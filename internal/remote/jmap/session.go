package jmap

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// Fallbacks for core limits a server leaves out or sets to nonsense.
const (
	defaultMaxCallsInRequest = 16
	defaultMaxObjectsInGet   = 500
	defaultMaxObjectsInSet   = 500
	maxAccounts              = 1000
)

// Session is the parsed and checked session resource (RFC 8620 2).
type Session struct {
	// Capabilities holds every capability's object as the server sent it.
	Capabilities    map[string]json.RawMessage
	Core            CoreCapability
	Accounts        map[string]Account
	PrimaryAccounts map[string]string
	Username        string
	APIURL          string
	DownloadURL     string // template with {accountId}, {blobId}, {name}, {type}
	UploadURL       string // template with {accountId}
	EventSourceURL  string // "" when the server named none on its own origin
	State           string

	url *url.URL // where the session was read (after redirects)
}

// CoreCapability holds the limits of urn:ietf:params:jmap:core.
type CoreCapability struct {
	MaxSizeUpload         int64    `json:"maxSizeUpload"`
	MaxConcurrentUpload   int      `json:"maxConcurrentUpload"`
	MaxSizeRequest        int64    `json:"maxSizeRequest"`
	MaxConcurrentRequests int      `json:"maxConcurrentRequests"`
	MaxCallsInRequest     int      `json:"maxCallsInRequest"`
	MaxObjectsInGet       int      `json:"maxObjectsInGet"`
	MaxObjectsInSet       int      `json:"maxObjectsInSet"`
	CollationAlgorithms   []string `json:"collationAlgorithms"`
}

// Account is one entry of the session's accounts.
type Account struct {
	Name                string                     `json:"name"`
	IsPersonal          bool                       `json:"isPersonal"`
	IsReadOnly          bool                       `json:"isReadOnly"`
	AccountCapabilities map[string]json.RawMessage `json:"accountCapabilities"`
}

// URL is where the session resource was read.
func (s *Session) URL() string { return s.url.String() }

// Has tells whether the server announces capability cap.
func (s *Session) Has(cap string) bool {
	_, ok := s.Capabilities[cap]
	return ok
}

// PrimaryAccount is the primary account for cap ("" when none).
func (s *Session) PrimaryAccount(cap string) string { return s.PrimaryAccounts[cap] }

// MailAccount is the account to work in: the primary mail account.
func (s *Session) MailAccount() string { return s.PrimaryAccounts[CapMail] }

// startURL turns what the person typed into an https URL. A host or an
// address gets the path /.well-known/jmap.
func startURL(start string) (*url.URL, error) {
	start = strings.TrimSpace(start)
	if !strings.Contains(start, "://") {
		if i := strings.LastIndexByte(start, '@'); i >= 0 {
			start = start[i+1:]
		}
		host := remote.NormalizeHost(start)
		if !remote.ValidHost(host) {
			return nil, remote.Fail(remote.CodeProtocol, "the address is not valid")
		}
		start = "https://" + host + "/"
	}
	u, err := url.Parse(start)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
		return nil, remote.Fail(remote.CodeProtocol, "the address must be an https address")
	}
	if !remote.ValidHost(remote.NormalizeHost(u.Hostname())) {
		return nil, remote.Fail(remote.CodeProtocol, "the address is not valid")
	}
	if strings.Trim(u.Path, "/") == "" {
		u.Path = "/.well-known/jmap"
		u.RawQuery = ""
	}
	return u, nil
}

// fetchSession finds and reads the session resource.
func (c *Client) fetchSession(ctx context.Context) error {
	u, err := startURL(c.creds.URL)
	if err != nil {
		return err
	}
	s, err := c.getSession(ctx, u)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.session, c.stale = s, false
	c.mu.Unlock()
	return nil
}

