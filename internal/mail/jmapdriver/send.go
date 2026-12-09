package jmapdriver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/jmap"
)

// identityFor is the server's identity for sending as from: one with
// that address, else one for the whole domain ("*@domain"). ok is false
// when there is none; hasAny is whether the server has identities at all.
func identityFor(ids []jmap.Identity, from string) (id jmap.Identity, ok, hasAny bool) {
	from = strings.ToLower(from)
	var wildcard *jmap.Identity
	for i := range ids {
		e := strings.ToLower(strings.TrimSpace(ids[i].Email))
		if ids[i].ID == "" {
			continue
		}
		hasAny = true
		if e == from {
			return ids[i], true, true
		}
		if strings.HasPrefix(e, "*@") && strings.HasSuffix(from, e[1:]) && wildcard == nil {
			wildcard = &ids[i]
		}
	}
	if wildcard != nil {
		return *wildcard, true, true
	}
	return jmap.Identity{}, false, hasAny
}

// Prepare builds the message of req for sending from account a
// (mail.Prepare). When the server says which sender addresses it allows
// (Capabilities.SenderIdentities), the sender must be one of them; a
// server without any identity yet gets one when the message is sent.
func (s *Service) Prepare(ctx context.Context, a *mail.Account, req mail.SendRequest) (mail.Prepared, error) {
	p, err := mail.Prepare(a, req, s.now())
	if err != nil || !a.Caps.SenderIdentities {
		return p, err
	}
	err = s.with(ctx, a, func(x *session) error {
		ids, err := x.c.Identities(ctx, x.acct)
		if err != nil {
			return mapErr(err)
		}
		if _, ok, hasAny := identityFor(ids, p.From); !ok && hasAny {
			return invalid("the mail server does not allow sending as %s from this account", p.From)
		}
		return nil
	})
	if err != nil {
		return mail.Prepared{}, err
	}
	return p, nil
}

// checkOwnID checks an id of opts before sending: one of this account.
func checkOwnID(a *mail.Account, what, s string) error {
	if s == "" {
		return nil
	}
	addr, _, err := ParseID(s)
	if err != nil {
		return invalid("%s: %s", what, err.Error())
	}
	if addr != a.Addr() {
		return invalid("%s must name a message of the account the message is sent from", what)
	}
	return nil
}

// sendErr turns a failure before the message went out into a
// *mail.SendError (or returns it as it is when it is the caller's).
func sendErr(err error) error {
	var ie *mail.InvalidError
	var se *jmap.SetError
	var re *remote.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ie), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.As(err, &se):
		e := &mail.SendError{Msg: "the mail server refused the message", Reason: remote.CodeProtocol, Err: se}
		switch se.Type {
		case jmap.SetForbiddenFrom, jmap.SetForbiddenMailFrom:
			e.Msg = "the mail server does not allow sending from this address"
		case jmap.SetForbiddenToSend, jmap.SetForbidden:
			e.Msg = "the mail server does not allow this account to send"
		case jmap.SetInvalidRecipients, jmap.SetNoRecipients, jmap.SetTooManyRecipients:
			e.Msg = "the mail server refused the recipients"
		case jmap.SetTooLarge:
			e.Msg = "the message is too large for the mail server"
		case jmap.SetRateLimit:
			e.Msg, e.Temporary = "the mail server takes no more messages for now", true
		case jmap.SetOverQuota:
			e.Msg = "the mailbox is full"
		}
		return e
	case errors.Is(err, mail.ErrTooLarge):
		return &mail.SendError{Msg: "the message is too large for the mail server", Reason: remote.CodeTooLarge, Err: err}
	case errors.Is(err, mail.ErrOverQuota):
		return &mail.SendError{Msg: "the mailbox is full", Reason: remote.CodeProtocol, Err: err}
	case errors.As(err, &re):
		e := &mail.SendError{Msg: "the mail server could not be reached", Temporary: true, Reason: re.Code, Err: err}
		if re.Code == remote.CodeAuth {
			e.Msg, e.Temporary = "the mail server refused the sign-in", false
		}
		return e
	case errors.Is(err, mail.ErrUnavailable):
		return &mail.SendError{Msg: "the mail server could not be reached", Temporary: true, Reason: remote.CodeConnect, Err: err}
	}
	var srv *mail.ServerError
	if errors.As(err, &srv) || errors.Is(err, mail.ErrForbidden) {
		return &mail.SendError{Msg: "the mail server refused the message", Reason: remote.CodeProtocol, Err: err}
	}
	return err
}

// identity finds the identity to send as from, creating one for the
// address when the server has none at all (as a fresh Stalwart account).
func (x *session) identity(ctx context.Context, from, name string) (string, error) {
	ids, err := x.c.Identities(ctx, x.acct)
	if err != nil {
		return "", err
	}
	id, ok, hasAny := identityFor(ids, from)
	if ok {
		return id.ID, nil
	}
	if hasAny {
		return "", &jmap.SetError{Type: jmap.SetForbiddenFrom}
	}
	resp, err := x.c.Do(ctx, []string{jmap.CapMail, jmap.CapSubmission}, jmap.Invocation{Name: "Identity/set", Args: map[string]any{
		"accountId": x.acct,
		"create":    map[string]any{"i": map[string]any{"email": from, "name": name}},
	}, ID: "0"})
	if err != nil {
		return "", err
	}
	m, err := resp.Get("0", "Identity/set")
	if err != nil {
		return "", err
	}
	var ans struct {
		Created    map[string]json.RawMessage `json:"created"`
		NotCreated map[string]*jmap.SetError  `json:"notCreated"`
	}
	if err := m.Decode(&ans); err != nil {
		return "", err
	}
	var created struct {
		ID string `json:"id"`
	}
	if raw, ok := ans.Created["i"]; ok && json.Unmarshal(raw, &created) == nil && created.ID != "" {
		return created.ID, nil
	}
	return "", &jmap.SetError{Type: jmap.SetForbiddenFrom}
}

