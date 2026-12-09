package dav

import (
	"context"
	"net/url"

	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
	"github.com/emersion/go-webdav/carddav"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// TestCalDAV signs in at a calendar home URL and counts its calendars.
// When the URL is not a home itself (an account or server address), the
// home is looked up through the current-user-principal first.
func TestCalDAV(ctx context.Context, guard netguard.Policy, homeURL, user, pass, pin string) remote.TestResult {
	return test(ctx, Account{Guard: guard, Username: user, Password: pass, Pin: pin}, homeURL, "caldav")
}

// TestCardDAV is TestCalDAV for address books.
func TestCardDAV(ctx context.Context, guard netguard.Policy, homeURL, user, pass, pin string) remote.TestResult {
	return test(ctx, Account{Guard: guard, Username: user, Password: pass, Pin: pin}, homeURL, "carddav")
}

func test(ctx context.Context, a Account, homeURL, service string) remote.TestResult {
	if err := checkURL(homeURL); err != nil {
		return remote.Result(err)
	}
	u, _ := url.Parse(homeURL)
	hc, cs := a.httpClient(false)
	client := webdav.HTTPClientWithBasicAuth(hc, a.Username, a.Password)
	fail := func(err error) remote.TestResult {
		r := remote.Result(a.classify(err, cs))
		if r.Cert == nil {
			r.Cert = cs.cert()
		}
		return r
	}
	n, err := count(ctx, client, u, service)
	if err != nil {
		return fail(err)
	}
	if n == 0 {
		// Perhaps not the home itself: ask for the principal's home.
		home, herr := a.homeAt(ctx, u, service)
		if herr == nil && home != homeURL {
			hu, _ := url.Parse(home)
			if n, err = count(ctx, client, hu, service); err != nil {
				return fail(err)
			}
		}
	}
	if n == 0 {
		what := "calendars"
		if service == "carddav" {
			what = "address books"
		}
		return remote.TestResult{Code: remote.CodeNotFound, Detail: "no " + what + " were found at this address", Cert: cs.cert()}
	}
	return remote.TestResult{OK: true, Code: remote.CodeOK, Cert: cs.cert(), Folders: n}
}

func count(ctx context.Context, client webdav.HTTPClient, u *url.URL, service string) (int, error) {
	if service == "caldav" {
		c, err := caldav.NewClient(client, u.String())
		if err != nil {
			return 0, err
		}
		cals, err := c.FindCalendars(ctx, u.Path)
		return len(cals), err
	}
	c, err := carddav.NewClient(client, u.String())
	if err != nil {
		return 0, err
	}
	books, err := c.FindAddressBooks(ctx, u.Path)
	return len(books), err
}
