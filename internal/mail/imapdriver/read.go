package mail

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"slices"
	"strings"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/ownlabs-dev/ownbridge/internal/mail/mailid"
	"github.com/ownlabs-dev/ownbridge/internal/msgtext"
)

// Address, Attachment and AttachmentData are msgtext's.
type (
	Address        = msgtext.Address
	Attachment     = msgtext.Attachment
	AttachmentData = msgtext.AttachmentData
)

// Summary is a message as a list shows it.
type Summary struct {
	ID       string
	Mailbox  string // the account's address
	Folder   string // the folder's name with "/"
	From     []Address
	To       []Address
	Cc       []Address
	Subject  string
	Date     time.Time // the Date header, else when the message arrived
	Received time.Time // when the message arrived (INTERNALDATE)
	Snippet  string
	Unread   bool
	Flagged  bool
	Answered bool
	Draft    bool
	Keywords []string
	Size     int64
	// HasAttachments: the message has an attachment that is not shown
	// within it (from BODYSTRUCTURE).
	HasAttachments bool
}

// Message is one message with its text.
type Message struct {
	Summary
	ReplyTo    []Address
	Bcc        []Address
	MessageID  string
	InReplyTo  []string
	References []string
	// Text is the plain text, or the HTML turned into text (FromHTML), at
	// most msgtext.MaxTextBytes (TextCut when there was more).
	Text        string
	TextCut     bool
	FromHTML    bool
	Attachments []Attachment
}

const (
	// snippetBytes is how much of the first text part a summary reads.
	snippetBytes = 4 << 10
	// fetchBatch is how many messages one FETCH asks for.
	fetchBatch = 50
	// overhead is what a summary is counted for besides the bytes of its
	// header fields and snippet (BODYSTRUCTURE, flags, framing).
	overhead = 512
)

// summaryFields are the header fields a summary reads. They are parsed by
// msgtext rather than taken from ENVELOPE, so encoded words in every
// charset msgtext knows are decoded (the shared IMAP client decodes only
// UTF-8 and ASCII), and References comes along for threads.
var summaryFields = []string{"From", "To", "Cc", "Subject", "Date", "Message-Id", "In-Reply-To", "References"}

// meta is what a summary FETCH returned for one message.
type meta struct {
	uid      uint32
	flags    []string
	received time.Time
	size     int64
	header   msgtext.Message // header fields only
	headerOK bool
	hasAtt   bool
	text     *goimap.BodyStructureSinglePart
	textPath []int
	snippet  string
	cost     int64
}

// locate parses an id of this account and selects its folder. A folder
// that is gone or has another UIDVALIDITY answers ErrNotFound.
func (x *session) locate(ctx context.Context, s string) (mailid.ID, folderInfo, error) {
	id, err := mailid.Parse(s)
	if err != nil {
		return mailid.ID{}, folderInfo{}, &InvalidError{Msg: err.Error()}
	}
	if id.Account != x.a.accountAddr() {
		return mailid.ID{}, folderInfo{}, ErrNotFound
	}
	fl, err := x.list(ctx)
	if err != nil {
		return mailid.ID{}, folderInfo{}, err
	}
	f, ok := fl.byServer(id.Folder)
	if !ok || f.noSelect {
		return mailid.ID{}, folderInfo{}, ErrNotFound
	}
	uv, err := x.open(f.server)
	if err != nil {
		return mailid.ID{}, folderInfo{}, err
	}
	if uv != id.UIDValidity {
		return mailid.ID{}, folderInfo{}, ErrNotFound
	}
	return id, f, nil
}

func uidSet(uids []uint32) goimap.UIDSet {
	var set goimap.UIDSet
	for _, u := range uids {
		set.AddNum(goimap.UID(u))
	}
	return set
}

func flagNames(fl []goimap.Flag) []string {
	out := make([]string, 0, len(fl))
	for _, f := range fl {
		out = append(out, string(f))
	}
	return out
}

func hasFlag(flags []string, f goimap.Flag) bool {
	return slices.ContainsFunc(flags, func(s string) bool { return strings.EqualFold(s, string(f)) })
}

