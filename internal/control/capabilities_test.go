package control

import (
	"context"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownbridge/internal/secrets"
)

// JMAP and the out-of-office server follow the rule that a password stays
// with its server: JMAP like SMTP (its own password or IMAP's), the
// out-of-office server always with IMAP's.
func TestJMAPAndSieveSettings(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ann := e.user(t, "ann@example.com", false)

	// Protocol and JMAP address are checked.
	bad := accountInput("ann@x.example")
	bad.Protocol = "pop3"
	_, err := e.svc.CreateAccount(ctx, ann, bad)
	wantCode(t, err, "protocol_invalid")
	bad = accountInput("ann@x.example")
	bad.Protocol = ProtocolJMAP
	_, err = e.svc.CreateAccount(ctx, ann, bad)
	wantCode(t, err, "field_required")
	bad.JMAP.URL = "http://jmap.example.com/.well-known/jmap"
	_, err = e.svc.CreateAccount(ctx, ann, bad)
	wantCode(t, err, "dav_url_invalid")
	bad = accountInput("ann@x.example")
	bad.Sieve.Port = 70000
	_, err = e.svc.CreateAccount(ctx, ann, bad)
	wantCode(t, err, "port_invalid")

	// A JMAP account with the IMAP password for JMAP.
	in := accountInput("ann@work.example")
	in.Protocol = "JMAP"
	in.JMAP.URL = "https://jmap.example.com/.well-known/jmap"
	acc, err := e.svc.CreateAccount(ctx, ann, in)
	if err != nil {
		t.Fatal(err)
	}
	if acc.Protocol != ProtocolJMAP || acc.JMAP.URL != "https://jmap.example.com/.well-known/jmap" || acc.Has.JMAP {
		t.Fatalf("%+v", acc)
	}
	c, err := e.svc.AccountCreds(ctx, acc.ID, secrets.KindJMAP)
	if err != nil || c.URL != acc.JMAP.URL || c.Password != testPassword || c.Username != "ann@work.example" || c.Host != "" {
		t.Fatalf("%+v %v", c, err)
	}
	// The out-of-office server: the IMAP host, port 4190, IMAP's password.
	c, err = e.svc.AccountCreds(ctx, acc.ID, KindSieve)
	if err != nil || c.Host != "imap.example.com" || c.Port != DefaultSievePort || c.TLS != TLSStartTLS || c.Password != testPassword {
		t.Fatalf("%+v %v", c, err)
	}

	update := func(change func(in *AccountInput)) error {
		t.Helper()
		in, err := e.svc.AccountInput(ctx, ann, acc.ID)
		if err != nil {
			t.Fatal(err)
		}
		change(&in)
		_, err = e.svc.UpdateAccount(ctx, ann, acc.ID, in)
		return err
	}
	for name, change := range map[string]func(in *AccountInput){
		"jmap moved":   func(in *AccountInput) { in.JMAP.URL = "https://evil.example.net/jmap" },
		"jmap user":    func(in *AccountInput) { in.IMAP.User = "other"; in.SMTP.User = "ann@work.example" },
		"sieve host":   func(in *AccountInput) { in.Sieve.Host = "evil.example.net" },
		"sieve port":   func(in *AccountInput) { in.Sieve.Port = 2000 },
		"sieve stated": func(in *AccountInput) { in.Sieve.Host = "sieve.example.com" },
	} {
		if err := update(change); CodeOf(err) != "password_for_new_server" {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// Stating the default, or trusting a certificate, needs no password.
	if err := update(func(in *AccountInput) {
		in.Sieve.Host, in.Sieve.Port = "imap.example.com", DefaultSievePort
		in.Pins.Sieve, in.Pins.JMAP = strings.Repeat("ab", 32), strings.Repeat("cd", 32)
	}); err != nil {
		t.Fatal(err)
	}
	// JMAP with its own password at another server, then "the same as IMAP".
	if err := update(func(in *AccountInput) {
		in.JMAP.URL = "https://evil.example.net/jmap"
		in.Passwords.JMAP = strPtr("attacker-typed")
	}); err != nil {
		t.Fatal(err)
	}
	err = update(func(in *AccountInput) { in.Passwords.JMAP = strPtr("") })
	wantCode(t, err, "imap_password_again")
	if c, _ := e.svc.AccountCreds(ctx, acc.ID, secrets.KindJMAP); c.Password != "attacker-typed" {
		t.Fatal("IMAP password handed to the new JMAP server")
	}
	// The out-of-office server moves with the IMAP password typed; the
	// pin of the old server does not move with it.
	if err := update(func(in *AccountInput) {
		in.Sieve.Host = "sieve.example.com"
		in.Passwords.IMAP = strPtr(testPassword)
	}); err != nil {
		t.Fatal(err)
	}
	if c, _ := e.svc.AccountCreds(ctx, acc.ID, KindSieve); c.Host != "sieve.example.com" || c.Pin != "" {
		t.Fatalf("%+v", c)
	}
	// An IMAP account has no JMAP credentials.
	other := e.account(t, ann, "ann@home.example")
	_, err = e.svc.AccountCreds(ctx, other.ID, secrets.KindJMAP)
	wantCode(t, err, "no_jmap")
	if other.Protocol != ProtocolIMAP {
		t.Fatalf("%+v", other)
	}
}

// The connection test keeps the capabilities it found with the account;
// the account's programs see them in their grants.
func TestCapabilitiesStored(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ann := e.user(t, "ann@example.com", false)
	acc := e.account(t, ann, "ann@work.example")
	if acc.Capabilities != (Capabilities{}) {
		t.Fatalf("%+v", acc.Capabilities)
	}
	e.remote.caps = Capabilities{OutOfOffice: true, Quota: true}
	in, _ := e.svc.AccountInput(ctx, ann, acc.ID)
	rep, err := e.svc.TestAccount(ctx, ann, TestAccountInput{ID: acc.ID, AccountInput: in})
	if err != nil || rep.Capabilities != e.remote.caps {
		t.Fatalf("%+v %v", rep, err)
	}
	v, _ := e.svc.Account(ctx, ann, acc.ID)
	if v.Capabilities != e.remote.caps {
		t.Fatalf("%+v", v.Capabilities)
	}
	// Changing the account keeps them until the next test.
	in.Name = "Renamed"
	if v, err := e.svc.UpdateAccount(ctx, ann, acc.ID, in); err != nil || v.Capabilities != e.remote.caps {
		t.Fatalf("%+v %v", v, err)
	}
	set, _ := e.svc.AccountSettings(ctx, acc.ID)
	if set.Capabilities != e.remote.caps {
		t.Fatalf("%+v", set)
	}
	if got := capabilitiesOf(strings.Fields("quota unknown shared")); got != (Capabilities{Quota: true, Shared: true}) {
		t.Fatalf("%+v", got)
	}
}

// A connection test of changed, unsaved settings does not touch what is
// stored with the account; changing a server on save forgets the stored
// capabilities until the next test.
func TestCapabilitiesOnlyForStoredSettings(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ann := e.user(t, "ann@example.com", false)
	acc := e.account(t, ann, "ann@work.example")
	e.remote.caps = Capabilities{Quota: true}
	in, _ := e.svc.AccountInput(ctx, ann, acc.ID)
	if _, err := e.svc.TestAccount(ctx, ann, TestAccountInput{ID: acc.ID, AccountInput: in}); err != nil {
		t.Fatal(err)
	}
	stored, _ := e.svc.Account(ctx, ann, acc.ID)
	if stored.Capabilities != e.remote.caps || stored.CheckedAt == nil {
		t.Fatalf("%+v", stored)
	}

	e.remote.caps = Capabilities{Quota: true, Shared: true, OutOfOffice: true}
	for name, change := range map[string]func(in *AccountInput){
		"other server":   func(in *AccountInput) { in.IMAP.Host = "imap.other.example"; in.Passwords.IMAP = strPtr(testPassword) },
		"other password": func(in *AccountInput) { in.Passwords.IMAP = strPtr("another-password") },
		"new pin":        func(in *AccountInput) { in.Pins.SMTP = strings.Repeat("ab", 32) },
		"out-of-office":  func(in *AccountInput) { in.Sieve.Port = 2000; in.Passwords.IMAP = strPtr(testPassword) },
	} {
		tin, _ := e.svc.AccountInput(ctx, ann, acc.ID)
		change(&tin)
		rep, err := e.svc.TestAccount(ctx, ann, TestAccountInput{ID: acc.ID, AccountInput: tin})
		if err != nil || rep.Capabilities != e.remote.caps {
			t.Fatalf("%s: %+v %v", name, rep, err)
		}
		v, _ := e.svc.Account(ctx, ann, acc.ID)
		if v.Capabilities != stored.Capabilities || !v.CheckedAt.Equal(*stored.CheckedAt) {
			t.Fatalf("%s: a test of unsaved settings changed the account: %+v", name, v)
		}
	}
	// The same password typed again tests the stored settings.
	tin, _ := e.svc.AccountInput(ctx, ann, acc.ID)
	tin.Passwords.IMAP = strPtr(testPassword)
	if _, err := e.svc.TestAccount(ctx, ann, TestAccountInput{ID: acc.ID, AccountInput: tin}); err != nil {
		t.Fatal(err)
	}
	if v, _ := e.svc.Account(ctx, ann, acc.ID); v.Capabilities != e.remote.caps {
		t.Fatalf("stored settings tested: %+v", v.Capabilities)
	}

	// Saving another server forgets them; a pin or a name does not.
	in, _ = e.svc.AccountInput(ctx, ann, acc.ID)
	in.Pins.IMAP, in.Name = strings.Repeat("cd", 32), "Renamed"
	if v, err := e.svc.UpdateAccount(ctx, ann, acc.ID, in); err != nil || v.Capabilities != e.remote.caps {
		t.Fatalf("%+v %v", v, err)
	}
	in.IMAP.Host, in.Passwords.IMAP = "imap.other.example", strPtr(testPassword)
	v, err := e.svc.UpdateAccount(ctx, ann, acc.ID, in)
	if err != nil || v.Capabilities != (Capabilities{}) {
		t.Fatalf("%+v %v", v, err)
	}
	if set, _ := e.svc.AccountSettings(ctx, acc.ID); set.Capabilities != (Capabilities{}) {
		t.Fatalf("%+v", set)
	}
}

// A pin belongs to the server whose certificate was confirmed: changing a
// server's address drops the pin kept from the old one, a pin confirmed
// for the new address with the change is kept.
func TestPinsFollowServers(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ann := e.user(t, "ann@example.com", false)
	pinA, pinB := strings.Repeat("ab", 32), strings.Repeat("cd", 32)
	in := accountInput("ann@work.example")
	in.DAV.CalendarURL = "https://dav.example.com/cal/"
	in.JMAP.URL = "https://jmap.example.com/.well-known/jmap"
	in.Sieve.Host = "sieve.example.com"
	in.Pins = Pins{IMAP: pinA, SMTP: pinA, DAV: pinA, JMAP: pinA, Sieve: pinA}
	acc, err := e.svc.CreateAccount(ctx, ann, in)
	if err != nil {
		t.Fatal(err)
	}
	in, _ = e.svc.AccountInput(ctx, ann, acc.ID)
	in.IMAP.Host = "imap.new.example"                     // pin kept from before: dropped
	in.SMTP.Host, in.Pins.SMTP = "smtp.new.example", pinB // confirmed anew: kept
	in.DAV.CalendarURL = "https://dav.example.com/other/" // same server
	in.JMAP.URL = "https://jmap.new.example/jmap"
	in.Sieve.Port = 2000 // same host
	in.Passwords = PasswordsInput{IMAP: strPtr(testPassword), SMTP: strPtr("smtp-pw"), DAV: strPtr("dav-pw"), JMAP: strPtr("jmap-pw")}
	v, err := e.svc.UpdateAccount(ctx, ann, acc.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if v.IMAP.Pin != "" || v.SMTP.Pin != pinB || v.DAV.Pin != pinA || v.JMAP.Pin != "" || v.Sieve.Pin != pinA {
		t.Fatalf("pins imap %q smtp %q dav %q jmap %q sieve %q", v.IMAP.Pin, v.SMTP.Pin, v.DAV.Pin, v.JMAP.Pin, v.Sieve.Pin)
	}
	// The connection test of a moved server does not use the old pin either.
	tin, _ := e.svc.AccountInput(ctx, ann, acc.ID)
	tin.Sieve.Host = "sieve.new.example"
	tin.Passwords.IMAP = strPtr(testPassword)
	if _, err := e.svc.TestAccount(ctx, ann, TestAccountInput{ID: acc.ID, AccountInput: tin}); err != nil {
		t.Fatal(err)
	}
	if last := e.remote.tests[len(e.remote.tests)-1]; last.Sieve.Host != "sieve.new.example" || last.Sieve.Pin != "" {
		t.Fatalf("test sieve %+v", last.Sieve)
	}
}

// Whether the JMAP server takes only an access token is kept with the
// account, so its page can ask for the token again.
func TestJMAPTokenKept(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ann := e.user(t, "ann@example.com", false)
	in := accountInput("ann@fastmail.example")
	in.Protocol, in.JMAP = ProtocolJMAP, JMAPInput{URL: "https://api.fastmail.example/jmap/session", Token: true}
	in.Passwords.JMAP = strPtr("fmu1-token")
	acc, err := e.svc.CreateAccount(ctx, ann, in)
	if err != nil || !acc.JMAP.Token {
		t.Fatalf("%+v %v", acc.JMAP, err)
	}
	cur, _ := e.svc.AccountInput(ctx, ann, acc.ID)
	cur.Name = "Renamed"
	if v, err := e.svc.UpdateAccount(ctx, ann, acc.ID, cur); err != nil || !v.JMAP.Token {
		t.Fatalf("kept: %+v %v", v.JMAP, err)
	}
	// Without a JMAP server there is nothing to take a token.
	cur.Protocol, cur.JMAP.URL = ProtocolIMAP, ""
	if v, err := e.svc.UpdateAccount(ctx, ann, acc.ID, cur); err != nil || v.JMAP.Token {
		t.Fatalf("dropped: %+v %v", v.JMAP, err)
	}
}

func TestFirstFailure(t *testing.T) {
	fine := TestResult{OK: true}
	jmap := TestResult{Code: "auth"}
	sieve := TestResult{Code: "connect"}
	rep := TestReport{IMAP: fine, SMTP: fine, JMAP: &jmap, Sieve: &sieve}
	if got := rep.firstFailure(ProtocolIMAP); got != "" {
		t.Fatalf("imap: %q", got)
	}
	if got := rep.firstFailure(ProtocolJMAP); got != "auth" {
		t.Fatalf("jmap: %q", got)
	}
}

// Turning the out-of-office reply off needs organising, turning it on
// sending to anyone without confirmation (it answers every sender).
func TestMayOutOfOffice(t *testing.T) {
	acc := &Access{Accounts: []AccountGrant{
		{Address: "ro@x.example", Read: true, Default: true},
		{Address: "org@x.example", Read: true, Organise: true, Send: true, SendPolicy: PolicyAllowlist},
		{Address: "any@x.example", Read: true, Organise: true, Send: true, SendPolicy: PolicyAnyone},
		{Address: "confirm@x.example", Read: true, Organise: true, Send: true, SendPolicy: PolicyAnyone, Confirm: true},
	}}
	_, err := acc.MayOutOfOffice("", false)
	wantCode(t, err, "right_missing")
	if _, err := acc.MayOutOfOffice("org@x.example", false); err != nil {
		t.Fatal(err)
	}
	_, err = acc.MayOutOfOffice("org@x.example", true)
	wantCode(t, err, "out_of_office_needs_anyone")
	if g, err := acc.MayOutOfOffice("any@x.example", true); err != nil || g.Address != "any@x.example" {
		t.Fatal(err)
	}
	_, err = acc.MayOutOfOffice("confirm@x.example", true)
	wantCode(t, err, "out_of_office_confirm")
	_, err = acc.MayOutOfOffice("nobody@x.example", false)
	wantCode(t, err, "mailbox_not_in_space")
}
