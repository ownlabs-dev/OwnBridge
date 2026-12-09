package mail

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"time"

	goimap "github.com/emersion/go-imap/v2"

	"github.com/ownlabs-dev/ownbridge/internal/compose"
	"github.com/ownlabs-dev/ownbridge/internal/mail/mailid"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/smtp"
)

// Sent-copy modes of an account.
const (
	SentCopyAuto = "auto"
	SentCopyOn   = "on"
	SentCopyOff  = "off"
)

// savesSent are submission servers known to put a copy of every message
// they send into the Sent folder themselves, so OwnBridge does not append
// a second one in SentCopyAuto. This is a heuristic from the providers'
// documented behaviour; an account where it is wrong sets SentCopy to
// "on" or "off".
var savesSent = map[string]bool{
	"smtp.gmail.com":        true,
	"smtp.googlemail.com":   true,
	"smtp.office365.com":    true,
	"smtp-mail.outlook.com": true,
}

// afterSendTimeout bounds the tidying up after a message went out (sent
// copy, draft, flags); it runs even when the caller's context ends.
const afterSendTimeout = 30 * time.Second

// SendRequest is a message to send.
type SendRequest struct {
	Draft       compose.Draft
	Attachments []compose.OutAttachment
	// From is the sender address; "" means Draft.From, and when that is
	// empty too, the account's address. It must be the account's address
	// or one of its identities.
	From string
}

// Prepared is a message built for sending: the envelope and the bytes.
// The caller checks the recipients (rights, allowlist, confirmation)
// between Prepare and Deliver.
type Prepared struct {
	From      string
	Rcpt      []string // To, Cc and Bcc, lowercased, without repeats
	Msg       []byte   // without a Bcc header
	MessageID string   // without angle brackets
}

// DeliverOpts say what Deliver does besides sending.
type DeliverOpts struct {
	// DraftID names a draft the message is sent from; it is removed once
	// the message is sent.
	DraftID string
	// Answered and Forwarded name a message that is marked answered or
	// $Forwarded once sent.
	Answered, Forwarded string
	// NoChanges: send only; leave the draft and the flags as they are (a
	// program not allowed to organise mail). The warning says so.
	NoChanges bool
}

// Sent is a message that went out.
type Sent struct {
	MessageID string
	// SentID is the id of the copy in the sent folder ("" when there is
	// none; Warning says why when one was wanted).
	SentID  string
	Warning string
}

// SendError is a refusal of the submission server or a failure to reach
// it; nothing was sent. Msg is cleaned and may be shown.
type SendError struct {
	Msg       string
	Temporary bool   // trying again later may work
	Code      int    // SMTP reply code, 0 when there was none
	Reason    string // stable remote.Code* value
	Err       *smtp.SendError
}

func (e *SendError) Error() string { return e.Err.Error() }

func (e *SendError) Unwrap() error { return e.Err }

// Prepare builds the message of req for sending from account a. Nothing
// is sent and no connection is made.
func (s *Service) Prepare(ctx context.Context, a *Account, req SendRequest) (Prepared, error) {
	from := req.From
	if from == "" {
		from = req.Draft.From
	}
	addr, name, err := a.sender(from)
	if err != nil {
		return Prepared{}, err
	}
	d := req.Draft
	d.From = addr
	msg, rcpt, mid, err := compose.Build(d, req.Attachments, compose.Options{
		MessageIDDomain: domainOf(addr), Date: s.now(), FromName: name,
	})
	if err != nil {
		return Prepared{}, composeErr(err)
	}
	return Prepared{From: addr, Rcpt: rcpt, Msg: msg, MessageID: mid}, nil
}

// checkOwnID checks an id of opts before sending: one of this account.
func (a *Account) checkOwnID(what, s string) error {
	if s == "" {
		return nil
	}
	id, err := mailid.Parse(s)
	if err != nil {
		return invalid("%s: %s", what, err.Error())
	}
	if id.Account != a.accountAddr() {
		return invalid("%s must name a message of the account the message is sent from", what)
	}
	return nil
}

