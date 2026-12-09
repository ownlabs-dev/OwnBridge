// Package control is the single place where OwnBridge's operations are
// defined, including who may do what. The web API (internal/api) and the
// MCP endpoints (internal/mcpd) only authenticate and translate to and
// from it.
//
// Two kinds of callers come here:
//
//   - people in the web interface, as an Actor (actor.go): every user sees
//     and changes only their own accounts, spaces and accesses, and
//     anything else answers "not found"; admins additionally manage users.
//   - programs through MCP, as an Access (resolve.go): an access token or
//     OAuth connection resolved to one space, with the rights of the space
//     narrowed by the access. Its methods (MayDraft, MaySend, …) are the
//     only place those rights are decided.
package control

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/ownlabs-dev/sesam/v2"
	"github.com/ownlabs-dev/sesam/v2/plugins/password"

	"github.com/ownlabs-dev/ownbridge/internal/secrets"
	"github.com/ownlabs-dev/ownbridge/internal/store"
)

// Config is what New needs.
type Config struct {
	Store *store.Store
	// Secrets seals account passwords and pending messages
	// (<data>/secret.key).
	Secrets *secrets.Box
	// PublicURL is where OwnBridge is reached from outside, e.g.
	// "https://bridge.example.com" (no trailing slash). It makes the MCP
	// addresses shown for spaces absolute; "" leaves them as paths.
	PublicURL string
	// Remote tests connections and looks up an address's settings; nil
	// answers Unavailable (it can be set later with SetRemote).
	Remote Remote
	// Sender sends messages a person approved in the queue; nil answers
	// Unavailable (it can be set later with SetSender).
	Sender Sender
	// AuthPlugins are further sesam plugins (the OAuth server of
	// internal/oauth), set up on the same sesam instance as sign-in.
	AuthPlugins []sesam.Plugin
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// Service owns every operation of OwnBridge.
type Service struct {
	store     *store.Store
	secrets   *secrets.Box
	now       func() time.Time
	publicURL string

	auth   *sesam.Auth
	pw     *password.Plugin
	signin signin

	// mu guards the parts other layers set after New (they need the
	// Service themselves, so they cannot be in Config).
	mu          sync.RWMutex
	remote      Remote
	sender      Sender
	oauthRevoke func(ctx context.Context, grantID string)
	accountHook []func(accountID string)
}

// New sets up the service on cfg.Store: sesam's sign-in on the same
// database, and the setup code while there is no user.
func New(ctx context.Context, cfg Config) (*Service, error) {
	if cfg.Store == nil {
		return nil, errors.New("control: no store")
	}
	if cfg.Secrets == nil {
		return nil, errors.New("control: no secret key")
	}
	s := &Service{
		store:     cfg.Store,
		secrets:   cfg.Secrets,
		now:       cfg.Now,
		publicURL: strings.TrimRight(cfg.PublicURL, "/"),
		remote:    cfg.Remote,
		sender:    cfg.Sender,
	}
	if s.now == nil {
		s.now = time.Now
	}
	if err := s.initSignIn(ctx, cfg.AuthPlugins); err != nil {
		return nil, err
	}
	return s, nil
}

// Auth is the sesam instance sign-in runs on, for the OAuth layer, which
// adds its plugin through Config.AuthPlugins and needs the same instance.
func (s *Service) Auth() *sesam.Auth { return s.auth }

// SetRemote sets what tests connections and looks up settings.
func (s *Service) SetRemote(r Remote) {
	s.mu.Lock()
	s.remote = r
	s.mu.Unlock()
}

// SetSender sets what sends approved messages.
func (s *Service) SetSender(snd Sender) {
	s.mu.Lock()
	s.sender = snd
	s.mu.Unlock()
}

// OnOAuthAccessDeleted sets what revokes an OAuth grant when a person
// deletes its access in the web interface (internal/oauth). The access
// stops working at once either way: resolving needs the access row.
func (s *Service) OnOAuthAccessDeleted(fn func(ctx context.Context, grantID string)) {
	s.mu.Lock()
	s.oauthRevoke = fn
	s.mu.Unlock()
}

// OnAccountChanged adds fn to what is called after an account was
// changed or deleted (also with its user), once the change is stored.
// internal/bridge drops pooled connections and cached addresses with it,
// so the next call uses the new settings. fn must not block.
func (s *Service) OnAccountChanged(fn func(accountID string)) {
	s.mu.Lock()
	s.accountHook = append(s.accountHook, fn)
	s.mu.Unlock()
}

func (s *Service) accountChanged(ids ...string) {
	s.mu.RLock()
	hooks := s.accountHook
	s.mu.RUnlock()
	for _, fn := range hooks {
		for _, id := range ids {
			fn(id)
		}
	}
}

func (s *Service) getRemote() Remote {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.remote
}

func (s *Service) getSender() Sender {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sender
}

// cleanupEvery is how often ended sessions, expired pending sends and old
// send marks are removed.
const cleanupEvery = 10 * time.Minute

// Run does the background work until ctx ends.
func (s *Service) Run(ctx context.Context) {
	for {
		s.cleanup(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(cleanupEvery):
		}
	}
}

func (s *Service) cleanup(ctx context.Context) {
	if err := s.auth.DeleteExpired(ctx); err != nil && ctx.Err() == nil {
		slog.Warn("could not remove ended sessions", "err", err)
	}
	if _, err := s.SweepPending(ctx); err != nil && ctx.Err() == nil {
		slog.Warn("could not remove expired messages waiting to be sent", "err", err)
	}
	if err := s.store.DeleteOldMarks(ctx, s.now().Add(-SendWindow)); err != nil && ctx.Err() == nil {
		slog.Warn("could not remove old send counts", "err", err)
	}
}

// record writes an entry of the activity log for the actor's user. Never
// pass secrets or mail content.
func (s *Service) record(ctx context.Context, a Actor, action, target, detail string) {
	s.recordFor(ctx, a.UserID, a.label(), action, target, detail)
}

func (s *Service) recordFor(ctx context.Context, userID, actor, action, target, detail string) {
	err := s.store.AddActivity(context.WithoutCancel(ctx), store.Activity{UserID: userID, Actor: actor, Action: action, Target: target, Detail: detail})
	if err != nil {
		slog.Error("could not write the activity log", "action", action, "err", err)
	}
}

// Activity is one entry of the activity log.
type Activity struct {
	ID     string    `json:"id"`
	At     time.Time `json:"at"`
	Actor  string    `json:"actor"`
	Action string    `json:"action"`
	Target string    `json:"target"`
	Detail string    `json:"detail"`
}

// Activities returns the newest entries of the actor's own activity log
// first.
func (s *Service) Activities(ctx context.Context, a Actor, limit int) ([]Activity, error) {
	if err := needUser(a); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	list, err := s.store.Activities(ctx, a.UserID, limit)
	if err != nil {
		return nil, storeError(err)
	}
	out := make([]Activity, len(list))
	for i, e := range list {
		out[i] = Activity{ID: e.ID, At: e.At, Actor: e.Actor, Action: e.Action, Target: e.Target, Detail: e.Detail}
	}
	return out, nil
}
