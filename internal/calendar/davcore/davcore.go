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

var (
	homeMu    sync.Mutex
	homeCache = map[string]homes{}
	// storedCache maps stored addresses to the homes they lead to.
	storedCache = map[storedKey]string{}
)

// ForgetHomes drops the cached homes of an account (after its settings
// changed).
func ForgetHomes(accountID string) {
	homeMu.Lock()
	delete(homeCache, accountID)
	for k := range storedCache {
		if k.account == accountID {
			delete(storedCache, k)
		}
	}
	homeMu.Unlock()
}

// storedHome is the home a stored address leads to. The connection test
// accepts a server or account address (https://host/dav/) when the
// server names the person's home there (dav.Home); the calendar and
// contact tools must then work in that home, not at the address itself.
// Found once per account, kind and address, and cached in memory.
func storedHome(ctx context.Context, a Account, da dav.Account, stored string, kind Kind) (string, error) {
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
	if a.ID != "" {
		homeMu.Lock()
		storedCache[key] = h
		homeMu.Unlock()
	}
	return h, nil
}

// Session is an account with its opened credentials and one home.
type Session struct {
	Account Account
	DAV     dav.Account
	// Home is the home URL; HomePath its path (with a trailing slash).
	Home     *url.URL
	HomePath string
}

// Open opens the credentials and finds the home of the kind.
func Open(ctx context.Context, a Account, kind Kind) (*Session, error) {
	if a.DAV == nil {
		return nil, unavailable(remote.Fail(remote.CodeAuth, "the account has no calendar and contacts access"))
	}
	da, err := a.DAV(ctx)
	if err != nil {
		return nil, Classify(err, false)
	}
	home := a.CalendarHome
	if kind == Contacts {
		home = a.ContactsHome
	}
	if home != "" {
		if home, err = storedHome(ctx, a, da, home, kind); err != nil {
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
			if a.ID != "" {
				homeMu.Lock()
				homeCache[a.ID] = h
				homeMu.Unlock()
			}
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
	return &Session{Account: a, DAV: da, Home: u, HomePath: hp}, nil
}

// Endpoint is the home URL, the endpoint of the DAV clients.
func (s *Session) Endpoint() string { return s.Home.String() }

// Classify is Classify with the session's secrets.
func (s *Session) Classify(err error, write bool) error {
	return Classify(err, write, Secrets(s.DAV)...)
}

// Owns tells whether a collection path from an id lies below the home.
func (s *Session) Owns(collection string) bool {
	return strings.HasPrefix(collection, s.HomePath) && len(collection) > len(s.HomePath)
}
