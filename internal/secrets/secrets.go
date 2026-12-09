// Package secrets seals what OwnBridge must keep but never show: account
// passwords and messages waiting for a person to send them.
//
// It uses envelope encryption with one data key per user:
//
//   - The master key (Master) seals only the users' data keys. By default
//     it is a panzerschrank Box with the key in <data>/secret.key
//     (OpenFile); the key source is an interface so the master key can
//     live somewhere other than a file.
//   - Every user has a random 32-byte data key, stored sealed in their
//     user row (users.sealed_key) under the purpose UserKeyPurpose.
//   - Account passwords and pending sends are sealed with a panzerschrank
//     Box built from the owner's data key (UserBox).
//
// Deleting a user deletes their row and with it the only copy of their
// data key: copies of the database (backups) can no longer open their
// passwords once the row is gone everywhere (crypto-shredding).
//
// Every purpose is authenticated with the sealed value: a value opens
// only under the purpose it was sealed with. Binding the user id, account
// id or pending send id into the purpose means a sealed value copied to
// another row does not open there.
package secrets

import (
	"encoding/base64"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/ownlabs-dev/panzerschrank"
)

// The purpose strings are FROZEN: every sealed value in every existing
// database depends on them byte for byte. Changing one makes every user
// key, account password or pending message sealed with it unreadable, and
// people would have to enter all their passwords again. Never change
// them; add a new one for a new kind of secret.
const (
	// userKeyPurpose is followed by the user id.
	userKeyPurpose = "ownbridge user key\x00"
	// accountPurpose is followed by the account id, "\x00" and the kind
	// ("imap", "smtp", "dav" or "jmap").
	accountPurpose = "ownbridge account secret\x00"
	// pendingPurpose is followed by the pending send's id.
	pendingPurpose = "ownbridge pending send\x00"
)

// Kinds of account secrets.
const (
	KindIMAP = "imap"
	KindSMTP = "smtp"
	KindDAV  = "dav"
	KindJMAP = "jmap"
)

// ErrDecrypt: a sealed value does not open (another key, another purpose
// or damaged data). It never says more, so it cannot leak anything.
var ErrDecrypt = errors.New("a stored secret could not be opened; it was sealed with another key or belongs to another record")

// UserKeyPurpose is the purpose a user's data key is sealed under with
// the master key.
func UserKeyPurpose(userID string) string { return userKeyPurpose + userID }

// AccountPurpose is the purpose an account secret of kind is sealed
// under with the owner's data key.
func AccountPurpose(accountID, kind string) string {
	return accountPurpose + accountID + "\x00" + kind
}

// PendingPurpose is the purpose a pending send's message and summary are
// sealed under with the owner's data key.
func PendingPurpose(id string) string { return pendingPurpose + id }

// Master seals and opens the users' data keys. The file key (OpenFile) is
// the default; another key source can implement it.
// Implementations must authenticate purpose and fail on any change.
type Master interface {
	Seal(plaintext []byte, purpose string) ([]byte, error)
	Open(sealed []byte, purpose string) ([]byte, error)
}

// fileMaster is a Master on a panzerschrank Box.
type fileMaster struct{ b *panzerschrank.Box }

func (m fileMaster) Seal(plaintext []byte, purpose string) ([]byte, error) {
	return m.b.Seal(plaintext, purpose), nil
}

func (m fileMaster) Open(sealed []byte, purpose string) ([]byte, error) {
	return m.b.Open(sealed, purpose)
}

// OpenFile is the master key in <dataDir>/secret.key, created (mode 0600)
// when it does not exist yet. Losing the file means every account password
// has to be entered again.
func OpenFile(dataDir string) (Master, error) {
	b, err := panzerschrank.OpenKeyFile(filepath.Join(dataDir, panzerschrank.KeyFile))
	if err != nil {
		return nil, fmt.Errorf("secret key: %w", err)
	}
	return fileMaster{b: b}, nil
}

// MasterFromKey is a master on a raw key (panzerschrank.KeySize bytes),
// for tests.
func MasterFromKey(key []byte) (Master, error) {
	b, err := panzerschrank.New(key)
	if err != nil {
		return nil, err
	}
	return fileMaster{b: b}, nil
}

// userKeyCache is how long an opened user key stays in memory, so not
// every MCP call opens it with the master again (which may be a remote
// service).
const userKeyCache = 5 * time.Minute

// Box opens users' data keys with the master and hands out their UserBox.
type Box struct {
	master Master
	// Now is the clock of the cache; tests may set it.
	Now func() time.Time

	mu    sync.Mutex
	cache map[string]cachedKey
}

