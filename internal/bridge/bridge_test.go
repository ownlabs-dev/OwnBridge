package bridge_test

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/autodetect"
	"github.com/ownlabs-dev/ownbridge/internal/bridge"
	"github.com/ownlabs-dev/ownbridge/internal/control"
	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/mcpd/mcpdtest"
	"github.com/ownlabs-dev/ownbridge/internal/netguard"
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

// The out-of-office server and JMAP are tested through their hooks, and
// the capabilities come from the servers the account's mail goes
// through.
func TestRemoteTestHooks(t *testing.T) {
	imapSrv, smtpSrv := mcpdtest.StartIMAP(t), mcpdtest.StartSMTP(t)
	imapSrv.AddUser(t, "ann@example.org")
	creds := func(port int, pin string) control.Creds {
		return control.Creds{Host: "127.0.0.1", Port: port, TLS: remote.TLSImplicit, Username: "ann@example.org", Password: mcpdtest.Password, Pin: pin}
	}
	var sieveGot remote.Creds
	var jmapURL string
	r := &bridge.Remote{Guard: remotetest.Guard(),
		Sieve: func(ctx context.Context, g netguard.Policy, c remote.Creds) (remote.TestResult, bool) {
			sieveGot = c
			return remote.TestResult{OK: true, Code: remote.CodeOK, Folders: 2}, true
		}}
	t0 := control.AccountTest{Address: "ann@example.org", Protocol: control.ProtocolIMAP,
		IMAP: creds(imapSrv.Port, imapSrv.Cert.Fingerprint), SMTP: creds(smtpSrv.Port, smtpSrv.Cert.Fingerprint),
		Sieve: control.Creds{Host: "127.0.0.1", Port: 4190, TLS: "starttls", Username: "ann@example.org", Password: mcpdtest.Password},
		JMAP:  &control.Creds{URL: "https://jmap.example.org/.well-known/jmap", Username: "ann@example.org", Password: mcpdtest.Password}}
	rep, err := r.TestAccount(context.Background(), t0)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Sieve == nil || !rep.Sieve.OK || rep.Sieve.Folders != nil || sieveGot.Port != 4190 || sieveGot.Password != mcpdtest.Password {
		t.Fatalf("sieve: %+v %+v", rep.Sieve, sieveGot)
	}
	// No JMAP tester: reported as not available, which an IMAP account
	// does not mind.
	if rep.JMAP == nil || rep.JMAP.OK || rep.JMAP.Code != remote.CodeProtocol {
		t.Fatalf("jmap: %+v", rep.JMAP)
	}
	if !rep.IMAP.OK || rep.Capabilities != (control.Capabilities{OutOfOffice: true}) {
		t.Fatalf("caps: %+v %+v", rep.Capabilities, rep.IMAP)
	}

	// A JMAP account: its capabilities are the JMAP server's, and the
	// out-of-office server is not tried.
	sieveGot = remote.Creds{}
	r.JMAP = func(ctx context.Context, g netguard.Policy, url string, c remote.Creds) (remote.TestResult, mail.Capabilities) {
		jmapURL = url
		return remote.TestResult{OK: true, Code: remote.CodeOK, Folders: 5}, mail.Capabilities{OutOfOffice: true, SenderIdentities: true, CrossFolderSort: true}
	}
	t0.Protocol = control.ProtocolJMAP
	rep, _ = r.TestAccount(context.Background(), t0)
	if rep.JMAP == nil || !rep.JMAP.OK || *rep.JMAP.Folders != 5 || jmapURL != "https://jmap.example.org/.well-known/jmap" || rep.Sieve != nil || sieveGot.Host != "" {
		t.Fatalf("jmap: %+v %+v", rep.JMAP, rep.Sieve)
	}
	if rep.Capabilities != (control.Capabilities{OutOfOffice: true, SenderIdentities: true, CrossFolderSort: true}) {
		t.Fatalf("caps: %+v", rep.Capabilities)
	}
}

