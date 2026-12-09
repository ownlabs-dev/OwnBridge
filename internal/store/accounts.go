package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/ownlabs-dev/ablage"
)

// Endpoint is a mail server of an account (IMAP or SMTP).
type Endpoint struct {
	Host string
	Port int
	// TLS is "tls" (implicit) or "starttls".
	TLS  string
	User string
	// Pin is the SHA-256 (hex) of a pinned leaf certificate; "" means
	// normal verification.
	Pin string
}

// DAV are the calendar and contact addresses of an account; "" means the
// account has none.
type DAV struct {
	CalendarURL string
	ContactsURL string
	User        string
	Pin         string
}

// JMAP is the JMAP server of an account; URL "" means none. Token tells
// that it takes only an access token made at the provider.
type JMAP struct {
	URL   string
	Pin   string
	Token bool
}

// Sieve is the ManageSieve server of an account; Host "" means the IMAP
// host, Port 0 the standard port (4190).
type Sieve struct {
	Host string
	Port int
	Pin  string
}

// Identity is a further sender address of an account.
type Identity struct {
	Address     string
	DisplayName string
}

// Account is one connection to an existing mail account. The Secret*
// fields are sealed (internal/secrets); only internal/control opens them.
type Account struct {
	ID          string
	UserID      string
	Name        string
	Address     string
	DisplayName string
	IMAP        Endpoint
	SMTP        Endpoint
	DAV         DAV
	// Protocol is "imap" or "jmap" (never "": rows without one read as
	// "imap").
	Protocol string
	JMAP     JMAP
	Sieve    Sieve
	// SecretSMTP, SecretDAV and SecretJMAP "" mean the IMAP password is
	// used.
	SecretIMAP, SecretSMTP, SecretDAV, SecretJMAP string

	SentCopy     string
	SentFolder   string
	DraftsFolder string
	TrashFolder  string

	CreatedAt time.Time
	CheckedAt *time.Time
	CheckCode string
	// Capabilities are the names the last connection test found.
	Capabilities []string

	Identities []Identity
}

var errAccountNotFound = notFoundf("account not found")

func accountOf(r accountRow) Account {
	a := Account{
		ID: r.ID, UserID: r.UserID, Name: r.Name, Address: r.Address, DisplayName: r.DisplayName,
		IMAP:       Endpoint{Host: r.IMAPHost, Port: r.IMAPPort, TLS: r.IMAPTLS, User: r.IMAPUser, Pin: r.IMAPPin},
		SMTP:       Endpoint{Host: r.SMTPHost, Port: r.SMTPPort, TLS: r.SMTPTLS, User: r.SMTPUser, Pin: r.SMTPPin},
		DAV:        DAV{CalendarURL: r.DAVCalendarURL, ContactsURL: r.DAVContactsURL, User: r.DAVUser, Pin: r.DAVPin},
		Protocol:   r.Protocol,
		JMAP:       JMAP{URL: r.JMAPURL, Pin: r.JMAPPin, Token: r.JMAPToken},
		Sieve:      Sieve{Host: r.SieveHost, Port: r.SievePort, Pin: r.SievePin},
		SecretIMAP: r.SecretIMAP, SecretSMTP: r.SecretSMTP, SecretDAV: r.SecretDAV, SecretJMAP: r.SecretJMAP,
		SentCopy: r.SentCopy, SentFolder: r.SentFolder, DraftsFolder: r.DraftsFolder, TrashFolder: r.TrashFolder,
		CreatedAt: r.CreatedAt, CheckedAt: r.CheckedAt, CheckCode: r.CheckCode,
		Capabilities: strings.Fields(r.Capabilities),
		Identities:   []Identity{},
	}
	if a.Protocol == "" {
		a.Protocol = ProtocolIMAP
	}
	return a
}

// Protocols of an account (accountRow.Protocol).
const (
	ProtocolIMAP = "imap"
	ProtocolJMAP = "jmap"
)

