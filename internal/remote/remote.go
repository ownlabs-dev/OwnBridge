// Package remote holds what all connections to remote mail, calendar and
// contacts servers share: where a server is (Endpoint), how to sign in
// (Creds), TLS with optional certificate pinning, the stable result codes
// of a connection test and the cleaning of server messages so that a
// password never reaches a log, an API answer or a tool error.
package remote

import (
	"errors"
	"net"
	"strconv"
	"strings"
)

// TLS modes of an Endpoint. Plain connections do not exist.
const (
	TLSImplicit = "tls"      // TLS from the first byte (IMAP 993, SMTP 465)
	TLSStartTLS = "starttls" // plain greeting, then STARTTLS (IMAP 143, SMTP 587)
)

// maxCredential bounds user names and passwords (as OwnMail's import).
const maxCredential = 1024

// Endpoint is where a remote server is and who signs in there.
type Endpoint struct {
	Host     string
	Port     int
	TLS      string // TLSImplicit or TLSStartTLS
	Username string
}

// Addr is host:port for dialing.
func (e Endpoint) Addr() string { return net.JoinHostPort(e.Host, strconv.Itoa(e.Port)) }

// Creds is an endpoint with the password (opened from its seal only to
// sign in) and the pinned certificate fingerprint ("" = normal
// verification).
type Creds struct {
	Endpoint
	Password string
	Pin      string
}

// Validate checks host, port and TLS mode. The user name may be empty
// (autodetect results carry none yet).
func (e Endpoint) Validate() error {
	if !ValidHost(e.Host) {
		return errors.New("the server name is not valid")
	}
	if e.Port < 1 || e.Port > 65535 {
		return errors.New("the port is not valid")
	}
	if e.TLS != TLSImplicit && e.TLS != TLSStartTLS {
		return errors.New("the connection must use TLS or STARTTLS")
	}
	if len(e.Username) > maxCredential || strings.ContainsAny(e.Username, "\x00\r\n") {
		return errors.New("the user name is not valid")
	}
	return nil
}

// Validate checks the endpoint, that user name and password are there
// and contain nothing that could break a protocol line, and the pin.
func (c Creds) Validate() error {
	if err := c.Endpoint.Validate(); err != nil {
		return err
	}
	if c.Username == "" {
		return errors.New("the user name is missing")
	}
	if c.Password == "" || len(c.Password) > maxCredential || strings.ContainsAny(c.Password, "\x00\r\n") {
		return errors.New("the password is missing or not valid")
	}
	if c.Pin != "" && NormalizePin(c.Pin) == "" {
		return errors.New("the certificate fingerprint is not valid")
	}
	return nil
}

// From ownmail internal/mail/transfer/remote.go (67b3447), adapted:
// exported, trailing dot and case are the caller's business (Normalize).

// ValidHost accepts an IP address or a DNS name of letters, digits,
// hyphens and underscores (internationalised names in their ASCII form).
func ValidHost(h string) bool {
	if net.ParseIP(h) != nil {
		return true
	}
	if h == "" || len(h) > 253 {
		return false
	}
	for _, l := range strings.Split(h, ".") {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for i := 0; i < len(l); i++ {
			c := l[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}

// NormalizeHost trims spaces and a trailing dot and lower-cases a host
// name, so stored hosts compare equal.
func NormalizeHost(h string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(h), "."))
}
