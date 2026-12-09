package control

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"reflect"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/secrets"
	"github.com/ownlabs-dev/ownbridge/internal/store"
)

// Accounts are connections to existing mail accounts. Their passwords are
// sealed (internal/secrets) with the account id in the purpose, opened
// only to sign in to the remote server (AccountCreds), and never returned:
// the API says only whether one is set.

// Limits of an account.
const (
	maxIdentities = 50
	maxSecretLen  = 1000
	nameLen       = 100
	folderLen     = 200
)

// Sent copy modes: whether OwnBridge saves a copy of sent mail in the Sent
// folder ("auto" leaves it to what the server is known to do).
const (
	SentCopyAuto = "auto"
	SentCopyOn   = "on"
	SentCopyOff  = "off"
)

// EndpointInput is an IMAP or SMTP server as people enter it.
type EndpointInput struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	TLS  string `json:"tls"`
	User string `json:"user"`
}

// DAVInput are the calendar and contact addresses as people enter them.
type DAVInput struct {
	CalendarURL string `json:"calendar_url"`
	ContactsURL string `json:"contacts_url"`
	User        string `json:"user"`
}

// JMAPInput is the JMAP server as people enter it: its session address
// ("" = none). It signs in with the IMAP user name. Token tells that the
// server takes only an access token made at the provider (the address
// lookup's jmap_token), so the web interface asks for that.
type JMAPInput struct {
	URL   string `json:"url"`
	Token bool   `json:"token"`
}

// SieveInput is the server of the out-of-office reply (ManageSieve) as
// people enter it: "" and 0 mean the IMAP host and port 4190. It signs in
// with the IMAP user name and password.
type SieveInput struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

// Pins are pinned certificate fingerprints per server ("" for none).
type Pins struct {
	IMAP  string `json:"imap"`
	SMTP  string `json:"smtp"`
	DAV   string `json:"dav"`
	JMAP  string `json:"jmap"`
	Sieve string `json:"sieve"`
}

// PasswordsInput are new passwords. On create IMAP is required and SMTP,
// DAV and JMAP nil or "" mean "the same as IMAP". On change nil keeps the
// stored one, "" turns SMTP, DAV or JMAP back to "the same as IMAP".
type PasswordsInput struct {
	IMAP *string `json:"imap,omitempty"`
	SMTP *string `json:"smtp,omitempty"`
	DAV  *string `json:"dav,omitempty"`
	JMAP *string `json:"jmap,omitempty"`
}

// Protocols of an account: which way OwnBridge works with its mail.
const (
	ProtocolIMAP = store.ProtocolIMAP
	ProtocolJMAP = store.ProtocolJMAP
)

// DefaultSievePort is ManageSieve's port (RFC 5804).
const DefaultSievePort = 4190

// Identity is a further sender address of an account.
type Identity struct {
	Address     string `json:"address"`
	DisplayName string `json:"display_name"`
}

// AccountInput is an account as people enter it. Spaces is only read on
// create: the spaces (kind all or custom) the account joins, read only.
// Protocol "" is ProtocolIMAP; ProtocolJMAP needs JMAP.URL.
type AccountInput struct {
	Name         string         `json:"name"`
	Address      string         `json:"address"`
	DisplayName  string         `json:"display_name"`
	Protocol     string         `json:"protocol"`
	IMAP         EndpointInput  `json:"imap"`
	SMTP         EndpointInput  `json:"smtp"`
	DAV          DAVInput       `json:"dav"`
	JMAP         JMAPInput      `json:"jmap"`
	Sieve        SieveInput     `json:"sieve"`
	Pins         Pins           `json:"pins"`
	Passwords    PasswordsInput `json:"passwords"`
	SentCopy     string         `json:"sent_copy"`
	SentFolder   string         `json:"sent_folder"`
	DraftsFolder string         `json:"drafts_folder"`
	TrashFolder  string         `json:"trash_folder"`
	Identities   []Identity     `json:"identities"`
	Spaces       []string       `json:"spaces,omitempty"`
}

// EndpointView is an IMAP or SMTP server as callers see it.
type EndpointView struct {
	Host   string `json:"host"`
	Port   int    `json:"port"`
	TLS    string `json:"tls"`
	User   string `json:"user"`
	Pinned bool   `json:"pinned"`
	Pin    string `json:"pin"`
}

// DAVView are the calendar and contact addresses as callers see them.
type DAVView struct {
	CalendarURL string `json:"calendar_url"`
	ContactsURL string `json:"contacts_url"`
	User        string `json:"user"`
	Pinned      bool   `json:"pinned"`
	Pin         string `json:"pin"`
}

// JMAPView is the JMAP server as callers see it; Token as in JMAPInput.
type JMAPView struct {
	URL    string `json:"url"`
	Pinned bool   `json:"pinned"`
	Pin    string `json:"pin"`
	Token  bool   `json:"token"`
}

// SieveView is the out-of-office server as callers see it: Host "" and
// Port 0 mean the IMAP host and port 4190.
type SieveView struct {
	Host   string `json:"host"`
	Port   int    `json:"port"`
	Pinned bool   `json:"pinned"`
	Pin    string `json:"pin"`
}

// SecretsSet tells which passwords are stored. SMTP, DAV and JMAP false
// mean the IMAP password is used for them.
type SecretsSet struct {
	IMAP bool `json:"imap"`
	SMTP bool `json:"smtp"`
	DAV  bool `json:"dav"`
	JMAP bool `json:"jmap"`
}