// An out-of-office server that never answers (a provider dropping port
// 4190) holds up the connection test only for SieveWait, and is reported
// as not answering, which leaves the account without an out-of-office
// reply but passes the test.
func TestRemoteSieveSilent(t *testing.T) {
	imapSrv, smtpSrv := mcpdtest.StartIMAP(t), mcpdtest.StartSMTP(t)
	imapSrv.AddUser(t, "ann@example.org")
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	go func() {
		for {
			c, err := silent.Accept()
			if err != nil {
				return
			}
			defer c.Close() // accepted, never greeted
		}
	}()
	creds := func(port int, pin string) control.Creds {
		return control.Creds{Host: "127.0.0.1", Port: port, TLS: remote.TLSImplicit, Username: "ann@example.org", Password: mcpdtest.Password, Pin: pin}
	}
	r := &bridge.Remote{Guard: remotetest.Guard(), Sieve: bridge.TestSieve, SieveWait: 300 * time.Millisecond}
	start := time.Now()
	rep, err := r.TestAccount(context.Background(), control.AccountTest{Address: "ann@example.org", Protocol: control.ProtocolIMAP,
		IMAP: creds(imapSrv.Port, imapSrv.Cert.Fingerprint), SMTP: creds(smtpSrv.Port, smtpSrv.Cert.Fingerprint),
		Sieve: control.Creds{Host: "127.0.0.1", Port: silent.Addr().(*net.TCPAddr).Port, TLS: remote.TLSStartTLS, Username: "ann@example.org", Password: mcpdtest.Password}})
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("the test took %v", took)
	}
	if !rep.IMAP.OK || !rep.SMTP.OK || rep.Sieve == nil || rep.Sieve.OK || rep.Sieve.Code != remote.CodeTimeout || rep.Capabilities.OutOfOffice {
		t.Fatalf("%+v %+v", rep.Sieve, rep.Capabilities)
	}

	// The probe is cancelled, not left running, and gets at least
	// SieveWait even when the other parts are quicker.
	cancelled := make(chan time.Duration, 1)
	r.Sieve = func(ctx context.Context, g netguard.Policy, c remote.Creds) (remote.TestResult, bool) {
		<-ctx.Done()
		cancelled <- time.Since(start)
		return remote.TestResult{Code: remote.CodeTimeout}, false
	}
	start = time.Now()
	rep, _ = r.TestAccount(context.Background(), control.AccountTest{Address: "ann@example.org", Protocol: control.ProtocolIMAP,
		IMAP: creds(imapSrv.Port, imapSrv.Cert.Fingerprint), SMTP: creds(smtpSrv.Port, smtpSrv.Cert.Fingerprint),
		Sieve: control.Creds{Host: "127.0.0.1", Port: 4190}})
	if took := <-cancelled; took < 300*time.Millisecond {
		t.Fatalf("given up after %v", took)
	}
	if rep.Sieve == nil || rep.Sieve.Code != remote.CodeTimeout || !rep.IMAP.OK {
		t.Fatalf("%+v", rep.Sieve)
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
		d.CalDAVURL != "https://dav.example.org/" || d.Source != "builtin" || d.JMAPURL != "" {
		t.Fatalf("%+v", d)
	}
	r := &bridge.Remote{Detector: fakeDetector{}, DiscoverJMAP: func(ctx context.Context, g netguard.Policy, address string) (string, error) {
		return "https://jmap.example.org/.well-known/jmap", nil
	}}
	if d, err := r.Autodetect(context.Background(), "ann@example.org"); err != nil || d.JMAPURL != "https://jmap.example.org/.well-known/jmap" || d.JMAPToken || d.JMAPTokenURL != "" {
		t.Fatalf("%+v %v", d, err)
	}
	// A provider whose JMAP takes only API tokens says so, with the page
	// where they are made.
	r.DiscoverJMAP = bridge.DiscoverJMAP
	if d, err := r.Autodetect(context.Background(), "ann@fastmail.com"); err != nil || d.JMAPURL != "https://api.fastmail.com/jmap/session" || !d.JMAPToken || d.JMAPTokenURL == "" {
		t.Fatalf("%+v %v", d, err)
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
		list, err := ma.Folders(ctx)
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
