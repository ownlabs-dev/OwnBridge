package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ownlabs-dev/ownbridge/internal/store"
)

// Sending by programs. Two things are decided here besides the rights
// (resolve.go):
//
//   - The cap: recipients not on the allowlist count against SendCap per
//     account in a rolling SendWindow (send marks, as OwnMail's mcpd
//     "allow"). mcpd reserves them before sending and releases them when
//     the message did not go out.
//   - The queue: with "confirm", a message waits (sealed) until a person
//     sends or discards it in the web interface; it expires after
//     PendingTTL.

// Limits of sending.
const (
	SendCap    = 100
	SendWindow = 24 * time.Hour
	PendingTTL = 24 * time.Hour
	// maxPendingBytes bounds a queued message.
	maxPendingBytes = 32 << 20
	// previewLen is the most characters of the text kept for the queue.
	previewLen = 300
)

// ReserveSendMarks counts n recipients that are not on the allowlist
// against the account's cap. The returned function must be called once
// the outcome is known: with false the marks are given back. When the cap
// would be exceeded, nothing is counted and the error is Throttled.
func (s *Service) ReserveSendMarks(ctx context.Context, acc *Access, accountID string, n int) (func(sent bool), error) {
	g, err := acc.grant(accountID)
	if err != nil {
		return nil, err
	}
	if !g.Send {
		return nil, coded(Forbidden, "right_missing", "this program may not {right} in {mailbox}", "right", "send mail", "mailbox", g.Address)
	}
	if n <= 0 {
		return func(bool) {}, nil
	}
	now := s.now()
	ok, err := s.store.ReserveMarks(ctx, accountID, n, SendCap, now.Add(-SendWindow), now)
	if err != nil {
		return nil, storeError(err)
	}
	if !ok {
		return nil, coded(Throttled, "send_cap_reached",
			"programs may send this account's mail to at most {max} recipients outside its allowlist in 24 hours, and this message would go beyond that; nothing was sent",
			"max", strconv.Itoa(SendCap))
	}
	return func(sent bool) {
		if sent {
			return
		}
		if err := s.store.ReleaseMarks(context.WithoutCancel(ctx), accountID, n, now); err != nil {
			slog.Error("could not give back send counts", "err", err)
		}
	}, nil
}

// grant returns the account with the id in the access's space.
func (a *Access) grant(accountID string) (*AccountGrant, error) {
	for i := range a.Accounts {
		if a.Accounts[i].AccountID == accountID {
			return &a.Accounts[i], nil
		}
	}
	return nil, errAccountNotFound
}

// PendingMessage is a message for the queue: the envelope, the complete
// message and what a person sees before deciding.
type PendingMessage struct {
	From    string
	Rcpt    []string
	Message []byte
	Summary PendingSummary
}

// PendingSummary is what the queue shows of a message.
type PendingSummary struct {
	From    string   `json:"from"`
	To      []string `json:"to"`
	Cc      []string `json:"cc"`
	Subject string   `json:"subject"`
	// Preview is the start of the text.
	Preview string `json:"preview"`
}

// sealedEnvelope is what is sealed of a pending send.
type sealedEnvelope struct {
	From    string   `json:"from"`
	Rcpt    []string `json:"rcpt"`
	Message []byte   `json:"message"`
}

// QueuedSend is what a program learns about a queued message.
type QueuedSend struct {
	ID        string
	ExpiresAt time.Time
}