// Account is what callers see of an account: never a password.
type Account struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Address      string       `json:"address"`
	DisplayName  string       `json:"display_name"`
	Protocol     string       `json:"protocol"`
	IMAP         EndpointView `json:"imap"`
	SMTP         EndpointView `json:"smtp"`
	DAV          DAVView      `json:"dav"`
	JMAP         JMAPView     `json:"jmap"`
	Sieve        SieveView    `json:"sieve"`
	Has          SecretsSet   `json:"has"`
	SentCopy     string       `json:"sent_copy"`
	SentFolder   string       `json:"sent_folder"`
	DraftsFolder string       `json:"drafts_folder"`
	TrashFolder  string       `json:"trash_folder"`
	Identities   []Identity   `json:"identities"`
	CreatedAt    time.Time    `json:"created_at"`
	CheckedAt    *time.Time   `json:"checked_at"`
	CheckCode    string       `json:"check_code"`
	// Capabilities are what the last connection test found.
	Capabilities Capabilities `json:"capabilities"`
	// SpaceID, SpaceSlug and SpaceURL are the account's own space.
	SpaceID   string `json:"space_id"`
	SpaceSlug string `json:"space_slug"`
	SpaceURL  string `json:"space_url"`
}

func endpointView(e store.Endpoint) EndpointView {
	return EndpointView{Host: e.Host, Port: e.Port, TLS: e.TLS, User: e.User, Pinned: e.Pin != "", Pin: e.Pin}
}

func (s *Service) accountView(acc store.Account, sp store.Space) Account {
	v := Account{
		ID: acc.ID, Name: acc.Name, Address: acc.Address, DisplayName: acc.DisplayName,
		IMAP: endpointView(acc.IMAP), SMTP: endpointView(acc.SMTP),
		DAV:      DAVView{CalendarURL: acc.DAV.CalendarURL, ContactsURL: acc.DAV.ContactsURL, User: acc.DAV.User, Pinned: acc.DAV.Pin != "", Pin: acc.DAV.Pin},
		Protocol: acc.Protocol,
		JMAP:     JMAPView{URL: acc.JMAP.URL, Pinned: acc.JMAP.Pin != "", Pin: acc.JMAP.Pin, Token: acc.JMAP.Token},
		Sieve:    SieveView{Host: acc.Sieve.Host, Port: acc.Sieve.Port, Pinned: acc.Sieve.Pin != "", Pin: acc.Sieve.Pin},
		Has:      SecretsSet{IMAP: acc.SecretIMAP != "", SMTP: acc.SecretSMTP != "", DAV: acc.SecretDAV != "", JMAP: acc.SecretJMAP != ""},
		SentCopy: acc.SentCopy, SentFolder: acc.SentFolder, DraftsFolder: acc.DraftsFolder, TrashFolder: acc.TrashFolder,
		Identities: []Identity{}, CreatedAt: acc.CreatedAt, CheckedAt: acc.CheckedAt, CheckCode: acc.CheckCode,
		Capabilities: capabilitiesOf(acc.Capabilities),
	}
	for _, id := range acc.Identities {
		v.Identities = append(v.Identities, Identity{Address: id.Address, DisplayName: id.DisplayName})
	}
	if sp.ID != "" {
		v.SpaceID, v.SpaceSlug, v.SpaceURL = sp.ID, sp.Slug, s.spaceURL(sp)
	}
	return v
}

// inputOf is the input that would store acc unchanged, without passwords.
func inputOf(acc store.Account) AccountInput {
	in := AccountInput{
		Name: acc.Name, Address: acc.Address, DisplayName: acc.DisplayName,
		IMAP:     EndpointInput{Host: acc.IMAP.Host, Port: acc.IMAP.Port, TLS: acc.IMAP.TLS, User: acc.IMAP.User},
		SMTP:     EndpointInput{Host: acc.SMTP.Host, Port: acc.SMTP.Port, TLS: acc.SMTP.TLS, User: acc.SMTP.User},
		DAV:      DAVInput{CalendarURL: acc.DAV.CalendarURL, ContactsURL: acc.DAV.ContactsURL, User: acc.DAV.User},
		Protocol: acc.Protocol,
		JMAP:     JMAPInput{URL: acc.JMAP.URL, Token: acc.JMAP.Token},
		Sieve:    SieveInput{Host: acc.Sieve.Host, Port: acc.Sieve.Port},
		Pins:     Pins{IMAP: acc.IMAP.Pin, SMTP: acc.SMTP.Pin, DAV: acc.DAV.Pin, JMAP: acc.JMAP.Pin, Sieve: acc.Sieve.Pin},
		SentCopy: acc.SentCopy, SentFolder: acc.SentFolder, DraftsFolder: acc.DraftsFolder, TrashFolder: acc.TrashFolder,
		Identities: []Identity{},
	}
	for _, id := range acc.Identities {
		in.Identities = append(in.Identities, Identity{Address: id.Address, DisplayName: id.DisplayName})
	}
	return in
}

func validEndpoint(in EndpointInput, what, defaultUser string) (store.Endpoint, error) {
	host, err := validHost(in.Host, what)
	if err != nil {
		return store.Endpoint{}, err
	}
	if err := validPort(in.Port, what); err != nil {
		return store.Endpoint{}, err
	}
	tls, err := validTLS(in.TLS, what)
	if err != nil {
		return store.Endpoint{}, err
	}
	user := strings.TrimSpace(in.User)
	if user == "" {
		user = defaultUser
	}
	if len(user) > 320 || strings.ContainsAny(user, "\r\n\x00") {
		return store.Endpoint{}, coded(Invalid, "user_invalid", "{field}: the user name is not valid", "field", what)
	}
	return store.Endpoint{Host: host, Port: in.Port, TLS: tls, User: user}, nil
}

