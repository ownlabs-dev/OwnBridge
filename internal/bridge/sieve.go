package bridge

import (
	"context"
	"errors"
	netmail "net/mail"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/sieve"
)

// TestSieve is the SieveTester of internal/remote/sieve: sign in, list
// the scripts and tell whether the server has the vacation extension.
func TestSieve(ctx context.Context, guard netguard.Policy, c remote.Creds) (remote.TestResult, bool) {
	res, info := sieve.Test(ctx, guard, c)
	return res, res.OK && info.Vacation
}

var _ SieveTester = TestSieve
var _ SieveVacation = ManageSieve

// ManageSieve is the SieveVacation of internal/remote/sieve: every call
// opens one connection (signing in with creds), reads or writes
// OwnBridge's script, and logs out. addresses may hold display names
// ("Ann <ann@example.org>"); the reply's :addresses are the bare
// addresses.
func ManageSieve(guard netguard.Policy, creds func(ctx context.Context) (remote.Creds, error), addresses []string) mail.Vacation {
	return &sieveVacation{guard: guard, creds: creds, addresses: bareAddresses(addresses), now: time.Now}
}

type sieveVacation struct {
	guard     netguard.Policy
	creds     func(ctx context.Context) (remote.Creds, error)
	addresses []string
	now       func() time.Time
}

func (v *sieveVacation) OutOfOffice(ctx context.Context) (mail.OutOfOffice, error) {
	var out sieve.OutOfOffice
	err := v.with(ctx, func(c *sieve.Client) error {
		var err error
		out, err = c.OutOfOffice(v.now())
		return err
	})
	if err != nil {
		return mail.OutOfOffice{}, err
	}
	return mailOOO(out), nil
}

func (v *sieveVacation) SetOutOfOffice(ctx context.Context, o mail.OutOfOffice) (mail.OutOfOffice, error) {
	in := sieve.OutOfOffice{Enabled: o.Enabled, Subject: o.Subject, Text: o.Text, Start: o.Start, End: o.End, Zone: o.Zone, Days: o.Days}
	var out sieve.OutOfOffice
	err := v.with(ctx, func(c *sieve.Client) error {
		var err error
		out, err = c.SetOutOfOffice(in, v.addresses, v.now())
		return err
	})
	if err != nil {
		return mail.OutOfOffice{}, err
	}
	return mailOOO(out), nil
}

// with signs in, runs fn and logs out; errors are mail's.
func (v *sieveVacation) with(ctx context.Context, fn func(c *sieve.Client) error) error {
	cr, err := v.creds(ctx)
	if err != nil {
		return err
	}
	c, err := sieve.Dial(ctx, v.guard, cr)
	if err != nil {
		return sieveErr(err)
	}
	err = fn(c)
	if err != nil {
		c.Close()
		return sieveErr(err)
	}
	_ = c.Logout()
	return nil
}

func mailOOO(o sieve.OutOfOffice) mail.OutOfOffice {
	return mail.OutOfOffice{Enabled: o.Enabled, On: o.On, Subject: o.Subject, Text: o.Text, Start: o.Start, End: o.End,
		Zone: o.Zone, Days: o.Days, HandWritten: o.HandWritten}
}

// sieveErr turns internal/remote/sieve's errors into mail's: a script
// written elsewhere is ErrHandWritten, a server without vacation
// ErrNotSupported, invalid settings an *InvalidError; a command the
// server refused is a *ServerError, a failed connection or sign-in
// ErrUnavailable.
func sieveErr(err error) error {
	var ie *sieve.InvalidError
	var re *remote.Error
	switch {
	case errors.Is(err, sieve.ErrHandWritten):
		return mail.ErrHandWritten
	case errors.Is(err, sieve.ErrNoVacation):
		return mail.ErrNotSupported
	case errors.Is(err, sieve.ErrNoDates):
		return &mail.InvalidError{Msg: sieve.ErrNoDates.Error()}
	case errors.As(err, &ie):
		return &mail.InvalidError{Msg: ie.Msg}
	case errors.As(err, &re):
		switch re.Code {
		case remote.CodeProtocol, remote.CodeNotFound, remote.CodeTooLarge:
			// NO to a command (a script the server does not take, its
			// script quota) or an answer that does not follow RFC 5804.
			return &mail.ServerError{Text: re.Detail}
		}
		return mail.Unavailable(re)
	}
	return err
}

// bareAddresses are the addresses of list without display names, lower
// case, each once; entries that are no address are left out.
func bareAddresses(list []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range list {
		s = strings.TrimSpace(s)
		if a, err := netmail.ParseAddress(s); err == nil {
			s = a.Address
		}
		s = strings.ToLower(s)
		if s == "" || !strings.Contains(s, "@") || strings.ContainsAny(s, " <>\"") || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
