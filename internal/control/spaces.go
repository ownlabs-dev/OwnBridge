package control

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/store"
)

// Spaces group accounts behind one MCP address with the rights per
// account. Kinds: "all" (one per user, created with them), "custom" (made
// by the user) and "account" (one account, created and deleted with it).

// Kinds of spaces.
const (
	KindAll     = store.KindAll
	KindCustom  = store.KindCustom
	KindAccount = store.KindAccount
)

// Send policies: to whom a program may send.
const (
	// PolicyAllowlist: only to the addresses and domains on the allowlist.
	PolicyAllowlist = "allowlist"
	// PolicyAnyone: to anyone; recipients not on the allowlist count
	// against the account's daily cap.
	PolicyAnyone = "anyone"
)

// Calendar and contact rights.
const (
	RightNone  = "none"
	RightRead  = "read"
	RightWrite = "write"
)

// SpaceAccount is an account in a space with its rights there. Reading
// mail is always allowed. Address is filled in on output.
type SpaceAccount struct {
	AccountID         string   `json:"account_id"`
	Address           string   `json:"address"`
	Drafts            bool     `json:"drafts"`
	Organise          bool     `json:"organise"`
	Send              bool     `json:"send"`
	SendPolicy        string   `json:"send_policy"`
	Confirm           bool     `json:"confirm"`
	AllowedRecipients []string `json:"allowed_recipients"`
	Calendar          string   `json:"calendar"`
	Contacts          string   `json:"contacts"`
}

// Space is what callers see of a space.
type Space struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
	Kind string `json:"kind"`
	// URL is the space's MCP address.
	URL              string `json:"url"`
	DefaultAccountID string `json:"default_account_id"`
	// AccountID is the account of a space of kind account.
	AccountID string         `json:"account_id,omitempty"`
	Accounts  []SpaceAccount `json:"accounts"`
	// Accesses is how many accesses the space has.
	Accesses  int       `json:"accesses"`
	CreatedAt time.Time `json:"created_at"`
}

// SpaceInput is a space as people enter it. Slug "" on create derives it
// from the name. DefaultAccountID "" (or one not in the space) means the
// first account.
type SpaceInput struct {
	Name             string         `json:"name"`
	Slug             string         `json:"slug"`
	DefaultAccountID string         `json:"default_account_id"`
	Accounts         []SpaceAccount `json:"accounts"`
}

var (
	errSpaceNotFound   = coded(NotFound, "space_not_found", "space not found")
	errSpaceFixed      = coded(Conflict, "space_accounts_fixed", "the accounts of an account's own space cannot be changed, only its rights")
	errSpaceNoDelete   = coded(Conflict, "space_not_deletable", "this space cannot be deleted; delete the account instead, or keep \"All accounts\"")
	errSpaceNameNeeded = coded(Invalid, "field_required", "{field} is required", "field", "name")
)

// spaceURL is the MCP address of sp.
func (s *Service) spaceURL(sp store.Space) string {
	if sp.Kind == KindAccount {
		return s.publicURL + "/mcp/a/" + sp.Slug
	}
	return s.publicURL + "/mcp/" + sp.Slug
}