// validAccount checks in and returns the account fields to store (no id,
// owner or secrets).
func validAccount(in AccountInput) (store.Account, error) {
	var acc store.Account
	var err error
	if acc.Address, err = validMailbox(in.Address); err != nil {
		return acc, err
	}
	if acc.Name, err = shortText(in.Name, "name", nameLen, true); err != nil {
		return acc, err
	}
	if acc.Name == "" {
		acc.Name = acc.Address
	}
	if acc.DisplayName, err = shortText(in.DisplayName, "display_name", folderLen, true); err != nil {
		return acc, err
	}
	if acc.IMAP, err = validEndpoint(in.IMAP, "imap", acc.Address); err != nil {
		return acc, err
	}
	if acc.SMTP, err = validEndpoint(in.SMTP, "smtp", acc.IMAP.User); err != nil {
		return acc, err
	}
	if acc.IMAP.Pin, err = validPin(in.Pins.IMAP, "imap"); err != nil {
		return acc, err
	}
	if acc.SMTP.Pin, err = validPin(in.Pins.SMTP, "smtp"); err != nil {
		return acc, err
	}
	if acc.DAV.CalendarURL, err = validDAVURL(in.DAV.CalendarURL, "calendar_url"); err != nil {
		return acc, err
	}
	if acc.DAV.ContactsURL, err = validDAVURL(in.DAV.ContactsURL, "contacts_url"); err != nil {
		return acc, err
	}
	if acc.DAV.CalendarURL != "" || acc.DAV.ContactsURL != "" {
		acc.DAV.User = strings.TrimSpace(in.DAV.User)
		if acc.DAV.User == "" {
			acc.DAV.User = acc.IMAP.User
		}
		if len(acc.DAV.User) > 320 || strings.ContainsAny(acc.DAV.User, "\r\n\x00") {
			return acc, coded(Invalid, "user_invalid", "{field}: the user name is not valid", "field", "dav")
		}
		if acc.DAV.Pin, err = validPin(in.Pins.DAV, "dav"); err != nil {
			return acc, err
		}
	}
	switch acc.Protocol = strings.ToLower(strings.TrimSpace(in.Protocol)); acc.Protocol {
	case "":
		acc.Protocol = ProtocolIMAP
	case ProtocolIMAP, ProtocolJMAP:
	default:
		return acc, coded(Invalid, "protocol_invalid", `the way to reach the mail must be "imap" or "jmap"`)
	}
	if acc.JMAP.URL, err = validDAVURL(in.JMAP.URL, "jmap_url"); err != nil {
		return acc, err
	}
	if acc.Protocol == ProtocolJMAP && acc.JMAP.URL == "" {
		return acc, coded(Invalid, "field_required", "{field} is required", "field", "jmap_url")
	}
	if acc.JMAP.URL != "" {
		if acc.JMAP.Pin, err = validPin(in.Pins.JMAP, "jmap"); err != nil {
			return acc, err
		}
		acc.JMAP.Token = in.JMAP.Token
	}
	if h := strings.TrimSpace(in.Sieve.Host); h != "" {
		if acc.Sieve.Host, err = validHost(h, "sieve"); err != nil {
			return acc, err
		}
	}
	if in.Sieve.Port != 0 {
		if err := validPort(in.Sieve.Port, "sieve"); err != nil {
			return acc, err
		}
		acc.Sieve.Port = in.Sieve.Port
	}
	if acc.Sieve.Pin, err = validPin(in.Pins.Sieve, "sieve"); err != nil {
		return acc, err
	}
	switch acc.SentCopy = strings.TrimSpace(in.SentCopy); acc.SentCopy {
	case "":
		acc.SentCopy = SentCopyAuto
	case SentCopyAuto, SentCopyOn, SentCopyOff:
	default:
		return acc, coded(Invalid, "sent_copy_invalid", `the copy of sent mail must be "auto", "on" or "off"`)
	}
	for _, f := range []struct {
		dst  *string
		v    string
		what string
	}{{&acc.SentFolder, in.SentFolder, "sent_folder"}, {&acc.DraftsFolder, in.DraftsFolder, "drafts_folder"}, {&acc.TrashFolder, in.TrashFolder, "trash_folder"}} {
		if *f.dst, err = shortText(f.v, f.what, folderLen, true); err != nil {
			return acc, err
		}
	}
	if len(in.Identities) > maxIdentities {
		return acc, coded(TooLarge, "too_many_identities", "an account can have at most {max} further addresses", "max", "50")
	}
	acc.Identities = []store.Identity{}
	seen := map[string]bool{acc.Address: true}
	for _, id := range in.Identities {
		addr, err := validMailbox(id.Address)
		if err != nil {
			return acc, err
		}
		name, err := shortText(id.DisplayName, "display_name", folderLen, true)
		if err != nil {
			return acc, err
		}
		if seen[addr] {
			continue
		}
		seen[addr] = true
		acc.Identities = append(acc.Identities, store.Identity{Address: addr, DisplayName: name})
	}
	return acc, nil
}

func validSecret(v string) error {
	if len(v) > maxSecretLen || strings.ContainsAny(v, "\r\n\x00") {
		return coded(Invalid, "account_password_invalid", "the password is too long or contains line breaks")
	}
	return nil
}