// fill copies the changeable fields of a into row (not the id, owner,
// creation time or last check with its capabilities).
func (a Account) fill(row *accountRow) {
	row.Name, row.Address, row.DisplayName = a.Name, NormalizeEmail(a.Address), a.DisplayName
	row.IMAPHost, row.IMAPPort, row.IMAPTLS, row.IMAPUser, row.IMAPPin = a.IMAP.Host, a.IMAP.Port, a.IMAP.TLS, a.IMAP.User, a.IMAP.Pin
	row.SMTPHost, row.SMTPPort, row.SMTPTLS, row.SMTPUser, row.SMTPPin = a.SMTP.Host, a.SMTP.Port, a.SMTP.TLS, a.SMTP.User, a.SMTP.Pin
	row.DAVCalendarURL, row.DAVContactsURL, row.DAVUser, row.DAVPin = a.DAV.CalendarURL, a.DAV.ContactsURL, a.DAV.User, a.DAV.Pin
	row.SecretIMAP, row.SecretSMTP, row.SecretDAV, row.SecretJMAP = a.SecretIMAP, a.SecretSMTP, a.SecretDAV, a.SecretJMAP
	row.Protocol = a.Protocol
	if row.Protocol == "" {
		row.Protocol = ProtocolIMAP
	}
	row.JMAPURL, row.JMAPPin, row.JMAPToken = a.JMAP.URL, a.JMAP.Pin, a.JMAP.Token
	row.SieveHost, row.SievePort, row.SievePin = a.Sieve.Host, a.Sieve.Port, a.Sieve.Pin
	row.SentCopy, row.SentFolder, row.DraftsFolder, row.TrashFolder = a.SentCopy, a.SentFolder, a.DraftsFolder, a.TrashFolder
}

// NewAccount is an account to create with its own space ("account") and
// the other spaces it is added to.
type NewAccount struct {
	// Account.ID may be set already: the sealed passwords are bound to it.
	Account Account
	// SpaceName and SpaceSlug are the account space's; a number is
	// appended to the slug when it is taken.
	SpaceName string
	SpaceSlug string
	// SpaceRights are the account's rights in its own space.
	SpaceRights SpaceAccount
	// AddTo are spaces of the same user (kind all or custom) the account
	// joins with AddRights. A space that is not the user's, or an account
	// space, is not found.
	AddTo     []string
	AddRights SpaceAccount
}

// CreateAccount stores an account, its identities, its own space and its
// place in the chosen spaces, in one transaction.
func (s *Store) CreateAccount(ctx context.Context, na NewAccount) (Account, Space, error) {
	var acc Account
	var sp Space
	err := s.tx(ctx, func(r repos) error {
		now := s.now()
		row := accountRow{ID: na.Account.ID, UserID: na.Account.UserID, CreatedAt: now}
		na.Account.fill(&row)
		if err := r.accounts.Create(ctx, &row); err != nil {
			if errors.Is(err, ablage.ErrReference) {
				return errUserNotFound
			}
			return err
		}
		if err := putIdentities(ctx, r, row.ID, na.Account.Identities); err != nil {
			return err
		}
		slug, err := freeSlug(ctx, r, na.SpaceSlug)
		if err != nil {
			return err
		}
		srow := spaceRow{UserID: row.UserID, Name: na.SpaceName, Slug: slug, Kind: KindAccount,
			AccountID: &row.ID, DefaultAccountID: &row.ID, CreatedAt: now}
		if err := r.spaces.Create(ctx, &srow); err != nil {
			return dup(err, ErrSlugTaken)
		}
		rights := na.SpaceRights
		rights.AccountID = row.ID
		if err := putSpaceAccount(ctx, r, srow.ID, rights); err != nil {
			return err
		}
		for _, id := range unique(na.AddTo) {
			other, err := r.spaces.Get(ctx, id)
			if err != nil || other.UserID != row.UserID || other.Kind == KindAccount {
				if err == nil || errors.Is(err, ablage.ErrNotFound) {
					return errSpaceNotFound
				}
				return err
			}
			rights := na.AddRights
			rights.AccountID = row.ID
			if err := putSpaceAccount(ctx, r, other.ID, rights); err != nil {
				return err
			}
			if other.DefaultAccountID == nil {
				if err := r.spaces.Patch(ctx, other.ID, ablage.Row{"default_account_id": row.ID}); err != nil {
					return err
				}
			}
		}
		acc, sp = accountOf(row), spaceOf(srow)
		acc.Identities = append(acc.Identities, na.Account.Identities...)
		return nil
	})
	return acc, sp, err
}

func putIdentities(ctx context.Context, r repos, accountID string, list []Identity) error {
	if _, err := r.identities.DeleteWhere(ctx, ablage.Eq("account_id", accountID)); err != nil {
		return err
	}
	for _, id := range list {
		if err := r.identities.Create(ctx, &identityRow{AccountID: accountID, Address: NormalizeEmail(id.Address), DisplayName: id.DisplayName}); err != nil {
			return err
		}
	}
	return nil
}

