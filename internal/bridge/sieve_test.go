package bridge

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
	"github.com/ownlabs-dev/ownbridge/internal/remote/sieve"
)

func TestBareAddresses(t *testing.T) {
	got := bareAddresses([]string{"Ann@Example.org", "Ann Example <ann@example.org>", "Sales <sales@example.org>",
		"not an address", "", "\"Bob, B\" <bob@example.org>"})
	want := []string{"ann@example.org", "sales@example.org", "bob@example.org"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestSieveErr(t *testing.T) {
	var ie *mail.InvalidError
	var se *mail.ServerError
	for _, c := range []struct {
		in    error
		check func(error) bool
	}{
		{sieve.ErrHandWritten, func(e error) bool { return errors.Is(e, mail.ErrHandWritten) }},
		{sieve.ErrNoVacation, func(e error) bool { return errors.Is(e, mail.ErrNotSupported) }},
		{sieve.ErrNoDates, func(e error) bool { return errors.As(e, &ie) && ie.Msg == sieve.ErrNoDates.Error() }},
		{&sieve.InvalidError{Msg: "write the text"}, func(e error) bool { return errors.As(e, &ie) && ie.Msg == "write the text" }},
		{remote.Fail(remote.CodeProtocol, "script rejected"), func(e error) bool { return errors.As(e, &se) && se.Text == "script rejected" }},
		{remote.Fail(remote.CodeAuth, "no"), func(e error) bool { return errors.Is(e, mail.ErrUnavailable) }},
		{remote.Fail(remote.CodeConnect, "gone"), func(e error) bool { return errors.Is(e, mail.ErrUnavailable) }},
	} {
		if got := sieveErr(c.in); !c.check(got) {
			t.Errorf("sieveErr(%v) = %v", c.in, got)
		}
	}
}

// A server that cannot be reached is the mail server not being
// available; the password is opened for each connection.
func TestManageSieveUnavailable(t *testing.T) {
	opened := 0
	v := ManageSieve(remotetest.Guard(), func(context.Context) (remote.Creds, error) {
		opened++
		return remote.Creds{Endpoint: remote.Endpoint{Host: "127.0.0.1", Port: 1, TLS: remote.TLSStartTLS, Username: "ann"}, Password: "pw"}, nil
	}, []string{"Ann <ann@example.org>"})
	if _, err := v.OutOfOffice(context.Background()); !errors.Is(err, mail.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if _, err := v.SetOutOfOffice(context.Background(), mail.OutOfOffice{}); !errors.Is(err, mail.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if opened != 2 {
		t.Fatalf("creds opened %d times", opened)
	}
	if sv := v.(*sieveVacation); !slices.Equal(sv.addresses, []string{"ann@example.org"}) {
		t.Fatalf("addresses %q", sv.addresses)
	}
	// Failing to open the password is passed on as it is.
	boom := errors.New("sealed")
	v = ManageSieve(remotetest.Guard(), func(context.Context) (remote.Creds, error) { return remote.Creds{}, boom }, nil)
	if _, err := v.OutOfOffice(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}
