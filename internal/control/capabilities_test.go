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
	// The out-of-office server moves with the IMAP password typed.
	if err := update(func(in *AccountInput) {
		in.Sieve.Host = "sieve.example.com"
		in.Passwords.IMAP = strPtr(testPassword)
	}); err != nil {
		t.Fatal(err)
	}
	if c, _ := e.svc.AccountCreds(ctx, acc.ID, KindSieve); c.Host != "sieve.example.com" || c.Pin != strings.Repeat("ab", 32) {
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
