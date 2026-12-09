package remote

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
)

// Stable codes of a connection test (and of *Error). The web interface
// translates them; never rename one.
const (
	CodeOK              = "ok"
	CodeDNS             = "dns"               // the host name has no address
	CodeBlockedAddress  = "blocked_address"   // the host is not on the internet
	CodeConnect         = "connect"           // no connection, or it broke
	CodeTimeout         = "timeout"           // the server did not answer in time
	CodeTLS             = "tls"               // no secure connection
	CodeCertUntrusted   = "cert_untrusted"    // certificate not valid for the host; Cert is filled
	CodeCertPinMismatch = "cert_pin_mismatch" // not the confirmed certificate; Cert is filled
	CodeAuth            = "auth"              // signing in failed
	CodeStartTLSMissing = "starttls_missing"  // the server does not offer STARTTLS
	CodeProtocol        = "protocol"          // the server answered something unexpected
	CodeNotFound        = "not_found"         // DAV: no calendars or address books there
	CodeTooLarge        = "too_large"         // the server sent more than allowed
)

// maxDetail is the most bytes of server text kept.
const maxDetail = 300

// TestResult is the answer of a connection test, as the web API returns
// it.
type TestResult struct {
	OK      bool      `json:"ok"`
	Code    string    `json:"code"`
	Detail  string    `json:"detail,omitempty"` // cleaned server text or a fixed sentence
	Cert    *CertInfo `json:"cert,omitempty"`
	Folders int       `json:"folders,omitempty"` // IMAP folders, calendars or address books
}

// Error is a failed connection or sign-in with a stable code. Detail is
// already cleaned: it never contains the password or the user name, so
// it may be logged and shown in the connection test.
type Error struct {
	Code   string
	Detail string
	Cert   *CertInfo
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return e.Code
	}
	return e.Code + ": " + e.Detail
}

// Result turns err into a test result (nil: ok).
func Result(err error) TestResult {
	if err == nil {
		return TestResult{OK: true, Code: CodeOK}
	}
	var e *Error
	if !errors.As(err, &e) {
		e = Classify(err, nil, CodeProtocol)
	}
	return TestResult{Code: e.Code, Detail: e.Detail, Cert: e.Cert}
}

// Fail makes an *Error with a fixed or cleaned detail.
func Fail(code, detail string, secrets ...string) *Error {
	return &Error{Code: code, Detail: Clean(detail, secrets...)}
}

// Code returns the code of err when it is an *Error ("" otherwise).
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Classify turns a failure of dialing, TLS or reading into an *Error.
// hs is the handshake of the connection (for the certificate of a pin
// mismatch; may be nil). fallback is the code when nothing more specific
// applies. secrets are removed from the detail.
func Classify(err error, hs *Handshake, fallback string, secrets ...string) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	var blocked *netguard.BlockedError
	var lookup *netguard.LookupError
	var ce *tls.CertificateVerificationError
	var ue x509.UnknownAuthorityError
	var he x509.HostnameError
	var ie x509.CertificateInvalidError
	var ae tls.AlertError
	var re tls.RecordHeaderError
	var ne net.Error
	switch {
	case errors.As(err, &blocked):
		return &Error{Code: CodeBlockedAddress, Detail: Clean(blocked.Error())}
	case errors.As(err, &lookup):
		return &Error{Code: CodeDNS, Detail: Clean(lookup.Error())}
	case errors.Is(err, netguard.ErrTooMuch):
		return &Error{Code: CodeTooLarge, Detail: netguard.ErrTooMuch.Error()}
	case errors.Is(err, ErrPinMismatch):
		return &Error{Code: CodeCertPinMismatch, Detail: ErrPinMismatch.Error(), Cert: hs.Cert()}
	case errors.As(err, &ce):
		return &Error{Code: CodeCertUntrusted, Detail: "the certificate is not valid for this server name", Cert: CertFromError(err)}
	case errors.As(err, &ue), errors.As(err, &he), errors.As(err, &ie):
		return &Error{Code: CodeCertUntrusted, Detail: "the certificate is not valid for this server name", Cert: hs.Cert()}
	case errors.As(err, &ae), errors.As(err, &re), strings.HasPrefix(err.Error(), "tls: "):
		return &Error{Code: CodeTLS, Detail: Clean(err.Error(), secrets...)}
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return &Error{Code: CodeTimeout, Detail: "the server did not answer in time"}
	case errors.Is(err, context.Canceled):
		return &Error{Code: CodeConnect, Detail: "the connection was cancelled"}
	}
	var oe *net.OpError
	if errors.As(err, &oe) && oe.Op == "dial" {
		return &Error{Code: CodeConnect, Detail: Clean(err.Error(), secrets...)}
	}
	return &Error{Code: fallback, Detail: Clean(err.Error(), secrets...)}
}

// Clean turns a message of a remote server (or an error that may quote
// one) into text that may be logged and shown: every secret (password,
// user name) is replaced by "***", also in quoted form; only printable
// characters of valid UTF-8 remain, on one line, at most 300 bytes.
//
// From ownmail internal/mail/transfer/remote.go cleanText (67b3447),
// adapted: several secrets (longest first, so a user name inside the
// password cannot leave the rest of it behind), non-printable characters
// removed, cut by bytes instead of runes.
func Clean(msg string, secrets ...string) string {
	secrets = slices.Clone(secrets)
	slices.SortFunc(secrets, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	// Replaced before and after normalising, so neither removing invalid
	// bytes nor joining whitespace can put a secret back together.
	msg = hide(strings.ToValidUTF8(msg, ""), secrets)
	msg = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, msg)
	// A secret that is not valid UTF-8 could have split a character.
	msg = strings.ToValidUTF8(hide(strings.Join(strings.Fields(msg), " "), secrets), "")
	if len(msg) > maxDetail {
		cut := maxDetail - len("…")
		for cut > 0 && !utf8.RuneStart(msg[cut]) {
			cut--
		}
		msg = msg[:cut] + "…"
	}
	return msg
}

func hide(msg string, secrets []string) string {
	for _, s := range secrets {
		if s == "" {
			continue
		}
		msg = strings.ReplaceAll(msg, s, "***")
		if q := strconv.Quote(s); len(q) > 2 && q[1:len(q)-1] != s {
			msg = strings.ReplaceAll(msg, q[1:len(q)-1], "***")
		}
	}
	return msg
}