// Deliver sends a prepared message: it is stored in the drafts folder
// (or, without one, the sent folder) and submitted with the checked
// envelope (EmailSubmission/set); on success the server moves it to the
// sent folder and drops $draft, so it is the sent copy (SentID). Then the
// draft it was sent from is removed and the original marked $answered or
// $forwarded. Once the message went out, every failure is a Warning,
// never an error. Errors before are *SendError or *InvalidError.
func (s *Service) Deliver(ctx context.Context, a *mail.Account, p mail.Prepared, opts mail.DeliverOpts) (mail.Sent, error) {
	if len(p.Rcpt) == 0 || len(p.Msg) == 0 || p.From == "" {
		return mail.Sent{}, invalid("name at least one recipient in to, cc or bcc")
	}
	for _, c := range []struct{ what, id string }{{"draft_id", opts.DraftID}, {"the answered message", opts.Answered}, {"the forwarded message", opts.Forwarded}} {
		if err := checkOwnID(a, c.what, c.id); err != nil {
			return mail.Sent{}, err
		}
	}
	out := mail.Sent{MessageID: p.MessageID}
	var warnings []string
	warn := func(w string) { warnings = append(warnings, w) }
	sentOK := false
	err := s.with(ctx, a, func(x *session) error {
		bl, err := x.list(ctx)
		if err != nil {
			return err
		}
		sent, hasSent := bl.role(mail.RoleSent)
		drafts, hasDrafts := bl.role(mail.RoleDrafts)
		var box string
		keywords := []string{jmap.KeywordSeen}
		switch {
		case hasDrafts:
			box = drafts.id
			keywords = append(keywords, jmap.KeywordDraft)
		case hasSent:
			box = sent.id
		default:
			return invalid("the account has neither a drafts nor a sent folder to send from")
		}
		_, name, _ := a.Sender(p.From)
		identity, err := x.identity(ctx, p.From, name)
		if err != nil {
			return err
		}
		eid, err := x.store(ctx, p.Msg, box, keywords)
		if err != nil {
			return err
		}
		rcpt := make([]jmap.Address, 0, len(p.Rcpt))
		for _, r := range p.Rcpt {
			rcpt = append(rcpt, jmap.Address{Email: r})
		}
		sub := jmap.Submission{IdentityID: identity, EmailID: eid,
			Envelope: &jmap.Envelope{MailFrom: jmap.Address{Email: p.From}, RcptTo: rcpt}}
		if hasDrafts && hasSent {
			sub.SentMailboxID = sent.id
		}
		_, err = x.c.Submit(ctx, x.acct, sub)
		var notMoved *jmap.SentButNotMoved
		switch {
		case errors.As(err, &notMoved):
			sentOK = true
			warn("the message was sent, but it could not be moved to the sent folder; it is in the drafts folder")
			out.SentID = FormatID(a.Addr(), eid)
		case err != nil:
			// Not sent: the stored message goes again.
			cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), tidyTimeout)
			defer cancel()
			_ = x.destroyOne(cctx, eid)
			return err
		default:
			sentOK = true
			if hasSent {
				out.SentID = FormatID(a.Addr(), eid)
			}
		}
		x.afterSend(ctx, eid, opts, &out, warn)
		return nil
	})
	if err != nil && !sentOK {
		return mail.Sent{}, sendErr(err)
	}
	if err != nil {
		warn("the message was sent, but the mail server could not be reached afterwards to tidy up")
	}
	out.Warning = strings.Join(warnings, "; ")
	return out, nil
}

// afterSend tidies up once the message went out (its own time limit, also
// when the caller gave up): the sent copy when the account keeps none,
// the draft, and the original's keyword.
func (x *session) afterSend(ctx context.Context, eid string, opts mail.DeliverOpts, out *mail.Sent, warn func(string)) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), tidyTimeout)
	defer cancel()
	if x.a.SentCopy == mail.SentCopyOff && out.SentID != "" {
		if err := x.destroyOne(ctx, eid); err == nil {
			out.SentID = ""
		}
	}
	switch {
	case opts.NoChanges && opts.DraftID != "":
		warn("the draft was kept: this program may not organise mail")
	case opts.NoChanges && (opts.Answered != "" || opts.Forwarded != ""):
		warn("the original was not marked as answered or forwarded: this program may not organise mail")
	}
	if opts.NoChanges {
		return
	}
	if opts.DraftID != "" {
		if e, err := x.draft(ctx, opts.DraftID, []string{"id"}); err != nil || x.destroyOne(ctx, e.ID) != nil {
			warn("the draft could not be removed; delete it with delete_draft")
		}
	}
	for _, m := range []struct{ id, keyword, failed string }{
		{opts.Answered, jmap.KeywordAnswered, "the original could not be marked as answered"},
		{opts.Forwarded, jmap.KeywordForwarded, "the original could not be marked as forwarded"},
	} {
		if m.id == "" {
			continue
		}
		eid, err := x.own(m.id)
		if err == nil {
			r, serr := x.c.SetKeyword(ctx, x.acct, []string{eid}, m.keyword, true)
			err = oneErr(r, serr)
		}
		if err != nil {
			warn(m.failed)
		}
	}
}