var errPasswordNeeded = coded(Invalid, "account_password_required", "enter the account's password")

// errPasswordForNewServer: a stored password is not sent to a server
// other than the one it was entered for, so a stolen session cannot point
// an account at its own server and collect the password.
func errPasswordForNewServer(what string) error {
	return coded(Invalid, "password_for_new_server", "{field} changed: enter the password again", "field", what)
}

// errIMAPPasswordAgain: SMTP or DAV would start using the IMAP password
// for a server it was not used with yet.
func errIMAPPasswordAgain(what string) error {
	return coded(Invalid, "imap_password_again", "to use the IMAP password for {field}, enter it again", "field", what)
}

// sameServer tells whether a password used with a may be used with b: the
// same host, port, TLS mode and user. The pin is not part of it: trusting
// a new certificate of the same server keeps the password (the connection
// test's "trust certificate").
func sameServer(a, b store.Endpoint) bool {
	return a.Host == b.Host && a.Port == b.Port && a.TLS == b.TLS && a.User == b.User
}

// davSet tells whether d has a calendar or contacts address.
func davSet(d store.DAV) bool { return d.CalendarURL != "" || d.ContactsURL != "" }

// sameDAV is sameServer for calendars and contacts: the same addresses and
// user (and set at all: an account without them used no password there).
func sameDAV(a, b store.DAV) bool {
	return davSet(a) && a.CalendarURL == b.CalendarURL && a.ContactsURL == b.ContactsURL && a.User == b.User
}

// jmapSet tells whether a has a JMAP server.
func jmapSet(a store.Account) bool { return a.JMAP.URL != "" }

// sameJMAP is sameServer for JMAP: the same session address and user (and
// set at all).
func sameJMAP(a, b store.Account) bool {
	return jmapSet(a) && a.JMAP.URL == b.JMAP.URL && a.IMAP.User == b.IMAP.User
}

// sieveServer is the ManageSieve server of a, which signs in with the
// IMAP user and password: the IMAP host and port 4190 unless set.
func sieveServer(a store.Account) store.Endpoint {
	e := store.Endpoint{Host: a.Sieve.Host, Port: a.Sieve.Port, TLS: TLSStartTLS, User: a.IMAP.User, Pin: a.Sieve.Pin}
	if e.Host == "" {
		e.Host = a.IMAP.Host
	}
	if e.Port == 0 {
		e.Port = DefaultSievePort
	}
	return e
}

// sealPasswords sets the secrets of acc (whose ID is set): from pw where
// given, else kept from old (nil on create).
//
// The rule is where each password ends up: a stored password (IMAP's, or
// SMTP's or DAV's own) is only used for a server it was already used with
// (sameServer, sameDAV), unless it is typed in the same request. So
// changing a server needs its password again, and SMTP or DAV switching to
// "the same as IMAP" needs the IMAP password typed again unless that kind
// already used IMAP's password with an unchanged server. Otherwise a
// stolen session could point SMTP at its own server in one request and
// switch it to IMAP's password in the next. JMAP is handled like SMTP;
// the out-of-office server (ManageSieve) always uses the IMAP password, so
// moving it to another server needs the IMAP password typed again.
func (s *Service) sealPasswords(ub *secrets.UserBox, acc *store.Account, old *store.Account, pw PasswordsInput) error {
	for _, p := range []*string{pw.IMAP, pw.SMTP, pw.DAV, pw.JMAP} {
		if p != nil {
			if err := validSecret(*p); err != nil {
				return err
			}
		}
	}
	seal := func(kind, v string) (string, error) {
		out, err := ub.SealAccount(acc.ID, kind, v)
		if err != nil {
			return "", newError(Internal, err)
		}
		return out, nil
	}
	typed := func(p *string) bool { return p != nil && *p != "" }
	var err error
	// IMAP.
	switch {
	case typed(pw.IMAP):
		if acc.SecretIMAP, err = seal(secrets.KindIMAP, *pw.IMAP); err != nil {
			return err
		}
	case old == nil || old.SecretIMAP == "" || pw.IMAP != nil:
		return errPasswordNeeded
	case !sameServer(old.IMAP, acc.IMAP):
		return errPasswordForNewServer("imap")
	default:
		acc.SecretIMAP = old.SecretIMAP
	}
	if old != nil && !typed(pw.IMAP) && !sameServer(sieveServer(*old), sieveServer(*acc)) {
		return errPasswordForNewServer("sieve")
	}
	if old == nil {
		// Created: SMTP, DAV and JMAP have their own typed password or the
		// IMAP password typed with them.
		if typed(pw.SMTP) {
			if acc.SecretSMTP, err = seal(secrets.KindSMTP, *pw.SMTP); err != nil {
				return err
			}
		}
		if typed(pw.DAV) {
			if acc.SecretDAV, err = seal(secrets.KindDAV, *pw.DAV); err != nil {
				return err
			}
		}
		if typed(pw.JMAP) && jmapSet(*acc) {
			if acc.SecretJMAP, err = seal(secrets.KindJMAP, *pw.JMAP); err != nil {
				return err
			}
		}
		return nil
	}
	// SMTP and DAV: their own password, or "" for the same as IMAP.
	// unchanged: the server is the one the old password of this kind (its
	// own, or IMAP's when oldOwn is "") was used with; inUse: the kind
	// connects anywhere at all (DAV may be off).
	other := func(p *string, kind, oldOwn string, unchanged, inUse bool, what string) (string, error) {
		if typed(p) {
			return seal(kind, *p)
		}
		if p == nil && oldOwn != "" {
			// Keep its own stored password.
			if inUse && !unchanged {
				return "", errPasswordForNewServer(what)
			}
			return oldOwn, nil
		}
		// IMAP's password: typed now, or already used with this server.
		if !inUse || typed(pw.IMAP) || oldOwn == "" && unchanged {
			return "", nil
		}
		if p == nil {
			return "", errPasswordForNewServer(what)
		}
		return "", errIMAPPasswordAgain(what)
	}
	if acc.SecretSMTP, err = other(pw.SMTP, secrets.KindSMTP, old.SecretSMTP, sameServer(old.SMTP, acc.SMTP), true, "smtp"); err != nil {
		return err
	}
	if acc.SecretDAV, err = other(pw.DAV, secrets.KindDAV, old.SecretDAV, sameDAV(old.DAV, acc.DAV), davSet(acc.DAV), "dav"); err != nil {
		return err
	}
	if acc.SecretJMAP, err = other(pw.JMAP, secrets.KindJMAP, old.SecretJMAP, sameJMAP(*old, *acc), jmapSet(*acc), "jmap"); err != nil {
		return err
	}
	return nil
}

