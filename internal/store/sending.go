package store

import (
	"context"
	"errors"
	"time"

	"github.com/ownlabs-dev/ablage"
)

// PendingSend is a message waiting for a person to send or discard it.
// Sealed and Summary are sealed (internal/secrets); only internal/control
// opens them.
type PendingSend struct {
	ID        string
	UserID    string
	SpaceID   string
	AccountID string
	AccessID  string
	CreatedAt time.Time
	ExpiresAt time.Time
	Sealed    []byte
	Summary   []byte
	// Marks is how many send marks were counted for the message at
	// CreatedAt.
	Marks int
}

var errPendingNotFound = notFoundf("message not found; it may have been sent, discarded or expired")

func pendingOf(r pendingSendRow) PendingSend {
	return PendingSend{ID: r.ID, UserID: r.UserID, SpaceID: r.SpaceID, AccountID: r.AccountID, AccessID: r.AccessID,
		CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, Sealed: r.Sealed, Summary: r.Summary, Marks: r.Marks}
}

// CreatePending stores a pending send. p.ID must be set (it is part of the
// sealing purpose); CreatedAt is set here unless given (putting a message
// back after a failed send keeps its times).
func (s *Store) CreatePending(ctx context.Context, p PendingSend) (PendingSend, error) {
	if p.ID == "" {
		return PendingSend{}, invalidf("a pending send needs an id")
	}
	created := s.now()
	if !p.CreatedAt.IsZero() {
		created = seconds(p.CreatedAt)
	}
	row := pendingSendRow{ID: p.ID, UserID: p.UserID, SpaceID: p.SpaceID, AccountID: p.AccountID, AccessID: p.AccessID,
		CreatedAt: created, ExpiresAt: seconds(p.ExpiresAt), Sealed: p.Sealed, Summary: p.Summary, Marks: p.Marks}
	if err := s.r.pending.Create(ctx, &row); err != nil {
		if errors.Is(err, ablage.ErrReference) {
			return PendingSend{}, notFoundf("the space or account of the message is gone")
		}
		return PendingSend{}, dup(err, conflictf("this message is queued already"))
	}
	return pendingOf(row), nil
}

// PendingOfUser lists a user's pending sends that have not expired at now,
// oldest first.
func (s *Store) PendingOfUser(ctx context.Context, userID string, now time.Time) ([]PendingSend, error) {
	rows, err := s.r.pending.Find(ctx, ablage.Query{
		Where:   ablage.And(ablage.Eq("user_id", userID), ablage.Gt("expires_at", seconds(now))),
		OrderBy: byCreation,
	})
	if err != nil {
		return nil, err
	}
	out := make([]PendingSend, len(rows))
	for i, r := range rows {
		out[i] = pendingOf(r)
	}
	return out, nil
}

// TakePending removes a pending send of userID and returns it, so two
// requests can never send the same message twice. One of someone else is
// not found.
func (s *Store) TakePending(ctx context.Context, userID, id string) (PendingSend, error) {
	var out PendingSend
	err := s.tx(ctx, func(r repos) error {
		row, err := r.pending.Get(ctx, id)
		if err != nil || row.UserID != userID {
			if err == nil || errors.Is(err, ablage.ErrNotFound) {
				return errPendingNotFound
			}
			return err
		}
		if err := r.pending.Delete(ctx, id); err != nil {
			return missing(err, errPendingNotFound)
		}
		out = pendingOf(row)
		return nil
	})
	return out, err
}

// DeleteExpiredPending removes pending sends that expired at or before now
// and returns how many.
func (s *Store) DeleteExpiredPending(ctx context.Context, now time.Time) (int, error) {
	n, err := s.r.pending.DeleteWhere(ctx, ablage.Lte("expires_at", seconds(now)))
	return int(n), err
}

// ReserveMarks records n recipients for an account if, together with the
// marks since since, they stay within limit; it reports whether they did.
// Marks older than since are removed on the way.
func (s *Store) ReserveMarks(ctx context.Context, accountID string, n, limit int, since, now time.Time) (bool, error) {
	if n <= 0 {
		return true, nil
	}
	ok := false
	err := s.tx(ctx, func(r repos) error {
		if _, err := r.marks.DeleteWhere(ctx, ablage.And(ablage.Eq("account_id", accountID), ablage.Lte("at", seconds(since)))); err != nil {
			return err
		}
		used, err := r.marks.Count(ctx, ablage.Eq("account_id", accountID))
		if err != nil {
			return err
		}
		if int(used)+n > limit {
			return nil
		}
		at := seconds(now)
		for range n {
			if err := r.marks.Create(ctx, &sendMarkRow{AccountID: accountID, At: at}); err != nil {
				if errors.Is(err, ablage.ErrReference) {
					return errAccountNotFound
				}
				return err
			}
		}
		ok = true
		return nil
	})
	return ok, err
}

// ReleaseMarks gives back up to n marks of an account made at at (a
// message that was not sent after all).
func (s *Store) ReleaseMarks(ctx context.Context, accountID string, n int, at time.Time) error {
	if n <= 0 {
		return nil
	}
	return s.tx(ctx, func(r repos) error { return releaseMarks(ctx, r, accountID, n, at) })
}

func releaseMarks(ctx context.Context, r repos, accountID string, n int, at time.Time) error {
	if n <= 0 {
		return nil
	}
	rows, err := r.marks.Find(ctx, ablage.Query{Where: ablage.And(ablage.Eq("account_id", accountID), ablage.Eq("at", seconds(at))), Limit: n})
	if err != nil {
		return err
	}
	for _, m := range rows {
		if err := r.marks.Delete(ctx, m.ID); err != nil && !errors.Is(err, ablage.ErrNotFound) {
			return err
		}
	}
	return nil
}

// dropPending removes the pending sends found by where and gives back
// their send marks: they will never be sent. It returns how many it
// removed.
func dropPending(ctx context.Context, r repos, where ablage.Cond) (int, error) {
	rows, err := r.pending.Find(ctx, ablage.Query{Where: where})
	if err != nil {
		return 0, err
	}
	for _, p := range rows {
		if err := r.pending.Delete(ctx, p.ID); err != nil {
			if errors.Is(err, ablage.ErrNotFound) {
				continue
			}
			return 0, err
		}
		if err := releaseMarks(ctx, r, p.AccountID, p.Marks, p.CreatedAt); err != nil {
			return 0, err
		}
	}
	return len(rows), nil
}

// DeleteOldMarks removes every mark made at or before since.
func (s *Store) DeleteOldMarks(ctx context.Context, since time.Time) error {
	_, err := s.r.marks.DeleteWhere(ctx, ablage.Lte("at", seconds(since)))
	return err
}
