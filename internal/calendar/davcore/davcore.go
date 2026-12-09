// Package davcore holds what the calendar and contacts packages share:
// the account they work on, finding and caching its DAV homes, the
// errors they return, and the opaque ids of collections and objects.
package davcore

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/dav"
)

// Account is one account's calendar and contacts access.
type Account struct {
	// ID is the account's id (key of the discovery cache).
	ID string
	// Address is the account's primary address; it starts every id.
	Address string
	// DAV opens the account's DAV credentials (only when needed).
	DAV func(ctx context.Context) (dav.Account, error)
	// CalendarHome and ContactsHome are the stored home URLs; when one is
	// empty it is discovered once and cached in memory.
	CalendarHome, ContactsHome string
}

// Errors. Their texts are for people and never contain secrets.
var (
	ErrNotFound    = errors.New("not found")
	ErrConflict    = errors.New("it was changed meanwhile; read it again")
	ErrReadOnly    = errors.New("this can only be read")
	ErrUnavailable = errors.New("the server is not available")
)

// InvalidError is input that cannot be used; Msg says why.
type InvalidError struct{ Msg string }

func (e *InvalidError) Error() string { return e.Msg }

// Invalid makes an *InvalidError.
func Invalid(format string, args ...any) error {
	return &InvalidError{Msg: fmt.Sprintf(format, args...)}
}

// UnavailableError is a failed connection or an unexpected answer. It is
// ErrUnavailable for errors.Is and keeps the *remote.Error (and so its
// code) for errors.As and remote.Code.
type UnavailableError struct{ Cause *remote.Error }

func (e *UnavailableError) Error() string {
	return ErrUnavailable.Error() + ": " + e.Cause.Error()
}

// Is makes errors.Is(err, ErrUnavailable) true.
func (e *UnavailableError) Is(target error) bool { return target == ErrUnavailable }

// Unwrap returns the remote error.
func (e *UnavailableError) Unwrap() error { return e.Cause }

func unavailable(e *remote.Error) error { return &UnavailableError{Cause: e} }

// Classify turns a failed DAV request into one of the package errors.
// write tells whether the request changed something (403 then means
// read-only). secrets never appear in the result.
func Classify(err error, write bool, secrets ...string) error {
	if err == nil {
		return nil
	}
	var ue *UnavailableError
	var ie *InvalidError
	if errors.As(err, &ue) || errors.As(err, &ie) || errors.Is(err, ErrNotFound) ||
		errors.Is(err, ErrConflict) || errors.Is(err, ErrReadOnly) {
		return err
	}
	switch st := dav.HTTPStatus(err); {
	case st == http.StatusNotFound || st == http.StatusGone:
		return ErrNotFound
	case st == http.StatusPreconditionFailed:
		return ErrConflict
	case write && (st == http.StatusForbidden || st == http.StatusMethodNotAllowed):
		return ErrReadOnly
	case write && (st == http.StatusBadRequest || st == http.StatusConflict ||
		st == http.StatusRequestEntityTooLarge || st == http.StatusUnsupportedMediaType ||
		st == http.StatusUnprocessableEntity || st == http.StatusInsufficientStorage):
		return Invalid("the server refused the change (%d %s)", st, http.StatusText(st))
	case st == http.StatusUnauthorized || st == http.StatusForbidden:
		return unavailable(remote.Fail(remote.CodeAuth, fmt.Sprintf("the server refused the sign-in (%d)", st)))
	case st != 0:
		return unavailable(remote.Fail(remote.CodeProtocol, fmt.Sprintf("the server answered %d %s", st, http.StatusText(st))))
	}
	if strings.Contains(err.Error(), "webdav: unauthenticated") {
		return unavailable(remote.Fail(remote.CodeAuth, "the server refused the sign-in"))
	}
	return unavailable(remote.Classify(err, nil, remote.CodeProtocol, secrets...))
}

// Secrets are the strings of a that must never appear in errors.
func Secrets(a dav.Account) []string { return []string{a.Password, a.Username} }

// Kind of home.
type Kind int

const (
	Calendars Kind = iota
	Contacts
)

// Discover is dav.Discover (tests replace it).
var Discover = dav.Discover

// ResolveHome is dav.Home (tests replace it).
var ResolveHome = dav.Home

type homes struct{ calendar, contacts string }

// storedKey names a stored address of an account in storedCache.
type storedKey struct {
	account string
	kind    Kind
	url     string
}

// collKey names the listed collections of one home in collCache.
type collKey struct {
	account string
	kind    Kind
	home    string
	user    string
}

var (
	homeMu    sync.Mutex
	homeCache = map[string]homes{}
	// storedCache maps stored addresses to the homes they lead to.
	storedCache = map[storedKey]string{}
	// collCache holds the collections the server listed in a home
	// (calendars or address books): only those are accepted in ids.
	collCache = map[collKey]map[string]bool{}
	// homeGen counts the ForgetHomes of each account. A lookup started
	// before a ForgetHomes stores nothing: its answer may be outdated.
	homeGen = map[string]uint64{}
)

// ForgetHomes drops the cached homes and collections of an account
// (after its settings changed).
func ForgetHomes(accountID string) {
	homeMu.Lock()
	homeGen[accountID]++
	delete(homeCache, accountID)
	for k := range storedCache {
		if k.account == accountID {
			delete(storedCache, k)
		}
	}
	for k := range collCache {
		if k.account == accountID {
			delete(collCache, k)
		}
	}
	homeMu.Unlock()
}

