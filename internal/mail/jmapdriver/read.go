package jmapdriver

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/mail/mailid"
	"github.com/ownlabs-dev/ownbridge/internal/msgtext"
	"github.com/ownlabs-dev/ownbridge/internal/remote/jmap"
)

// maxSearchText bounds each text criterion (as the IMAP driver's).
const maxSearchText = 1000

// summaryProperties are what a summary reads of an Email.
var summaryProperties = []string{"id", "blobId", "threadId", "mailboxIds", "keywords", "size", "receivedAt",
	"from", "to", "cc", "subject", "sentAt", "hasAttachment", "preview"}

// Keywords of RFC 8621 and the IMAP flags they stand for in results.
var systemKeywords = map[string]string{
	jmap.KeywordSeen:     `\Seen`,
	jmap.KeywordFlagged:  `\Flagged`,
	jmap.KeywordAnswered: `\Answered`,
	jmap.KeywordDraft:    `\Draft`,
}

// own parses an id of this account; ErrNotFound for another account's.
func (x *session) own(id string) (string, error) {
	addr, eid, err := ParseID(id)
	if err != nil {
		return "", &mail.InvalidError{Msg: err.Error()}
	}
	if addr != x.a.Addr() {
		return "", mail.ErrNotFound
	}
	return eid, nil
}

// emails reads Emails with properties; the found ones by id.
func (x *session) emails(ctx context.Context, ids []string, props []string) (map[string]jmap.Email, error) {
	list, _, err := x.c.GetEmails(ctx, x.acct, jmap.EmailGet{IDs: ids, Properties: props})
	if err != nil {
		return nil, mapErr(err)
	}
	asked := make(map[string]bool, len(ids))
	for _, id := range ids {
		asked[id] = true
	}
	out := make(map[string]jmap.Email, len(ids))
	for i, e := range list {
		if i%1024 == 1023 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Only what was asked for, once: a server answering more is not
		// read further than that.
		if len(out) == len(asked) {
			break
		}
		if validJMAPID(e.ID) && asked[e.ID] {
			out[e.ID] = e
		}
	}
	return out, nil
}

// one reads one Email of this account by message id.
func (x *session) one(ctx context.Context, id string, props []string) (jmap.Email, error) {
	eid, err := x.own(id)
	if err != nil {
		return jmap.Email{}, err
	}
	es, err := x.emails(ctx, []string{eid}, props)
	if err != nil {
		return jmap.Email{}, err
	}
	e, ok := es[eid]
	if !ok {
		return jmap.Email{}, mail.ErrNotFound
	}
	return e, nil
}

// summary makes the Summary of an Email; folder is the mailbox id to show
// it in when it is there ("" for the first of its mailboxes).
func (x *session) summary(bl *boxList, e jmap.Email, folder string) mail.Summary {
	s := mail.Summary{
		ID: FormatID(x.a.Addr(), e.ID), Mailbox: x.a.Addr(), Folder: bl.folderOf(e.MailboxIDs, folder),
		From: addrs(e.From), To: addrs(e.To), Cc: addrs(e.Cc), Subject: oneLine(e.Subject), Keywords: []string{},
		Date: e.ReceivedAt, Received: e.ReceivedAt, Snippet: msgtext.Snippet(e.Preview), Size: max(e.Size, 0),
		HasAttachments: e.HasAttachment,
		Unread:         !e.Keywords[jmap.KeywordSeen], Flagged: e.Keywords[jmap.KeywordFlagged],
		Answered: e.Keywords[jmap.KeywordAnswered], Draft: e.Keywords[jmap.KeywordDraft],
	}
	if e.SentAt != nil && !e.SentAt.IsZero() {
		s.Date = *e.SentAt
	}
	for _, k := range sortedKeywords(e.Keywords) {
		if _, sys := systemKeywords[k]; !sys && mail.ValidKeyword(k) {
			s.Keywords = append(s.Keywords, k)
		}
	}
	return s
}

