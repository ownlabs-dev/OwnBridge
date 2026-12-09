package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ownlabs-dev/ablage"
)

// Kinds of spaces.
const (
	// KindAll is "All accounts", one per user, created with the user.
	KindAll = "all"
	// KindCustom is a space the user put together.
	KindCustom = "custom"
	// KindAccount holds exactly one account and goes with it.
	KindAccount = "account"
)

// MaxSlugLen is the longest slug of a space.
const MaxSlugLen = 40

// Space is a set of accounts with its own MCP address.
type Space struct {
	ID     string
	UserID string
	Name   string
	Slug   string
	Kind   string
	// AccountID is the account of a space of kind account, else "".
	AccountID string
	// DefaultAccountID is the account used when a program names none; ""
	// when unset (the first account is used).
	DefaultAccountID string
	CreatedAt        time.Time
}

// SpaceAccount is an account in a space with its rights there. Reading is
// always allowed.
type SpaceAccount struct {
	AccountID string
	Drafts    bool
	Organise  bool
	Send      bool
	// SendPolicy is "allowlist" or "anyone".
	SendPolicy string
	Confirm    bool
	// Calendar and Contacts are "none", "read" or "write".
	Calendar string
	Contacts string
	// Allowed are the allowlist's patterns, "ann@x.de" or "@x.de".
	Allowed []string
}

var errSpaceNotFound = notFoundf("space not found")

func spaceOf(r spaceRow) Space {
	return Space{ID: r.ID, UserID: r.UserID, Name: r.Name, Slug: r.Slug, Kind: r.Kind,
		AccountID: deref(r.AccountID), DefaultAccountID: deref(r.DefaultAccountID), CreatedAt: r.CreatedAt}
}

// freeSlug returns base, or base with "-2", "-3", … when it is taken,
// shortened so the result stays within MaxSlugLen.
func freeSlug(ctx context.Context, r repos, base string) (string, error) {
	for n := 1; n < 10000; n++ {
		slug := base
		if n > 1 {
			suffix := fmt.Sprintf("-%d", n)
			b := base
			if len(b)+len(suffix) > MaxSlugLen {
				b = b[:MaxSlugLen-len(suffix)]
			}
			slug = b + suffix
		}
		taken, err := r.spaces.Count(ctx, ablage.Eq("slug", slug))
		if err != nil {
			return "", err
		}
		if taken == 0 {
			return slug, nil
		}
	}
	return "", ErrSlugTaken
}

// putSpaceAccount stores an account's place in a space with its allowlist.
func putSpaceAccount(ctx context.Context, r repos, spaceID string, sa SpaceAccount) error {
	row := spaceAccountRow{SpaceID: spaceID, AccountID: sa.AccountID, Drafts: sa.Drafts, Organise: sa.Organise, Send: sa.Send,
		SendPolicy: sa.SendPolicy, Confirm: sa.Confirm, Calendar: sa.Calendar, Contacts: sa.Contacts}
	if err := r.spaceAccts.Create(ctx, &row); err != nil {
		if errors.Is(err, ablage.ErrReference) {
			return errAccountNotFound
		}
		return dup(err, conflictf("an account is in the space twice"))
	}
	for _, p := range sa.Allowed {
		if err := r.allowed.Create(ctx, &allowedRecipientRow{SpaceAccountID: row.ID, Pattern: p}); err != nil {
			return err
		}
	}
	return nil
}

// checkOwnAccounts makes sure every account in list belongs to userID.
func checkOwnAccounts(ctx context.Context, r repos, userID string, list []SpaceAccount) error {
	var ids []string
	for _, sa := range list {
		ids = append(ids, sa.AccountID)
	}
	ids = unique(ids)
	if len(ids) != len(list) {
		return invalidf("an account is in the space twice, or has no id")
	}
	if len(ids) == 0 {
		return nil
	}
	n, err := r.accounts.Count(ctx, ablage.And(ablage.In("id", ids...), ablage.Eq("user_id", userID)))
	if err != nil {
		return err
	}
	if int(n) != len(ids) {
		return errAccountNotFound
	}
	return nil
}

// NewSpace is a space to create (kind custom or all).
type NewSpace struct {
	Space Space
	// AutoSlug: Space.Slug was derived from the name, so a number is
	// appended when it is taken; otherwise a taken slug is ErrSlugTaken.
	AutoSlug bool
	Accounts []SpaceAccount
}

// CreateSpace stores a space with its accounts. Accounts that are not the
// user's are not found.
func (s *Store) CreateSpace(ctx context.Context, ns NewSpace) (Space, error) {
	var out Space
	err := s.tx(ctx, func(r repos) error {
		if err := checkOwnAccounts(ctx, r, ns.Space.UserID, ns.Accounts); err != nil {
			return err
		}
		slug := ns.Space.Slug
		if ns.AutoSlug {
			var err error
			if slug, err = freeSlug(ctx, r, slug); err != nil {
				return err
			}
		}
		row := spaceRow{UserID: ns.Space.UserID, Name: ns.Space.Name, Slug: slug, Kind: ns.Space.Kind,
			AccountID: optional(ns.Space.AccountID), DefaultAccountID: optional(ns.Space.DefaultAccountID), CreatedAt: s.now()}
		if err := r.spaces.Create(ctx, &row); err != nil {
			if errors.Is(err, ablage.ErrReference) {
				return errUserNotFound
			}
			return dup(err, ErrSlugTaken)
		}
		for _, sa := range ns.Accounts {
			if err := putSpaceAccount(ctx, r, row.ID, sa); err != nil {
				return err
			}
		}
		out = spaceOf(row)
		return nil
	})
	return out, err
}

