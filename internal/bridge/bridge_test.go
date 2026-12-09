package bridge_test

import (
	"context"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownbridge/internal/autodetect"
	"github.com/ownlabs-dev/ownbridge/internal/bridge"
	"github.com/ownlabs-dev/ownbridge/internal/control"
	"github.com/ownlabs-dev/ownbridge/internal/mcpd/mcpdtest"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

func TestRemoteTestAccount(t *testing.T) {
	imapSrv, smtpSrv, cal := mcpdtest.StartIMAP(t), mcpdtest.StartSMTP(t), mcpdtest.StartCalDAV(t)
	imapSrv.AddUser(t, "ann@example.org")
	r := &bridge.Remote{Guard: remotetest.Guard()}
	creds := func(port int, pin string) control.Creds {
		return control.Creds{Host: "127.0.0.1", Port: port, TLS: remote.TLSImplicit, Username: "ann@example.org", Password: mcpdtest.Password, Pin: pin}
	}
	rep, err := r.TestAccount(context.Background(), control.AccountTest{Address: "ann@example.org",
		IMAP: creds(imapSrv.Port, imapSrv.Cert.Fingerprint), SMTP: creds(smtpSrv.Port, smtpSrv.Cert.Fingerprint),
		DAV: &control.DAVCreds{CalendarURL: cal.URL, Username: "ann@example.org", Password: mcpdtest.Password, Pin: cal.Cert.Fingerprint}})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.IMAP.OK || rep.IMAP.Code != "" || rep.IMAP.Folders == nil || *rep.IMAP.Folders != 4 || rep.IMAP.Cert == nil {
		t.Fatalf("imap: %+v", rep.IMAP)
	}
	if !rep.SMTP.OK || rep.SMTP.Folders != nil {
		t.Fatalf("smtp: %+v", rep.SMTP)
	}
	if rep.CalDAV == nil || !rep.CalDAV.OK || *rep.CalDAV.Folders != 1 || rep.CardDAV != nil {
		t.Fatalf("dav: %+v %+v", rep.CalDAV, rep.CardDAV)
	}

	// Without the pin, the self-signed certificate is shown to be
	// confirmed; a wrong password is a sign-in failure.
	bad := creds(imapSrv.Port, imapSrv.Cert.Fingerprint)
	bad.Password = "wrong-password"
	rep, _ = r.TestAccount(context.Background(), control.AccountTest{IMAP: bad, SMTP: creds(smtpSrv.Port, "")})
	if rep.IMAP.OK || rep.IMAP.Code != remote.CodeAuth || strings.Contains(rep.IMAP.Detail, "wrong-password") {
		t.Fatalf("imap: %+v", rep.IMAP)
	}
	if rep.SMTP.OK || rep.SMTP.Code != remote.CodeCertUntrusted || rep.SMTP.Cert == nil || rep.SMTP.Cert.Fingerprint != smtpSrv.Cert.Fingerprint || rep.SMTP.Cert.Trusted {
		t.Fatalf("smtp: %+v", rep.SMTP)
	}
}

type fakeDetector struct{}

func (fakeDetector) Detect(ctx context.Context, address string) (autodetect.Result, error) {
	return autodetect.Result{IMAP: remote.Endpoint{Host: "imap.example.org", Port: 993, TLS: "tls"},
		SMTP: remote.Endpoint{Host: "smtp.example.org", Port: 587, TLS: "starttls"}, CalDAVURL: "https://dav.example.org/", Source: "builtin"}, nil
}

func TestRemoteAutodetect(t *testing.T) {
	d, err := (&bridge.Remote{Detector: fakeDetector{}}).Autodetect(context.Background(), "ann@example.org")
	if err != nil {
		t.Fatal(err)
	}
	if d.IMAP != (control.ServerSettings{Host: "imap.example.org", Port: 993, TLS: "tls"}) || d.SMTP.TLS != "starttls" ||
		d.CalDAVURL != "https://dav.example.org/" || d.Source != "builtin" {
		t.Fatalf("%+v", d)
	}
}

// A message a program queued goes out through the account's submission
// server when the person sends it, with a copy in Sent.
func TestSenderSendsQueued(t *testing.T) {
	e := mcpdtest.New(t, "https://bridge.example.com")
	imapSrv, smtpSrv := mcpdtest.StartIMAP(t), mcpdtest.StartSMTP(t)
	ann, _ := e.User("ann@example.com")
	acc := e.Account(ann, "ann@example.org", mcpdtest.Servers{IMAP: imapSrv, SMTP: smtpSrv})
	sp := e.AccountSpace(ann, acc, control.SpaceAccount{Send: true, SendPolicy: control.PolicyAnyone, Confirm: true})
	ctx := context.Background()
	access, err := e.Control.ResolveToken(ctx, e.Token(ann, sp.ID, false, false), "")
	if err != nil {
		t.Fatal(err)
	}
	msg := "From: ann@example.org\r\nTo: bob@example.net\r\nSubject: Hi\r\nMessage-ID: <q1@example.org>\r\n\r\nHello\r\n"
	q, err := e.Control.QueuePending(ctx, access, acc.ID, control.PendingMessage{From: "ann@example.org", Rcpt: []string{"bob@example.net"},
		Message: []byte(msg)})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Control.SendPending(ctx, ann, q.ID); err != nil {
		t.Fatal(err)
	}
	got := smtpSrv.Got()
	if len(got) != 1 || got[0].From != "ann@example.org" || got[0].To[0] != "bob@example.net" || !strings.Contains(got[0].Data, "Subject: Hi") {
		t.Fatalf("got %+v", got)
	}
}

// When an account's server changes, pooled connections to the old one
// are dropped and the next call reaches the new one.
func TestAccountChangeDropsConnections(t *testing.T) {
	e := mcpdtest.New(t, "https://bridge.example.com")
	a, b := mcpdtest.StartIMAP(t), mcpdtest.StartIMAP(t)
	ann, _ := e.User("ann@example.com")
	acc := e.Account(ann, "ann@example.org", mcpdtest.Servers{IMAP: a})
	b.AddUser(t, "ann@example.org")
	b.Deliver(t, "ann@example.org", "INBOX", "From: x@example.net\nSubject: on b\n\nhi\n")
	ctx := context.Background()
	inbox := func() int {
		t.Helper()
		ma, err := e.Accounts.Mail(ctx, &control.AccountGrant{AccountID: acc.ID, Address: acc.Address})
		if err != nil {
			t.Fatal(err)
		}
		list, err := e.Mail.Folders(ctx, ma)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range list {
			if f.Name == "INBOX" {
				return f.Total
			}
		}
		return -1
	}
	if n := inbox(); n != 0 {
		t.Fatalf("on a: %d", n)
	}
	in, err := e.Control.AccountInput(ctx, ann, acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Another port is another server: the password is entered again.
	pw := mcpdtest.Password
	in.IMAP.Port, in.Pins.IMAP, in.Passwords.IMAP = b.Port, b.Cert.Fingerprint, &pw
	if _, err := e.Control.UpdateAccount(ctx, ann, acc.ID, in); err != nil {
		t.Fatal(err)
	}
	if n := inbox(); n != 1 {
		t.Fatalf("after the change: %d (still the old server?)", n)
	}
}
