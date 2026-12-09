package control

import (
	"context"
	"errors"
	"strconv"

	"github.com/ownlabs-dev/ownbridge/internal/secrets"
	"github.com/ownlabs-dev/ownbridge/internal/store"
)

// newUserKey makes the id and the sealed data key of a new user: the key
// is bound to the id, so both are made before the row.
func (s *Service) newUserKey() (id, sealedKey string, err error) {
	id = store.NewID()
	sealedKey, err = s.secrets.NewUserKey(id)
	if err != nil {
		return "", "", newError(Internal, err)
	}
	return id, sealedKey, nil
}

// userBox opens a user's data key (internal/secrets keeps it in memory for
// a few minutes) for sealing and opening their secrets.
func (s *Service) userBox(ctx context.Context, userID string) (*secrets.UserBox, error) {
	u, err := s.store.User(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errSignInNeeded
	}
	if err != nil {
		return nil, storeError(err)
	}
	ub, err := s.secrets.User(u.ID, u.SealedKey)
	if err != nil {
		return nil, errSecretUnreadable
	}
	return ub, nil
}

// What a user's limits apply to.
const (
	limitAccounts = "accounts"
	limitSpaces   = "spaces"
	limitAccesses = "accesses"
)

// checkLimit refuses creating one more of what when the user has reached
// their limit (0: none).
func (s *Service) checkLimit(ctx context.Context, userID, what string) error {
	u, err := s.store.User(ctx, userID)
	if err != nil {
		return storeError(err)
	}
	limit := map[string]int{limitAccounts: u.MaxAccounts, limitSpaces: u.MaxSpaces, limitAccesses: u.MaxAccesses}[what]
	if limit <= 0 {
		return nil
	}
	accounts, spaces, accesses, err := s.store.CountUserRows(ctx, userID)
	if err != nil {
		return storeError(err)
	}
	have := map[string]int{limitAccounts: accounts, limitSpaces: spaces, limitAccesses: accesses}[what]
	if have >= limit {
		return coded(Conflict, "limit_reached", "you have reached the limit of {max} {what}", "what", what, "max", strconv.Itoa(limit))
	}
	return nil
}

// Health tells whether the database answers.
func (s *Service) Health(ctx context.Context) error {
	if err := s.store.Ping(ctx); err != nil {
		return newError(Unavailable, err)
	}
	return nil
}
