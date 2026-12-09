// Package bridge wires the packages that talk to remote servers
// (internal/remote, internal/autodetect, internal/mail and its drivers,
// internal/calendar, internal/contacts) to internal/control, which knows
// nothing about them:
//
//   - Remote is control.Remote: the connection test of the web interface
//     and looking up an address's settings.
//   - Sender is control.Sender: sending a message a person approved in the
//     queue.
//   - Accounts builds the accounts of the mail, calendar and contacts
//     packages from an account a control.Access allowed, the mail account
//     behind the driver of its protocol; passwords are opened only when a
//     connection is made.
package bridge

import (
	"context"
	"sync"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/autodetect"
	"github.com/ownlabs-dev/ownbridge/internal/control"
	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/dav"
	"github.com/ownlabs-dev/ownbridge/internal/remote/imap"
	"github.com/ownlabs-dev/ownbridge/internal/remote/smtp"
)

// JMAPTester tests a JMAP server for the connection test: fetch the
// session at sessionURL, sign in with c (Endpoint.Username, Password,
// Pin; Host, Port and TLS are empty) and report what the account offers.
// Folders of the result may be the number of mailboxes. Every connection
// goes through guard; the result's Detail is cleaned (remote.Clean).
type JMAPTester func(ctx context.Context, guard netguard.Policy, sessionURL string, c remote.Creds) (remote.TestResult, mail.Capabilities)

// SieveTester tests a ManageSieve server for the connection test: sign in
// with c (STARTTLS) and tell whether the vacation extension is there, so
// the out-of-office reply can be used.
type SieveTester func(ctx context.Context, guard netguard.Policy, c remote.Creds) (res remote.TestResult, vacation bool)

// JMAPDiscoverer finds the JMAP session address of an e-mail address's
// domain (/.well-known/jmap); "" with a nil error when there is none.
type JMAPDiscoverer func(ctx context.Context, guard netguard.Policy, address string) (sessionURL string, err error)

// Remote tests connections and looks up settings through internal/remote
// and internal/autodetect. Every connection goes through Guard.
type Remote struct {
	Guard netguard.Policy
	// Detector replaces the default lookup of settings (tests); nil uses
	// autodetect.Detector{Guard: Guard}.
	Detector interface {
		Detect(ctx context.Context, address string) (autodetect.Result, error)
	}
	// JMAP tests JMAP servers; nil reports JMAP as not available.
	JMAP JMAPTester
	// Sieve tests out-of-office servers (ManageSieve); nil skips them, so
	// no account gets an out-of-office reply.
	Sieve SieveTester
	// DiscoverJMAP looks for a JMAP server when settings are looked up;
	// nil looks for none.
	DiscoverJMAP JMAPDiscoverer
	// SieveWait is how long the out-of-office server may take beyond the
	// other parts of a connection test; 0 means DefaultSieveWait.
	SieveWait time.Duration
}

// DefaultSieveWait bounds the out-of-office probe: it is tried on every
// IMAP account at the incoming server's name and port 4190, and many
// providers silently drop that port, so waiting for the usual connection
// timeout would hold up every test. The probe may take this long from
// the start of the test, or as long as the other parts take; then it
// is given up (the account has no out-of-office reply).
const DefaultSieveWait = 5 * time.Second

var _ control.Remote = (*Remote)(nil)

// errJMAPMissing is the result of a JMAP test without a JMAPTester.
var errJMAPMissing = remote.Fail(remote.CodeProtocol, "connecting over JMAP is not available in this version of OwnBridge")