// validSpaceAccounts checks the rights of accounts in a space.
func validSpaceAccounts(list []SpaceAccount) ([]store.SpaceAccount, error) {
	out := make([]store.SpaceAccount, 0, len(list))
	seen := map[string]bool{}
	for _, sa := range list {
		if sa.AccountID == "" {
			return nil, errAccountNotFound
		}
		if seen[sa.AccountID] {
			return nil, coded(Invalid, "space_account_twice", "an account is in the space twice")
		}
		seen[sa.AccountID] = true
		v := store.SpaceAccount{AccountID: sa.AccountID, Drafts: sa.Drafts, Organise: sa.Organise, Send: sa.Send, Confirm: sa.Confirm}
		switch v.SendPolicy = sa.SendPolicy; v.SendPolicy {
		case "":
			v.SendPolicy = PolicyAllowlist
		case PolicyAllowlist, PolicyAnyone:
		default:
			return nil, coded(Invalid, "send_policy_invalid", `the send policy must be "allowlist" or "anyone"`)
		}
		for _, r := range []struct {
			dst *string
			v   string
		}{{&v.Calendar, sa.Calendar}, {&v.Contacts, sa.Contacts}} {
			switch *r.dst = r.v; *r.dst {
			case "":
				*r.dst = RightNone
			case RightNone, RightRead, RightWrite:
			default:
				return nil, coded(Invalid, "right_invalid", `calendar and contact rights must be "none", "read" or "write"`)
			}
		}
		var err error
		if v.Allowed, err = normalizePatterns(sa.AllowedRecipients); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// defaultOf is want if it is one of the accounts, else the first one ("").
func defaultOf(want string, list []store.SpaceAccount) string {
	for _, sa := range list {
		if sa.AccountID == want {
			return want
		}
	}
	if len(list) > 0 {
		return list[0].AccountID
	}
	return ""
}

// spaceViews are the spaces with their accounts and the number of their
// accesses, all of user's.
func (s *Service) spaceViews(ctx context.Context, userID string, list []store.Space) ([]Space, error) {
	ids := make([]string, len(list))
	for i, sp := range list {
		ids[i] = sp.ID
	}
	members, err := s.store.SpaceAccounts(ctx, ids...)
	if err != nil {
		return nil, storeError(err)
	}
	accounts, err := s.store.AccountsOfUser(ctx, userID)
	if err != nil {
		return nil, storeError(err)
	}
	order := map[string]int{}
	address := map[string]string{}
	for i, acc := range accounts {
		order[acc.ID], address[acc.ID] = i, acc.Address
	}
	accesses, err := s.store.AccessesOfUser(ctx, userID)
	if err != nil {
		return nil, storeError(err)
	}
	count := map[string]int{}
	for _, ac := range accesses {
		count[ac.SpaceID]++
	}
	out := make([]Space, len(list))
	for i, sp := range list {
		m := slices.Clone(members[sp.ID])
		slices.SortStableFunc(m, func(a, b store.SpaceAccount) int { return order[a.AccountID] - order[b.AccountID] })
		v := Space{ID: sp.ID, Name: sp.Name, Slug: sp.Slug, Kind: sp.Kind, URL: s.spaceURL(sp),
			DefaultAccountID: defaultOf(sp.DefaultAccountID, m), AccountID: sp.AccountID,
			Accounts: make([]SpaceAccount, len(m)), Accesses: count[sp.ID], CreatedAt: sp.CreatedAt}
		for j, sa := range m {
			v.Accounts[j] = SpaceAccount{AccountID: sa.AccountID, Address: address[sa.AccountID], Drafts: sa.Drafts, Organise: sa.Organise,
				Send: sa.Send, SendPolicy: sa.SendPolicy, Confirm: sa.Confirm, AllowedRecipients: sa.Allowed,
				Calendar: sa.Calendar, Contacts: sa.Contacts}
		}
		out[i] = v
	}
	return out, nil
}

// Spaces lists the actor's spaces of kind all and custom (an account's
// own space is shown with the account).
func (s *Service) Spaces(ctx context.Context, a Actor) ([]Space, error) {
	if err := needUser(a); err != nil {
		return nil, err
	}
	list, err := s.store.SpacesOfUser(ctx, a.UserID)
	if err != nil {
		return nil, storeError(err)
	}
	list = slices.DeleteFunc(list, func(sp store.Space) bool { return sp.Kind == KindAccount })
	return s.spaceViews(ctx, a.UserID, list)
}

// ownSpace loads a space of the actor; anyone else's is not found.
func (s *Service) ownSpace(ctx context.Context, a Actor, id string) (store.Space, error) {
	if err := needUser(a); err != nil {
		return store.Space{}, err
	}
	sp, err := s.store.Space(ctx, id)
	if errors.Is(err, store.ErrNotFound) || err == nil && sp.UserID != a.UserID {
		return store.Space{}, errSpaceNotFound
	}
	if err != nil {
		return store.Space{}, storeError(err)
	}
	return sp, nil
}

// Space returns one of the actor's spaces, of any kind.
func (s *Service) Space(ctx context.Context, a Actor, id string) (Space, error) {
	sp, err := s.ownSpace(ctx, a, id)
	if err != nil {
		return Space{}, err
	}
	v, err := s.spaceViews(ctx, a.UserID, []store.Space{sp})
	if err != nil {
		return Space{}, err
	}
	return v[0], nil
}

// SpaceInput returns the input that would keep one of the actor's spaces
// as it is, so a partial change can be laid over it.
func (s *Service) SpaceInput(ctx context.Context, a Actor, id string) (SpaceInput, error) {
	v, err := s.Space(ctx, a, id)
	if err != nil {
		return SpaceInput{}, err
	}
	return SpaceInput{Name: v.Name, Slug: v.Slug, DefaultAccountID: v.DefaultAccountID, Accounts: v.Accounts}, nil
}

// spaceStoreError maps the store's answers about a space's accounts.
func spaceStoreError(err error) error {
	switch {
	case errors.Is(err, store.ErrSlugTaken):
		return errSlugTaken
	case errors.Is(err, store.ErrNotFound):
		// An account that is not the actor's.
		return errAccountNotFound
	}
	return storeError(err)
}

// CreateSpace makes a custom space for the actor.
func (s *Service) CreateSpace(ctx context.Context, a Actor, in SpaceInput) (Space, error) {
	if err := needUser(a); err != nil {
		return Space{}, err
	}
	name, err := shortText(in.Name, "name", nameLen, false)
	if err != nil {
		return Space{}, errSpaceNameNeeded
	}
	slug, auto := in.Slug, false
	if slug == "" {
		slug, auto = slugFromName(name), true
	} else if err := ValidateSlug(slug); err != nil {
		return Space{}, err
	}
	members, err := validSpaceAccounts(in.Accounts)
	if err != nil {
		return Space{}, err
	}
	if err := s.checkLimit(ctx, a.UserID, limitSpaces); err != nil {
		return Space{}, err
	}
	sp, err := s.store.CreateSpace(ctx, store.NewSpace{
		Space:    store.Space{UserID: a.UserID, Name: name, Slug: slug, Kind: KindCustom, DefaultAccountID: defaultOf(in.DefaultAccountID, members)},
		AutoSlug: auto, Accounts: members,
	})
	if err != nil {
		return Space{}, spaceStoreError(err)
	}
	s.record(ctx, a, "space.create", sp.Slug, "")
	return s.Space(ctx, a, sp.ID)
}

// UpdateSpace changes one of the actor's spaces. An account's own space
// keeps its one account; only its rights change.
func (s *Service) UpdateSpace(ctx context.Context, a Actor, id string, in SpaceInput) (Space, error) {
	cur, err := s.ownSpace(ctx, a, id)
	if err != nil {
		return Space{}, err
	}
	name, err := shortText(in.Name, "name", nameLen, false)
	if err != nil {
		return Space{}, errSpaceNameNeeded
	}
	if in.Slug != cur.Slug {
		if err := ValidateSlug(in.Slug); err != nil {
			return Space{}, err
		}
	}
	members, err := validSpaceAccounts(in.Accounts)
	if err != nil {
		return Space{}, err
	}
	if cur.Kind == KindAccount && (len(members) != 1 || members[0].AccountID != cur.AccountID) {
		return Space{}, errSpaceFixed
	}
	sp, err := s.store.UpdateSpace(ctx, a.UserID, store.Space{ID: cur.ID, Name: name, Slug: in.Slug,
		DefaultAccountID: defaultOf(in.DefaultAccountID, members)}, members)
	if errors.Is(err, store.ErrNotFound) {
		// The space went in between, or an account is not the actor's.
		if _, e := s.ownSpace(ctx, a, id); e != nil {
			return Space{}, e
		}
	}
	if err != nil {
		return Space{}, spaceStoreError(err)
	}
	detail := ""
	if sp.Slug != cur.Slug {
		detail = "address name was " + cur.Slug
	}
	s.record(ctx, a, "space.update", sp.Slug, detail)
	return s.Space(ctx, a, sp.ID)
}

// DeleteSpace removes one of the actor's custom spaces with its accesses.
func (s *Service) DeleteSpace(ctx context.Context, a Actor, id string) error {
	sp, err := s.ownSpace(ctx, a, id)
	if err != nil {
		return err
	}
	if sp.Kind != KindCustom {
		return errSpaceNoDelete
	}
	accesses, err := s.store.AccessesOfSpace(ctx, sp.ID)
	if err != nil {
		return storeError(err)
	}
	if err := s.store.DeleteSpace(ctx, a.UserID, sp.ID); errors.Is(err, store.ErrNotFound) {
		return errSpaceNotFound
	} else if err != nil {
		return storeError(err)
	}
	for _, ac := range accesses {
		s.revokeGrant(ctx, ac)
	}
	s.record(ctx, a, "space.delete", sp.Slug, "")
	return nil
}

// SpaceKindBySlug tells whether a space has the slug and its kind ("all",
// "custom" or "account"), for OAuth's check of a resource address before
// anyone signed in. It reveals no owner and nothing else of the space.
func (s *Service) SpaceKindBySlug(ctx context.Context, slug string) (kind string, ok bool, err error) {
	sp, err := s.store.SpaceBySlug(ctx, slug)
	if errors.Is(err, store.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, storeError(err)
	}
	return sp.Kind, true, nil
}