// QueuePending puts a message from an account of the access's space into
// the queue, sealed, for a person to send or discard.
func (s *Service) QueuePending(ctx context.Context, acc *Access, accountID string, m PendingMessage) (QueuedSend, error) {
	g, err := acc.grant(accountID)
	if err != nil {
		return QueuedSend{}, err
	}
	if !g.Send {
		return QueuedSend{}, coded(Forbidden, "right_missing", "this program may not {right} in {mailbox}", "right", "send mail", "mailbox", g.Address)
	}
	if len(m.Message) > maxPendingBytes {
		return QueuedSend{}, coded(TooLarge, "message_too_large", "the message is too large")
	}
	if m.From == "" || len(m.Rcpt) == 0 {
		return QueuedSend{}, coded(Invalid, "envelope_invalid", "a message needs a sender and at least one recipient")
	}
	ub, err := s.userBox(ctx, acc.UserID)
	if err != nil {
		return QueuedSend{}, err
	}
	sum := m.Summary
	sum.Preview = cut(sum.Preview, previewLen)
	sum.Subject = cut(sum.Subject, 1000)
	if sum.To == nil {
		sum.To = []string{}
	}
	if sum.Cc == nil {
		sum.Cc = []string{}
	}
	env, err := json.Marshal(sealedEnvelope{From: m.From, Rcpt: m.Rcpt, Message: m.Message})
	if err != nil {
		return QueuedSend{}, newError(Internal, err)
	}
	summary, err := json.Marshal(sum)
	if err != nil {
		return QueuedSend{}, newError(Internal, err)
	}
	id := store.NewID()
	sealedEnv, err := ub.SealPending(id, env)
	if err != nil {
		return QueuedSend{}, newError(Internal, err)
	}
	sealedSum, err := ub.SealPending(id, summary)
	if err != nil {
		return QueuedSend{}, newError(Internal, err)
	}
	p, err := s.store.CreatePending(ctx, store.PendingSend{ID: id, UserID: acc.UserID, SpaceID: acc.Space.ID, AccountID: accountID,
		AccessID: acc.AccessID, ExpiresAt: s.now().Add(PendingTTL), Sealed: sealedEnv, Summary: sealedSum})
	if err != nil {
		return QueuedSend{}, storeError(err)
	}
	s.recordFor(ctx, acc.UserID, acc.AccessName, "pending.queue", g.Address, fmt.Sprintf("%d recipients", len(m.Rcpt)))
	return QueuedSend{ID: p.ID, ExpiresAt: p.ExpiresAt}, nil
}

// cut shortens v to at most n characters.
func cut(v string, n int) string {
	if utf8.RuneCountInString(v) <= n {
		return v
	}
	r := []rune(v)
	return strings.TrimSpace(string(r[:n])) + "…"
}