// Deliver sends a prepared message over the account's SMTP submission,
// then keeps a copy in the sent folder (Account.SentCopy: "on", "off", or
// "auto": unless the provider is known to keep one itself), removes the
// draft and marks the original answered or forwarded. Once the message
// went out, every failure is a Warning, never an error (or the caller
// would send it again). Errors before are *SendError, *InvalidError or the
// failure to open the SMTP password.
func (s *Service) Deliver(ctx context.Context, a *Account, p Prepared, opts DeliverOpts) (Sent, error) {
	if len(p.Rcpt) == 0 || len(p.Msg) == 0 || p.From == "" {
		return Sent{}, invalid("name at least one recipient in to, cc or bcc")
	}
	for _, c := range []struct{ what, id string }{{"draft_id", opts.DraftID}, {"the answered message", opts.Answered}, {"the forwarded message", opts.Forwarded}} {
		if err := a.checkOwnID(c.what, c.id); err != nil {
			return Sent{}, err
		}
	}
	if a.SMTP == nil {
		return Sent{}, errors.New("mail: account without SMTP settings")
	}
	creds, err := a.SMTP(ctx)
	if err != nil {
		return Sent{}, err
	}
	host := remote.NormalizeHost(creds.Host)
	if err := smtp.Send(ctx, s.SMTPGuard, creds, p.From, p.Rcpt, bytes.NewReader(p.Msg)); err != nil {
		var se *smtp.SendError
		if errors.As(err, &se) {
			return Sent{}, &SendError{Msg: se.Msg, Temporary: se.Temporary, Code: se.Code, Reason: se.Reason, Err: se}
		}
		return Sent{}, err
	}

	out := Sent{MessageID: p.MessageID}
	var warnings []string
	warn := func(w string) { warnings = append(warnings, w) }
	copySent := wantSentCopy(a.SentCopy, host)
	changes := !opts.NoChanges && (opts.DraftID != "" || opts.Answered != "" || opts.Forwarded != "")
	switch {
	case opts.NoChanges && opts.DraftID != "":
		warn("the draft was kept: this program may not organise mail")
	case opts.NoChanges && (opts.Answered != "" || opts.Forwarded != ""):
		warn("the original was not marked as answered or forwarded: this program may not organise mail")
	}
	if copySent || changes {
		actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), afterSendTimeout)
		defer cancel()
		err := s.with(actx, a, func(x *session) error {
			if copySent {
				out.SentID = x.keepSent(actx, p, warn)
			}
			if !changes {
				return nil
			}
			if opts.DraftID != "" {
				if err := x.removeDraft(actx, opts.DraftID); err != nil {
					warn("the draft could not be removed; delete it with delete_draft")
				}
			}
			if opts.Answered != "" {
				if err := x.flagOne(actx, opts.Answered, goimap.FlagAnswered); err != nil {
					warn("the original could not be marked as answered")
				}
			}
			if opts.Forwarded != "" {
				if err := x.flagOne(actx, opts.Forwarded, goimap.Flag("$Forwarded")); err != nil {
					warn("the original could not be marked as forwarded")
				}
			}
			return nil
		})
		if err != nil {
			warn("the message was sent, but the mail server could not be reached afterwards to keep a copy and tidy up")
		}
	}
	out.Warning = strings.Join(warnings, "; ")
	return out, nil
}

// wantSentCopy decides whether Deliver appends a copy to the sent folder.
func wantSentCopy(mode, smtpHost string) bool {
	switch mode {
	case SentCopyOn:
		return true
	case SentCopyOff:
		return false
	}
	return !savesSent[remote.NormalizeHost(smtpHost)]
}

// keepSent appends the sent message, read, to the sent folder and
// returns its id ("" with a warning when that fails).
func (x *session) keepSent(ctx context.Context, p Prepared, warn func(string)) string {
	fl, err := x.list(ctx)
	if err != nil {
		warn("the message was sent, but its copy could not be stored in the sent folder")
		return ""
	}
	sent, ok := fl.role(RoleSent)
	if !ok {
		warn("the message was sent, but there is no sent folder for a copy")
		return ""
	}
	id, err := x.appendMsg(sent, p.Msg, []goimap.Flag{goimap.FlagSeen}, p.MessageID)
	if err != nil {
		warn("the message was sent, but its copy could not be stored in the sent folder")
		return ""
	}
	return id
}

// removeDraft removes the draft a message was sent from.
func (x *session) removeDraft(ctx context.Context, id string) error {
	mid, f, err := x.locate(ctx, id)
	if err != nil {
		return err
	}
	if f.role != RoleDrafts {
		return invalid("not a draft")
	}
	return x.removeOne(f, mid)
}

// flagOne adds flag to one message.
func (x *session) flagOne(ctx context.Context, id string, flag goimap.Flag) error {
	mid, _, err := x.locate(ctx, id)
	if err != nil {
		return err
	}
	x.conn.AllowControl()
	return x.fail(x.c.Store(goimap.UIDSetNum(goimap.UID(mid.UID)), &goimap.StoreFlags{
		Op: goimap.StoreFlagsAdd, Silent: true, Flags: []goimap.Flag{flag},
	}, nil).Close())
}