// generation is the account's current generation (see homeGen).
func generation(accountID string) uint64 {
	homeMu.Lock()
	defer homeMu.Unlock()
	return homeGen[accountID]
}

// remember runs store under the lock when accountID is set and no
// ForgetHomes ran since gen was read.
func remember(accountID string, gen uint64, store func()) {
	if accountID == "" {
		return
	}
	homeMu.Lock()
	if homeGen[accountID] == gen {
		store()
	}
	homeMu.Unlock()
}

// storedHome is the home a stored address leads to. The connection test
// accepts a server or account address (https://host/dav/) when the
// server names the person's home there (dav.Home); the calendar and
// contact tools must then work in that home, not at the address itself.
// Found once per account, kind and address, and cached in memory.
func storedHome(ctx context.Context, a Account, da dav.Account, stored string, kind Kind, gen uint64) (string, error) {
	key := storedKey{a.ID, kind, stored}
	homeMu.Lock()
	h, ok := storedCache[key]
	homeMu.Unlock()
	if ok {
		return h, nil
	}
	service := "caldav"
	if kind == Contacts {
		service = "carddav"
	}
	h, err := ResolveHome(ctx, da, stored, service)
	if err != nil {
		return "", err
	}
	remember(a.ID, gen, func() { storedCache[key] = h })
	return h, nil
}

// Session is an account with its opened credentials and one home.
type Session struct {
	Account Account
	DAV     dav.Account
	// Home is the home URL; HomePath its path (with a trailing slash).
	Home     *url.URL
	HomePath string
	kind     Kind
	gen      uint64
}

// Open opens the credentials and finds the home of the kind.
func Open(ctx context.Context, a Account, kind Kind) (*Session, error) {
	if a.DAV == nil {
		return nil, unavailable(remote.Fail(remote.CodeAuth, "the account has no calendar and contacts access"))
	}
	gen := generation(a.ID)
	da, err := a.DAV(ctx)
	if err != nil {
		return nil, Classify(err, false)
	}
	home := a.CalendarHome
	if kind == Contacts {
		home = a.ContactsHome
	}
	if home != "" {
		if home, err = storedHome(ctx, a, da, home, kind, gen); err != nil {
			return nil, Classify(err, false, Secrets(da)...)
		}
	} else {
		homeMu.Lock()
		h, ok := homeCache[a.ID]
		homeMu.Unlock()
		if !ok {
			cal, card, err := Discover(ctx, da.Guard, a.Address, da.Username, da.Password, da.Pin)
			if err != nil {
				return nil, Classify(err, false, Secrets(da)...)
			}
			h = homes{calendar: cal, contacts: card}
			remember(a.ID, gen, func() { homeCache[a.ID] = h })
		}
		home = h.calendar
		if kind == Contacts {
			home = h.contacts
		}
		if home == "" {
			return nil, ErrNotFound
		}
	}
	u, err := url.Parse(home)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, unavailable(remote.Fail(remote.CodeProtocol, "the stored address is not an https address"))
	}
	hp := u.Path
	if !strings.HasSuffix(hp, "/") {
		hp += "/"
	}
	return &Session{Account: a, DAV: da, Home: u, HomePath: hp, kind: kind, gen: gen}, nil
}

// Endpoint is the home URL, the endpoint of the DAV clients.
func (s *Session) Endpoint() string { return s.Home.String() }

// Classify is Classify with the session's secrets.
func (s *Session) Classify(err error, write bool) error {
	return Classify(err, write, Secrets(s.DAV)...)
}

// Owns tells whether a collection path lies below the home. It is only
// a first filter of a listing: a home may be "/" or a base shared by
// calendars and address books, so ids are checked with Listed.
func (s *Session) Owns(collection string) bool {
	return strings.HasPrefix(collection, s.HomePath) && len(collection) > len(s.HomePath)
}

func (s *Session) collKey() collKey {
	return collKey{account: s.Account.ID, kind: s.kind, home: s.Home.String(), user: s.DAV.Username}
}

// Remember caches the collections a listing of the home returned (the
// calendars that hold events, or the address books), as Listed uses them.
func (s *Session) Remember(paths []string) {
	set := make(map[string]bool, len(paths))
	for _, p := range paths {
		set[p] = true
	}
	key := s.collKey()
	remember(s.Account.ID, s.gen, func() { collCache[key] = set })
}

// Listed tells whether collection is one of the collections the server
// lists in the home (a calendar for a calendar session, an address book
// for a contacts session). The listing is cached; on a miss it is asked
// for once more (a collection may be new). list returns the paths of
// the listed collections.
func (s *Session) Listed(ctx context.Context, collection string, list func(context.Context) ([]string, error)) (bool, error) {
	if !s.Owns(collection) {
		return false, nil
	}
	key := s.collKey()
	homeMu.Lock()
	set, ok := collCache[key]
	found := set[collection]
	homeMu.Unlock()
	if ok && found {
		return true, nil
	}
	paths, err := list(ctx)
	if err != nil {
		return false, err
	}
	s.Remember(paths)
	for _, p := range paths {
		if p == collection {
			return true, nil
		}
	}
	return false, nil
}
