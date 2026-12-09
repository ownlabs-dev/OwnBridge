package mail

import (
	"bytes"
	"context"
	"errors"
	"strings"

	goimap "github.com/emersion/go-imap/v2"

	"github.com/ownlabs-dev/ownbridge/internal/compose"
	"github.com/ownlabs-dev/ownbridge/internal/mail/mailid"
	"github.com/ownlabs-dev/ownbridge/internal/msgtext"
)

// DraftKept: SaveDraft stored the new draft (its id is returned with this
// error) but could not remove the one it replaces.
type DraftKept struct {
	Old string
	Err error
}

func (e *DraftKept) Error() string {
	return "the draft was saved, but the earlier draft could not be removed; delete it with delete_draft"
}

func (e *DraftKept) Unwrap() error { return e.Err }

// sender checks a sender address: the account's address or one of its
// identities. It returns the address and the name to show with it (the
// one given, else the account's or identity's).
func (a *Account) sender(from string) (addr, name string, err error) {
	if strings.TrimSpace(from) == "" {
		from = a.Address
	}
	p, err := compose.ParseAddress(from)
	if err != nil {
		return "", "", invalid("the sender address is not valid")
	}
	addr = strings.ToLower(p.Address)
	name = p.Name
	if addr == compose.NormalizeAddress(a.Address) {
		if name == "" {
			name = a.DisplayName
		}
		return addr, name, nil
	}
	for _, id := range a.Identities {
		ip, err := compose.ParseAddress(id)
		if err != nil || strings.ToLower(ip.Address) != addr {
			continue
		}
		if name == "" {
			name = ip.Name
		}
		return addr, name, nil
	}
	return "", "", invalid("%s is not an address of this account; use its address or one of its sender addresses", addr)
}

// self are the account's own addresses (left out of reply-all).
func (a *Account) self() []string { return append([]string{a.Address}, a.Identities...) }

// domainOf is the part after the last "@".
func domainOf(addr string) string { return addr[strings.LastIndexByte(addr, '@')+1:] }

// appendMsg stores msg in folder f with flags and returns its id: from
// APPENDUID (UIDPLUS), else by searching its Message-ID ("" when it
// cannot be found again).
func (x *session) appendMsg(f folderInfo, msg []byte, flags []goimap.Flag, messageID string) (string, error) {
	if limit, ok := x.conn.Caps().AppendLimit(); ok && limit != nil && *limit > 0 && uint64(len(msg)) > uint64(*limit) {
		return "", ErrTooLarge
	}
	x.conn.AllowControl()
	cmd := x.c.Append(f.server, int64(len(msg)), &goimap.AppendOptions{Flags: flags, Time: x.s.now()})
	if _, err := cmd.Write(msg); err != nil {
		cmd.Close()
		return "", x.fail(err)
	}
	if err := cmd.Close(); err != nil {
		return "", x.fail(err)
	}
	data, err := cmd.Wait()
	if err != nil {
		return "", x.fail(err)
	}
	if data.UID != 0 && data.UIDValidity != 0 {
		return mailid.Format(mailid.ID{Account: x.a.accountAddr(), Folder: f.server, UIDValidity: data.UIDValidity, UID: uint32(data.UID)}), nil
	}
	// No APPENDUID: look for the message by its (random) Message-ID.
	x.selected = "" // see the new message
	uv, err := x.open(f.server)
	if err != nil {
		return "", err
	}
	if !searchableID(messageID) {
		return "", nil
	}
	uids, err := x.searchUIDs(&goimap.SearchCriteria{Header: []goimap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: "<" + messageID + ">"}}})
	if err != nil || len(uids) == 0 {
		return "", err
	}
	return mailid.Format(mailid.ID{Account: x.a.accountAddr(), Folder: f.server, UIDValidity: uv, UID: uids[0]}), nil
}

