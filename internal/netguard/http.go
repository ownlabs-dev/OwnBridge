package netguard

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// Defaults of HTTPOptions.
const (
	DefaultMaxHeaderBytes = 64 << 10
	DefaultMaxBodyBytes   = 16 << 20
	DefaultHTTPTimeout    = 60 * time.Second
	maxRedirects          = 5
)

// ErrNotHTTPS: a request or redirect was not to an https URL. Passwords
// go to remote servers in basic auth, so plain HTTP is never used.
var ErrNotHTTPS = errors.New("only https addresses are allowed")

// ErrRedirect: a server redirected to another host.
var ErrRedirect = errors.New("the server redirected to another host")

// HTTPOptions configure an HTTP client from Policy.HTTPClient.
type HTTPOptions struct {
	// TLS returns the TLS configuration for a connection to host (the
	// name in the URL). Required: it decides verification and pinning.
	TLS func(host string) *tls.Config
	// MaxHeaderBytes caps the response header (default 64 KB).
	MaxHeaderBytes int64
	// MaxBodyBytes caps every response body; reading more fails with
	// ErrTooMuch (default 16 MB).
	MaxBodyBytes int64
	// Timeout bounds a whole request including reading the body
	// (default 60 s).
	Timeout time.Duration
	// FollowOtherHosts lets redirects go to other hosts (still https and
	// through the policy). Only discovery of a service's address uses
	// it, and it sends no credentials.
	FollowOtherHosts bool
}

// HTTPClient returns a client whose connections go through the policy's
// checks: no proxy from the environment (it would bypass them), https
// only, TLS from o.TLS, capped headers and bodies, redirects only to https
// on the same host (unless o.FollowOtherHosts) and at most 5 of them.
func (p Policy) HTTPClient(o HTTPOptions) *http.Client {
	if o.MaxHeaderBytes <= 0 {
		o.MaxHeaderBytes = DefaultMaxHeaderBytes
	}
	if o.MaxBodyBytes <= 0 {
		o.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if o.Timeout <= 0 {
		o.Timeout = DefaultHTTPTimeout
	}
	tlsFor := o.TLS
	if tlsFor == nil {
		// Normal verification with the policy's roots.
		tlsFor = func(host string) *tls.Config {
			return &tls.Config{ServerName: host, RootCAs: p.RootCAs, MinVersion: tls.VersionTLS12}
		}
	}
	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			// Plain connections are never made (see roundTripper).
			return nil, ErrNotHTTPS
		},
		DialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			raw, err := p.Dial(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			// No byte budget here (the body cap below is the bound), only
			// the idle timeout.
			tc := tls.Client(NewLimitConn(raw, -1, o.Timeout), tlsFor(host))
			if err := tc.HandshakeContext(ctx); err != nil {
				raw.Close()
				return nil, err
			}
			return tc, nil
		},
		MaxResponseHeaderBytes: o.MaxHeaderBytes,
		ResponseHeaderTimeout:  o.Timeout,
		IdleConnTimeout:        90 * time.Second,
		MaxIdleConnsPerHost:    2,
	}
	return &http.Client{
		Transport: &roundTripper{next: tr, max: o.MaxBodyBytes},
		Timeout:   o.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "https" {
				return ErrNotHTTPS
			}
			if !o.FollowOtherHosts && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
				return ErrRedirect
			}
			return nil
		},
	}
}

// roundTripper refuses non-https requests and caps response bodies.
type roundTripper struct {
	next http.RoundTripper
	max  int64
}

func (rt *roundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, ErrNotHTTPS
	}
	resp, err := rt.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.ContentLength > rt.max {
		resp.Body.Close()
		return nil, ErrTooMuch
	}
	resp.Body = &capBody{rc: resp.Body, left: rt.max}
	return resp, nil
}

// capBody fails with ErrTooMuch instead of quietly cutting the body off,
// so a cut document is never taken for a whole one.
type capBody struct {
	rc   io.ReadCloser
	left int64
}

func (b *capBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if int64(len(p)) > b.left+1 {
		p = p[:b.left+1]
	}
	n, err := b.rc.Read(p)
	if int64(n) > b.left {
		n = int(b.left)
		b.left = 0
		return n, ErrTooMuch
	}
	b.left -= int64(n)
	return n, err
}

func (b *capBody) Close() error { return b.rc.Close() }