func sortedKeywords(kw map[string]bool) []string {
	out := make([]string, 0, len(kw))
	for k, on := range kw {
		if on {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// flagNames are an Email's keywords as the IMAP driver names flags.
func flagNames(kw map[string]bool) []string {
	out := []string{}
	for _, k := range sortedKeywords(kw) {
		if f, ok := systemKeywords[k]; ok {
			out = append(out, f)
		} else if mail.ValidKeyword(k) {
			out = append(out, k)
		}
	}
	return out
}

func addrs(in []jmap.EmailAddress) []mail.Address {
	out := make([]mail.Address, 0, len(in))
	for _, a := range in {
		out = append(out, mail.Address{Name: oneLine(a.Name), Email: oneLine(a.Email)})
	}
	return out
}

// oneLine drops control characters from server text meant for one line.
func oneLine(s string) string {
	if !strings.ContainsFunc(s, unicode.IsControl) {
		return s
	}
	return strings.Join(strings.FieldsFunc(s, unicode.IsControl), " ")
}

// filter turns a query into an Email/query filter (nil: all messages).
func filter(q mail.Query, mailbox string) (any, error) {
	for _, t := range []struct{ what, v string }{{"from", q.From}, {"to", q.To}, {"subject", q.Subject}, {"text", q.Text}} {
		if len(t.v) > maxSearchText || strings.ContainsFunc(t.v, unicode.IsControl) {
			return nil, invalid("%s must be one line of at most %d bytes", t.what, maxSearchText)
		}
	}
	f := jmap.EmailFilter{InMailbox: mailbox, From: q.From, Subject: q.Subject, Text: q.Text}
	if !q.Since.IsZero() {
		d := jmap.UTCDate(day(q.Since))
		f.After = &d
	}
	if !q.Before.IsZero() {
		d := jmap.UTCDate(day(q.Before))
		f.Before = &d
	}
	if q.Unread {
		f.NotKeyword = jmap.KeywordSeen
	}
	if q.Flagged {
		f.HasKeyword = jmap.KeywordFlagged
	}
	if q.HasAttachment {
		t := true
		f.HasAttachment = &t
	}
	if q.To != "" {
		return jmap.FilterOperator{Operator: "AND", Conditions: []any{f, jmap.FilterOperator{Operator: "OR",
			Conditions: []any{jmap.EmailFilter{To: q.To}, jmap.EmailFilter{Cc: q.To}}}}}, nil
	}
	if f.InMailbox == "" && f.From == "" && f.Subject == "" && f.Text == "" && f.After == nil && f.Before == nil &&
		f.NotKeyword == "" && f.HasKeyword == "" && f.HasAttachment == nil {
		return nil, nil
	}
	return f, nil
}

func day(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// Search finds messages with Email/query on the server, newest (by
// arrival) first: in the one folder asked for, or across all folders in
// one order (CrossFolderSort). The server does the work in one request,
// so a page is never Stopped early; Cursor goes on after the last message
// of the page.
func (s *Service) Search(ctx context.Context, a *mail.Account, q mail.Query) (mail.Page, error) {
	limit := q.Limit
	if limit <= 0 || limit > mail.PageSize {
		limit = mail.PageSize
	}
	if _, err := filter(q, ""); err != nil {
		return mail.Page{}, err
	}
	var cur *cursor
	if q.Cursor != "" {
		c, err := decodeCursor(q.Cursor)
		if err != nil || c.Account != a.Addr() {
			return mail.Page{}, &mail.InvalidError{Msg: mailid.ErrInvalidCursor.Error()}
		}
		cur = &c
	}
	page := mail.Page{Messages: []mail.Summary{}}
	err := s.with(ctx, a, func(x *session) error {
		bl, err := x.list(ctx)
		if err != nil {
			return err
		}
		folder := ""
		if q.Folder != "" {
			f, err := bl.find(q.Folder)
			if err != nil {
				return err
			}
			folder = f.id
		}
		flt, _ := filter(q, folder)
		eq := jmap.EmailQuery{Filter: flt, Limit: limit}
		if cur != nil {
			eq.Anchor, eq.AnchorOffset = cur.Last, 1
		}
		qr, list, err := x.c.QueryAndGetEmails(ctx, x.acct, eq, summaryProperties)
		if cur != nil && jmap.IsType(err, jmap.ErrAnchorNotFound) {
			// The last message of the page is gone: go on by position.
			eq.Anchor, eq.AnchorOffset, eq.Position = "", 0, cur.Position
			qr, list, err = x.c.QueryAndGetEmails(ctx, x.acct, eq, summaryProperties)
		}
		if err != nil {
			return mapErr(err)
		}
		for _, e := range list {
			if !validJMAPID(e.ID) {
				continue
			}
			page.Messages = append(page.Messages, x.summary(bl, e, folder))
		}
		max := limit
		if qr.Limit != nil && *qr.Limit > 0 {
			max = min(max, *qr.Limit)
		}
		if n := len(qr.IDs); n > 0 && n >= max && validJMAPID(qr.IDs[n-1]) {
			pos := qr.Position + n
			if pos >= 1 && pos <= maxPosition {
				page.Cursor = encodeCursor(cursor{Account: a.Addr(), Position: pos, Last: qr.IDs[n-1]})
			}
		}
		return nil
	})
	if err != nil {
		return mail.Page{}, err
	}
	return page, nil
}

// download reads the raw message of e, at most max bytes (more:
// ErrTooLarge).
func (x *session) download(ctx context.Context, e jmap.Email, max int64) ([]byte, error) {
	max = min(max, jmap.MaxResponseBytes)
	if e.Size > max {
		return nil, mail.ErrTooLarge
	}
	if e.BlobID == "" {
		return nil, mail.ErrNotFound
	}
	raw, err := x.c.Download(ctx, x.acct, e.BlobID, "message.eml", "message/rfc822", max)
	if err != nil {
		return nil, mapErr(err)
	}
	return raw, nil
}

// Message reads one message (its text at most msgtext.MaxTextBytes) from
// its raw form, as the IMAP driver does. With markRead it is marked as
// read afterwards.
func (s *Service) Message(ctx context.Context, a *mail.Account, id string, markRead bool) (mail.Message, error) {
	var out mail.Message
	err := s.with(ctx, a, func(x *session) error {
		bl, err := x.list(ctx)
		if err != nil {
			return err
		}
		e, err := x.one(ctx, id, summaryProperties)
		if err != nil {
			return err
		}
		sum := x.summary(bl, e, "")
		raw, err := x.download(ctx, e, msgtext.MaxScanBytes)
		switch {
		case errors.Is(err, mail.ErrTooLarge):
			out, err = x.bigMessage(ctx, sum, e.ID)
			if err != nil {
				return err
			}
		case err != nil:
			return err
		default:
			p, perr := msgtext.Parse(bytes.NewReader(raw), msgtext.Options{})
			out = message(sum, p, perr == nil)
		}
		if markRead && out.Unread {
			r, err := x.c.SetKeyword(ctx, x.acct, []string{e.ID}, jmap.KeywordSeen, true)
			if err := oneErr(r, err); err != nil {
				return err
			}
			out.Unread = false
		}
		return nil
	})
	return out, err
}

// oneErr is the failure of a /set of one object.
func oneErr(r *jmap.SetResult, err error) error {
	if err != nil {
		return mapErr(err)
	}
	return mapErr(r.Err())
}

// bigMessage reads a message too large to download here from the text
// the server decodes (no attachments are listed).
func (x *session) bigMessage(ctx context.Context, sum mail.Summary, eid string) (mail.Message, error) {
	list, _, err := x.c.GetEmails(ctx, x.acct, jmap.EmailGet{IDs: []string{eid},
		Properties:          []string{"id", "textBody", "htmlBody", "bodyValues", "messageId", "inReplyTo", "references", "replyTo", "bcc"},
		FetchTextBodyValues: true, FetchHTMLBodyValues: true, MaxBodyValueBytes: msgtext.MaxTextBytes})
	if err != nil {
		return mail.Message{}, mapErr(err)
	}
	out := message(sum, msgtext.Message{}, false)
	if len(list) == 0 {
		return out, nil
	}
	e := list[0]
	out.ReplyTo, out.Bcc = addrs(e.ReplyTo), addrs(e.Bcc)
	if len(e.MessageID) > 0 {
		out.MessageID = e.MessageID[0]
	}
	if e.InReplyTo != nil {
		out.InReplyTo = e.InReplyTo
	}
	if e.References != nil {
		out.References = e.References
	}
	var text strings.Builder
	parts, html := e.TextBody, false
	if len(parts) == 0 || !slices.ContainsFunc(parts, func(p jmap.BodyPart) bool { return p.Type == "text/plain" }) {
		if len(e.HTMLBody) > 0 {
			parts, html = e.HTMLBody, true
		}
	}
	for _, p := range parts {
		if v, ok := e.BodyValues[p.PartID]; ok {
			text.WriteString(v.Value)
			if v.IsTruncated {
				out.TextCut = true
			}
		}
	}
	t := text.String()
	if html {
		t, out.FromHTML = msgtext.HTMLText(t), true
	}
	if len(t) > msgtext.MaxTextBytes {
		t, out.TextCut = strings.ToValidUTF8(t[:msgtext.MaxTextBytes], ""), true
	}
	out.Text = t
	return out, nil
}

// message makes a Message of a summary and the parsed message (as the
// IMAP driver's).
func message(s mail.Summary, p msgtext.Message, ok bool) mail.Message {
	out := mail.Message{Summary: s, ReplyTo: []mail.Address{}, Bcc: []mail.Address{}, InReplyTo: []string{}, References: []string{}, Attachments: []mail.Attachment{}}
	if !ok {
		return out
	}
	out.From, out.To, out.Cc, out.Subject = p.From, p.To, p.Cc, p.Subject
	if !p.Date.IsZero() {
		out.Date = p.Date
	}
	out.ReplyTo, out.Bcc = p.ReplyTo, p.Bcc
	out.MessageID, out.InReplyTo, out.References = p.MessageID, p.InReplyTo, p.References
	out.Text, out.TextCut, out.FromHTML = p.Text, p.TextCut, p.FromHTML
	out.Attachments = p.Attachments
	out.HasAttachments = p.HasAttachments
	if p.Snippet != "" {
		out.Snippet = p.Snippet
	}
	return out
}

// Attachment returns attachment index (Attachment.Index, from 1) of a
// message, at most msgtext.MaxAttachmentBytes, read from its raw form so
// the numbering is get_message's.
func (s *Service) Attachment(ctx context.Context, a *mail.Account, id string, index int) (mail.AttachmentData, error) {
	if index < 1 {
		return mail.AttachmentData{}, invalid("attachments are numbered from 1, as get_message lists them")
	}
	var out mail.AttachmentData
	err := s.with(ctx, a, func(x *session) error {
		e, err := x.one(ctx, id, []string{"id", "blobId", "size"})
		if err != nil {
			return err
		}
		raw, err := x.download(ctx, e, msgtext.MaxScanBytes)
		if errors.Is(err, mail.ErrTooLarge) {
			return invalid("the message is too large to read its attachments here")
		} else if err != nil {
			return err
		}
		out, err = msgtext.ReadAttachment(bytes.NewReader(raw), index)
		switch {
		case errors.Is(err, msgtext.ErrNoAttachment):
			return mail.ErrNotFound
		case errors.Is(err, msgtext.ErrAttachmentTooLarge):
			return &mail.InvalidError{Msg: err.Error()}
		}
		return err
	})
	return out, err
}

// maxThreadIDs is the most ids of a server's Thread looked at (the
// newest): ten times what Thread returns, so duplicates and invalid ids
// cannot make it read without bound.
const maxThreadIDs = 10 * mail.MaxThread

// threadIDs are the valid ids of a Thread's emailIds without duplicates,
// at most MaxThread, the newest (the list is oldest first).
func threadIDs(ctx context.Context, emailIDs []string) ([]string, error) {
	if len(emailIDs) > maxThreadIDs {
		emailIDs = emailIDs[len(emailIDs)-maxThreadIDs:]
	}
	seen := make(map[string]bool, len(emailIDs))
	ids := make([]string, 0, min(len(emailIDs), mail.MaxThread))
	// From the newest back, so the newest MaxThread are kept.
	for i := len(emailIDs) - 1; i >= 0 && len(ids) < mail.MaxThread; i-- {
		if (len(emailIDs)-1-i)%256 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		tid := emailIDs[i]
		if validJMAPID(tid) && !seen[tid] {
			seen[tid] = true
			ids = append(ids, tid)
		}
	}
	slices.Reverse(ids)
	return ids, nil
}

// Thread lists the conversation of a message (the server's Thread),
// oldest first, at most MaxThread (the newest). The server knows the
// whole thread, so stopped is always false.
func (s *Service) Thread(ctx context.Context, a *mail.Account, id string) ([]mail.Summary, bool, error) {
	var out []mail.Summary
	err := s.with(ctx, a, func(x *session) error {
		bl, err := x.list(ctx)
		if err != nil {
			return err
		}
		e, err := x.one(ctx, id, []string{"id", "threadId"})
		if err != nil {
			return err
		}
		ids := []string{e.ID}
		if e.ThreadID != "" {
			ts, err := x.c.GetThreads(ctx, x.acct, []string{e.ThreadID})
			if err != nil {
				return mapErr(err)
			}
			for _, t := range ts {
				if t.ID == e.ThreadID && len(t.EmailIDs) > 0 {
					if ids, err = threadIDs(ctx, t.EmailIDs); err != nil {
						return err
					}
					break
				}
			}
		}
		es, err := x.emails(ctx, ids, summaryProperties)
		if err != nil {
			return err
		}
		for _, tid := range ids {
			if m, ok := es[tid]; ok {
				out = append(out, x.summary(bl, m, ""))
			}
		}
		slices.SortStableFunc(out, func(p, q mail.Summary) int {
			if c := p.Date.Compare(q.Date); c != 0 {
				return c
			}
			if c := p.Received.Compare(q.Received); c != 0 {
				return c
			}
			return strings.Compare(p.ID, q.ID)
		})
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return out, false, nil
}