// TestAccount tests IMAP, SMTP and, when the account has them, CalDAV,
// CardDAV, JMAP and the out-of-office server at the same time, and finds
// the capabilities: for IMAP accounts quota and shared mailboxes from the
// IMAP server and the out-of-office reply from ManageSieve, for JMAP
// accounts all of them from the JMAP server. Failures are in the report;
// the error is always nil.
func (r *Remote) TestAccount(ctx context.Context, t control.AccountTest) (control.TestReport, error) {
	var rep control.TestReport
	var imapFeat imap.Features
	var jmapCaps mail.Capabilities
	vacation := false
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
		if rep.IMAP.OK {
			imapFeat = r.imapFeatures(ctx, creds(t.IMAP))
		}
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
	if j := t.JMAP; j != nil {
		run(func() {
			var res remote.TestResult
			if r.JMAP == nil {
				res = remote.Result(errJMAPMissing)
			} else {
				res, jmapCaps = r.JMAP(ctx, r.Guard, j.URL, creds(*j))
			}
			tr := testResult(res, true)
			rep.JMAP = &tr
		})
	}
	var sieveDone chan struct{}
	var sieveStop context.CancelFunc
	sieveBy := time.Now().Add(r.sieveWait())
	if r.Sieve != nil && t.Protocol != control.ProtocolJMAP && t.Sieve.Host != "" {
		var sctx context.Context
		sctx, sieveStop = context.WithCancel(ctx)
		defer sieveStop()
		sieveDone = make(chan struct{})
		go func() {
			defer close(sieveDone)
			res, ok := r.Sieve(sctx, r.Guard, creds(t.Sieve))
			if sctx.Err() != nil && ctx.Err() == nil {
				// Given up below: no answer in time.
				res = remote.Result(remote.Fail(remote.CodeTimeout, "the out-of-office server did not answer in time"))
				ok = false
			}
			tr := testResult(res, false)
			rep.Sieve = &tr
			vacation = res.OK && ok
		}()
	}
	wg.Wait()
	if sieveDone != nil {
		select {
		case <-sieveDone:
		case <-time.After(time.Until(sieveBy)):
			sieveStop()
			<-sieveDone
		}
	}
	if t.Protocol == control.ProtocolJMAP {
		if rep.JMAP != nil && rep.JMAP.OK {
			rep.Capabilities = controlCaps(jmapCaps)
		}
	} else {
		rep.Capabilities = control.Capabilities{OutOfOffice: vacation, Quota: imapFeat.Quota, Shared: imapFeat.ACL && imapFeat.Namespace}
	}
	return rep, nil
}

func (r *Remote) sieveWait() time.Duration {
	if r.SieveWait > 0 {
		return r.SieveWait
	}
	return DefaultSieveWait
}

// imapFeatures signs in to the IMAP server again and reads the extensions
// it announces (none when that fails: the test itself reported why).
func (r *Remote) imapFeatures(ctx context.Context, c remote.Creds) imap.Features {
	conn, err := imap.Dialer{Guard: r.Guard}.Connect(ctx, c)
	if err != nil {
		return imap.Features{}
	}
	defer conn.Close()
	return imap.Caps(conn)
}

// Autodetect looks up the settings of an address, and its JMAP server
// when DiscoverJMAP is set (a failure there only means none is reported).
func (r *Remote) Autodetect(ctx context.Context, address string) (control.Detected, error) {
	var jmapURL string
	var wg sync.WaitGroup
	if r.DiscoverJMAP != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if u, err := r.DiscoverJMAP(ctx, r.Guard, address); err == nil {
				jmapURL = u
			}
		}()
	}
	var res autodetect.Result
	var err error
	if r.Detector != nil {
		res, err = r.Detector.Detect(ctx, address)
	} else {
		res, err = autodetect.Detector{Guard: r.Guard}.Detect(ctx, address)
	}
	wg.Wait()
	if err != nil {
		return control.Detected{}, err
	}
	if jmapURL == "" && r.DiscoverJMAP != nil {
		// A custom domain of a known provider (found by its MX hosts).
		jmapURL = res.JMAPURL
	}
	token, tokenPage := autodetect.JMAPTokenOnly(jmapURL)
	return control.Detected{
		IMAP:         control.ServerSettings{Host: res.IMAP.Host, Port: res.IMAP.Port, TLS: res.IMAP.TLS},
		SMTP:         control.ServerSettings{Host: res.SMTP.Host, Port: res.SMTP.Port, TLS: res.SMTP.TLS},
		CalDAVURL:    res.CalDAVURL,
		CardDAVURL:   res.CardDAVURL,
		JMAPURL:      jmapURL,
		JMAPToken:    token,
		JMAPTokenURL: tokenPage,
		Source:       res.Source,
	}, nil
}

// creds turns control's credentials into remote's (a JMAP URL is passed
// on its own).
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