// defaultRights are an account's rights where it is added without a
// choice: reading only, calendars and contacts read where it has them.
func defaultRights(acc store.Account) store.SpaceAccount {
	sa := store.SpaceAccount{SendPolicy: PolicyAllowlist, Calendar: RightNone, Contacts: RightNone, Allowed: []string{}}
	if acc.DAV.CalendarURL != "" {
		sa.Calendar = RightRead
	}
	if acc.DAV.ContactsURL != "" {
		sa.Contacts = RightRead
	}
	return sa
}

// Accounts lists the actor's accounts.
func (s *Service) Accounts(ctx context.Context, a Actor) ([]Account, error) {
	if err := needUser(a); err != nil {
		return nil, err
	}
	list, err := s.store.AccountsOfUser(ctx, a.UserID)
	if err != nil {
		return nil, storeError(err)
	}
	spaces, err := s.accountSpaces(ctx, a.UserID)
	if err != nil {
		return nil, err
	}
	out := make([]Account, len(list))
	for i, acc := range list {
		out[i] = s.accountView(acc, spaces[acc.ID])
	}
	return out, nil
}

// accountSpaces are the user's account spaces by account id.
func (s *Service) accountSpaces(ctx context.Context, userID string) (map[string]store.Space, error) {
	list, err := s.store.SpacesOfUser(ctx, userID)
	if err != nil {
		return nil, storeError(err)
	}
	out := map[string]store.Space{}
	for _, sp := range list {
		if sp.Kind == store.KindAccount {
			out[sp.AccountID] = sp
		}
	}
	return out, nil
}

var errAccountNotFound = coded(NotFound, "account_not_found", "account not found")

// ownAccount loads an account of the actor; anyone else's is not found.
func (s *Service) ownAccount(ctx context.Context, a Actor, id string) (store.Account, error) {
	if err := needUser(a); err != nil {
		return store.Account{}, err
	}
	acc, err := s.store.Account(ctx, id)
	if errors.Is(err, store.ErrNotFound) || err == nil && acc.UserID != a.UserID {
		return store.Account{}, errAccountNotFound
	}
	if err != nil {
		return store.Account{}, storeError(err)
	}
	return acc, nil
}

// Account returns one of the actor's accounts.
func (s *Service) Account(ctx context.Context, a Actor, id string) (Account, error) {
	acc, err := s.ownAccount(ctx, a, id)
	if err != nil {
		return Account{}, err
	}
	spaces, err := s.accountSpaces(ctx, a.UserID)
	if err != nil {
		return Account{}, err
	}
	return s.accountView(acc, spaces[acc.ID]), nil
}

// AccountInput returns the input that would keep one of the actor's
// accounts as it is (without passwords), so a partial change can be laid
// over it.
func (s *Service) AccountInput(ctx context.Context, a Actor, id string) (AccountInput, error) {
	acc, err := s.ownAccount(ctx, a, id)
	if err != nil {
		return AccountInput{}, err
	}
	return inputOf(acc), nil
}

// CreateAccount adds an account for the actor with its own space, and
// adds it read only to the chosen spaces.
func (s *Service) CreateAccount(ctx context.Context, a Actor, in AccountInput) (Account, error) {
	if err := needUser(a); err != nil {
		return Account{}, err
	}
	acc, err := validAccount(in)
	if err != nil {
		return Account{}, err
	}
	if err := s.checkLimit(ctx, a.UserID, limitAccounts); err != nil {
		return Account{}, err
	}
	ub, err := s.userBox(ctx, a.UserID)
	if err != nil {
		return Account{}, err
	}
	acc.ID, acc.UserID = store.NewID(), a.UserID
	if err := s.sealPasswords(ub, &acc, nil, in.Passwords); err != nil {
		return Account{}, err
	}
	rights := defaultRights(acc)
	created, sp, err := s.store.CreateAccount(ctx, store.NewAccount{
		Account: acc, SpaceName: acc.Name, SpaceSlug: randomSlugPart(12), // never the address: see allSlug
		SpaceRights: rights,
		AddTo:       in.Spaces, AddRights: rights,
	})
	if errors.Is(err, store.ErrNotFound) {
		return Account{}, errSpaceNotFound
	}
	if err != nil {
		return Account{}, storeError(err)
	}
	s.record(ctx, a, "account.create", created.Address, "")
	return s.accountView(created, sp), nil
}

