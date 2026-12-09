package jmapdriver

import (
	"bytes"
	"context"
	"errors"

	"github.com/ownlabs-dev/ownbridge/internal/compose"
	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/msgtext"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/jmap"
)

// store uploads msg and imports it into the mailbox with keywords; it
// returns the new Email's id.
func (x *session) store(ctx context.Context, msg []byte, mailbox string, keywords []string) (string, error) {
	im, err := x.c.ImportRawEmail(ctx, x.acct, msg, []string{mailbox}, keywords)
	if err != nil {
		return "", mapErr(err)
	}
	if !validJMAPID(im.ID) {
		return "", mail.Unavailable(remote.Fail(remote.CodeProtocol, "the server named the stored message with an id that is not valid"))
	}
	return im.ID, nil
}

// destroyOne removes one Email for good (ErrNotFound when it is gone).
func (x *session) destroyOne(ctx context.Context, eid string) error {
	r, err := x.c.DestroyEmails(ctx, x.acct, []string{eid})
	return oneErr(r, err)
}

// SaveDraft stores a draft in the account's drafts folder ($draft, $seen)
// and returns its id. With replaceID (an earlier draft in the drafts
// folder) that one is removed once the new one is stored; if only that
// removal fails, the new id comes with a *DraftKept error.
func (s *Service) SaveDraft(ctx context.Context, a *mail.Account, d compose.Draft, replaceID string) (string, error) {
	var newID string
	err := s.with(ctx, a, func(x *session) error {
		bl, err := x.list(ctx)
		if err != nil {
			return err
		}
		drafts, ok := bl.role(mail.RoleDrafts)
		if !ok {
			return invalid("the account has no drafts folder")
		}
		old := ""
		if replaceID != "" {
			addr, eid, err := ParseID(replaceID)
			if err != nil {
				return &mail.InvalidError{Msg: err.Error()}
			}
			if addr != a.Addr() {
				return invalid("draft_id must be a draft in the drafts folder of the same account")
			}
			es, err := x.emails(ctx, []string{eid}, []string{"id", "mailboxIds"})
			if err != nil {
				return err
			}
			if e, ok := es[eid]; ok && !e.MailboxIDs[drafts.id] {
				return invalid("draft_id must be a draft in the drafts folder of the same account")
			}
			old = eid
		}
		from, name, err := a.Sender(d.From)
		if err != nil {
			return err
		}
		d.From = from
		msg, _, _, err := compose.Build(d, nil, compose.Options{
			MessageIDDomain: mail.DomainOf(from), Date: s.now(), KeepBcc: true, DraftFlag: true, FromName: name,
		})
		if err != nil {
			return mail.ComposeErr(err)
		}
		eid, err := x.store(ctx, msg, drafts.id, []string{jmap.KeywordDraft, jmap.KeywordSeen})
		if err != nil {
			return err
		}
		newID = FormatID(a.Addr(), eid)
		if old != "" {
			if err := x.destroyOne(ctx, old); err != nil && !errors.Is(err, mail.ErrNotFound) {
				// The new draft is stored: say so rather than fail, or the
				// caller would save it again.
				return &mail.DraftKept{Old: replaceID, Err: err}
			}
		}
		return nil
	})
	var kept *mail.DraftKept
	if errors.As(err, &kept) {
		return newID, err
	}
	if err != nil {
		return "", err
	}
	return newID, nil
}

// draft reads a message that must be in the drafts folder.
func (x *session) draft(ctx context.Context, id string, props []string) (jmap.Email, error) {
	bl, err := x.list(ctx)
	if err != nil {
		return jmap.Email{}, err
	}
	e, err := x.one(ctx, id, append([]string{"mailboxIds"}, props...))
	if err != nil {
		return jmap.Email{}, err
	}
	if !bl.in(e.MailboxIDs, mail.RoleDrafts) {
		return jmap.Email{}, invalid("this message is not in the drafts folder; use delete_messages")
	}
	return e, nil
}

// DeleteDraft deletes a draft (a message in the drafts folder) for good.
func (s *Service) DeleteDraft(ctx context.Context, a *mail.Account, id string) error {
	return s.with(ctx, a, func(x *session) error {
		e, err := x.draft(ctx, id, []string{"id"})
		if err != nil {
			return err
		}
		return x.destroyOne(ctx, e.ID)
	})
}

