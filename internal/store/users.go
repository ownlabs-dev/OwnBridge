package store

import (
	"context"
	"errors"
	"time"

	"github.com/ownlabs-dev/ablage"
)

// User is a person who signs in. AuthUserID is their sesam user, which
// holds the password and the sessions.
type User struct {
	ID         string
	Email      string
	AuthUserID string
	Admin      bool
	Language   string
	CreatedAt  time.Time
	// SealedKey is the user's data key sealed with the master key; only
	// internal/control hands it to internal/secrets.
	SealedKey string
	// Limits; 0 means none.
	MaxAccounts int
	MaxSpaces   int
	MaxAccesses int
}

var errUserNotFound = notFoundf("user not found")

func userOf(r userRow) User {
	return User{ID: r.ID, Email: r.Email, AuthUserID: deref(r.AuthUserID), Admin: r.Admin, Language: r.Language, CreatedAt: r.CreatedAt, SealedKey: r.SealedKey,
		MaxAccounts: r.MaxAccounts, MaxSpaces: r.MaxSpaces, MaxAccesses: r.MaxAccesses}
}

// NewUser is a user to create with their "all" space.
type NewUser struct {
	// ID may be set already: the sealed key is bound to it.
	ID         string
	SealedKey  string
	Email      string
	AuthUserID string
	Admin      bool
	// FirstOnly refuses when a user exists already, in the same
	// transaction (first-run setup).
	FirstOnly bool
	// AllName and AllSlug are the name and wanted slug of the user's "all"
	// space; a number is appended to the slug when it is taken.
	AllName string
	AllSlug string
}

// CountUsers returns how many users there are.
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	n, err := s.r.users.Count(ctx, ablage.All)
	return int(n), err
}

// CreateUser stores a new user and their "all" space in one transaction.
func (s *Store) CreateUser(ctx context.Context, nu NewUser) (User, Space, error) {
	var u User
	var sp Space
	err := s.tx(ctx, func(r repos) error {
		if nu.FirstOnly {
			n, err := r.users.Count(ctx, ablage.All)
			if err != nil {
				return err
			}
			if n > 0 {
				return conflictf("the server is set up already; sign in instead")
			}
		}
		now := s.now()
		row := userRow{ID: nu.ID, Email: NormalizeEmail(nu.Email), AuthUserID: optional(nu.AuthUserID), Admin: nu.Admin, CreatedAt: now, SealedKey: nu.SealedKey}
		if err := r.users.Create(ctx, &row); err != nil {
			return dup(err, conflictf("there is a user with the address %s already", row.Email))
		}
		slug, err := freeSlug(ctx, r, nu.AllSlug)
		if err != nil {
			return err
		}
		srow := spaceRow{UserID: row.ID, Name: nu.AllName, Slug: slug, Kind: KindAll, CreatedAt: now}
		if err := r.spaces.Create(ctx, &srow); err != nil {
			return dup(err, ErrSlugTaken)
		}
		u, sp = userOf(row), spaceOf(srow)
		return nil
	})
	return u, sp, err
}

// User returns the user with the id.
func (s *Store) User(ctx context.Context, id string) (User, error) {
	row, err := s.r.users.Get(ctx, id)
	if err != nil {
		return User{}, missing(err, errUserNotFound)
	}
	return userOf(row), nil
}

// UserByEmail returns the user with the address.
func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	row, err := s.r.users.First(ctx, ablage.Query{Where: ablage.Eq("email", NormalizeEmail(email))})
	if err != nil {
		return User{}, missing(err, errUserNotFound)
	}
	return userOf(row), nil
}

// UserByAuthUserID returns the user signing in as the sesam user id.
func (s *Store) UserByAuthUserID(ctx context.Context, id string) (User, error) {
	if id == "" {
		return User{}, errUserNotFound
	}
	row, err := s.r.users.First(ctx, ablage.Query{Where: ablage.Eq("auth_user_id", id)})
	if err != nil {
		return User{}, missing(err, errUserNotFound)
	}
	return userOf(row), nil
}

// Users lists every user, oldest first.
func (s *Store) Users(ctx context.Context) ([]User, error) {
	rows, err := s.r.users.Find(ctx, ablage.Query{OrderBy: byCreation})
	if err != nil {
		return nil, err
	}
	out := make([]User, len(rows))
	for i, r := range rows {
		out[i] = userOf(r)
	}
	return out, nil
}

// AuthUserIDs returns the sesam user ids that users are linked to.
func (s *Store) AuthUserIDs(ctx context.Context) (map[string]bool, error) {
	rows, err := s.r.users.Find(ctx, ablage.Query{Where: ablage.NotNull("auth_user_id")})
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, r := range rows {
		out[*r.AuthUserID] = true
	}
	return out, nil
}

// SetUserLanguage stores the language a user chose.
func (s *Store) SetUserLanguage(ctx context.Context, id, language string) error {
	return missing(s.r.users.Patch(ctx, id, ablage.Row{"language": language}), errUserNotFound)
}

// UserUpdate changes a user; nil fields stay as they are.
type UserUpdate struct {
	Admin       *bool
	MaxAccounts *int
	MaxSpaces   *int
	MaxAccesses *int
}

// UpdateUser changes a user and returns them.
func (s *Store) UpdateUser(ctx context.Context, id string, up UserUpdate) (User, error) {
	row, err := s.r.users.Update(ctx, id, func(r *userRow) error {
		if up.Admin != nil {
			r.Admin = *up.Admin
		}
		if up.MaxAccounts != nil {
			r.MaxAccounts = *up.MaxAccounts
		}
		if up.MaxSpaces != nil {
			r.MaxSpaces = *up.MaxSpaces
		}
		if up.MaxAccesses != nil {
			r.MaxAccesses = *up.MaxAccesses
		}
		return nil
	})
	if err != nil {
		return User{}, missing(err, errUserNotFound)
	}
	return userOf(row), nil
}

// CountUserRows counts what limits apply to: a user's accounts, custom
// spaces and accesses.
func (s *Store) CountUserRows(ctx context.Context, userID string) (accounts, spaces, accesses int, err error) {
	n, err := s.r.accounts.Count(ctx, ablage.Eq("user_id", userID))
	if err != nil {
		return 0, 0, 0, err
	}
	m, err := s.r.spaces.Count(ctx, ablage.And(ablage.Eq("user_id", userID), ablage.Eq("kind", KindCustom)))
	if err != nil {
		return 0, 0, 0, err
	}
	k, err := s.r.accesses.Count(ctx, ablage.Eq("user_id", userID))
	if err != nil {
		return 0, 0, 0, err
	}
	return int(n), int(m), int(k), nil
}

// DeleteUser removes a user; their accounts, spaces, accesses and pending
// sends go with them (cascade), and so does their sealed data key.
func (s *Store) DeleteUser(ctx context.Context, id string) error {
	err := s.r.users.Delete(ctx, id)
	if errors.Is(err, ablage.ErrNotFound) {
		return errUserNotFound
	}
	return err
}
