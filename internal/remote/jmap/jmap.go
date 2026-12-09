// Package jmap is a small client for JMAP (RFC 8620) and JMAP for Mail
// (RFC 8621, with submission, identities and the vacation response) and
// Quotas (RFC 9425), on the guarded HTTP transport: https only, TLS with
// optional pinning, capped response bodies, credentials sent only to the
// origin of the session resource.
//
// It is written on encoding/json rather than on a JMAP library: JMAP is
// plain JSON over HTTPS, and the checks OwnBridge needs (where credentials
// may go, how much a server may send, which errors carry server text)
// sit between every request and its answer.
package jmap

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// Bounds of JMAP requests (tests may lower them).
var (
	// MaxResponseBytes caps every response body (API answers and
	// downloads); an answer is parsed in memory whole.
	MaxResponseBytes int64 = 32 << 20
	// MaxSessionBytes caps the session resource.
	MaxSessionBytes int64 = 1 << 20
	// MaxUploadBytes caps an upload (the server's maxSizeUpload may lower
	// it further).
	MaxUploadBytes int64 = 32 << 20
	// MaxRequestBytes caps a request body (the server's maxSizeRequest may
	// lower it further).
	MaxRequestBytes int64 = 10 << 20
	// Timeout bounds one HTTP request including its body.
	Timeout = 60 * time.Second
)

// Capabilities used here.
const (
	CapCore             = "urn:ietf:params:jmap:core"
	CapMail             = "urn:ietf:params:jmap:mail"
	CapSubmission       = "urn:ietf:params:jmap:submission"
	CapVacationResponse = "urn:ietf:params:jmap:vacationresponse"
	CapQuota            = "urn:ietf:params:jmap:quota"
	CapSieve            = "urn:ietf:params:jmap:sieve"
)

// Ways of signing in.
const (
	AuthBasic  = "basic"  // user name and password or app password
	AuthBearer = "bearer" // an API token (Fastmail, Stalwart API keys)
)

// maxCredential bounds user names and secrets (as remote.Creds).
const maxCredential = 4096

// Creds is how to reach one JMAP account.
type Creds struct {
	// URL is where to start: an https URL (the session resource, or a
	// server address whose /.well-known/jmap is asked), a host name or an
	// e-mail address (its domain's /.well-known/jmap).
	URL string
	// Auth is AuthBasic or AuthBearer ("" is AuthBasic).
	Auth string
	// Username signs in with AuthBasic; unused with AuthBearer.
	Username string
	// Secret is the password or app password (AuthBasic) or the token
	// (AuthBearer).
	Secret string
	// Pin is the SHA-256 fingerprint of the leaf certificate ("" = normal
	// verification).
	Pin string
}

// Validate checks the credentials before they are sent anywhere.
func (c Creds) Validate() error {
	if _, err := startURL(c.URL); err != nil {
		return err
	}
	switch c.auth() {
	case AuthBasic:
		if c.Username == "" || len(c.Username) > maxCredential || strings.ContainsAny(c.Username, "\x00\r\n:") {
			return remote.Fail(remote.CodeProtocol, "the user name is missing or not valid")
		}
	case AuthBearer:
	default:
		return remote.Fail(remote.CodeProtocol, "the sign-in method is not valid")
	}
	if c.Secret == "" || len(c.Secret) > maxCredential || strings.ContainsAny(c.Secret, "\x00\r\n") {
		return remote.Fail(remote.CodeProtocol, "the password or token is missing or not valid")
	}
	if c.auth() == AuthBearer && strings.ContainsAny(c.Secret, " \t") {
		return remote.Fail(remote.CodeProtocol, "the password or token is missing or not valid")
	}
	if c.Pin != "" && remote.NormalizePin(c.Pin) == "" {
		return remote.Fail(remote.CodeProtocol, "the certificate fingerprint is not valid")
	}
	return nil
}

func (c Creds) auth() string {
	if c.Auth == "" {
		return AuthBasic
	}
	return c.Auth
}

// authorization is the value of the Authorization header.
func (c Creds) authorization() string {
	if c.auth() == AuthBearer {
		return "Bearer " + c.Secret
	}
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(c.Username+":"+c.Secret))
}

// secrets are removed from every text that leaves the package.
func (c Creds) secrets() []string {
	s := []string{c.Secret, c.Username}
	if c.auth() == AuthBasic {
		s = append(s, base64.StdEncoding.EncodeToString([]byte(c.Username+":"+c.Secret)))
	}
	return s
}

// Client is a signed-in JMAP session. It is safe for concurrent use.
type Client struct {
	creds Creds
	hc    *http.Client
	cs    *certs

	mu      sync.Mutex
	session *Session
	stale   bool // the server's session state changed; fetch it again
}

