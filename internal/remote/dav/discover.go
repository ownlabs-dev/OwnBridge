package dav

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
	"github.com/emersion/go-webdav/carddav"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// maxWellKnownRedirects bounds the redirects of a /.well-known address.
const maxWellKnownRedirects = 5

// Discover finds the calendar home and address book home of an account
// (RFC 6764): start is an https URL, an email address or a domain. For a
// URL with a path, that path is tried first; then /.well-known/caldav and
// /.well-known/carddav of the host, then the current-user-principal and
// its home sets. A home that is not found is "" (many accounts have only
// one of the two); err is set only when neither is found, or at once for
// a refused sign-in or a certificate problem. Errors are *remote.Error.
func Discover(ctx context.Context, guard netguard.Policy, start, user, pass, pin string) (calendarHome, addressbookHome string, err error) {
	a := Account{Guard: guard, Username: user, Password: pass, Pin: pin}
	base, err := startURL(start)
	if err != nil {
		return "", "", err
	}
	calendarHome, calErr := a.discover(ctx, base, "caldav")
	if fatal(calErr) {
		return "", "", calErr
	}
	addressbookHome, cardErr := a.discover(ctx, base, "carddav")
	if fatal(cardErr) {
		return "", "", cardErr
	}
	if calendarHome == "" && addressbookHome == "" {
		if calErr != nil && remote.Code(calErr) != remote.CodeNotFound {
			return "", "", calErr
		}
		if cardErr != nil && remote.Code(cardErr) != remote.CodeNotFound {
			return "", "", cardErr
		}
		return "", "", remote.Fail(remote.CodeNotFound, "no calendars or address books were found at this address")
	}
	return calendarHome, addressbookHome, nil
}

// fatal errors end discovery: trying other addresses would only repeat
// them (and a wrong password many times).
func fatal(err error) bool {
	switch remote.Code(err) {
	case remote.CodeAuth, remote.CodeCertUntrusted, remote.CodeCertPinMismatch, remote.CodeBlockedAddress, remote.CodeDNS:
		return true
	}
	return false
}

// startURL turns what the person typed into an https URL.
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
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil, remote.Fail(remote.CodeProtocol, "the address must be an https address")
	}
	return u, nil
}

// discover finds the home of one service ("caldav" or "carddav").
func (a Account) discover(ctx context.Context, base *url.URL, service string) (string, error) {
	var candidates []*url.URL
	if strings.Trim(base.Path, "/") != "" {
		candidates = append(candidates, base)
	}
	wk, err := a.wellKnown(ctx, base, service)
	if fatal(err) {
		return "", err
	}
	// The well-known address may lead to another host; credentials go
	// only to the host of the address the person entered.
	var refused error
	if wk != nil {
		if sameOrigin(wk, base) {
			candidates = append(candidates, wk)
		} else {
			refused = otherHost(service)
		}
	}
	if len(candidates) == 0 {
		candidates = append(candidates, base)
	}
	var lastErr error
	for _, u := range candidates {
		home, err := a.homeAt(ctx, u, service)
		if err == nil && home != "" {
			return home, nil
		}
		if fatal(err) {
			return "", err
		}
		if err != nil {
			lastErr = err
		}
	}
	if refused != nil && !isOtherHost(lastErr) {
		lastErr = refused
	}
	if lastErr == nil {
		lastErr = remote.Fail(remote.CodeNotFound, "nothing found at this address")
	}
	return "", lastErr
}

// wellKnown follows the redirects of https://host/.well-known/<service>
// without credentials (they go only to the address the chain ends at,
// which must be https and passes the guard like every connection) and
// returns where it ends.
func (a Account) wellKnown(ctx context.Context, base *url.URL, service string) (*url.URL, error) {
	hc, cs := a.httpClient(true)
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	u := &url.URL{Scheme: "https", Host: base.Host, Path: "/.well-known/" + service}
	for range maxWellKnownRedirects {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, remote.Fail(remote.CodeProtocol, err.Error())
		}
		resp, err := hc.Do(req)
		if err != nil {
			return nil, a.classify(err, cs)
		}
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
			http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
			next, err := u.Parse(resp.Header.Get("Location"))
			if err != nil || next.Scheme != "https" || next.Host == "" || next.User != nil {
				return nil, nil
			}
			u = next
			continue
		case http.StatusNotFound:
			return nil, nil
		}
		// Some servers answer the well-known address itself (often 401 or
		// 207 for a GET); it is then the context path.
		return u, nil
	}
	return nil, nil
}

// homeAt asks the server at u for the current user's principal and its
// home set. When u is itself a home (servers without principals), it is
// returned. A home on another host than u is refused (otherHost): the
// credentials go only to u's scheme, host and port.
func (a Account) homeAt(ctx context.Context, u *url.URL, service string) (string, error) {
	hc, cs := a.httpClient(false)
	client := webdav.HTTPClientWithBasicAuth(hc, a.Username, a.Password)
	wc, err := webdav.NewClient(client, u.String())
	if err != nil {
		return "", remote.Fail(remote.CodeProtocol, err.Error())
	}
	principal, err := wc.FindCurrentUserPrincipal(ctx)
	if err != nil {
		return "", a.classify(err, cs)
	}
	if principal == "" {
		principal = u.Path
	}
	var home string
	switch service {
	case "caldav":
		c, err := caldav.NewClient(client, u.String())
		if err != nil {
			return "", remote.Fail(remote.CodeProtocol, err.Error())
		}
		home, err = c.FindCalendarHomeSet(ctx, principal)
		if err != nil {
			return "", a.classify(err, cs)
		}
	default:
		c, err := carddav.NewClient(client, u.String())
		if err != nil {
			return "", remote.Fail(remote.CodeProtocol, err.Error())
		}
		home, err = c.FindAddressBookHomeSet(ctx, principal)
		if err != nil {
			return "", a.classify(err, cs)
		}
	}
	if home == "" {
		return "", remote.Fail(remote.CodeNotFound, "the server names no home for this account")
	}
	// go-webdav keeps only the path of the href; a path starting with
	// "//" (an encoded "/%2Fother.host/…") would name another host.
	if strings.HasPrefix(home, "//") {
		return "", otherHost(service)
	}
	h := abs(u, home)
	hu, err := url.Parse(h)
	if h == "" || err != nil || !sameOrigin(hu, u) {
		return "", otherHost(service)
	}
	return h, nil
}