// UpdateAccount changes one of the actor's accounts. Passwords not given
// are kept, unless the server they were entered for changed.
func (s *Service) UpdateAccount(ctx context.Context, a Actor, id string, in AccountInput) (Account, error) {
	old, err := s.ownAccount(ctx, a, id)
	if err != nil {
		return Account{}, err
	}
	acc, err := validAccount(in)
	if err != nil {
		return Account{}, err
	}
	ub, err := s.userBox(ctx, a.UserID)
	if err != nil {
		return Account{}, err
	}
	acc.ID, acc.UserID = old.ID, old.UserID
	dropStalePins(&acc, old)
	if err := s.sealPasswords(ub, &acc, &old, in.Passwords); err != nil {
		return Account{}, err
	}
	updated, err := s.store.UpdateAccount(ctx, a.UserID, acc, serversChanged(old, acc))
	if errors.Is(err, store.ErrNotFound) {
		return Account{}, errAccountNotFound
	}
	if err != nil {
		return Account{}, storeError(err)
	}
	s.accountChanged(updated.ID)
	s.record(ctx, a, "account.update", updated.Address, "")
	spaces, err := s.accountSpaces(ctx, a.UserID)
	if err != nil {
		return Account{}, err
	}
	return s.accountView(updated, spaces[updated.ID]), nil
}

// DeleteAccount removes one of the actor's accounts with its own space,
// its place in other spaces and its waiting messages.
func (s *Service) DeleteAccount(ctx context.Context, a Actor, id string) error {
	acc, err := s.ownAccount(ctx, a, id)
	if err != nil {
		return err
	}
	// The accesses of the account's own space go with it; OAuth grants
	// among them are revoked afterwards.
	spaces, err := s.accountSpaces(ctx, a.UserID)
	if err != nil {
		return err
	}
	var accesses []store.Access
	if sp, ok := spaces[acc.ID]; ok {
		if accesses, err = s.store.AccessesOfSpace(ctx, sp.ID); err != nil {
			return storeError(err)
		}
	}
	if err := s.store.DeleteAccount(ctx, a.UserID, acc.ID); errors.Is(err, store.ErrNotFound) {
		return errAccountNotFound
	} else if err != nil {
		return storeError(err)
	}
	s.accountChanged(acc.ID)
	for _, ac := range accesses {
		s.revokeGrant(ctx, ac)
	}
	s.record(ctx, a, "account.delete", acc.Address, "")
	return nil
}

// TestAccountInput is a connection test: the account's fields with
// passwords, or with ID to use the stored passwords of one of the actor's
// accounts (only for the servers they were entered for).
type TestAccountInput struct {
	ID string `json:"id"`
	AccountInput
}

// remoteTimeout bounds a connection test or a lookup of settings.
const remoteTimeout = 90 * time.Second

// TestAccount tests the connections of an account through Remote. With an
// ID, the result is kept as the account's last check.
func (s *Service) TestAccount(ctx context.Context, a Actor, in TestAccountInput) (TestReport, error) {
	if err := needUser(a); err != nil {
		return TestReport{}, err
	}
	acc, err := validAccount(in.AccountInput)
	if err != nil {
		return TestReport{}, err
	}
	var old *store.Account
	if in.ID != "" {
		o, err := s.ownAccount(ctx, a, in.ID)
		if err != nil {
			return TestReport{}, err
		}
		old = &o
		acc.ID = o.ID
		dropStalePins(&acc, o)
	} else {
		// Sealed only for this test and dropped afterwards.
		acc.ID = store.NewID()
	}
	ub, err := s.userBox(ctx, a.UserID)
	if err != nil {
		return TestReport{}, err
	}
	if err := s.sealPasswords(ub, &acc, old, in.Passwords); err != nil {
		return TestReport{}, err
	}
	t, err := s.testOf(ub, acc)
	if err != nil {
		return TestReport{}, err
	}
	r := s.getRemote()
	if r == nil {
		return TestReport{}, errNoRemote
	}
	tctx, cancel := context.WithTimeout(ctx, remoteTimeout)
	defer cancel()
	rep, err := r.TestAccount(tctx, t)
	if err != nil {
		slog.Warn("connection test failed", "err", err)
		return TestReport{}, coded(Unavailable, "test_failed", "the connection test could not be run; try again")
	}
	rep = scrubReport(rep, t)
	// The result is the account's only when the stored settings were
	// tested: a test of changed, unsaved settings (another server, user,
	// pin or password) says nothing about what is stored, and keeping its
	// capabilities would offer tools the stored account may not have.
	if old != nil && s.testsStored(ub, *old, t) {
		if err := s.store.SetAccountCheck(ctx, old.ID, s.now(), rep.firstFailure(acc.Protocol), rep.Capabilities.names()); err != nil {
			slog.Warn("could not keep the result of a connection test", "err", err)
		}
	}
	return rep, nil
}

// testsStored tells whether t is exactly what a test of the stored
// account old would check: the same servers, users, pins and passwords.
func (s *Service) testsStored(ub *secrets.UserBox, old store.Account, t AccountTest) bool {
	stored, err := s.testOf(ub, old)
	return err == nil && reflect.DeepEqual(stored, t)
}

