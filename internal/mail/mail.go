// Package mail is what OwnBridge does with a mail account, whatever
// protocol it speaks: the Backend interface the MCP layer works through,
// the types of its inputs and results, and the errors callers map to
// sentences. It is the counterpart of OwnMail's internal/mail/client, so
// the MCP layer can map results 1:1 to OwnMail's tool outputs, but it
// knows nothing about MCP, HTTP or rights: control decides what a caller
// may do before a Backend is called, and applies the recipient check for
// sending between Prepare and Deliver.
//
// The drivers live below it: imapdriver (IMAP and SMTP submission, the
// first one) and, later, a JMAP driver. Each driver owns the format of its
// message ids ("<account address>/…", so the MCP layer finds the account
// of an id by its prefix); imapdriver's are mailid ids.
//
// From ownmail internal/mail/client (67b3447), adapted: remote accounts
// behind a driver instead of the local store and submission pipeline; no
// rights or directory.
package mail

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/compose"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// Limits (as OwnMail's client where they apply).
const (
	// MaxIDs is the most message ids one call takes.
	MaxIDs = 1000
	// PageSize is how many messages a search returns at most per page.
	PageSize = 50
	// SearchBytes and SearchTime bound one search call (and one thread
	// lookup) when a driver is not told otherwise.
	SearchBytes = 256 << 20
	SearchTime  = 10 * time.Second
	// MaxThread is the most messages Thread returns.
	MaxThread = 100
	// MaxFolderName is the longest folder name accepted, in bytes.
	MaxFolderName = 200
)

// Errors. Callers show an *InvalidError's text as it is; the others are
// fixed sentences.
var (
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("the mail server does not allow this")
	ErrTooLarge  = errors.New("the message is too large")
	ErrOverQuota = errors.New("the mailbox is full")
	ErrExists    = errors.New("a folder of that name exists already")
	// ErrBusy: no connection to the account became free in time.
	ErrBusy = errors.New("too many requests for this account at once; try again in a moment")
	// ErrUnavailable: the server could not be reached, refused the sign-in
	// or broke the connection. The error also unwraps to the
	// *remote.Error with the stable code (errors.As) when there is one.
	ErrUnavailable = errors.New("the mail server is not available")
	// ErrNotSupported: the account's server (or its driver) does not offer
	// this, e.g. an out-of-office reply without ManageSieve. Capabilities
	// tell beforehand.
	ErrNotSupported = errors.New("the mail server of this account does not offer this")
	// ErrHandWritten: the out-of-office reply is part of filters written
	// in a mail program; OwnBridge does not replace them.
	ErrHandWritten = errors.New("this mailbox's filters were written in a mail program; change the out-of-office reply there")
)

// InvalidError is a mistake in the caller's input, with a text for people.
type InvalidError struct{ Msg string }

func (e *InvalidError) Error() string { return e.Msg }

// Invalid is an *InvalidError with a formatted text.
func Invalid(format string, args ...any) error {
	return &InvalidError{Msg: fmt.Sprintf(format, args...)}
}

// unavailableError is ErrUnavailable with the remote error behind it.
// Its text has only the stable code, never server text: the detail (already
// cleaned) is there for callers that unwrap it.
type unavailableError struct{ re *remote.Error }

func (e *unavailableError) Error() string {
	return ErrUnavailable.Error() + " (" + e.re.Code + ")"
}

func (e *unavailableError) Unwrap() []error { return []error{ErrUnavailable, e.re} }

// Unavailable is ErrUnavailable for the failure re (a connection, the
// sign-in or the protocol).
func Unavailable(re *remote.Error) error { return &unavailableError{re: re} }

// ServerError is a command the server refused for a reason the driver
// does not know. Text is the server's text, cleaned.
type ServerError struct{ Text string }

func (e *ServerError) Error() string {
	if e.Text == "" {
		return "the mail server refused this"
	}
	return "the mail server refused this: " + e.Text
}

// Account is one mail account as the drivers need it. bridge fills it
// from the stored account; passwords are opened only when a connection is
// made (the credential functions).
type Account struct {
	ID          string
	Address     string // primary address
	DisplayName string
	// Identities are further sender addresses ("ann@example.org" or
	// "Ann <ann@example.org>").
	Identities []string
	// Protocol is ProtocolIMAP or ProtocolJMAP: the driver that works on
	// the account.
	Protocol string
	// Caps are what the account's servers offered at the last connection
	// test (stored with the account). A driver offers at most these.
	Caps Capabilities
	// SentCopy is "auto", "on" or "off" (see the driver's Deliver).
	SentCopy string
	// SentFolder, DraftsFolder and TrashFolder override the detected
	// folders ("" = detect); a server name or the name with "/".
	SentFolder, DraftsFolder, TrashFolder string
	// IMAP and SMTP sign in to the account's IMAP and SMTP servers.
	IMAP, SMTP func(ctx context.Context) (remote.Creds, error)
	// JMAPURL is the JMAP session address ("" when the account has none);
	// JMAP signs in there (Endpoint.Username, Password, Pin; the host is
	// the URL's).
	JMAPURL string
	JMAP    func(ctx context.Context) (remote.Creds, error)
	// Vacation reaches the out-of-office reply when it is kept apart from
	// the mail protocol (ManageSieve for IMAP accounts); nil when the
	// account has none.
	Vacation Vacation
}

// Addr is the account's address lowercased, as ids carry it.
func (a *Account) Addr() string { return strings.ToLower(strings.TrimSpace(a.Address)) }

// Sender checks a sender address: the account's address or one of its
// identities. It returns the address and the name to show with it (the
// one given, else the account's or identity's).
func (a *Account) Sender(from string) (addr, name string, err error) {
	if strings.TrimSpace(from) == "" {
		from = a.Address
	}
	p, err := compose.ParseAddress(from)
	if err != nil {
		return "", "", Invalid("the sender address is not valid")
	}
	addr = strings.ToLower(p.Address)
	name = p.Name
	if addr == compose.NormalizeAddress(a.Address) {
		if name == "" {
			name = a.DisplayName
		}
		return addr, name, nil
	}
	for _, id := range a.Identities {
		ip, err := compose.ParseAddress(id)
		if err != nil || strings.ToLower(ip.Address) != addr {
			continue
		}
		if name == "" {
			name = ip.Name
		}
		return addr, name, nil
	}
	return "", "", Invalid("%s is not an address of this account; use its address or one of its sender addresses", addr)
}

// Self are the account's own addresses (left out of reply-all).
func (a *Account) Self() []string { return append([]string{a.Address}, a.Identities...) }

// DomainOf is the part of addr after the last "@".
func DomainOf(addr string) string { return addr[strings.LastIndexByte(addr, '@')+1:] }

// ComposeErr turns compose's input errors into this package's.
func ComposeErr(err error) error {
	var ce *compose.InvalidError
	if errors.As(err, &ce) {
		return &InvalidError{Msg: ce.Msg}
	}
	return err
}
