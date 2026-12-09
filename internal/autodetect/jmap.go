package autodetect

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// jmapTokenHosts are JMAP servers that take only API tokens: the
// password field holds the token and is sent as a Bearer token. Fastmail
// documents its JMAP API for tokens made under Settings → Privacy &
// Security → API tokens; app passwords are for IMAP, SMTP and DAV.
// The value is the provider's page where such a token is made ("" when
// not known), linked from the form. Fastmail's address is from
// knowledge of its settings, not checked against the live site.
var jmapTokenHosts = map[string]string{
	"api.fastmail.com": "https://app.fastmail.com/settings/security/tokens",
}

// JMAPTokenOnly tells whether the JMAP server of the session address
// takes only an API token (not the password or app password of IMAP),
// and the provider's page where one is made ("" when not known).
func JMAPTokenOnly(sessionURL string) (bool, string) {
	u, err := url.Parse(sessionURL)
	if err != nil || u.Scheme != "https" {
		return false, ""
	}
	page, ok := jmapTokenHosts[remote.NormalizeHost(u.Hostname())]
	return ok, page
}

// jmapTokenPrefixes start API tokens that are recognised as such
// wherever they are used (Fastmail's user tokens).
var jmapTokenPrefixes = []string{"fmu1-"}

// JMAPBearer tells whether the JMAP server at host signs in with the
// secret as a Bearer token instead of Basic user name and password: a
// provider that takes only tokens, or a secret that is a known kind of
// API token.
func JMAPBearer(host, secret string) bool {
	if _, ok := jmapTokenHosts[remote.NormalizeHost(host)]; ok {
		return true
	}
	for _, p := range jmapTokenPrefixes {
		if strings.HasPrefix(secret, p) {
			return true
		}
	}
	return false
}

// MaxJMAPDiscoveryBytes caps the answer read while looking for a JMAP
// server.
var MaxJMAPDiscoveryBytes int64 = 64 << 10

// DiscoverJMAP is Detector{Guard: guard}.DiscoverJMAP.
func DiscoverJMAP(ctx context.Context, guard netguard.Policy, address string) (string, error) {
	return Detector{Guard: guard}.DiscoverJMAP(ctx, address)
}

// DiscoverJMAP finds the JMAP session address for an e-mail address: the
// built-in provider's, else the address's own domain's (RFC 8620 2.2):
// https://<domain>/.well-known/jmap, following redirects (also to other
// hosts, without credentials). The session address is where the answer
// asks for a sign-in (401) or is a JMAP session. "" with a nil error
// means the domain offers none.
func (d Detector) DiscoverJMAP(ctx context.Context, address string) (string, error) {
	_, domain, ok := splitAddress(address)
	if !ok {
		return "", ErrAddress
	}
	if p := byDomain(domain); p != nil {
		return p.jmap, nil
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	hc := d.Guard.HTTPClient(netguard.HTTPOptions{
		MaxBodyBytes:     MaxJMAPDiscoveryBytes,
		Timeout:          Timeout,
		FollowOtherHosts: true,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+domain+"/.well-known/jmap", nil)
	if err != nil {
		return "", ErrAddress
	}
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return "", nil // nothing there (or not reachable): no JMAP
	}
	defer resp.Body.Close()
	final := resp.Request.URL
	if final.Scheme != "https" || final.User != nil || !remote.ValidHost(remote.NormalizeHost(final.Hostname())) {
		return "", nil
	}
	session := final.Scheme + "://" + final.Host + final.EscapedPath()
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		// A JMAP server asks for the sign-in; anything else that does
		// (a web login) would fail the connection test later.
		if strings.Contains(strings.ToLower(resp.Header.Get("WWW-Authenticate")), "basic") ||
			strings.Contains(strings.ToLower(resp.Header.Get("WWW-Authenticate")), "bearer") {
			return session, nil
		}
		return "", nil
	case http.StatusOK:
		ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if ct != "application/json" {
			return "", nil
		}
		var s struct {
			Capabilities map[string]json.RawMessage `json:"capabilities"`
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, MaxJMAPDiscoveryBytes))
		if err != nil || json.Unmarshal(data, &s) != nil {
			return "", nil
		}
		if _, ok := s.Capabilities["urn:ietf:params:jmap:core"]; ok {
			return session, nil
		}
	}
	return "", nil
}