// SaveDraft stores a draft in the account's drafts folder (\Draft \Seen)
// and returns its id. With replaceID (an earlier draft in the same drafts
// folder) that one is removed once the new one is stored; if only that
// removal fails, the new id comes with a *DraftKept error. The id is ""
// when the server neither tells it nor lets the draft be found again.
func (s *Service) SaveDraft(ctx context.Context, a *Account, d compose.Draft, replaceID string) (string, error) {
	var newID string
	err := s.with(ctx, a, func(x *session) error {
		fl, err := x.list(ctx)
		if err != nil {
			return err
		}
		drafts, ok := fl.role(RoleDrafts)
		if !ok {
			return invalid("the account has no drafts folder")
		}
		var old mailid.ID
		if replaceID != "" {
			id, err := mailid.Parse(replaceID)
			if err != nil {
				return &InvalidError{Msg: err.Error()}
			}
			if id.Account != a.accountAddr() || id.Folder != drafts.server {
				return invalid("draft_id must be a draft in the drafts folder of the same account")
			}
			old = id
		}
		from, name, err := a.sender(d.From)
		if err != nil {
			return err
		}
		d.From = from
		msg, _, mid, err := compose.Build(d, nil, compose.Options{
			MessageIDDomain: domainOf(from), Date: s.now(), KeepBcc: true, DraftFlag: true, FromName: name,
		})
		if err != nil {
			return composeErr(err)
		}
		newID, err = x.appendMsg(drafts, msg, []goimap.Flag{goimap.FlagDraft, goimap.FlagSeen}, mid)
		if err != nil {
			return err
		}
		if replaceID != "" {
			if err := x.removeOne(drafts, old); err != nil && !errors.Is(err, ErrNotFound) {
				// The new draft is stored: say so rather than fail, or the
				// caller would save it again.
				return &DraftKept{Old: replaceID, Err: err}
			}
		}
		return nil
	})
	var kept *DraftKept
	if errors.As(err, &kept) {
		return newID, err
	}
	if err != nil {
		return "", err
	}
	return newID, nil
}

// removeOne removes one message of folder f for good (ErrNotFound when it
// is not there).
func (x *session) removeOne(f folderInfo, id mailid.ID) error {
	g := &group{f: f, uv: id.UIDValidity, uids: []uint32{id.UID}}
	existing, err := x.openGroup(g)
	if err != nil {
		return err
	}
	if len(existing) == 0 {
		return ErrNotFound
	}
	return x.expunge(existing, nil)
}

// DeleteDraft deletes a draft (a message in the drafts folder) for good.
// Without UIDPLUS it is only marked deleted.
func (s *Service) DeleteDraft(ctx context.Context, a *Account, id string) error {
	return s.with(ctx, a, func(x *session) error {
		mid, f, err := x.locate(ctx, id)
		if err != nil {
			return err
		}
		if f.role != RoleDrafts {
			return invalid("this message is not in the drafts folder; use delete_messages")
		}
		return x.removeOne(f, mid)
	})
}

// DraftContent reads a draft back for sending it: its recipients,
// subject, text and attachments (the HTML version is not kept).
func (s *Service) DraftContent(ctx context.Context, a *Account, id string) (compose.Draft, []compose.OutAttachment, error) {
	var d compose.Draft
	var atts []compose.OutAttachment
	err := s.with(ctx, a, func(x *session) error {
		mid, f, err := x.locate(ctx, id)
		if err != nil {
			return err
		}
		if f.role != RoleDrafts {
			return invalid("draft_id must name a message in the drafts folder")
		}
		m, err := x.one(mid)
		if err != nil {
			return err
		}
		raw, err := x.fetchRaw(mid.UID, m.size, msgtext.MaxScanBytes)
		if errors.Is(err, ErrTooLarge) {
			return invalid("the draft is too large to be sent from here")
		} else if err != nil {
			return err
		}
		p, err := msgtext.Parse(bytes.NewReader(raw), msgtext.Options{})
		if err != nil {
			return invalid("the draft could not be read")
		}
		list := func(as []Address) []string {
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
func formatAddress(a Address) string {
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
func (s *Service) Reply(ctx context.Context, a *Account, id string, replyAll bool) (compose.Draft, error) {
	var d compose.Draft
	err := s.with(ctx, a, func(x *session) error {
		mid, _, err := x.locate(ctx, id)
		if err != nil {
			return err
		}
		m, err := x.one(mid)
		if err != nil {
			return err
		}
		// At most msgtext.MaxScanBytes: a larger message is answered from
		// its start, which holds the header and the text.
		raw, err := x.fetchStart(mid.UID, m.size)
		if err != nil {
			return err
		}
		d, err = compose.Reply(raw, replyAll, a.self())
		return composeErr(err)
	})
	return d, err
}

// Forward is a draft forwarding message id with the original attached as
// it is (compose.Forward); messages larger than compose.MaxForwardBytes
// are refused.
func (s *Service) Forward(ctx context.Context, a *Account, id string) (compose.Draft, compose.OutAttachment, error) {
	var d compose.Draft
	var att compose.OutAttachment
	err := s.with(ctx, a, func(x *session) error {
		mid, _, err := x.locate(ctx, id)
		if err != nil {
			return err
		}
		m, err := x.one(mid)
		if err != nil {
			return err
		}
		raw, err := x.fetchRaw(mid.UID, m.size, compose.MaxForwardBytes)
		if errors.Is(err, ErrTooLarge) {
			return invalid("the message is larger than %d MB and cannot be forwarded here", compose.MaxForwardBytes>>20)
		} else if err != nil {
			return err
		}
		d, att, err = compose.Forward(raw)
		return composeErr(err)
	})
	return d, att, err
}
