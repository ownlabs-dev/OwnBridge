package bridge

import (
	"context"
	"errors"

	"github.com/ownlabs-dev/ownbridge/internal/calendar"
	"github.com/ownlabs-dev/ownbridge/internal/calendar/davcore"
	"github.com/ownlabs-dev/ownbridge/internal/contacts"
	"github.com/ownlabs-dev/ownbridge/internal/control"
	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/dav"
	"github.com/ownlabs-dev/ownbridge/internal/remote/imap"
	"github.com/ownlabs-dev/ownbridge/internal/secrets"
)

// Accounts builds the accounts the mail, calendar and contacts packages
// work on. Only call it for an account a control.Access allowed the
// operation on: it checks no rights. Settings are read from control on
// every call; passwords are opened from their seal only when a connection
// is made (control.AccountCreds), never kept.
type Accounts struct {
	Control *control.Service
	// Guard is what calendar and contacts connections go through (mail's
	// is mail.Service's).
	Guard netguard.Policy
	// Pool is mail's connection pool, emptied for an account by Forget.
	Pool *imap.Pool
}

// Forget drops what is kept in memory for an account: its pooled IMAP
// connections and its cached calendar and contacts homes. Register it
// with control.Service.OnAccountChanged, so a changed server, user name,
// pin or password is used at once and a deleted account keeps no
// connection open.
//
// This replaces comparing a fingerprint of the settings on every call:
// every change goes through control, which calls this once it is
// stored. Calls running at that moment cannot keep old IMAP connections
// alive: the pool closes connections of an older generation when they are
// given back instead of keeping them, and settings and passwords are read
// again for every new connection. davcore's home cache has no such
// generation: a home a running call looks up while the account changes
// may be stored after this ran (keyed by account and address, so only
// when the address itself stayed the same).
func (b *Accounts) Forget(accountID string) {
	if b.Pool != nil {
		b.Pool.Forget(accountID)
	}
	davcore.ForgetHomes(accountID)
}

// Mail is the mail account of g.
func (b *Accounts) Mail(ctx context.Context, g *control.AccountGrant) (*mail.Account, error) {
	if g == nil {
		return nil, errors.New("bridge: no account")
	}
	ids := make([]string, 0, len(g.Identities))
	for _, id := range g.Identities {
		if id.DisplayName != "" {
			ids = append(ids, id.DisplayName+" <"+id.Address+">")
		} else {
			ids = append(ids, id.Address)
		}
	}
	return b.mailAccount(ctx, g.AccountID, g.Address, g.DisplayName, ids)
}

func (b *Accounts) mailAccount(ctx context.Context, accountID, address, displayName string, identities []string) (*mail.Account, error) {
	set, err := b.Control.AccountSettings(ctx, accountID)
	if err != nil {
		return nil, err
	}
	return b.mailAccountWith(accountID, address, displayName, identities, set), nil
}

func (b *Accounts) mailAccountWith(accountID, address, displayName string, identities []string, set control.AccountSettings) *mail.Account {
	return &mail.Account{
		ID: accountID, Address: address, DisplayName: displayName, Identities: identities,
		SentCopy: set.SentCopy, SentFolder: set.SentFolder, DraftsFolder: set.DraftsFolder, TrashFolder: set.TrashFolder,
		IMAP: b.creds(accountID, secrets.KindIMAP),
		SMTP: b.creds(accountID, secrets.KindSMTP),
	}
}

// creds opens an account's password when a connection is made.
func (b *Accounts) creds(accountID, kind string) func(ctx context.Context) (remote.Creds, error) {
	return func(ctx context.Context) (remote.Creds, error) {
		c, err := b.Control.AccountCreds(ctx, accountID, kind)
		if err != nil {
			return remote.Creds{}, err
		}
		return creds(c), nil
	}
}

// Calendar is the calendar account of g; ok is false when the account
// has no calendar address.
func (b *Accounts) Calendar(ctx context.Context, g *control.AccountGrant) (a calendar.Account, ok bool, err error) {
	set, err := b.Control.AccountSettings(ctx, g.AccountID)
	if err != nil || set.CalendarURL == "" {
		return calendar.Account{}, false, err
	}
	return b.davAccount(g, set), true, nil
}

// Contacts is the contacts account of g; ok is false when the account has
// no contacts address.
func (b *Accounts) Contacts(ctx context.Context, g *control.AccountGrant) (a contacts.Account, ok bool, err error) {
	set, err := b.Control.AccountSettings(ctx, g.AccountID)
	if err != nil || set.ContactsURL == "" {
		return contacts.Account{}, false, err
	}
	return b.davAccount(g, set), true, nil
}

// davAccount opens the DAV password when a connection is made.
func (b *Accounts) davAccount(g *control.AccountGrant, set control.AccountSettings) calendar.Account {
	id := g.AccountID
	return calendar.Account{ID: id, Address: g.Address, CalendarHome: set.CalendarURL, ContactsHome: set.ContactsURL,
		DAV: func(ctx context.Context) (dav.Account, error) {
			c, err := b.Control.AccountDAVCreds(ctx, id)
			if err != nil {
				return dav.Account{}, err
			}
			return dav.Account{Guard: b.Guard, Username: c.Username, Password: c.Password, Pin: c.Pin}, nil
		}}
}

// Sender sends messages a person approved in the queue (control.Sender)
// with mail.Service.Deliver: SMTP submission and the sent copy.
type Sender struct {
	Mail     *mail.Service
	Accounts *Accounts
}

var _ control.Sender = (*Sender)(nil)

// SendPending sends the message as it was queued: the envelope is the
// one checked when the program asked to send it.
func (s *Sender) SendPending(ctx context.Context, accountID, from string, rcpt []string, msg []byte) error {
	set, err := s.Accounts.Control.AccountSettings(ctx, accountID)
	if err != nil {
		return err
	}
	a := s.Accounts.mailAccountWith(accountID, set.Address, set.DisplayName, nil, set)
	sent, err := s.Mail.Deliver(ctx, a, mail.Prepared{From: from, Rcpt: rcpt, Msg: msg}, mail.DeliverOpts{})
	if err != nil {
		return err
	}
	_ = sent // the warning (no sent copy) has no one to go to here
	return nil
}