// UpdateSpace changes name, slug and default account of a space of userID
// and, when accounts is not nil, replaces its accounts. A space of someone
// else is not found.
func (s *Store) UpdateSpace(ctx context.Context, userID string, sp Space, accounts []SpaceAccount) (Space, error) {
	var out Space
	err := s.tx(ctx, func(r repos) error {
		cur, err := r.spaces.Get(ctx, sp.ID)
		if err != nil || cur.UserID != userID {
			if err == nil || errors.Is(err, ablage.ErrNotFound) {
				return errSpaceNotFound
			}
			return err
		}
		if accounts != nil {
			if err := checkOwnAccounts(ctx, r, userID, accounts); err != nil {
				return err
			}
		}
		row, err := r.spaces.Update(ctx, sp.ID, func(row *spaceRow) error {
			row.Name, row.Slug, row.DefaultAccountID = sp.Name, sp.Slug, optional(sp.DefaultAccountID)
			return nil
		})
		if err != nil {
			return dup(missing(err, errSpaceNotFound), ErrSlugTaken)
		}
		if accounts != nil {
			if _, err := r.spaceAccts.DeleteWhere(ctx, ablage.Eq("space_id", sp.ID)); err != nil {
				return err
			}
			// Messages queued in this space from accounts that leave it are
			// dropped: the space no longer lets anyone send from them.
			stay := make([]string, 0, len(accounts))
			for _, sa := range accounts {
				stay = append(stay, sa.AccountID)
			}
			gone := ablage.Eq("space_id", sp.ID)
			if len(stay) > 0 {
				gone = ablage.And(gone, ablage.Not(ablage.In("account_id", stay...)))
			}
			if _, err := dropPending(ctx, r, gone); err != nil {
				return err
			}
			for _, sa := range accounts {
				if err := putSpaceAccount(ctx, r, sp.ID, sa); err != nil {
					return err
				}
			}
		}
		out = spaceOf(row)
		return nil
	})
	return out, err
}

// Space returns the space with the id.
func (s *Store) Space(ctx context.Context, id string) (Space, error) {
	row, err := s.r.spaces.Get(ctx, id)
	if err != nil {
		return Space{}, missing(err, errSpaceNotFound)
	}
	return spaceOf(row), nil
}

// SpaceBySlug returns the space with the slug.
func (s *Store) SpaceBySlug(ctx context.Context, slug string) (Space, error) {
	if slug == "" {
		return Space{}, errSpaceNotFound
	}
	row, err := s.r.spaces.First(ctx, ablage.Query{Where: ablage.Eq("slug", slug)})
	if err != nil {
		return Space{}, missing(err, errSpaceNotFound)
	}
	return spaceOf(row), nil
}

// SpacesOfUser lists a user's spaces of every kind, oldest first.
func (s *Store) SpacesOfUser(ctx context.Context, userID string) ([]Space, error) {
	rows, err := s.r.spaces.Find(ctx, ablage.Query{Where: ablage.Eq("user_id", userID), OrderBy: byCreation})
	if err != nil {
		return nil, err
	}
	out := make([]Space, len(rows))
	for i, r := range rows {
		out[i] = spaceOf(r)
	}
	return out, nil
}

// DeleteSpace removes a space of userID with its accesses (cascade). A
// space of someone else is not found.
func (s *Store) DeleteSpace(ctx context.Context, userID, id string) error {
	n, err := s.r.spaces.DeleteWhere(ctx, ablage.And(ablage.Eq("id", id), ablage.Eq("user_id", userID)))
	if err != nil {
		return err
	}
	if n == 0 {
		return errSpaceNotFound
	}
	return nil
}

// SpaceAccounts returns the accounts of the spaces with their rights and
// allowlists, by space id.
func (s *Store) SpaceAccounts(ctx context.Context, spaceIDs ...string) (map[string][]SpaceAccount, error) {
	out := map[string][]SpaceAccount{}
	spaceIDs = unique(spaceIDs)
	if len(spaceIDs) == 0 {
		return out, nil
	}
	rows, err := s.r.spaceAccts.Find(ctx, ablage.Query{Where: ablage.In("space_id", spaceIDs...), OrderBy: []ablage.Order{ablage.Asc("id")}})
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	patterns := map[string][]string{}
	if len(ids) > 0 {
		list, err := s.r.allowed.Find(ctx, ablage.Query{Where: ablage.In("space_account_id", ids...), OrderBy: []ablage.Order{ablage.Asc("pattern")}})
		if err != nil {
			return nil, err
		}
		for _, p := range list {
			patterns[p.SpaceAccountID] = append(patterns[p.SpaceAccountID], p.Pattern)
		}
	}
	for _, r := range rows {
		allowed := patterns[r.ID]
		if allowed == nil {
			allowed = []string{}
		}
		out[r.SpaceID] = append(out[r.SpaceID], SpaceAccount{AccountID: r.AccountID, Drafts: r.Drafts, Organise: r.Organise, Send: r.Send,
			SendPolicy: r.SendPolicy, Confirm: r.Confirm, Calendar: r.Calendar, Contacts: r.Contacts, Allowed: allowed})
	}
	return out, nil
}
