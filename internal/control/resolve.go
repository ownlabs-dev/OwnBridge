package control

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"github.com/ownlabs-dev/ownbridge/internal/store"
)

// Resolving an MCP request: internal/mcpd authenticates a program (an
// access token, or an OAuth grant the OAuth layer checked) and asks here
// for its Access. The Access holds the space's accounts with the rights
// the space gives them, already narrowed by the access; its methods are
// the only place those rights are decided. mcpd only translates.

// SpaceRef names the space of an Access.
type SpaceRef struct {
	ID   string
	Name string
	Slug string
	// Kind is KindAll, KindCustom or KindAccount; mcpd checks that an
	// account space is reached at /mcp/a/{slug} and the others at
	// /mcp/{slug}.
	Kind string
}

// AccountGrant is one account of a space with what the program may do in
// it, after narrowing. Read is always true.
type AccountGrant struct {
	AccountID   string
	Address     string
	DisplayName string
	Identities  []Identity
	// Default: the account used when a program names no mailbox.
	Default  bool
	Read     bool
	Drafts   bool
	Organise bool
	Send     bool
	// SendPolicy is PolicyAllowlist or PolicyAnyone.
	SendPolicy string
	// Confirm: every message waits for a person in the web interface
	// (QueuePending) instead of going out.
	Confirm bool
	// Allowed are the allowlist's patterns ("ann@x.de", "@x.de").
	Allowed []string
	// Calendar and Contacts are RightNone, RightRead or RightWrite.
	Calendar string
	Contacts string
	// Capabilities are what the account's servers offered at the last
	// connection test (tools for them are offered when one account of the
	// space has them).
	Capabilities Capabilities
}

// Access is a program's way into one space, resolved from an access token
// or an OAuth grant.
type Access struct {
	UserID    string
	UserEmail string
	Space     SpaceRef
	AccessID  string
	// AccessName is the token's name or the OAuth program's name.
	AccessName string
	// Kind is "token" or "oauth".
	Kind string
	// ReadOnly and NoSend are the access's narrowing (already applied to
	// Accounts).
	ReadOnly bool
	NoSend   bool
	// Accounts are the space's accounts in the order they were added to
	// the user, the default one marked.
	Accounts []AccountGrant
}

var (
	errAccessInvalid = coded(Unauthenticated, "access_invalid", "this access token is not valid; it may have been deleted")
	errAccessExpired = coded(Unauthenticated, "access_expired", "this access has expired; make a new one in OwnBridge")
)

// ResolveToken resolves an access token. slug is the space named in the
// address (/mcp/{slug}); "" means the token's own space (/mcp). A slug of
// another space answers NotFound: a token works only at its own space.
func (s *Service) ResolveToken(ctx context.Context, token string, slug string) (*Access, error) {
	if !strings.HasPrefix(token, TokenPrefix) || len(token) > 200 {
		return nil, errAccessInvalid
	}
	ac, err := s.store.AccessByTokenHash(ctx, sha256Hex(token))
	if errors.Is(err, store.ErrNotFound) {
		return nil, errAccessInvalid
	}
	if err != nil {
		return nil, storeError(err)
	}
	return s.resolve(ctx, ac, slug, true)
}

// ResolveOAuth resolves the OAuth grant the OAuth layer checked. slug is
// the space named in the address, which the grant must be for; OAuth
// tokens are bound to their space's address, so "" answers NotFound.
func (s *Service) ResolveOAuth(ctx context.Context, grantID string, slug string) (*Access, error) {
	if slug == "" {
		return nil, errSpaceNotFound
	}
	ac, err := s.store.AccessByGrant(ctx, grantID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errAccessInvalid
	}
	if err != nil {
		return nil, storeError(err)
	}
	return s.resolve(ctx, ac, slug, false)
}

