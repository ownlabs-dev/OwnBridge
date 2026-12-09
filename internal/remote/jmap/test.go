package jmap

import (
	"context"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// Features are what the server offers the account, for the connection
// test.
type Features struct {
	SessionURL       string `json:"session_url,omitempty"`
	Mail             bool   `json:"mail"`
	Submission       bool   `json:"submission"`
	VacationResponse bool   `json:"vacation_response"`
	Quota            bool   `json:"quota"`
	Sieve            bool   `json:"sieve"`
	// SharedMail: the session has further accounts with mail besides the
	// primary one (shared or other people's mailboxes).
	SharedMail bool `json:"shared_mail"`
}

// Test signs in, reads the session and counts the mailboxes of the
// primary mail account, for the connection test in the web interface.
func Test(ctx context.Context, guard netguard.Policy, creds Creds) remote.TestResult {
	r, _ := Check(ctx, guard, creds)
	return r
}

// Check is Test that also reports the features the server offers (filled
// as far as the session was read).
func Check(ctx context.Context, guard netguard.Policy, creds Creds) (remote.TestResult, Features) {
	var f Features
	if err := creds.Validate(); err != nil {
		return remote.Result(err), f
	}
	c := newClient(guard, creds)
	fail := func(err error) remote.TestResult {
		r := remote.Result(err)
		if r.Cert == nil {
			r.Cert = c.Cert()
		}
		return r
	}
	if err := c.fetchSession(ctx); err != nil {
		return fail(err), f
	}
	s := c.Session()
	acct := s.MailAccount()
	has := func(cap string) bool {
		if !s.Has(cap) {
			return false
		}
		a, ok := s.Accounts[acct]
		if !ok {
			return false
		}
		_, ok = a.AccountCapabilities[cap]
		// Some servers leave accountCapabilities out; the primary
		// account then stands for it.
		return ok || len(a.AccountCapabilities) == 0 || s.PrimaryAccount(cap) == acct
	}
	f = Features{
		SessionURL:       s.URL(),
		Mail:             acct != "" && s.Has(CapMail),
		Submission:       has(CapSubmission),
		VacationResponse: has(CapVacationResponse),
		Quota:            s.Has(CapQuota),
		Sieve:            has(CapSieve),
	}
	for id, a := range s.Accounts {
		if _, ok := a.AccountCapabilities[CapMail]; ok && id != acct {
			f.SharedMail = true
		}
	}
	if !f.Mail {
		return remote.TestResult{Code: remote.CodeNotFound, Detail: "the server offers no mail for this account", Cert: c.Cert()}, f
	}
	boxes, err := c.Mailboxes(ctx, acct)
	if err != nil {
		return fail(err), f
	}
	return remote.TestResult{OK: true, Code: remote.CodeOK, Cert: c.Cert(), Folders: len(boxes)}, f
}
