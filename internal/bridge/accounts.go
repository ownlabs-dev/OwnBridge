package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"

	"github.com/ownlabs-dev/ownbridge/internal/calendar"
	"github.com/ownlabs-dev/ownbridge/internal/calendar/davcore"
	"github.com/ownlabs-dev/ownbridge/internal/contacts"
	"github.com/ownlabs-dev/ownbridge/internal/control"
	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/dav"
	"github.com/ownlabs-dev/ownbridge/internal/remote/imap"
	"github.com/ownlabs-dev/ownbridge/internal/secrets"
	"github.com/ownlabs-dev/ownbridge/internal/store"
)

// Accounts builds the accounts the mail, calendar and contacts packages
// work on. Only call it for an account a control.Access allowed the
// operation on: it checks no rights. Passwords are opened from their seal
// only when a connection is made (control.AccountCreds), never kept.
type Accounts struct {
	Control *control.Service
	// Guard is what calendar and contacts connections go through (mail's
	// is mail.Service's).
	Guard netguard.Policy
	// Settings reads what the packages need of an account besides its
	// rights and credentials (the sent copy mode and folder overrides);
	// nil uses the defaults. Use StoreSettings.
	Settings func(ctx context.Context, accountID string) (AccountSettings, error)
	// Pool is mail's connection pool. When an account's connection
	// settings or passwords changed since it was last used (control has no
	// callback for that), its pooled connections and its cached calendar
	// and contacts homes are dropped, so the new ones are used at once.
	Pool *imap.Pool

	mu   sync.Mutex
	seen map[string]string // account id → AccountSettings.Fingerprint
}

// AccountSettings are an account's choices about its folders and its
// calendar and contacts addresses ("" = none).
type AccountSettings struct {
	SentCopy                              string
	SentFolder, DraftsFolder, TrashFolder string
	CalendarURL, ContactsURL              string
	// Fingerprint changes whenever how the account connects changes:
	// servers, user names, pins or a password (its seal changes).
	Fingerprint string
}

// StoreSettings reads AccountSettings from the store (no secrets).
func StoreSettings(st *store.Store) func(ctx context.Context, accountID string) (AccountSettings, error) {
	return func(ctx context.Context, accountID string) (AccountSettings, error) {
		a, err := st.Account(ctx, accountID)
		if err != nil {
			return AccountSettings{}, err
		}
		h := sha256.New()
		for _, v := range []any{a.IMAP, a.SMTP, a.DAV, a.SecretIMAP, a.SecretSMTP, a.SecretDAV} {
			fmt.Fprintf(h, "%#v\x00", v)
		}
		return AccountSettings{SentCopy: a.SentCopy, SentFolder: a.SentFolder, DraftsFolder: a.DraftsFolder, TrashFolder: a.TrashFolder,
			CalendarURL: a.DAV.CalendarURL, ContactsURL: a.DAV.ContactsURL, Fingerprint: hex.EncodeToString(h.Sum(nil))}, nil
	}
}

// changed drops what is cached for an account whose connection settings
// changed since it was last used.
func (b *Accounts) changed(accountID string, set AccountSettings) {
	if set.Fingerprint == "" {
		return
	}
	b.mu.Lock()
	if b.seen == nil {
		b.seen = map[string]string{}
	}
	old, known := b.seen[accountID]
	b.seen[accountID] = set.Fingerprint
	b.mu.Unlock()
	if !known || old == set.Fingerprint {
		return
	}
	if b.Pool != nil {
		b.Pool.Forget(accountID)
	}
	davcore.ForgetHomes(accountID)
}

// Mail is the mail account of g.
func (b *Accounts) Mail(ctx context.Context, g *control.AccountGrant) (*mail.Account, error) {
	if g == nil {
		return nil, errors.New("bridge: no account")
	}
	ids := make([]string, 0, len(g.Identities))
	for _, id := range g.Identities {
		if id.DisplayName != "" {
			ids = append(ids, id.DisplayName+" <"+id.Address+">")
		} else {
			ids = append(ids, id.Address)
		}
	}
	return b.mailAccount(ctx, g.AccountID, g.Address, g.DisplayName, ids)
}

