package control

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/store"
)

// Accesses are keys to one space: access tokens a person makes here and
// hands to a program, and OAuth connections programs make themselves
// (internal/oauth calls CreateOAuthAccess). Only the SHA-256 of a token is
// stored; the token itself is shown once, when it is made. An access only
// narrows what the space allows (read only, no sending), never widens it.

// TokenPrefix starts every access token, so it is told apart at a glance
// and by programs that look for leaked secrets.
const TokenPrefix = "obr_"

// MaxTokenDays is the longest expiry that can be chosen for a token, short
// of never.
const MaxTokenDays = 3650

// touchEvery: an access's last use is written at most this often.
const touchEvery = time.Minute

// AccessView is what callers see of an access; never the token.
type AccessView struct {
	ID         string     `json:"id"`
	SpaceID    string     `json:"space_id"`
	Name       string     `json:"name"`
	Kind       string     `json:"kind"`
	ReadOnly   bool       `json:"read_only"`
	NoSend     bool       `json:"no_send"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	// ExpiresAt is when a token stops working; null means never.
	ExpiresAt *time.Time `json:"expires_at"`
	Expired   bool       `json:"expired"`
	// ClientName is the program of an OAuth connection.
	ClientName string `json:"client_name,omitempty"`
}

// AccessInput is a new access token.
type AccessInput struct {
	Name     string `json:"name"`
	ReadOnly bool   `json:"read_only"`
	NoSend   bool   `json:"no_send"`
	// ExpiresInDays 0 means the token never expires.
	ExpiresInDays int `json:"expires_in_days"`
}

// NewAccess is a freshly made access token: Token is shown only here.
type NewAccess struct {
	Access AccessView `json:"access"`
	Token  string     `json:"token"`
}

var errAccessNotFound = coded(NotFound, "access_not_found", "access not found")

func (s *Service) accessView(ac store.Access) AccessView {
	v := AccessView{ID: ac.ID, SpaceID: ac.SpaceID, Name: ac.Name, Kind: ac.Kind, ReadOnly: ac.ReadOnly, NoSend: ac.NoSend,
		CreatedAt: ac.CreatedAt, LastUsedAt: ac.LastUsedAt, ExpiresAt: ac.ExpiresAt, Expired: expired(ac, s.now())}
	if ac.Kind == store.AccessOAuth {
		v.ClientName = ac.Name
	}
	return v
}

func expired(ac store.Access, now time.Time) bool {
	return ac.ExpiresAt != nil && !now.Before(*ac.ExpiresAt)
}

// Accesses lists the accesses to one of the actor's spaces.
func (s *Service) Accesses(ctx context.Context, a Actor, spaceID string) ([]AccessView, error) {
	sp, err := s.ownSpace(ctx, a, spaceID)
	if err != nil {
		return nil, err
	}
	list, err := s.store.AccessesOfSpace(ctx, sp.ID)
	if err != nil {
		return nil, storeError(err)
	}
	out := make([]AccessView, len(list))
	for i, ac := range list {
		out[i] = s.accessView(ac)
	}
	return out, nil
}

// CreateAccess makes an access token to one of the actor's spaces. The
// token is in the answer and nowhere else.
func (s *Service) CreateAccess(ctx context.Context, a Actor, spaceID string, in AccessInput) (NewAccess, error) {
	sp, err := s.ownSpace(ctx, a, spaceID)
	if err != nil {
		return NewAccess{}, err
	}
	name, err := shortText(in.Name, "name of the access (the program that uses it)", nameLen, false)
	if err != nil {
		return NewAccess{}, err
	}
	if in.ExpiresInDays < 0 || in.ExpiresInDays > MaxTokenDays {
		return NewAccess{}, coded(Invalid, "token_expiry_range", "a token can expire after 1 to {max} days; leave the expiry out for one that never expires", "max", strconv.Itoa(MaxTokenDays))
	}
	if err := s.checkLimit(ctx, a.UserID, limitAccesses); err != nil {
		return NewAccess{}, err
	}
	var expires *time.Time
	if in.ExpiresInDays > 0 {
		at := s.now().Add(time.Duration(in.ExpiresInDays) * 24 * time.Hour)
		expires = &at
	}
	token := TokenPrefix + randomString(32)
	ac, err := s.store.CreateAccess(ctx, store.Access{UserID: a.UserID, SpaceID: sp.ID, Name: name, Kind: store.AccessToken,
		TokenHash: sha256Hex(token), ReadOnly: in.ReadOnly, NoSend: in.NoSend, ExpiresAt: expires})
	if errors.Is(err, store.ErrNotFound) {
		return NewAccess{}, errSpaceNotFound
	}
	if err != nil {
		return NewAccess{}, storeError(err)
	}
	s.record(ctx, a, "access.create", name, fmt.Sprintf("token for space %s%s", sp.Slug, narrowingDetail(in.ReadOnly, in.NoSend)))
	return NewAccess{Access: s.accessView(ac), Token: token}, nil
}

func narrowingDetail(readOnly, noSend bool) string {
	switch {
	case readOnly:
		return ", read only"
	case noSend:
		return ", no sending"
	}
	return ""
}

// DeleteAccess removes one of the actor's accesses; an OAuth connection's
// grant is revoked too.
func (s *Service) DeleteAccess(ctx context.Context, a Actor, id string) error {
	if err := needUser(a); err != nil {
		return err
	}
	ac, err := s.store.DeleteAccess(ctx, a.UserID, id)
	if errors.Is(err, store.ErrNotFound) {
		return errAccessNotFound
	}
	if err != nil {
		return storeError(err)
	}
	s.revokeGrant(ctx, ac)
	s.record(ctx, a, "access.delete", ac.Name, ac.Kind)
	return nil
}

// revokeGrant tells the OAuth layer that an OAuth access is gone.
func (s *Service) revokeGrant(ctx context.Context, ac store.Access) {
	if ac.Kind != store.AccessOAuth || ac.OAuthGrantID == "" {
		return
	}
	s.mu.RLock()
	fn := s.oauthRevoke
	s.mu.RUnlock()
	if fn != nil {
		fn(context.WithoutCancel(ctx), ac.OAuthGrantID)
	}
}

// CreateOAuthAccess records the OAuth connection of a program to a space
// after the user approved it (internal/oauth, consent). The space must be
// the user's; readOnly and noSend are the narrowing the user chose.
func (s *Service) CreateOAuthAccess(ctx context.Context, userID, spaceID, clientID, grantID, clientName string, readOnly, noSend bool) (AccessView, error) {
	if userID == "" || grantID == "" {
		return AccessView{}, errorf(Invalid, "an OAuth connection needs a user and a grant")
	}
	name, err := shortText(clientName, "name of the program", nameLen, true)
	if err != nil || name == "" {
		name = "Program"
	}
	if err := s.checkLimit(ctx, userID, limitAccesses); err != nil {
		return AccessView{}, err
	}
	ac, err := s.store.CreateAccess(ctx, store.Access{UserID: userID, SpaceID: spaceID, Name: name, Kind: store.AccessOAuth,
		OAuthClientID: clientID, OAuthGrantID: grantID, ReadOnly: readOnly, NoSend: noSend})
	if errors.Is(err, store.ErrNotFound) {
		return AccessView{}, errSpaceNotFound
	}
	if err != nil {
		return AccessView{}, storeError(err)
	}
	u, err := s.store.User(ctx, userID)
	if err == nil {
		s.recordFor(ctx, userID, u.Email, "access.create", name, "program connected"+narrowingDetail(readOnly, noSend))
	}
	return s.accessView(ac), nil
}

// DeleteOAuthAccessByGrant removes the access of a revoked or expired
// OAuth grant (internal/oauth).
func (s *Service) DeleteOAuthAccessByGrant(ctx context.Context, grantID string) error {
	ac, err := s.store.AccessByGrant(ctx, grantID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return storeError(err)
	}
	if _, err := s.store.DeleteAccessesByGrant(ctx, grantID); err != nil {
		return storeError(err)
	}
	if u, err := s.store.User(ctx, ac.UserID); err == nil {
		s.recordFor(ctx, ac.UserID, u.Email, "access.delete", ac.Name, "program disconnected")
	}
	return nil
}