// fetchMeta fetches what summaries need of the messages uids in the
// selected folder: flags, dates, size, BODYSTRUCTURE and the header fields,
// and with snippets the start of the first text part. Messages that are
// gone are missing from the map.
func (x *session) fetchMeta(uids []uint32, snippets bool) (map[uint32]*meta, error) {
	out := map[uint32]*meta{}
	want := map[uint32]bool{}
	for _, u := range uids {
		want[u] = true
	}
	for i := 0; i < len(uids); i += fetchBatch {
		part := uids[i:min(i+fetchBatch, len(uids))]
		// One budget for the batch: responses are held in memory whole.
		x.conn.AllowControl()
		cmd := x.c.Fetch(uidSet(part), &goimap.FetchOptions{
			UID: true, Flags: true, InternalDate: true, RFC822Size: true,
			BodyStructure: &goimap.FetchItemBodyStructure{Extended: true},
			BodySection:   []*goimap.FetchItemBodySection{{Specifier: goimap.PartSpecifierHeader, HeaderFields: summaryFields, Peek: true}},
		})
		for msg := cmd.Next(); msg != nil; msg = cmd.Next() {
			buf, err := msg.Collect()
			if err != nil {
				break // cmd.Close reports it
			}
			u := uint32(buf.UID)
			if !want[u] || out[u] != nil {
				continue // an unsolicited FETCH (flag change of another message)
			}
			m := &meta{uid: u, flags: flagNames(buf.Flags), received: buf.InternalDate, size: max(buf.RFC822Size, 0), cost: overhead}
			if len(buf.BodySection) > 0 {
				h := buf.BodySection[0].Bytes
				m.cost += int64(len(h))
				if len(h) <= msgtext.MaxHeaderBytes {
					// The blank line ends the header even when the server
					// left it out.
					p, err := msgtext.Parse(io.MultiReader(bytes.NewReader(h), strings.NewReader("\r\n\r\n")), msgtext.Options{HeaderOnly: true})
					m.header, m.headerOK = p, err == nil
				}
			}
			if buf.BodyStructure != nil {
				m.text, m.textPath, m.hasAtt = inspect(buf.BodyStructure)
			}
			out[u] = m
		}
		if err := cmd.Close(); err != nil {
			return nil, x.fail(err)
		}
	}
	if snippets {
		if err := x.fetchSnippets(out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// fetchSnippets reads the start of the first text part of each message
// (BODY.PEEK[part]<0.4096>), pipelined: the parts differ per message.
//
// PREVIEW (RFC 8970) would let the server make the snippet, but the IMAP
// library cannot ask for it yet; the partial fetch works everywhere.
func (x *session) fetchSnippets(ms map[uint32]*meta) error {
	var list []*meta
	for _, m := range ms {
		if m.text != nil {
			list = append(list, m)
		}
	}
	slices.SortFunc(list, func(a, b *meta) int { return int(int64(b.uid) - int64(a.uid)) })
	for i := 0; i < len(list); i += fetchBatch {
		part := list[i:min(i+fetchBatch, len(list))]
		x.conn.Allow(int64(len(part))*(snippetBytes+4<<10) + 64<<10)
		cmds := make([]*imapclient.FetchCommand, len(part))
		for j, m := range part {
			cmds[j] = x.c.Fetch(goimap.UIDSetNum(goimap.UID(m.uid)), &goimap.FetchOptions{
				UID: true,
				BodySection: []*goimap.FetchItemBodySection{{
					Part: m.textPath, Peek: true, Partial: &goimap.SectionPartial{Offset: 0, Size: snippetBytes},
				}},
			})
		}
		var failed error
		for j, cmd := range cmds {
			m := part[j]
			for msg := cmd.Next(); msg != nil; msg = cmd.Next() {
				buf, err := msg.Collect()
				if err != nil {
					break
				}
				if uint32(buf.UID) != m.uid || len(buf.BodySection) == 0 {
					continue
				}
				data := buf.BodySection[0].Bytes
				if len(data) > snippetBytes {
					data = data[:snippetBytes]
				}
				m.cost += int64(len(data))
				m.snippet = decodeSnippet(data, len(data) >= snippetBytes, m.text)
			}
			if err := cmd.Close(); err != nil && failed == nil {
				failed = err
			}
		}
		if failed != nil {
			if err := x.fail(failed); errors.Is(err, ErrUnavailable) {
				return err
			}
			// A server that refuses the partial fetch of a part: no
			// snippets, the rest of the summary stays.
		}
	}
	return nil
}

// inspect finds the text part a snippet comes from (the first text/plain,
// else the first text/html, that is not an attachment) and whether there
// is an attachment not shown within the message, with msgtext's rules.
func inspect(bs goimap.BodyStructure) (*goimap.BodyStructureSinglePart, []int, bool) {
	var plain, html *goimap.BodyStructureSinglePart
	var plainPath, htmlPath []int
	hasAtt := false
	n := 0
	bs.Walk(func(path []int, p goimap.BodyStructure) bool {
		n++
		if n > msgtext.MaxParts || len(path) > msgtext.MaxDepth {
			return false
		}
		sp, ok := p.(*goimap.BodyStructureSinglePart)
		if !ok {
			return true
		}
		ct := sp.MediaType()
		disp := ""
		if d := sp.Disposition(); d != nil {
			disp = strings.ToLower(d.Value)
		}
		filename := msgtext.CleanFilename(sp.Filename())
		if disp == "attachment" || filename != "" || !strings.HasPrefix(ct, "text/") {
			if !(disp == "inline" || (disp == "" && sp.ID != "")) {
				hasAtt = true
			}
			return true
		}
		switch {
		case ct == "text/plain" && plain == nil:
			plain, plainPath = sp, slices.Clone(path)
		case ct == "text/html" && html == nil:
			html, htmlPath = sp, slices.Clone(path)
		}
		return true
	})
	if plain != nil {
		return plain, plainPath, hasAtt
	}
	return html, htmlPath, hasAtt
}

// decodeSnippet decodes the start of a text part (transfer encoding and
// charset from BODYSTRUCTURE) and makes a snippet of it. cut: the data
// is only the start of the part, so a broken last line is dropped.
func decodeSnippet(data []byte, cut bool, part *goimap.BodyStructureSinglePart) string {
	enc := strings.ToLower(part.Encoding)
	switch enc {
	case "7bit", "8bit", "binary", "quoted-printable", "base64":
	default:
		enc = ""
	}
	if cut {
		if i := bytes.LastIndexByte(data, '\n'); i > 0 {
			data = data[:i+1]
		}
	}
	switch enc {
	case "base64":
		data = bytes.Join(bytes.Fields(data), nil)
		data = data[:len(data)/4*4]
	case "quoted-printable":
		if i := bytes.LastIndexByte(data, '='); i >= 0 && i >= len(data)-2 {
			data = data[:i]
		}
	}
	mt := part.MediaType()
	ct := ""
	if cs := part.Params["charset"]; cs != "" {
		ct = mime.FormatMediaType(mt, map[string]string{"charset": cs})
	}
	if ct == "" {
		ct = mime.FormatMediaType(mt, nil)
	}
	if ct == "" {
		ct = "text/plain"
	}
	hdr := "Content-Type: " + ct + "\r\n"
	if enc != "" {
		hdr += "Content-Transfer-Encoding: " + enc + "\r\n"
	}
	m, err := msgtext.Parse(io.MultiReader(strings.NewReader(hdr+"\r\n"), bytes.NewReader(data)), msgtext.Options{TextLimit: snippetBytes})
	if err != nil {
		return ""
	}
	return m.Snippet
}

// summary makes the Summary of a fetched message.
func (x *session) summary(f folderInfo, uv uint32, m *meta) Summary {
	s := Summary{
		ID:      mailid.Format(mailid.ID{Account: x.a.accountAddr(), Folder: f.server, UIDValidity: uv, UID: m.uid}),
		Mailbox: x.a.accountAddr(), Folder: f.name,
		From: []Address{}, To: []Address{}, Cc: []Address{}, Keywords: []string{},
		Date: m.received, Received: m.received, Snippet: m.snippet, Size: m.size, HasAttachments: m.hasAtt,
		Unread: !hasFlag(m.flags, goimap.FlagSeen), Flagged: hasFlag(m.flags, goimap.FlagFlagged),
		Answered: hasFlag(m.flags, goimap.FlagAnswered), Draft: hasFlag(m.flags, goimap.FlagDraft),
	}
	for _, fl := range m.flags {
		if fl != "" && fl[0] != '\\' && validKeyword(fl) {
			s.Keywords = append(s.Keywords, fl)
		}
	}
	if m.headerOK {
		h := m.header
		s.From, s.To, s.Cc, s.Subject = h.From, h.To, h.Cc, h.Subject
		if !h.Date.IsZero() {
			s.Date = h.Date
		}
	}
	return s
}

// fetchBody streams the message uid of the selected folder (BODY.PEEK[],
// at most msgtext.MaxScanBytes) to fn. size is its RFC822.SIZE, for the
// byte budget.
func (x *session) fetchBody(uid uint32, size int64, fn func(r io.Reader) error) error {
	limit := int64(msgtext.MaxScanBytes)
	if size > 0 && size < limit {
		limit = size
	}
	x.conn.Allow(limit + 1<<20)
	cmd := x.c.Fetch(goimap.UIDSetNum(goimap.UID(uid)), &goimap.FetchOptions{
		UID:         true,
		BodySection: []*goimap.FetchItemBodySection{{Peek: true, Partial: &goimap.SectionPartial{Offset: 0, Size: msgtext.MaxScanBytes}}},
	})
	found := false
	var fnErr error
	for msg := cmd.Next(); msg != nil; msg = cmd.Next() {
		for item := msg.Next(); item != nil; item = msg.Next() {
			// Only one message was asked for, and only its FETCH carries a
			// body section; the UID may come before or after it.
			if b, ok := item.(imapclient.FetchItemDataBodySection); ok && !found && b.Literal != nil {
				found = true
				fnErr = fn(b.Literal)
			}
		}
	}
	if err := cmd.Close(); err != nil {
		return x.fail(err)
	}
	if fnErr != nil {
		return fnErr
	}
	if !found {
		return ErrNotFound
	}
	return nil
}

// fetchRaw reads the message uid whole, at most max bytes (more:
// ErrTooLarge).
func (x *session) fetchRaw(uid uint32, size, max int64) ([]byte, error) {
	if size > max {
		return nil, ErrTooLarge
	}
	var raw []byte
	err := x.fetchBody(uid, size, func(r io.Reader) error {
		b, err := io.ReadAll(io.LimitReader(r, max+1))
		if err != nil {
			return err
		}
		if int64(len(b)) > max {
			return ErrTooLarge
		}
		raw = b
		return nil
	})
	if err != nil && !errors.Is(err, ErrTooLarge) && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrUnavailable) {
		// A read failure inside fn is a broken connection.
		x.broken = true
		return nil, err
	}
	return raw, err
}

// fetchStart reads the message uid, at most msgtext.MaxScanBytes of it.
func (x *session) fetchStart(uid uint32, size int64) ([]byte, error) {
	var raw []byte
	var rerr error
	err := x.fetchBody(uid, size, func(r io.Reader) error {
		raw, rerr = io.ReadAll(io.LimitReader(r, msgtext.MaxScanBytes))
		return nil
	})
	if err != nil {
		return nil, err
	}
	if rerr != nil {
		x.broken = true
		return nil, x.fail(rerr)
	}
	return raw, nil
}

// one fetches the summary data of one located message.
func (x *session) one(id mailid.ID) (*meta, error) {
	ms, err := x.fetchMeta([]uint32{id.UID}, false)
	if err != nil {
		return nil, err
	}
	m := ms[id.UID]
	if m == nil {
		return nil, ErrNotFound
	}
	return m, nil
}

// Message reads one message (its text at most msgtext.MaxTextBytes). With
// markRead it is marked as read afterwards.
func (s *Service) Message(ctx context.Context, a *Account, id string, markRead bool) (Message, error) {
	var out Message
	err := s.with(ctx, a, func(x *session) error {
		mid, f, err := x.locate(ctx, id)
		if err != nil {
			return err
		}
		m, err := x.one(mid)
		if err != nil {
			return err
		}
		var p msgtext.Message
		var perr error
		if err := x.fetchBody(mid.UID, m.size, func(r io.Reader) error {
			p, perr = msgtext.Parse(r, msgtext.Options{})
			return nil
		}); err != nil {
			return err
		}
		out = message(x.summary(f, mid.UIDValidity, m), p, perr == nil)
		if markRead && out.Unread {
			x.conn.AllowControl()
			if err := x.c.Store(goimap.UIDSetNum(goimap.UID(mid.UID)), &goimap.StoreFlags{
				Op: goimap.StoreFlagsAdd, Silent: true, Flags: []goimap.Flag{goimap.FlagSeen},
			}, nil).Close(); err != nil {
				return x.fail(err)
			}
			out.Unread = false
		}
		return nil
	})
	return out, err
}

// message makes a Message of a summary and the parsed message.
func message(s Summary, p msgtext.Message, ok bool) Message {
	out := Message{Summary: s, ReplyTo: []Address{}, Bcc: []Address{}, InReplyTo: []string{}, References: []string{}, Attachments: []Attachment{}}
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
	if out.Snippet == "" {
		out.Snippet = p.Snippet
	}
	return out
}

// Attachment returns attachment index (Attachment.Index, from 1) of a
// message, at most msgtext.MaxAttachmentBytes.
func (s *Service) Attachment(ctx context.Context, a *Account, id string, index int) (AttachmentData, error) {
	if index < 1 {
		return AttachmentData{}, invalid("attachments are numbered from 1, as get_message lists them")
	}
	var out AttachmentData
	err := s.with(ctx, a, func(x *session) error {
		mid, _, err := x.locate(ctx, id)
		if err != nil {
			return err
		}
		m, err := x.one(mid)
		if err != nil {
			return err
		}
		var aerr error
		if err := x.fetchBody(mid.UID, m.size, func(r io.Reader) error {
			out, aerr = msgtext.ReadAttachment(r, index)
			return nil
		}); err != nil {
			return err
		}
		switch {
		case errors.Is(aerr, msgtext.ErrNoAttachment):
			return ErrNotFound
		case errors.Is(aerr, msgtext.ErrAttachmentTooLarge):
			return &InvalidError{Msg: aerr.Error()}
		}
		return aerr
	})
	return out, err
}