// DraftContent reads a draft back for sending it: its recipients,
// subject, text and attachments (the HTML version is not kept).
func (s *Service) DraftContent(ctx context.Context, a *mail.Account, id string) (compose.Draft, []compose.OutAttachment, error) {
	var d compose.Draft
	var atts []compose.OutAttachment
	err := s.with(ctx, a, func(x *session) error {
		e, err := x.draft(ctx, id, []string{"id", "blobId", "size"})
		if errors.Is(err, mail.ErrNotFound) {
			return err
		} else if err != nil {
			var ie *mail.InvalidError
			if errors.As(err, &ie) {
				return invalid("draft_id must name a message in the drafts folder")
			}
			return err
		}
		raw, err := x.download(ctx, e, msgtext.MaxScanBytes)
		if errors.Is(err, mail.ErrTooLarge) {
			return invalid("the draft is too large to be sent from here")
		} else if err != nil {
			return err
		}
		p, err := msgtext.Parse(bytes.NewReader(raw), msgtext.Options{})
		if err != nil {
			return invalid("the draft could not be read")
		}
		list := func(as []mail.Address) []string {
			var out []string
			for _, a := range as {
				if a.Email == "" {
					continue
				}
				out = append(out, formatAddress(a))
			}
			return out
		}
		d = compose.Draft{To: list(p.To), Cc: list(p.Cc), Bcc: list(p.Bcc), ReplyTo: list(p.ReplyTo),
			Subject: p.Subject, Text: p.Text, References: p.References}
		if len(p.From) > 0 {
			d.From = p.From[0].Email
		}
		if len(p.InReplyTo) > 0 {
			d.InReplyTo = p.InReplyTo[0]
		}
		for _, at := range p.Attachments {
			if at.Inline {
				continue
			}
			ad, err := msgtext.ReadAttachment(bytes.NewReader(raw), at.Index)
			if err != nil {
				return invalid("an attachment of the draft could not be read")
			}
			atts = append(atts, compose.OutAttachment{Filename: ad.Filename, ContentType: ad.ContentType, Data: ad.Data})
		}
		return nil
	})
	if err != nil {
		return compose.Draft{}, nil, err
	}
	return d, atts, nil
}

// formatAddress is "Name <addr>" (the name quoted where needed) or addr.
func formatAddress(a mail.Address) string {
	if a.Name == "" {
		return a.Email
	}
	p, err := compose.ParseAddress(a.Email)
	if err != nil {
		return a.Email
	}
	p.Name = a.Name
	return p.String()
}

// Reply is a draft answering message id (compose.Reply): to its Reply-To
// or From, with replyAll the other recipients in Cc, never the account's
// own addresses.
func (s *Service) Reply(ctx context.Context, a *mail.Account, id string, replyAll bool) (compose.Draft, error) {
	var d compose.Draft
	err := s.with(ctx, a, func(x *session) error {
		e, err := x.one(ctx, id, []string{"id", "blobId", "size"})
		if err != nil {
			return err
		}
		raw, err := x.download(ctx, e, msgtext.MaxScanBytes)
		if errors.Is(err, mail.ErrTooLarge) {
			return invalid("the message is too large to be answered here")
		} else if err != nil {
			return err
		}
		d, err = compose.Reply(raw, replyAll, a.Self())
		return mail.ComposeErr(err)
	})
	return d, err
}

// Forward is a draft forwarding message id with the original attached as
// it is (compose.Forward); messages larger than compose.MaxForwardBytes
// are refused.
func (s *Service) Forward(ctx context.Context, a *mail.Account, id string) (compose.Draft, compose.OutAttachment, error) {
	var d compose.Draft
	var att compose.OutAttachment
	err := s.with(ctx, a, func(x *session) error {
		e, err := x.one(ctx, id, []string{"id", "blobId", "size"})
		if err != nil {
			return err
		}
		raw, err := x.download(ctx, e, compose.MaxForwardBytes)
		if errors.Is(err, mail.ErrTooLarge) {
			return invalid("the message is larger than %d MB and cannot be forwarded here", compose.MaxForwardBytes>>20)
		} else if err != nil {
			return err
		}
		d, att, err = compose.Forward(raw)
		return mail.ComposeErr(err)
	})
	return d, att, err
}