// PendingView is a waiting message as the queue shows it.
type PendingView struct {
	ID        string    `json:"id"`
	SpaceID   string    `json:"space_id"`
	Space     string    `json:"space"`
	AccountID string    `json:"account_id"`
	Account   string    `json:"account"`
	From      string    `json:"from"`
	To        []string  `json:"to"`
	Cc        []string  `json:"cc"`
	Subject   string    `json:"subject"`
	Preview   string    `json:"preview"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// PendingSends lists the actor's waiting messages.
func (s *Service) PendingSends(ctx context.Context, a Actor) ([]PendingView, error) {
	if err := needUser(a); err != nil {
		return nil, err
	}
	list, err := s.store.PendingOfUser(ctx, a.UserID, s.now())
	if err != nil {
		return nil, storeError(err)
	}
	out := []PendingView{}
	if len(list) == 0 {
		return out, nil
	}
	ub, err := s.userBox(ctx, a.UserID)
	if err != nil {
		return nil, err
	}
	spaces, err := s.store.SpacesOfUser(ctx, a.UserID)
	if err != nil {
		return nil, storeError(err)
	}
	spaceName := map[string]string{}
	for _, sp := range spaces {
		spaceName[sp.ID] = sp.Name
	}
	var ids []string
	for _, p := range list {
		ids = append(ids, p.AccountID)
	}
	accounts, err := s.store.Accounts(ctx, ids...)
	if err != nil {
		return nil, storeError(err)
	}
	for _, p := range list {
		v := PendingView{ID: p.ID, SpaceID: p.SpaceID, Space: spaceName[p.SpaceID], AccountID: p.AccountID,
			Account: accounts[p.AccountID].Address, To: []string{}, Cc: []string{}, CreatedAt: p.CreatedAt, ExpiresAt: p.ExpiresAt}
		raw, err := ub.OpenPending(p.ID, p.Summary)
		var sum PendingSummary
		if err == nil {
			err = json.Unmarshal(raw, &sum)
		}
		if err != nil {
			slog.Warn("a waiting message could not be opened", "err", err)
			v.Subject = "(this message could not be opened)"
		} else {
			v.From, v.Subject, v.Preview = sum.From, sum.Subject, sum.Preview
			if sum.To != nil {
				v.To = sum.To
			}
			if sum.Cc != nil {
				v.Cc = sum.Cc
			}
		}
		out = append(out, v)
	}
	return out, nil
}

var errPendingNotFound = coded(NotFound, "pending_not_found", "message not found; it may have been sent, discarded or expired")

// takePending removes a waiting message of the actor that has not expired.
func (s *Service) takePending(ctx context.Context, a Actor, id string) (store.PendingSend, error) {
	if err := needUser(a); err != nil {
		return store.PendingSend{}, err
	}
	p, err := s.store.TakePending(ctx, a.UserID, id)
	if errors.Is(err, store.ErrNotFound) {
		return store.PendingSend{}, errPendingNotFound
	}
	if err != nil {
		return store.PendingSend{}, storeError(err)
	}
	if !s.now().Before(p.ExpiresAt) {
		return store.PendingSend{}, errPendingNotFound
	}
	return p, nil
}

// SendPending sends one of the actor's waiting messages through the
// Sender. If it fails the message goes back into the queue.
func (s *Service) SendPending(ctx context.Context, a Actor, id string) error {
	p, err := s.takePending(ctx, a, id)
	if err != nil {
		return err
	}
	putBack := func() {
		if _, err := s.store.CreatePending(context.WithoutCancel(ctx), p); err != nil {
			slog.Error("could not put a message back into the queue", "err", err)
		}
	}
	snd := s.getSender()
	if snd == nil {
		putBack()
		return coded(Unavailable, "sending_unavailable", "sending is not available on this server")
	}
	ub, err := s.userBox(ctx, a.UserID)
	if err != nil {
		putBack()
		return err
	}
	raw, err := ub.OpenPending(p.ID, p.Sealed)
	var env sealedEnvelope
	if err == nil {
		err = json.Unmarshal(raw, &env)
	}
	if err != nil {
		// It can never be sent; keeping it would only fail again.
		slog.Error("a waiting message could not be opened and was dropped", "err", err)
		return coded(Internal, "pending_unreadable", "this message could not be opened and was removed")
	}
	if err := snd.SendPending(ctx, p.AccountID, env.From, env.Rcpt, env.Message); err != nil {
		// The error may carry the mail server's words; they go to the log
		// only.
		slog.Warn("sending a waiting message failed", "err", err)
		putBack()
		return coded(Unavailable, "send_failed", "the mail server did not take the message; it is still waiting, try again later")
	}
	acc, _ := s.store.Account(ctx, p.AccountID)
	s.record(ctx, a, "pending.send", acc.Address, fmt.Sprintf("%d recipients", len(env.Rcpt)))
	return nil
}

// DiscardPending drops one of the actor's waiting messages.
func (s *Service) DiscardPending(ctx context.Context, a Actor, id string) error {
	p, err := s.takePending(ctx, a, id)
	if err != nil {
		return err
	}
	acc, _ := s.store.Account(ctx, p.AccountID)
	s.record(ctx, a, "pending.discard", acc.Address, "")
	return nil
}

// SweepPending removes expired waiting messages and returns how many.
func (s *Service) SweepPending(ctx context.Context) (int, error) {
	n, err := s.store.DeleteExpiredPending(ctx, s.now())
	if err != nil {
		return 0, storeError(err)
	}
	return n, nil
}
