// Package dav builds CalDAV and CardDAV clients (emersion/go-webdav) on
// the guarded HTTP transport, finds an account's calendar and address
// book homes (RFC 6764) and tests a DAV account.
package dav

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
	"github.com/emersion/go-webdav/carddav"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// Bounds of DAV requests (tests may shorten them).
var (
	// MaxResponseBytes caps every response body: a calendar query answer
	// is parsed in memory whole.
	MaxResponseBytes int64 = 16 << 20
	// Timeout bounds one request including its body.
	Timeout = 60 * time.Second
)

// Account is how to reach one DAV account.
type Account struct {
	Guard    netguard.Policy
	Username string
	Password string
	Pin      string // SHA-256 of the leaf certificate, "" = normal verification
}

// certs remembers the handshake of the latest connection of a client, for
// the certificate a test reports.
type certs struct {
	mu   sync.Mutex
	last *remote.Handshake
}

func (c *certs) cert() *remote.CertInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last.Cert()
}

func (c *certs) handshake() *remote.Handshake {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}

// httpClient is the guarded client with TLS (pin) per connection.
func (a Account) httpClient(followOtherHosts bool) (*http.Client, *certs) {
	cs := &certs{}
	hc := a.Guard.HTTPClient(netguard.HTTPOptions{
		TLS: func(host string) *tls.Config {
			conf, hs := remote.NewTLS(host, a.Pin, a.Guard.RootCAs)
			cs.mu.Lock()
			cs.last = hs
			cs.mu.Unlock()
			return conf
		},
		MaxBodyBytes:     MaxResponseBytes,
		Timeout:          Timeout,
		FollowOtherHosts: followOtherHosts,
	})
	return hc, cs
}

// HTTPClient returns a client that signs in with basic auth (only ever
// over https: the transport refuses anything else).
func (a Account) HTTPClient() webdav.HTTPClient {
	hc, _ := a.httpClient(false)
	return webdav.HTTPClientWithBasicAuth(hc, a.Username, a.Password)
}

// CalDAV returns a CalDAV client for endpoint (an https URL).
func (a Account) CalDAV(endpoint string) (*caldav.Client, error) {
	if err := checkURL(endpoint); err != nil {
		return nil, err
	}
	return caldav.NewClient(a.HTTPClient(), endpoint)
}

// CardDAV returns a CardDAV client for endpoint (an https URL).
func (a Account) CardDAV(endpoint string) (*carddav.Client, error) {
	if err := checkURL(endpoint); err != nil {
		return nil, err
	}
	return carddav.NewClient(a.HTTPClient(), endpoint)
}

func checkURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return remote.Fail(remote.CodeProtocol, "the address must be an https address")
	}
	return nil
}

// HTTPStatus returns the HTTP status of a failed go-webdav request (0
// when err is not one). go-webdav keeps its error type internal, so it
// is found by name.
func HTTPStatus(err error) int {
	for e := err; e != nil; e = errors.Unwrap(e) {
		v := reflect.ValueOf(e)
		if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
			continue
		}
		t := v.Elem().Type()
		if t.Name() == "HTTPError" && strings.HasPrefix(t.PkgPath(), "github.com/emersion/go-webdav") {
			if f := v.Elem().FieldByName("Code"); f.IsValid() && f.CanInt() {
				return int(f.Int())
			}
		}
	}
	return 0
}

// classify turns a failed DAV request into a *remote.Error.
func (a Account) classify(err error, cs *certs) *remote.Error {
	secrets := []string{a.Password, a.Username}
	switch status := HTTPStatus(err); {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return remote.Fail(remote.CodeAuth, fmt.Sprintf("the server refused the sign-in (%d)", status))
	case status == http.StatusNotFound:
		return remote.Fail(remote.CodeNotFound, "there is nothing at this address (404)")
	case status != 0:
		return remote.Fail(remote.CodeProtocol, fmt.Sprintf("the server answered %d %s", status, http.StatusText(status)))
	}
	if err != nil && strings.Contains(err.Error(), "webdav: unauthenticated") {
		return remote.Fail(remote.CodeAuth, "the server refused the sign-in")
	}
	var hs *remote.Handshake
	if cs != nil {
		hs = cs.handshake()
	}
	return remote.Classify(err, hs, remote.CodeProtocol, secrets...)
}

// abs makes path absolute against base. The result is always on base's
// host: path is a path (as go-webdav returns hrefs), never an address of
// its own, so "//other.host/x" stays a path on base's host.
func abs(base *url.URL, path string) string {
	if strings.HasPrefix(path, "/") {
		return (&url.URL{Scheme: base.Scheme, Host: base.Host, Path: path}).String()
	}
	ref, err := url.Parse(path)
	if err != nil || ref.Scheme != "" || ref.Host != "" {
		return ""
	}
	return base.ResolveReference(ref).String()
}

// sameOrigin tells whether a and b have the same scheme, host and port
// (443 when none is given): only there are credentials sent.
func sameOrigin(a, b *url.URL) bool {
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		return "443"
	}
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

// otherHost is the refusal of a home set or redirect on another host
// than the address the person entered: credentials never go there.
func otherHost(service string) *remote.Error {
	what := "calendar"
	if service == "carddav" {
		what = "contacts"
	}
	return remote.Fail(remote.CodeProtocol, what+" server points to another host")
}

// isOtherHost tells whether err is an otherHost refusal.
func isOtherHost(err error) bool {
	var re *remote.Error
	return errors.As(err, &re) && re.Code == remote.CodeProtocol &&
		(re.Detail == otherHost("caldav").Detail || re.Detail == otherHost("carddav").Detail)
}