// UpdateAccount replaces the changeable fields and the identities of an
// account of userID; an account of someone else is not found. The last
// check is kept; clearCapabilities forgets the capabilities it found
// (when a server changed, they are found again by the next test).
func (s *Store) UpdateAccount(ctx context.Context, userID string, a Account, clearCapabilities bool) (Account, error) {
	var out Account
	err := s.tx(ctx, func(r repos) error {
		row, err := r.accounts.Get(ctx, a.ID)
		if err != nil || row.UserID != userID {
			if err == nil || errors.Is(err, ablage.ErrNotFound) {
				return errAccountNotFound
			}
			return err
		}
		row, err = r.accounts.Update(ctx, a.ID, func(row *accountRow) error {
			a.fill(row)
			if clearCapabilities {
				row.Capabilities = ""
			}
			return nil
		})
		if err != nil {
			return missing(err, errAccountNotFound)
		}
		if err := putIdentities(ctx, r, row.ID, a.Identities); err != nil {
			return err
		}
		out = accountOf(row)
		out.Identities = append(out.Identities, a.Identities...)
		return nil
	})
	return out, err
}

// SetAccountCheck records the result of a connection test: the code of
// the first failure ("" = fine) and the capabilities found.
func (s *Store) SetAccountCheck(ctx context.Context, id string, at time.Time, code string, capabilities []string) error {
	return missing(s.r.accounts.Patch(ctx, id, ablage.Row{"checked_at": seconds(at), "check_code": code,
		"capabilities": strings.Join(capabilities, " ")}), errAccountNotFound)
}

// Account returns the account with the id, with its identities.
func (s *Store) Account(ctx context.Context, id string) (Account, error) {
	row, err := s.r.accounts.Get(ctx, id)
	if err != nil {
		return Account{}, missing(err, errAccountNotFound)
	}
	list, err := s.withIdentities(ctx, []accountRow{row})
	if err != nil {
		return Account{}, err
	}
	return list[0], nil
}

// AccountsOfUser lists a user's accounts with their identities, oldest
// first.
func (s *Store) AccountsOfUser(ctx context.Context, userID string) ([]Account, error) {
	rows, err := s.r.accounts.Find(ctx, ablage.Query{Where: ablage.Eq("user_id", userID), OrderBy: byCreation})
	if err != nil {
		return nil, err
	}
	return s.withIdentities(ctx, rows)
}

// Accounts returns the accounts with the ids (those that exist), with
// their identities, by id.
func (s *Store) Accounts(ctx context.Context, ids ...string) (map[string]Account, error) {
	out := map[string]Account{}
	ids = unique(ids)
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.r.accounts.Find(ctx, ablage.Query{Where: ablage.In("id", ids...)})
	if err != nil {
		return nil, err
	}
	list, err := s.withIdentities(ctx, rows)
	if err != nil {
		return nil, err
	}
	for _, a := range list {
		out[a.ID] = a
	}
	return out, nil
}

// withIdentities loads the identities of rows in one batch.
func (s *Store) withIdentities(ctx context.Context, rows []accountRow) ([]Account, error) {
	out := make([]Account, len(rows))
	ids := make([]string, len(rows))
	for i, r := range rows {
		out[i] = accountOf(r)
		ids[i] = r.ID
	}
	if len(ids) == 0 {
		return out, nil
	}
	idents, err := s.r.identities.Find(ctx, ablage.Query{Where: ablage.In("account_id", ids...), OrderBy: []ablage.Order{ablage.Asc("address")}})
	if err != nil {
		return nil, err
	}
	pos := map[string]int{}
	for i, id := range ids {
		pos[id] = i
	}
	for _, id := range idents {
		i := pos[id.AccountID]
		out[i].Identities = append(out[i].Identities, Identity{Address: id.Address, DisplayName: id.DisplayName})
	}
	return out, nil
}

// DeleteAccount removes an account of userID with its space, its place in
// other spaces and its pending sends (cascade). An account of someone else
// is not found.
func (s *Store) DeleteAccount(ctx context.Context, userID, id string) error {
	n, err := s.r.accounts.DeleteWhere(ctx, ablage.And(ablage.Eq("id", id), ablage.Eq("user_id", userID)))
	if err != nil {
		return err
	}
	if n == 0 {
		return errAccountNotFound
	}
	return nil
}
