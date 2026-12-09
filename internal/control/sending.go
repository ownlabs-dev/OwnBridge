package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/msgtext"
	"github.com/ownlabs-dev/ownbridge/internal/secrets"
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
//     PendingTTL. Queuing counts its recipients against the cap at once
//     (the marks stay with the message: given back when it is discarded or
//     dropped, aging out with it when it expires, since PendingTTL is
//     SendWindow). Sending it checks the space's rights as they are then,
//     not as they were when it was queued.

// Limits of sending.
const (
	SendCap    = 100
	SendWindow = 24 * time.Hour
	PendingTTL = 24 * time.Hour
	// maxPendingBytes bounds a queued message.
	maxPendingBytes = 32 << 20
	// pendingTextLimit is the most bytes of a queued message's text the
	// queue shows.
	pendingTextLimit = 20 << 10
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
	now := time.Unix(s.now().Unix(), 0).UTC()
	if err := s.reserveMarks(ctx, accountID, n, now); err != nil {
		return nil, err
	}
	return func(sent bool) {
		if !sent {
			s.releaseMarks(ctx, accountID, n, now)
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

// PendingMessage is a message for the queue: the envelope and the
// complete message, as it would be sent. What the queue shows is read from
// these, so the person sees what goes out.
type PendingMessage struct {
	From    string
	Rcpt    []string
	Message []byte
}

// PendingAddress is a sender or recipient as the queue shows it.
type PendingAddress struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// PendingAttachment is a file a queued message carries (a forwarded
// message among them).
type PendingAttachment struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// PendingSummary is what the queue shows of a message, read from the
// message itself: every envelope recipient once, in To, Cc or Bcc (Bcc:
// in the envelope, not in the header), the text up to pendingTextLimit
// bytes (TextCut when there is more), whether there is an HTML version,
// and the attachments.
type PendingSummary struct {
	From        PendingAddress      `json:"from"`
	To          []PendingAddress    `json:"to"`
	Cc          []PendingAddress    `json:"cc"`
	Bcc         []PendingAddress    `json:"bcc"`
	Subject     string              `json:"subject"`
	Text        string              `json:"text"`
	TextCut     bool                `json:"text_cut"`
	HasHTML     bool                `json:"has_html"`
	Attachments []PendingAttachment `json:"attachments"`
}

// summaryVersion marks summaries in the current form; older ones (from,
// to and cc as written by the program, a preview) are read again from the
// sealed message.
const summaryVersion = 2

type storedSummary struct {
	V int `json:"v"`
	PendingSummary
}

// summarize reads what the queue shows from the message that would be
// sent: from is the envelope sender, rcpt the envelope recipients.
func summarize(from string, rcpt []string, msg []byte) PendingSummary {
	m, _ := msgtext.Parse(bytes.NewReader(msg), msgtext.Options{TextLimit: pendingTextLimit})
	sum := PendingSummary{From: PendingAddress{Email: from}, To: []PendingAddress{}, Cc: []PendingAddress{}, Bcc: []PendingAddress{},
		Subject: m.Subject, Text: m.Text, TextCut: m.TextCut, HasHTML: m.HasHTML, Attachments: []PendingAttachment{}}
	for _, a := range m.From {
		if strings.EqualFold(a.Email, from) {
			sum.From.Name = a.Name
		}
	}
	names := map[string]string{}
	inTo, inCc := map[string]bool{}, map[string]bool{}
	for _, l := range []struct {
		list []msgtext.Address
		in   map[string]bool
	}{{m.To, inTo}, {m.Cc, inCc}} {
		for _, a := range l.list {
			e := strings.ToLower(a.Email)
			l.in[e] = true
			if names[e] == "" {
				names[e] = a.Name
			}
		}
	}
	for _, r := range rcpt {
		e := strings.ToLower(r)
		a := PendingAddress{Name: names[e], Email: e}
		switch {
		case inTo[e]:
			sum.To = append(sum.To, a)
		case inCc[e]:
			sum.Cc = append(sum.Cc, a)
		default:
			sum.Bcc = append(sum.Bcc, a)
		}
	}
	for _, a := range m.Attachments {
		sum.Attachments = append(sum.Attachments, PendingAttachment{Name: a.Filename, Size: a.Size})
	}
	return sum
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

// errRecipientsNotAllowed names (some of) the recipients g may not send to.
func errRecipientsNotAllowed(g *AccountGrant, refused []string) error {
	if len(refused) > 5 {
		refused = append(refused[:5:5], "…")
	}
	return coded(Forbidden, "recipients_not_allowed",
		"{mailbox} may send only to the addresses and domains on its allowlist, and these recipients are not on it: {recipients}; nothing was sent",
		"mailbox", g.Address, "recipients", strings.Join(refused, ", "))
}

func errSenderNotAllowed(g *AccountGrant, from string) error {
	return coded(Forbidden, "sender_not_allowed", "{address} is not an address of {mailbox}; nothing was sent", "address", from, "mailbox", g.Address)
}

// senderAllowed tells whether from is g's address or one of its identities.
func senderAllowed(g *AccountGrant, from string) bool {
	from = store.NormalizeEmail(from)
	if from == g.Address {
		return true
	}
	for _, id := range g.Identities {
		if id.Address == from {
			return true
		}
	}
	return false
}

// checkRecipients checks rcpt against g's send policy and returns how many
// are not on the allowlist (they count against the cap).
func checkRecipients(acc *Access, g *AccountGrant, rcpt []string) (int, error) {
	var refused []string
	outside := 0
	for _, r := range rcpt {
		switch {
		case !acc.RecipientAllowed(g, r):
			refused = append(refused, r)
		case !acc.OnAllowlist(g, r):
			outside++
		}
	}
	if len(refused) > 0 {
		return 0, errRecipientsNotAllowed(g, refused)
	}
	return outside, nil
}

// QueuePending puts a message from an account of the access's space into
// the queue, sealed, for a person to send or discard. It checks the sender
// and the recipients like sending does and counts the recipients not on
// the allowlist against the cap now; the marks stay with the message.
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
	if !senderAllowed(g, m.From) {
		return QueuedSend{}, errSenderNotAllowed(g, m.From)
	}
	outside, err := checkRecipients(acc, g, m.Rcpt)
	if err != nil {
		return QueuedSend{}, err
	}
	ub, err := s.userBox(ctx, acc.UserID)
	if err != nil {
		return QueuedSend{}, err
	}
	env, err := json.Marshal(sealedEnvelope{From: m.From, Rcpt: m.Rcpt, Message: m.Message})
	if err != nil {
		return QueuedSend{}, newError(Internal, err)
	}
	summary, err := json.Marshal(storedSummary{V: summaryVersion, PendingSummary: summarize(m.From, m.Rcpt, m.Message)})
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
	// The marks and the row share their time, so the marks can be found
	// again when the message is discarded.
	now := time.Unix(s.now().Unix(), 0).UTC()
	if err := s.reserveMarks(ctx, accountID, outside, now); err != nil {
		return QueuedSend{}, err
	}
	p, err := s.store.CreatePending(ctx, store.PendingSend{ID: id, UserID: acc.UserID, SpaceID: acc.Space.ID, AccountID: accountID,
		AccessID: acc.AccessID, CreatedAt: now, ExpiresAt: now.Add(PendingTTL), Sealed: sealedEnv, Summary: sealedSum, Marks: outside})
	if err != nil {
		s.releaseMarks(ctx, accountID, outside, now)
		return QueuedSend{}, storeError(err)
	}
	s.recordFor(ctx, acc.UserID, acc.AccessName, "pending.queue", g.Address, fmt.Sprintf("%d recipients", len(m.Rcpt)))
	return QueuedSend{ID: p.ID, ExpiresAt: p.ExpiresAt}, nil
}

var errSendCap = coded(Throttled, "send_cap_reached",
	"programs may send this account's mail to at most {max} recipients outside its allowlist in 24 hours, and this message would go beyond that; nothing was sent",
	"max", strconv.Itoa(SendCap))

// reserveMarks counts n recipients against the account's cap at now.
func (s *Service) reserveMarks(ctx context.Context, accountID string, n int, now time.Time) error {
	if n <= 0 {
		return nil
	}
	ok, err := s.store.ReserveMarks(ctx, accountID, n, SendCap, now.Add(-SendWindow), now)
	if err != nil {
		return storeError(err)
	}
	if !ok {
		return errSendCap
	}
	return nil
}

// releaseMarks gives back n marks made at at.
func (s *Service) releaseMarks(ctx context.Context, accountID string, n int, at time.Time) {
	if n <= 0 {
		return
	}
	if err := s.store.ReleaseMarks(context.WithoutCancel(ctx), accountID, n, at); err != nil {
		slog.Error("could not give back send counts", "err", err)
	}
}

// PendingView is a waiting message as the queue shows it (PendingSummary
// with where it waits).
type PendingView struct {
	ID        string `json:"id"`
	SpaceID   string `json:"space_id"`
	Space     string `json:"space"`
	AccountID string `json:"account_id"`
	Account   string `json:"account"`
	PendingSummary
	// Unreadable: the message could not be opened (sending it removes it).
	Unreadable bool      `json:"unreadable,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at"`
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
			Account: accounts[p.AccountID].Address, CreatedAt: p.CreatedAt, ExpiresAt: p.ExpiresAt}
		sum, err := s.pendingSummary(ub, p)
		if err != nil {
			slog.Warn("a waiting message could not be opened", "err", err)
			v.Unreadable = true
			sum = PendingSummary{Subject: "(this message could not be opened)"}
		}
		v.PendingSummary = sum
		for _, l := range []*[]PendingAddress{&v.To, &v.Cc, &v.Bcc} {
			if *l == nil {
				*l = []PendingAddress{}
			}
		}
		if v.Attachments == nil {
			v.Attachments = []PendingAttachment{}
		}
		out = append(out, v)
	}
	return out, nil
}

// pendingSummary opens what the queue shows of p; a summary of an older
// form is read again from the sealed message.
func (s *Service) pendingSummary(ub *secrets.UserBox, p store.PendingSend) (PendingSummary, error) {
	raw, err := ub.OpenPending(p.ID, p.Summary)
	if err == nil {
		var st storedSummary
		if json.Unmarshal(raw, &st) == nil && st.V == summaryVersion {
			return st.PendingSummary, nil
		}
	}
	raw, err = ub.OpenPending(p.ID, p.Sealed)
	if err != nil {
		return PendingSummary{}, err
	}
	var env sealedEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return PendingSummary{}, err
	}
	return summarize(env.From, env.Rcpt, env.Message), nil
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

// errPendingGone: what allowed the message is gone (the access that queued
// it, the space, or the account's place in it); the message is removed.
func errPendingGone(address string) error {
	return coded(Forbidden, "pending_not_allowed_any_more",
		"the program that queued this message may no longer send from {mailbox} in this space; the message was removed and nothing was sent",
		"mailbox", address)
}

// currentGrant is what the access that queued p may do in p's account
// now. gone reports that the access, the space or the account's place in
// it is gone, so the message can never be sent.
func (s *Service) currentGrant(ctx context.Context, p store.PendingSend) (g *AccountGrant, gone bool, err error) {
	acc, err := s.store.Account(ctx, p.AccountID)
	if errors.Is(err, store.ErrNotFound) || err == nil && acc.UserID != p.UserID {
		// Deleted with its account (its rows go with it).
		return nil, true, errPendingNotFound
	}
	if err != nil {
		return nil, false, storeError(err)
	}
	ac, err := s.store.Access(ctx, p.AccessID)
	if errors.Is(err, store.ErrNotFound) || err == nil && (ac.UserID != p.UserID || ac.SpaceID != p.SpaceID || expired(ac, s.now())) {
		return nil, true, errPendingGone(acc.Address)
	}
	if err != nil {
		return nil, false, storeError(err)
	}
	sp, err := s.store.Space(ctx, p.SpaceID)
	if errors.Is(err, store.ErrNotFound) || err == nil && sp.UserID != p.UserID {
		return nil, true, errPendingGone(acc.Address)
	}
	if err != nil {
		return nil, false, storeError(err)
	}
	members, err := s.store.SpaceAccounts(ctx, sp.ID)
	if err != nil {
		return nil, false, storeError(err)
	}
	for _, m := range members[sp.ID] {
		if m.AccountID == acc.ID {
			grant := grantOf(acc, m, ac)
			return &grant, false, nil
		}
	}
	return nil, true, errPendingGone(acc.Address)
}

// SendPending sends one of the actor's waiting messages through the
// Sender, if the space still allows it: the access that queued it, the
// space and the account's place in it still exist (else the message is
// removed), the access may still send from the account, the sender is
// still one of its addresses, every recipient is still allowed and the cap
// holds. If it is refused for a right or fails, the message goes back
// into the queue.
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
	g, gone, err := s.currentGrant(ctx, p)
	if err != nil {
		if gone {
			s.releaseMarks(ctx, p.AccountID, p.Marks, p.CreatedAt)
		} else {
			putBack()
		}
		return err
	}
	if !g.Send {
		putBack()
		return coded(Forbidden, "right_missing", "this program may not {right} in {mailbox}", "right", "send mail", "mailbox", g.Address)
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
		s.releaseMarks(ctx, p.AccountID, p.Marks, p.CreatedAt)
		return coded(Internal, "pending_unreadable", "this message could not be opened and was removed")
	}
	if !senderAllowed(g, env.From) {
		putBack()
		return errSenderNotAllowed(g, env.From)
	}
	access := &Access{UserID: p.UserID, AccessID: p.AccessID}
	outside, err := checkRecipients(access, g, env.Rcpt)
	if err != nil {
		putBack()
		return err
	}
	// The allowlist may have changed: count what is outside it now.
	more := outside - p.Marks
	now := time.Unix(s.now().Unix(), 0).UTC()
	if err := s.reserveMarks(ctx, p.AccountID, more, now); err != nil {
		putBack()
		return err
	}
	if err := snd.SendPending(ctx, p.AccountID, env.From, env.Rcpt, env.Message); err != nil {
		// The error may carry the mail server's words; they go to the log
		// only.
		slog.Warn("sending a waiting message failed", "err", err)
		s.releaseMarks(ctx, p.AccountID, more, now)
		putBack()
		return coded(Unavailable, "send_failed", "the mail server did not take the message; it is still waiting, try again later")
	}
	s.releaseMarks(ctx, p.AccountID, -more, p.CreatedAt)
	s.record(ctx, a, "pending.send", g.Address, fmt.Sprintf("%d recipients", len(env.Rcpt)))
	return nil
}

// DiscardPending drops one of the actor's waiting messages and gives back
// its send marks.
func (s *Service) DiscardPending(ctx context.Context, a Actor, id string) error {
	p, err := s.takePending(ctx, a, id)
	if err != nil {
		return err
	}
	s.releaseMarks(ctx, p.AccountID, p.Marks, p.CreatedAt)
	acc, _ := s.store.Account(ctx, p.AccountID)
	s.record(ctx, a, "pending.discard", acc.Address, "")
	return nil
}

// SweepPending removes expired waiting messages and returns how many. Their
// send marks need no giving back: made when the message was queued, they
// leave the rolling window (SendWindow) when it expires (PendingTTL).
func (s *Service) SweepPending(ctx context.Context) (int, error) {
	n, err := s.store.DeleteExpiredPending(ctx, s.now())
	if err != nil {
		return 0, storeError(err)
	}
	return n, nil
}
