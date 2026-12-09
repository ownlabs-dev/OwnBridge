// Package bridge wires the packages that talk to remote servers
// (internal/remote, internal/autodetect, internal/mail, internal/calendar,
// internal/contacts) to internal/control, which knows nothing about them:
//
//   - Remote is control.Remote: the connection test of the web interface
//     and looking up an address's settings.
//   - Sender is control.Sender: sending a message a person approved in the
//     queue.
//   - Accounts builds the accounts of the mail, calendar and contacts
//     packages from an account a control.Access allowed; passwords are
//     opened only when a connection is made.
package bridge

import (
	"context"
	"sync"

	"github.com/ownlabs-dev/ownbridge/internal/autodetect"
	"github.com/ownlabs-dev/ownbridge/internal/control"
	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/dav"
	"github.com/ownlabs-dev/ownbridge/internal/remote/imap"
	"github.com/ownlabs-dev/ownbridge/internal/remote/smtp"
)

// Remote tests connections and looks up settings through internal/remote
// and internal/autodetect. Every connection goes through Guard.
type Remote struct {
	Guard netguard.Policy
	// Detector replaces the default lookup of settings (tests); nil uses
	// autodetect.Detector{Guard: Guard}.
	Detector interface {
		Detect(ctx context.Context, address string) (autodetect.Result, error)
	}
}

var _ control.Remote = (*Remote)(nil)

// TestAccount tests IMAP, SMTP and, when the account has them, CalDAV and
// CardDAV at the same time. Failures are in the report; the error is
// always nil.
func (r *Remote) TestAccount(ctx context.Context, t control.AccountTest) (control.TestReport, error) {
	var rep control.TestReport
	var wg sync.WaitGroup
	run := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
		}()
	}
	run(func() {
		rep.IMAP = testResult(imap.Test(ctx, imap.Dialer{Guard: r.Guard}, creds(t.IMAP)), true)
	})
	run(func() {
		rep.SMTP = testResult(smtp.Test(ctx, r.Guard, creds(t.SMTP)), false)
	})
	if d := t.DAV; d != nil {
		if d.CalendarURL != "" {
			run(func() {
				res := testResult(dav.TestCalDAV(ctx, r.Guard, d.CalendarURL, d.Username, d.Password, d.Pin), true)
				rep.CalDAV = &res
			})
		}
		if d.ContactsURL != "" {
			run(func() {
				res := testResult(dav.TestCardDAV(ctx, r.Guard, d.ContactsURL, d.Username, d.Password, d.Pin), true)
				rep.CardDAV = &res
			})
		}
	}
	wg.Wait()
	return rep, nil
}

// Autodetect looks up the settings of an address.
func (r *Remote) Autodetect(ctx context.Context, address string) (control.Detected, error) {
	var res autodetect.Result
	var err error
	if r.Detector != nil {
		res, err = r.Detector.Detect(ctx, address)
	} else {
		res, err = autodetect.Detector{Guard: r.Guard}.Detect(ctx, address)
	}
	if err != nil {
		return control.Detected{}, err
	}
	return control.Detected{
		IMAP:       control.ServerSettings{Host: res.IMAP.Host, Port: res.IMAP.Port, TLS: res.IMAP.TLS},
		SMTP:       control.ServerSettings{Host: res.SMTP.Host, Port: res.SMTP.Port, TLS: res.SMTP.TLS},
		CalDAVURL:  res.CalDAVURL,
		CardDAVURL: res.CardDAVURL,
		Source:     res.Source,
	}, nil
}

// creds turns control's credentials into remote's.
func creds(c control.Creds) remote.Creds {
	return remote.Creds{Endpoint: remote.Endpoint{Host: c.Host, Port: c.Port, TLS: c.TLS, Username: c.Username}, Password: c.Password, Pin: c.Pin}
}

// testResult maps a remote test result to control's: Code "" when it
// worked; counted is whether Folders means something for the server.
func testResult(r remote.TestResult, counted bool) control.TestResult {
	out := control.TestResult{OK: r.OK, Code: r.Code, Detail: r.Detail}
	if r.OK {
		out.Code = ""
		if counted {
			n := r.Folders
			out.Folders = &n
		}
	}
	if r.Cert != nil {
		out.Cert = &control.CertInfo{Fingerprint: r.Cert.Fingerprint, Trusted: r.Cert.Trusted, Subject: r.Cert.Subject, NotAfter: r.Cert.NotAfter}
	}
	return out
}