type cachedKey struct {
	sealed  string // the sealed key it was opened from
	box     *panzerschrank.Box
	expires time.Time
}

// New returns a Box on master.
func New(master Master) *Box {
	return &Box{master: master, Now: time.Now, cache: map[string]cachedKey{}}
}

// Open is New with the file master in dataDir (OpenFile).
func Open(dataDir string) (*Box, error) {
	m, err := OpenFile(dataDir)
	if err != nil {
		return nil, err
	}
	return New(m), nil
}

// NewRandom returns a Box with a fresh random master key, for tests.
func NewRandom() *Box {
	m, err := MasterFromKey(panzerschrank.GenerateKey())
	if err != nil {
		// A generated key always has the right size.
		panic(err)
	}
	return New(m)
}

// NewUserKey makes a data key for a new user and returns it sealed with
// the master, as text for the user row.
func (b *Box) NewUserKey(userID string) (string, error) {
	if userID == "" {
		return "", errors.New("a user key needs the user id")
	}
	sealed, err := b.master.Seal(panzerschrank.GenerateKey(), UserKeyPurpose(userID))
	if err != nil {
		return "", fmt.Errorf("seal a user key: %w", err)
	}
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// User returns the box of a user from the sealed key in their row. The
// opened key is kept in memory for a few minutes; it is never logged.
func (b *Box) User(userID, sealedKey string) (*UserBox, error) {
	if userID == "" || sealedKey == "" {
		return nil, ErrDecrypt
	}
	now := b.Now()
	b.mu.Lock()
	c, ok := b.cache[userID]
	b.mu.Unlock()
	if ok && c.sealed == sealedKey && now.Before(c.expires) {
		return &UserBox{b: c.box}, nil
	}
	raw, err := base64.StdEncoding.DecodeString(sealedKey)
	if err != nil {
		return nil, ErrDecrypt
	}
	key, err := b.master.Open(raw, UserKeyPurpose(userID))
	if err != nil {
		return nil, ErrDecrypt
	}
	box, err := panzerschrank.New(key)
	clear(key)
	if err != nil {
		return nil, ErrDecrypt
	}
	b.mu.Lock()
	// Drop what expired while we are here, so the cache never grows with
	// users that are not used any more.
	for id, c := range b.cache {
		if !now.Before(c.expires) {
			delete(b.cache, id)
		}
	}
	b.cache[userID] = cachedKey{sealed: sealedKey, box: box, expires: now.Add(userKeyCache)}
	b.mu.Unlock()
	return &UserBox{b: box}, nil
}

// Forget drops a user's key from memory (the user was deleted).
func (b *Box) Forget(userID string) {
	b.mu.Lock()
	delete(b.cache, userID)
	b.mu.Unlock()
}

// UserBox seals and opens one user's secrets with their data key.
type UserBox struct {
	b *panzerschrank.Box
}

func checkKind(kind string) error {
	switch kind {
	case KindIMAP, KindSMTP, KindDAV, KindJMAP:
		return nil
	}
	return fmt.Errorf("unknown kind of account secret %q", kind)
}

// SealAccount seals an account's password of kind, as text for the
// database.
func (u *UserBox) SealAccount(accountID, kind, plaintext string) (string, error) {
	if accountID == "" {
		return "", errors.New("an account secret needs the account id")
	}
	if err := checkKind(kind); err != nil {
		return "", err
	}
	return u.b.SealString(plaintext, AccountPurpose(accountID, kind)), nil
}

// OpenAccount opens what SealAccount returned for the same account and
// kind.
func (u *UserBox) OpenAccount(accountID, kind, sealed string) (string, error) {
	if err := checkKind(kind); err != nil {
		return "", err
	}
	out, err := u.b.OpenString(sealed, AccountPurpose(accountID, kind))
	if err != nil {
		return "", ErrDecrypt
	}
	return out, nil
}

// SealPending seals a pending send's data.
func (u *UserBox) SealPending(id string, plaintext []byte) ([]byte, error) {
	if id == "" {
		return nil, errors.New("a pending send needs its id")
	}
	return u.b.Seal(plaintext, PendingPurpose(id)), nil
}

// OpenPending opens what SealPending returned for the same id.
func (u *UserBox) OpenPending(id string, sealed []byte) ([]byte, error) {
	out, err := u.b.Open(sealed, PendingPurpose(id))
	if err != nil {
		return nil, ErrDecrypt
	}
	return out, nil
}