func (s *Service) resolve(ctx context.Context, ac store.Access, slug string, ownSpaceOK bool) (*Access, error) {
	now := s.now()
	if expired(ac, now) {
		return nil, errAccessExpired
	}
	var sp store.Space
	var err error
	if slug == "" && ownSpaceOK {
		sp, err = s.store.Space(ctx, ac.SpaceID)
	} else {
		sp, err = s.store.SpaceBySlug(ctx, slug)
		if err == nil && sp.ID != ac.SpaceID {
			return nil, errSpaceNotFound
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, errSpaceNotFound
	}
	if err != nil {
		return nil, storeError(err)
	}
	u, err := s.store.User(ctx, ac.UserID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errAccessInvalid
	}
	if err != nil {
		return nil, storeError(err)
	}
	members, err := s.store.SpaceAccounts(ctx, sp.ID)
	if err != nil {
		return nil, storeError(err)
	}
	accounts, err := s.store.AccountsOfUser(ctx, ac.UserID)
	if err != nil {
		return nil, storeError(err)
	}
	rights := map[string]store.SpaceAccount{}
	for _, m := range members[sp.ID] {
		rights[m.AccountID] = m
	}
	out := &Access{UserID: u.ID, UserEmail: u.Email, Space: SpaceRef{ID: sp.ID, Name: sp.Name, Slug: sp.Slug, Kind: sp.Kind},
		AccessID: ac.ID, AccessName: ac.Name, Kind: ac.Kind, ReadOnly: ac.ReadOnly, NoSend: ac.NoSend, Accounts: []AccountGrant{}}
	var inSpace []store.SpaceAccount
	for _, acc := range accounts {
		r, ok := rights[acc.ID]
		if !ok {
			continue
		}
		inSpace = append(inSpace, r)
		out.Accounts = append(out.Accounts, grantOf(acc, r, ac))
	}
	def := defaultOf(sp.DefaultAccountID, inSpace)
	for i := range out.Accounts {
		out.Accounts[i].Default = out.Accounts[i].AccountID == def
	}
	s.touch(ctx, ac)
	return out, nil
}

// grantOf is what access ac may do in acc, whose rights in the space are r.
func grantOf(acc store.Account, r store.SpaceAccount, ac store.Access) AccountGrant {
	g := AccountGrant{AccountID: acc.ID, Address: acc.Address, DisplayName: acc.DisplayName, Identities: []Identity{},
		Read: true, Drafts: r.Drafts, Organise: r.Organise, Send: r.Send, SendPolicy: r.SendPolicy, Confirm: r.Confirm,
		Allowed: slices.Clone(r.Allowed), Calendar: r.Calendar, Contacts: r.Contacts, Capabilities: capabilitiesOf(acc.Capabilities)}
	for _, id := range acc.Identities {
		g.Identities = append(g.Identities, Identity{Address: id.Address, DisplayName: id.DisplayName})
	}
	g.narrow(ac.ReadOnly, ac.NoSend)
	return g
}

// narrow applies an access's narrowing: read only leaves reading
// everything; no sending takes sending away.
func (g *AccountGrant) narrow(readOnly, noSend bool) {
	if readOnly {
		g.Drafts, g.Organise, g.Send, g.Confirm = false, false, false, false
		if g.Calendar == RightWrite {
			g.Calendar = RightRead
		}
		if g.Contacts == RightWrite {
			g.Contacts = RightRead
		}
	}
	if noSend {
		g.Send, g.Confirm = false, false
	}
}

// touch records the use of an access, at most once a minute.
func (s *Service) touch(ctx context.Context, ac store.Access) {
	now := s.now()
	if ac.LastUsedAt != nil && now.Sub(*ac.LastUsedAt) < touchEvery {
		return
	}
	if err := s.store.TouchAccess(context.WithoutCancel(ctx), ac.ID, now); err != nil && !errors.Is(err, store.ErrNotFound) {
		slog.Warn("could not record the use of an access", "err", err)
	}
}

// Account returns the account with the primary address in the space; ""
// is the default account. An address not in the space answers NotFound.
func (a *Access) Account(address string) (*AccountGrant, error) {
	if address == "" {
		for i := range a.Accounts {
			if a.Accounts[i].Default {
				return &a.Accounts[i], nil
			}
		}
		return nil, coded(NotFound, "space_empty", "this space has no accounts")
	}
	addr := store.NormalizeEmail(address)
	for i := range a.Accounts {
		if a.Accounts[i].Address == addr {
			return &a.Accounts[i], nil
		}
	}
	return nil, coded(NotFound, "mailbox_not_in_space", `"{mailbox}" is not an account of this space`, "mailbox", strings.TrimSpace(address))
}

// may returns the account with the address if ok(g) holds, else
// Forbidden naming what is missing.
func (a *Access) may(address, right string, ok func(g *AccountGrant) bool) (*AccountGrant, error) {
	g, err := a.Account(address)
	if err != nil {
		return nil, err
	}
	if !ok(g) {
		return nil, coded(Forbidden, "right_missing", "this program may not {right} in {mailbox}", "right", right, "mailbox", g.Address)
	}
	return g, nil
}

// MayDraft returns the account if the program may save and delete drafts
// in it.
func (a *Access) MayDraft(address string) (*AccountGrant, error) {
	return a.may(address, "save drafts", func(g *AccountGrant) bool { return g.Drafts })
}

// MayOrganise returns the account if the program may set flags, move,
// copy and delete messages and manage folders in it.
func (a *Access) MayOrganise(address string) (*AccountGrant, error) {
	return a.may(address, "organise mail", func(g *AccountGrant) bool { return g.Organise })
}

// MaySend returns the account if the program may send from it. Whether a
// recipient is allowed is RecipientAllowed; whether the message goes out
// or waits is AccountGrant.Confirm.
func (a *Access) MaySend(address string) (*AccountGrant, error) {
	return a.may(address, "send mail", func(g *AccountGrant) bool { return g.Send })
}

// MayCalendar returns the account if the program may read (write false)
// or change (write true) its calendars.
func (a *Access) MayCalendar(address string, write bool) (*AccountGrant, error) {
	if write {
		return a.may(address, "change calendars", func(g *AccountGrant) bool { return g.Calendar == RightWrite })
	}
	return a.may(address, "read calendars", func(g *AccountGrant) bool { return g.Calendar == RightRead || g.Calendar == RightWrite })
}

// MayContacts returns the account if the program may read (write false)
// or change (write true) its contacts.
func (a *Access) MayContacts(address string, write bool) (*AccountGrant, error) {
	if write {
		return a.may(address, "change contacts", func(g *AccountGrant) bool { return g.Contacts == RightWrite })
	}
	return a.may(address, "read contacts", func(g *AccountGrant) bool { return g.Contacts == RightRead || g.Contacts == RightWrite })
}

// RecipientAllowed tells whether the program may send from acct to email:
// always with the policy "anyone" (recipients not on the allowlist then
// count against the cap, ReserveSendMarks), else only to addresses and
// domains on the allowlist.
func (a *Access) RecipientAllowed(acct *AccountGrant, email string) bool {
	if acct == nil || !acct.Send {
		return false
	}
	if acct.SendPolicy == PolicyAnyone {
		return true
	}
	return matchPattern(acct.Allowed, email)
}

// OnAllowlist tells whether email is on acct's allowlist; recipients that
// are not count against the cap (ReserveSendMarks).
func (a *Access) OnAllowlist(acct *AccountGrant, email string) bool {
	return acct != nil && matchPattern(acct.Allowed, email)
}
