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

// SieveVacation opens the out-of-office reply of an IMAP account over
// ManageSieve (internal/remote/sieve): creds signs in to the account's
// ManageSieve server (the IMAP user and password; opened at each
// connection, never kept), addresses are the account's own addresses
// (the reply's :addresses). Every connection goes through guard.
type SieveVacation func(guard netguard.Policy, creds func(ctx context.Context) (remote.Creds, error), addresses []string) mail.Vacation

// Accounts builds the accounts the mail, calendar and contacts packages
// work on. Only call it for an account a control.Access allowed the
// operation on: it checks no rights. Settings are read from control on
// every call; passwords are opened from their seal only when a connection
// is made (control.AccountCreds), never kept.
type Accounts struct {
	Control *control.Service
	// Guard is what calendar, contacts and ManageSieve connections go
	// through (the mail drivers have their own).
	Guard netguard.Policy
	// Pool is the IMAP driver's connection pool, emptied for an account by
	// Forget.
	Pool *imap.Pool
	// Drivers are the mail drivers by protocol (mail.ProtocolIMAP:
	// imapdriver.Service; mail.ProtocolJMAP: the JMAP driver). An account
	// whose protocol has no driver here gets mail.Unsupported: every tool
	// answers that the server does not offer it.
	Drivers map[string]mail.Driver
	// Vacation reaches the out-of-office reply of IMAP accounts whose
	// connection test found ManageSieve with vacation; nil: none.
	Vacation SieveVacation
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

// Mail is the mail account of g behind the driver of its protocol.
func (b *Accounts) Mail(ctx context.Context, g *control.AccountGrant) (mail.Backend, error) {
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
	set, err := b.Control.AccountSettings(ctx, g.AccountID)
	if err != nil {
		return nil, err
	}
	return b.backend(b.mailAccount(g.AccountID, g.Address, g.DisplayName, ids, set)), nil
}

// backend is a's Backend from the driver of its protocol.
func (b *Accounts) backend(a *mail.Account) mail.Backend {
	if d := b.Drivers[a.Protocol]; d != nil {
		return d.Backend(a)
	}
	return mail.Unsupported{}
}

func (b *Accounts) mailAccount(accountID, address, displayName string, identities []string, set control.AccountSettings) *mail.Account {
	protocol := set.Protocol
	if protocol == "" {
		protocol = mail.ProtocolIMAP
	}
	a := &mail.Account{
		ID: accountID, Address: address, DisplayName: displayName, Identities: identities,
		Protocol: protocol, Caps: capsOf(set.Capabilities),
		SentCopy: set.SentCopy, SentFolder: set.SentFolder, DraftsFolder: set.DraftsFolder, TrashFolder: set.TrashFolder,
		IMAP: b.creds(accountID, secrets.KindIMAP),
		SMTP: b.creds(accountID, secrets.KindSMTP),
	}
	if set.JMAPURL != "" {
		a.JMAPURL = set.JMAPURL
		a.JMAP = b.creds(accountID, secrets.KindJMAP)
	}
	if protocol == mail.ProtocolIMAP && a.Caps.OutOfOffice && b.Vacation != nil {
		a.Vacation = b.Vacation(b.Guard, b.creds(accountID, control.KindSieve), a.Self())
	}
	return a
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

// capsOf turns control's capabilities into mail's.
func capsOf(c control.Capabilities) mail.Capabilities {
	return mail.Capabilities{OutOfOffice: c.OutOfOffice, Quota: c.Quota, Shared: c.Shared,
		SenderIdentities: c.SenderIdentities, CrossFolderSort: c.CrossFolderSort}
}

// controlCaps turns mail's capabilities into control's.
func controlCaps(c mail.Capabilities) control.Capabilities {
	return control.Capabilities{OutOfOffice: c.OutOfOffice, Quota: c.Quota, Shared: c.Shared,
		SenderIdentities: c.SenderIdentities, CrossFolderSort: c.CrossFolderSort}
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
// with the Deliver of the account's mail driver: submission and the sent
// copy.
type Sender struct {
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
	be := s.Accounts.backend(s.Accounts.mailAccount(accountID, set.Address, set.DisplayName, nil, set))
	sent, err := be.Deliver(ctx, mail.Prepared{From: from, Rcpt: rcpt, Msg: msg}, mail.DeliverOpts{})
	if err != nil {
		return err
	}
	_ = sent // the warning (no sent copy) has no one to go to here
	return nil
}