// serversChanged tells whether a server setting of the account changed
// (the way mail is reached, a host, port, TLS mode, user or address of
// IMAP, SMTP, calendars and contacts, JMAP or ManageSieve; not pins or
// passwords): what the last connection test found is then not known for
// the new settings.
func serversChanged(old, acc store.Account) bool {
	unpinned := func(e store.Endpoint) store.Endpoint { e.Pin = ""; return e }
	return old.Protocol != acc.Protocol ||
		unpinned(old.IMAP) != unpinned(acc.IMAP) || unpinned(old.SMTP) != unpinned(acc.SMTP) ||
		old.DAV.CalendarURL != acc.DAV.CalendarURL || old.DAV.ContactsURL != acc.DAV.ContactsURL || old.DAV.User != acc.DAV.User ||
		old.JMAP.URL != acc.JMAP.URL ||
		unpinned(sieveServer(old)) != unpinned(sieveServer(acc))
}

// dropStalePins removes from acc the pins kept from old for a server
// whose address changed: a pin belongs to the server whose certificate
// was confirmed. A pin given anew with the change (confirmed for the new
// server in its connection test) is kept.
func dropStalePins(acc *store.Account, old store.Account) {
	if acc.IMAP.Pin == old.IMAP.Pin && acc.IMAP.Host != old.IMAP.Host {
		acc.IMAP.Pin = ""
	}
	if acc.SMTP.Pin == old.SMTP.Pin && acc.SMTP.Host != old.SMTP.Host {
		acc.SMTP.Pin = ""
	}
	if acc.DAV.Pin == old.DAV.Pin && (urlHost(acc.DAV.CalendarURL) != urlHost(old.DAV.CalendarURL) || urlHost(acc.DAV.ContactsURL) != urlHost(old.DAV.ContactsURL)) {
		acc.DAV.Pin = ""
	}
	if acc.JMAP.Pin == old.JMAP.Pin && urlHost(acc.JMAP.URL) != urlHost(old.JMAP.URL) {
		acc.JMAP.Pin = ""
	}
	if acc.Sieve.Pin == old.Sieve.Pin && sieveServer(*acc).Host != sieveServer(old).Host {
		acc.Sieve.Pin = ""
	}
}

// urlHost is the host of a server address ("" for none).
func urlHost(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return s
	}
	return strings.ToLower(u.Hostname())
}

// testOf opens the passwords of acc (sealed, ID set) for a test.
func (s *Service) testOf(ub *secrets.UserBox, acc store.Account) (AccountTest, error) {
	imap, err := s.creds(ub, acc, secrets.KindIMAP)
	if err != nil {
		return AccountTest{}, err
	}
	smtp, err := s.creds(ub, acc, secrets.KindSMTP)
	if err != nil {
		return AccountTest{}, err
	}
	sieve, err := s.creds(ub, acc, KindSieve)
	if err != nil {
		return AccountTest{}, err
	}
	t := AccountTest{Address: acc.Address, Protocol: acc.Protocol, IMAP: imap, SMTP: smtp, Sieve: sieve}
	if acc.DAV.CalendarURL != "" || acc.DAV.ContactsURL != "" {
		d, err := s.davCreds(ub, acc)
		if err != nil {
			return AccountTest{}, err
		}
		t.DAV = &d
	}
	if jmapSet(acc) {
		j, err := s.creds(ub, acc, secrets.KindJMAP)
		if err != nil {
			return AccountTest{}, err
		}
		t.JMAP = &j
	}
	return t, nil
}

// scrubReport removes the passwords from what servers answered, in case
// a server repeated one; internal/remote cleans the text already.
func scrubReport(rep TestReport, t AccountTest) TestReport {
	var pws []string
	for _, p := range []string{t.IMAP.Password, t.SMTP.Password, t.Sieve.Password} {
		if p != "" {
			pws = append(pws, p, "***")
		}
	}
	if t.JMAP != nil && t.JMAP.Password != "" {
		pws = append(pws, t.JMAP.Password, "***")
	}
	if t.DAV != nil && t.DAV.Password != "" {
		pws = append(pws, t.DAV.Password, "***")
	}
	if len(pws) == 0 {
		return rep
	}
	r := strings.NewReplacer(pws...)
	for _, tr := range []*TestResult{&rep.IMAP, &rep.SMTP, rep.CalDAV, rep.CardDAV, rep.JMAP, rep.Sieve} {
		if tr != nil {
			tr.Detail = r.Replace(tr.Detail)
		}
	}
	return rep
}

// Autodetect looks up the server settings for an address.
func (s *Service) Autodetect(ctx context.Context, a Actor, address string) (Detected, error) {
	if err := needUser(a); err != nil {
		return Detected{}, err
	}
	addr, err := validMailbox(address)
	if err != nil {
		return Detected{}, err
	}
	r := s.getRemote()
	if r == nil {
		return Detected{}, errNoRemote
	}
	tctx, cancel := context.WithTimeout(ctx, remoteTimeout)
	defer cancel()
	d, err := r.Autodetect(tctx, addr)
	if err != nil {
		slog.Info("no settings found for an address", "err", err)
		return Detected{}, coded(NotFound, "settings_not_found", "no settings were found for {address}; enter them by hand", "address", addr)
	}
	return d, nil
}

var errSecretUnreadable = coded(Internal, "secret_unreadable", "a stored password could not be opened; enter it again")

// KindSieve names the out-of-office server's credentials (AccountCreds):
// the IMAP password, so there is no sealed secret of this kind.
const KindSieve = "sieve"

