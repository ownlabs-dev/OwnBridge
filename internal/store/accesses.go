package store

import (
	"context"
	"errors"
	"time"

	"github.com/ownlabs-dev/ablage"
)

// Kinds of accesses.
const (
	AccessToken = "token"
	AccessOAuth = "oauth"
)

// Access is a key to one space: an access token or an OAuth connection of
// a program. TokenHash is the hex SHA-256 of a token ("" for OAuth); the
// token itself is never stored.
type Access struct {
	ID            string
	UserID        string
	SpaceID       string
	Name          string
	Kind          string
	TokenHash     string
	OAuthClientID string
	OAuthGrantID  string
	ReadOnly      bool
	NoSend        bool
	CreatedAt     time.Time
	LastUsedAt    *time.Time
	// ExpiresAt nil means the access never expires.
	ExpiresAt *time.Time
}

var errAccessNotFound = notFoundf("access not found")

func accessOf(r accessRow) Access {
	return Access{ID: r.ID, UserID: r.UserID, SpaceID: r.SpaceID, Name: r.Name, Kind: r.Kind, TokenHash: deref(r.TokenHash),
		OAuthClientID: r.OAuthClientID, OAuthGrantID: r.OAuthGrantID, ReadOnly: r.ReadOnly, NoSend: r.NoSend,
		CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt, ExpiresAt: r.ExpiresAt}
}

// CreateAccess stores a new access to a space of a.UserID; ID and
// CreatedAt are set here. A space of someone else is not found.
func (s *Store) CreateAccess(ctx context.Context, a Access) (Access, error) {
	var out Access
	err := s.tx(ctx, func(r repos) error {
		sp, err := r.spaces.Get(ctx, a.SpaceID)
		if err != nil || sp.UserID != a.UserID {
			if err == nil || errors.Is(err, ablage.ErrNotFound) {
				return errSpaceNotFound
			}
			return err
		}
		row := accessRow{UserID: a.UserID, SpaceID: a.SpaceID, Name: a.Name, Kind: a.Kind, TokenHash: optional(a.TokenHash),
			OAuthClientID: a.OAuthClientID, OAuthGrantID: a.OAuthGrantID, ReadOnly: a.ReadOnly, NoSend: a.NoSend,
			CreatedAt: s.now(), ExpiresAt: secondsPtr(a.ExpiresAt)}
		if err := r.accesses.Create(ctx, &row); err != nil {
			return dup(err, conflictf("this access exists already"))
		}
		out = accessOf(row)
		return nil
	})
	return out, err
}

// AccessesOfSpace lists the accesses to a space, oldest first.
func (s *Store) AccessesOfSpace(ctx context.Context, spaceID string) ([]Access, error) {
	return s.findAccesses(ctx, ablage.Eq("space_id", spaceID))
}

// AccessesOfUser lists every access of a user, oldest first.
func (s *Store) AccessesOfUser(ctx context.Context, userID string) ([]Access, error) {
	return s.findAccesses(ctx, ablage.Eq("user_id", userID))
}

func (s *Store) findAccesses(ctx context.Context, where ablage.Cond) ([]Access, error) {
	rows, err := s.r.accesses.Find(ctx, ablage.Query{Where: where, OrderBy: byCreation})
	if err != nil {
		return nil, err
	}
	out := make([]Access, len(rows))
	for i, r := range rows {
		out[i] = accessOf(r)
	}
	return out, nil
}

// Access returns the access with the id.
func (s *Store) Access(ctx context.Context, id string) (Access, error) {
	row, err := s.r.accesses.Get(ctx, id)
	if err != nil {
		return Access{}, missing(err, errAccessNotFound)
	}
	return accessOf(row), nil
}

// AccessByTokenHash returns the token access with the hash.
func (s *Store) AccessByTokenHash(ctx context.Context, hash string) (Access, error) {
	if hash == "" {
		return Access{}, errAccessNotFound
	}
	row, err := s.r.accesses.First(ctx, ablage.Query{Where: ablage.And(ablage.Eq("token_hash", hash), ablage.Eq("kind", AccessToken))})
	if err != nil {
		return Access{}, missing(err, errAccessNotFound)
	}
	return accessOf(row), nil
}

// AccessByGrant returns the OAuth access of the grant.
func (s *Store) AccessByGrant(ctx context.Context, grantID string) (Access, error) {
	if grantID == "" {
		return Access{}, errAccessNotFound
	}
	row, err := s.r.accesses.First(ctx, ablage.Query{Where: ablage.And(ablage.Eq("oauth_grant_id", grantID), ablage.Eq("kind", AccessOAuth))})
	if err != nil {
		return Access{}, missing(err, errAccessNotFound)
	}
	return accessOf(row), nil
}

// TouchAccess records a use of an access.
func (s *Store) TouchAccess(ctx context.Context, id string, at time.Time) error {
	return missing(s.r.accesses.Patch(ctx, id, ablage.Row{"last_used_at": seconds(at)}), errAccessNotFound)
}

// DeleteAccess removes an access of userID and returns it; an access of
// someone else is not found.
func (s *Store) DeleteAccess(ctx context.Context, userID, id string) (Access, error) {
	var out Access
	err := s.tx(ctx, func(r repos) error {
		row, err := r.accesses.Get(ctx, id)
		if err != nil || row.UserID != userID {
			if err == nil || errors.Is(err, ablage.ErrNotFound) {
				return errAccessNotFound
			}
			return err
		}
		if err := r.accesses.Delete(ctx, id); err != nil {
			return missing(err, errAccessNotFound)
		}
		// What the program queued goes with its access.
		if _, err := dropPending(ctx, r, ablage.Eq("access_id", id)); err != nil {
			return err
		}
		out = accessOf(row)
		return nil
	})
	return out, err
}

// DeleteAccessesByGrant removes the OAuth accesses of a grant, with the
// messages they queued, and returns how many there were.
func (s *Store) DeleteAccessesByGrant(ctx context.Context, grantID string) (int, error) {
	if grantID == "" {
		return 0, nil
	}
	n := 0
	err := s.tx(ctx, func(r repos) error {
		rows, err := r.accesses.Find(ctx, ablage.Query{Where: ablage.And(ablage.Eq("oauth_grant_id", grantID), ablage.Eq("kind", AccessOAuth))})
		if err != nil {
			return err
		}
		for _, a := range rows {
			if err := r.accesses.Delete(ctx, a.ID); err != nil && !errors.Is(err, ablage.ErrNotFound) {
				return err
			}
			if _, err := dropPending(ctx, r, ablage.Eq("access_id", a.ID)); err != nil {
				return err
			}
		}
		n = len(rows)
		return nil
	})
	return n, err
}