// certs remembers the handshake of the latest connection, for the
// certificate a test reports.
type certs struct {
	mu   sync.Mutex
	last *remote.Handshake
}

func (c *certs) handshake() *remote.Handshake {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}

// Connect finds the session resource for creds.URL, signs in and reads
// the session. Errors are *remote.Error (or wrap one).
func Connect(ctx context.Context, guard netguard.Policy, creds Creds) (*Client, error) {
	if err := creds.Validate(); err != nil {
		return nil, err
	}
	c := newClient(guard, creds)
	if err := c.fetchSession(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

func newClient(guard netguard.Policy, creds Creds) *Client {
	cs := &certs{}
	hc := guard.HTTPClient(netguard.HTTPOptions{
		TLS: func(host string) *tls.Config {
			conf, hs := remote.NewTLS(host, creds.Pin, guard.RootCAs)
			cs.mu.Lock()
			cs.last = hs
			cs.mu.Unlock()
			return conf
		},
		MaxBodyBytes: MaxResponseBytes,
		Timeout:      Timeout,
	})
	return &Client{creds: creds, hc: hc, cs: cs}
}

// Cert is the certificate the server showed last (nil before a
// connection).
func (c *Client) Cert() *remote.CertInfo { return c.cs.handshake().Cert() }

// Session returns the current session (do not change it).
func (c *Client) Session() *Session {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.session
}

// Refresh reads the session resource again (after the server's session
// state changed, which Do notices and handles by itself).
func (c *Client) Refresh(ctx context.Context) error {
	c.mu.Lock()
	s := c.session
	c.mu.Unlock()
	if s == nil {
		return c.fetchSession(ctx)
	}
	ns, err := c.getSession(ctx, s.url)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.session, c.stale = ns, false
	c.mu.Unlock()
	return nil
}

// fail turns a failed request into a *remote.Error without secrets.
func (c *Client) fail(err error) *remote.Error {
	return remote.Classify(err, c.cs.handshake(), remote.CodeProtocol, c.creds.secrets()...)
}

// send makes one signed-in request to u, which must be on the session's
// origin (or, before there is a session, the address being discovered).
func (c *Client) send(ctx context.Context, method string, u *url.URL, contentType string, body io.Reader) (*http.Response, error) {
	if u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil, remote.Fail(remote.CodeProtocol, "the address must be an https address")
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, remote.Fail(remote.CodeProtocol, "the address is not valid")
	}
	req.Header.Set("Authorization", c.creds.authorization())
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, c.fail(err)
	}
	return resp, nil
}

// readJSON reads a whole JSON body of at most max bytes into v, and
// refuses anything after the value.
func readJSON(r io.Reader, max int64, v any) error {
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > max {
		return netguard.ErrTooMuch
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(v); err != nil {
		return errors.New("the server's answer is not valid JSON")
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("the server's answer is not valid JSON")
	}
	return nil
}

// httpError turns a non-2xx answer into an error: a refused sign-in, a
// JMAP request-level problem (RFC 8620 3.6.1) or a bare status.
func (c *Client) httpError(resp *http.Response) error {
	defer resp.Body.Close()
	status := resp.StatusCode
	switch status {
	case http.StatusUnauthorized:
		return remote.Fail(remote.CodeAuth, "the server refused the sign-in (401)")
	case http.StatusNotFound:
		return remote.Fail(remote.CodeNotFound, "there is nothing at this address (404)")
	case http.StatusRequestEntityTooLarge:
		return remote.Fail(remote.CodeTooLarge, "the server refused a request as too large (413)")
	case http.StatusTooManyRequests:
		return remote.Fail(remote.CodeProtocol, "the server is busy, try again later (429)")
	}
	ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if ct == "application/problem+json" || ct == "application/json" {
		var p struct {
			Type   string `json:"type"`
			Status int    `json:"status"`
			Detail string `json:"detail"`
			Limit  string `json:"limit"`
		}
		if readJSON(resp.Body, 64<<10, &p) == nil && strings.HasPrefix(p.Type, requestErrorPrefix) {
			return &RequestError{
				Type:   strings.TrimPrefix(p.Type, requestErrorPrefix),
				Status: status,
				Limit:  remote.Clean(p.Limit),
				Detail: remote.Clean(p.Detail, c.creds.secrets()...),
			}
		}
	}
	if status == http.StatusForbidden {
		return remote.Fail(remote.CodeAuth, "the server refused the sign-in (403)")
	}
	return remote.Fail(remote.CodeProtocol, fmt.Sprintf("the server answered %d %s", status, http.StatusText(status)))
}