// creds opens the password of kind ("imap", "smtp", "jmap" or "sieve") of
// acc.
func (s *Service) creds(ub *secrets.UserBox, acc store.Account, kind string) (Creds, error) {
	var e store.Endpoint
	var url string
	sealed, sealedKind := acc.SecretIMAP, secrets.KindIMAP
	switch kind {
	case secrets.KindIMAP:
		e = acc.IMAP
	case secrets.KindSMTP:
		e = acc.SMTP
		if acc.SecretSMTP != "" {
			sealed, sealedKind = acc.SecretSMTP, secrets.KindSMTP
		}
	case KindSieve:
		e = sieveServer(acc)
	case secrets.KindJMAP:
		if !jmapSet(acc) {
			return Creds{}, coded(NotFound, "no_jmap", "this account has no JMAP server")
		}
		e, url = store.Endpoint{User: acc.IMAP.User, Pin: acc.JMAP.Pin}, acc.JMAP.URL
		if acc.SecretJMAP != "" {
			sealed, sealedKind = acc.SecretJMAP, secrets.KindJMAP
		}
	default:
		return Creds{}, errorf(Internal, "unknown kind of credentials %q", kind)
	}
	pw, err := ub.OpenAccount(acc.ID, sealedKind, sealed)
	if err != nil {
		return Creds{}, errSecretUnreadable
	}
	return Creds{Host: e.Host, Port: e.Port, TLS: e.TLS, Username: e.User, Password: pw, Pin: e.Pin, URL: url}, nil
}

func (s *Service) davCreds(ub *secrets.UserBox, acc store.Account) (DAVCreds, error) {
	sealed, sealedKind := acc.SecretIMAP, secrets.KindIMAP
	if acc.SecretDAV != "" {
		sealed, sealedKind = acc.SecretDAV, secrets.KindDAV
	}
	pw, err := ub.OpenAccount(acc.ID, sealedKind, sealed)
	if err != nil {
		return DAVCreds{}, errSecretUnreadable
	}
	return DAVCreds{CalendarURL: acc.DAV.CalendarURL, ContactsURL: acc.DAV.ContactsURL, Username: acc.DAV.User, Password: pw, Pin: acc.DAV.Pin}, nil
}

// AccountCreds returns what it takes to sign in to an account's IMAP
// ("imap"), SMTP ("smtp"), JMAP ("jmap") or out-of-office ("sieve")
// server. It is internal: it takes no Actor and
// checks no rights, so call it only after an Access allowed the operation
// on accountID (internal/mail, internal/calendar, internal/contacts).
func (s *Service) AccountCreds(ctx context.Context, accountID, kind string) (Creds, error) {
	acc, err := s.store.Account(ctx, accountID)
	if errors.Is(err, store.ErrNotFound) {
		return Creds{}, errAccountNotFound
	}
	if err != nil {
		return Creds{}, storeError(err)
	}
	ub, err := s.userBox(ctx, acc.UserID)
	if err != nil {
		return Creds{}, err
	}
	return s.creds(ub, acc, kind)
}

// AccountDAVCreds returns what it takes to reach an account's calendars
// and contacts. Internal like AccountCreds.
func (s *Service) AccountDAVCreds(ctx context.Context, accountID string) (DAVCreds, error) {
	acc, err := s.store.Account(ctx, accountID)
	if errors.Is(err, store.ErrNotFound) {
		return DAVCreds{}, errAccountNotFound
	}
	if err != nil {
		return DAVCreds{}, storeError(err)
	}
	if acc.DAV.CalendarURL == "" && acc.DAV.ContactsURL == "" {
		return DAVCreds{}, coded(NotFound, "no_dav", "this account has no calendars or contacts")
	}
	ub, err := s.userBox(ctx, acc.UserID)
	if err != nil {
		return DAVCreds{}, err
	}
	return s.davCreds(ub, acc)
}

// AccountSettings is what the mail, calendar and contacts packages need
// of an account besides its rights and passwords.
type AccountSettings struct {
	Address, DisplayName string
	// Protocol is ProtocolIMAP or ProtocolJMAP; JMAPURL "" means the
	// account has no JMAP server.
	Protocol string
	JMAPURL  string
	// Capabilities are what the last connection test found.
	Capabilities Capabilities
	// SentCopy is "auto", "on" or "off"; the folders are overrides ("" =
	// detect).
	SentCopy                              string
	SentFolder, DraftsFolder, TrashFolder string
	// CalendarURL and ContactsURL "" mean the account has none.
	CalendarURL, ContactsURL string
}

// AccountSettings returns an account's connection settings (no secrets).
// Internal like AccountCreds: it takes no Actor and checks no rights, so
// call it only after an Access allowed the operation on accountID, or for
// a message a person approved in the queue.
func (s *Service) AccountSettings(ctx context.Context, accountID string) (AccountSettings, error) {
	acc, err := s.store.Account(ctx, accountID)
	if errors.Is(err, store.ErrNotFound) {
		return AccountSettings{}, errAccountNotFound
	}
	if err != nil {
		return AccountSettings{}, storeError(err)
	}
	return AccountSettings{Address: acc.Address, DisplayName: acc.DisplayName,
		Protocol: acc.Protocol, JMAPURL: acc.JMAP.URL, Capabilities: capabilitiesOf(acc.Capabilities),
		SentCopy: acc.SentCopy, SentFolder: acc.SentFolder, DraftsFolder: acc.DraftsFolder, TrashFolder: acc.TrashFolder,
		CalendarURL: acc.DAV.CalendarURL, ContactsURL: acc.DAV.ContactsURL}, nil
}