func (b *Accounts) mailAccount(ctx context.Context, accountID, address, displayName string, identities []string) (*mail.Account, error) {
	set := AccountSettings{SentCopy: mail.SentCopyAuto}
	if b.Settings != nil {
		var err error
		if set, err = b.settings(ctx, accountID); err != nil {
			return nil, err
		}
	}
	return &mail.Account{
		ID: accountID, Address: address, DisplayName: displayName, Identities: identities,
		SentCopy: set.SentCopy, SentFolder: set.SentFolder, DraftsFolder: set.DraftsFolder, TrashFolder: set.TrashFolder,
		IMAP: b.creds(accountID, secrets.KindIMAP),
		SMTP: b.creds(accountID, secrets.KindSMTP),
	}, nil
}

// creds opens an account's password when a connection is made.
func (b *Accounts) creds(accountID, kind string) func(ctx context.Context) (remote.Creds, error) {
	return func(ctx context.Context) (remote.Creds, error) {
		c, err := b.Control.AccountCreds(ctx, accountID, kind)
		if err != nil {
			return remote.Creds{}, err
		}
		return creds(c), nil
	}
}

// Calendar is the calendar account of g; ok is false when the account
// has no calendar address.
func (b *Accounts) Calendar(ctx context.Context, g *control.AccountGrant) (a calendar.Account, ok bool, err error) {
	set, err := b.settings(ctx, g.AccountID)
	if err != nil || set.CalendarURL == "" {
		return calendar.Account{}, false, err
	}
	return b.davAccount(g, set), true, nil
}

// Contacts is the contacts account of g; ok is false when the account has
// no contacts address.
func (b *Accounts) Contacts(ctx context.Context, g *control.AccountGrant) (a contacts.Account, ok bool, err error) {
	set, err := b.settings(ctx, g.AccountID)
	if err != nil || set.ContactsURL == "" {
		return contacts.Account{}, false, err
	}
	return b.davAccount(g, set), true, nil
}

func (b *Accounts) settings(ctx context.Context, accountID string) (AccountSettings, error) {
	if b.Settings == nil {
		return AccountSettings{}, nil
	}
	set, err := b.Settings(ctx, accountID)
	if err == nil {
		b.changed(accountID, set)
	}
	return set, err
}

// davAccount opens the DAV password when a connection is made.
func (b *Accounts) davAccount(g *control.AccountGrant, set AccountSettings) calendar.Account {
	id := g.AccountID
	return calendar.Account{ID: id, Address: g.Address, CalendarHome: set.CalendarURL, ContactsHome: set.ContactsURL,
		DAV: func(ctx context.Context) (dav.Account, error) {
			c, err := b.Control.AccountDAVCreds(ctx, id)
			if err != nil {
				return dav.Account{}, err
			}
			return dav.Account{Guard: b.Guard, Username: c.Username, Password: c.Password, Pin: c.Pin}, nil
		}}
}

// Sender sends messages a person approved in the queue (control.Sender)
// with mail.Service.Deliver: SMTP submission and the sent copy.
type Sender struct {
	Mail     *mail.Service
	Accounts *Accounts
	// Account reads the stored account (its address and identities) by
	// id; use StoreAccount.
	Account func(ctx context.Context, accountID string) (address, displayName string, err error)
}

var _ control.Sender = (*Sender)(nil)

// StoreAccount reads an account's address and name from the store.
func StoreAccount(st *store.Store) func(ctx context.Context, accountID string) (string, string, error) {
	return func(ctx context.Context, accountID string) (string, string, error) {
		a, err := st.Account(ctx, accountID)
		if err != nil {
			return "", "", err
		}
		return a.Address, a.DisplayName, nil
	}
}

// SendPending sends the message as it was queued: the envelope is the
// one checked when the program asked to send it.
func (s *Sender) SendPending(ctx context.Context, accountID, from string, rcpt []string, msg []byte) error {
	address, name, err := s.Account(ctx, accountID)
	if err != nil {
		return err
	}
	a, err := s.Accounts.mailAccount(ctx, accountID, address, name, nil)
	if err != nil {
		return err
	}
	sent, err := s.Mail.Deliver(ctx, a, mail.Prepared{From: from, Rcpt: rcpt, Msg: msg}, mail.DeliverOpts{})
	if err != nil {
		return err
	}
	_ = sent // the warning (no sent copy) has no one to go to here
	return nil
}