// getSession reads the session at u. Redirects stay on u's host (the
// guarded client refuses others); the session's own URLs must be on the
// origin where it was finally read.
func (c *Client) getSession(ctx context.Context, u *url.URL) (*Session, error) {
	resp, err := c.send(ctx, http.MethodGet, u, "", nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, c.httpError(resp)
	}
	defer resp.Body.Close()
	var raw struct {
		Capabilities    map[string]json.RawMessage `json:"capabilities"`
		Accounts        map[string]Account         `json:"accounts"`
		PrimaryAccounts map[string]string          `json:"primaryAccounts"`
		Username        string                     `json:"username"`
		APIURL          string                     `json:"apiUrl"`
		DownloadURL     string                     `json:"downloadUrl"`
		UploadURL       string                     `json:"uploadUrl"`
		EventSourceURL  string                     `json:"eventSourceUrl"`
		State           string                     `json:"state"`
	}
	if err := readJSON(resp.Body, MaxSessionBytes, &raw); err != nil {
		return nil, c.fail(err)
	}
	final := resp.Request.URL
	if final.Scheme != "https" || !sameOrigin(final, u) {
		return nil, otherOrigin()
	}
	s := &Session{
		Capabilities:    raw.Capabilities,
		Accounts:        raw.Accounts,
		PrimaryAccounts: raw.PrimaryAccounts,
		Username:        raw.Username,
		State:           raw.State,
		url:             final,
	}
	core, ok := raw.Capabilities[CapCore]
	if !ok {
		return nil, remote.Fail(remote.CodeProtocol, "the server's answer is not a JMAP session")
	}
	if err := json.Unmarshal(core, &s.Core); err != nil {
		return nil, remote.Fail(remote.CodeProtocol, "the server's JMAP limits are not valid")
	}
	if s.Core.MaxCallsInRequest < 1 {
		s.Core.MaxCallsInRequest = defaultMaxCallsInRequest
	}
	if s.Core.MaxObjectsInGet < 1 {
		s.Core.MaxObjectsInGet = defaultMaxObjectsInGet
	}
	if s.Core.MaxObjectsInSet < 1 {
		s.Core.MaxObjectsInSet = defaultMaxObjectsInSet
	}
	if len(s.Accounts) > maxAccounts {
		return nil, remote.Fail(remote.CodeTooLarge, "the server lists too many accounts")
	}
	for capName, id := range s.PrimaryAccounts {
		if _, ok := s.Accounts[id]; !ok {
			delete(s.PrimaryAccounts, capName)
		}
	}
	// Credentials go only to the session's origin.
	if s.APIURL, err = checkSessionURL(final, raw.APIURL, false); err != nil || s.APIURL == "" {
		if err == nil {
			err = remote.Fail(remote.CodeProtocol, "the server's answer is not a JMAP session")
		}
		return nil, err
	}
	if s.DownloadURL, err = checkSessionURL(final, raw.DownloadURL, true); err != nil {
		return nil, err
	}
	if s.UploadURL, err = checkSessionURL(final, raw.UploadURL, true); err != nil {
		return nil, err
	}
	// Push is not used; an event source elsewhere is only left out.
	s.EventSourceURL, _ = checkSessionURL(final, raw.EventSourceURL, true)
	return s, nil
}

// checkSessionURL resolves a URL (or URL template) of the session against
// base and refuses it when it is not https on base's origin.
func checkSessionURL(base *url.URL, s string, template bool) (string, error) {
	if s == "" {
		return "", nil
	}
	probe := s
	if template {
		// Variables become a plain value to check the URL around them.
		probe = templateVar.ReplaceAllString(s, "x")
	}
	ref, err := url.Parse(probe)
	if err != nil || ref.User != nil {
		return "", remote.Fail(remote.CodeProtocol, "the server's JMAP addresses are not valid")
	}
	abs := base.ResolveReference(ref)
	if abs.Scheme != "https" || !sameOrigin(abs, base) {
		return "", otherOrigin()
	}
	if ref.IsAbs() || strings.HasPrefix(probe, "//") {
		return s, nil
	}
	// A relative URL: made absolute on base's origin.
	if strings.HasPrefix(s, "/") {
		return base.Scheme + "://" + base.Host + s, nil
	}
	return "", remote.Fail(remote.CodeProtocol, "the server's JMAP addresses are not valid")
}

// sameOrigin tells whether a and b have the same scheme, host and port
// (443 when none is given).
func sameOrigin(a, b *url.URL) bool {
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		return "443"
	}
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

// otherOrigin refuses a session that sends requests elsewhere: the
// credentials never go there.
func otherOrigin() *remote.Error {
	return remote.Fail(remote.CodeProtocol, "the mail server points to another host")
}
