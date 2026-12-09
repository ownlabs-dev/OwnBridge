// From ownmail internal/mail/client/parse.go and read.go (67b3447), adapted:
// works on a raw message reader instead of a stored message (OwnBridge
// fetches messages over IMAP), exported as Parse and ReadAttachment; the text
// search while reading is left out (the IMAP server searches); a part with
// an unknown charset or transfer encoding is read as it is instead of
// ending the walk; the date falls back to zero instead of the internal date.

package msgtext

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	gomessage "github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
)

// Limits (OwnMail's internal/mail/client constants).
const (
	// MaxTextBytes is the most text of a message Parse returns.
	MaxTextBytes = 200 << 10
	// MaxAttachmentBytes is the largest attachment ReadAttachment returns.
	MaxAttachmentBytes = 10 << 20
	// MaxScanBytes is the most of one message Parse and ReadAttachment read.
	MaxScanBytes = 64 << 20
	// SnippetRunes is the length of a snippet.
	SnippetRunes = 200
	// maxHTMLBytes is the most HTML read to turn into text, and at most
	// htmlPerText times the text wanted (a snippet needs only the start).
	maxHTMLBytes = 4 << 20
	htmlPerText  = 16
	// maxIDs is the most message ids kept of In-Reply-To or References.
	maxIDs = 100
	// maxField is the most bytes kept of one header field's text.
	maxField = 998
)

// Errors.
var (
	// ErrNoAttachment: the message has no attachment with that index.
	ErrNoAttachment = errors.New("not found")
	// ErrAttachmentTooLarge: the attachment is larger than MaxAttachmentBytes.
	ErrAttachmentTooLarge = fmt.Errorf("the attachment is larger than %d MB and cannot be returned here", MaxAttachmentBytes>>20)
)

// Address is a mailbox in a header field.
type Address struct {
	Name  string
	Email string
}

// Attachment is a part of a message that is not its text.
type Attachment struct {
	// Index numbers attachments from 1 in the order they appear.
	Index       int
	Filename    string
	ContentType string
	// Size is the decoded size in bytes (as far as it was read).
	Size int64
	// Inline: shown within the message (pictures in HTML mail).
	Inline bool
}

// AttachmentData is one attachment's content.
type AttachmentData struct {
	Attachment
	Data []byte
}

// Message is what Parse read of a message. Slices are never nil.
type Message struct {
	From    []Address
	To      []Address
	Cc      []Address
	ReplyTo []Address
	Bcc     []Address
	Subject string
	// Date is the Date header; zero when it is missing or not valid (the
	// caller falls back to the server's internal date).
	Date       time.Time
	MessageID  string
	InReplyTo  []string
	References []string
	// Snippet is the start of Text on one line.
	Snippet string
	// Text is the plain text, or the HTML turned into text (FromHTML), at
	// most Options.TextLimit bytes (TextCut when there was more).
	Text     string
	TextCut  bool
	FromHTML bool
	// HasHTML: the message has an HTML text part (not an attachment).
	HasHTML     bool
	Attachments []Attachment
	// HasAttachments: there is an attachment that is not inline.
	HasAttachments bool
}

// Options say what Parse reads.
type Options struct {
	// TextLimit is the most bytes of text kept; 0 means MaxTextBytes.
	TextLimit int
	// HeaderOnly reads the header only: no text, snippet or attachments.
	HeaderOnly bool
}

// Parse reads a raw RFC 5322 message from r, at most MaxScanBytes of it.
// It fails only when the header cannot be read (too long or broken);
// broken parts of the body are skipped.
func Parse(r io.Reader, o Options) (Message, error) {
	if o.TextLimit <= 0 {
		o.TextLimit = MaxTextBytes
	}
	p, err := parse(io.LimitReader(r, MaxScanBytes), o, 0)
	m := Message{From: []Address{}, To: []Address{}, Cc: []Address{}, ReplyTo: []Address{}, Bcc: []Address{},
		InReplyTo: []string{}, References: []string{}, Attachments: []Attachment{}}
	if err != nil {
		return m, err
	}
	h := p.header
	m.From, m.To, m.Cc = addresses(h, "From"), addresses(h, "To"), addresses(h, "Cc")
	m.ReplyTo, m.Bcc = addresses(h, "Reply-To"), addresses(h, "Bcc")
	m.Subject = headerText(h, "Subject")
	if t, err := h.Date(); err == nil {
		m.Date = t
	}
	if ids := messageIDs(h, "Message-Id"); len(ids) > 0 {
		m.MessageID = ids[0]
	}
	m.InReplyTo = orEmpty(messageIDs(h, "In-Reply-To"))
	m.References = orEmpty(messageIDs(h, "References"))
	m.Text, m.TextCut, m.FromHTML, m.HasHTML = p.text, p.textCut, p.fromHTML, p.hasHTML
	m.Snippet = Snippet(p.text)
	if p.atts != nil {
		m.Attachments = p.atts
	}
	for _, a := range m.Attachments {
		if !a.Inline {
			m.HasAttachments = true
		}
	}
	return m, nil
}

// ReadAttachment reads attachment index (Attachment.Index, from 1) of a raw
// message from r. It answers ErrNoAttachment when there is none with that
// index and ErrAttachmentTooLarge when it is larger than
// MaxAttachmentBytes.
func ReadAttachment(r io.Reader, index int) (AttachmentData, error) {
	if index < 1 {
		return AttachmentData{}, ErrNoAttachment
	}
	p, err := parse(io.LimitReader(r, MaxScanBytes), Options{TextLimit: 1}, index)
	if err != nil || !p.captureOK || index > len(p.atts) {
		return AttachmentData{}, ErrNoAttachment
	}
	if p.tooLarge {
		return AttachmentData{}, ErrAttachmentTooLarge
	}
	return AttachmentData{Attachment: p.atts[index-1], Data: p.capture}, nil
}

// parsed is what one read of a message found.
type parsed struct {
	header    mail.Header
	text      string // the plain text, or the HTML turned into text
	textCut   bool
	fromHTML  bool
	hasHTML   bool
	atts      []Attachment
	capture   []byte // the attachment asked for
	captureOK bool
	tooLarge  bool // the attachment asked for is larger than allowed
}

// parse reads a message from r (already bounded); want is the attachment
// to capture, 0 for none.
func parse(r io.Reader, o Options, want int) (*parsed, error) {
	p := &parsed{}
	h, body, err := ReadHeader(r)
	if err != nil {
		return p, err
	}
	p.header = mail.Header{Header: gomessage.Header{Header: h}}
	if o.HeaderOnly {
		return p, nil
	}
	// An unknown charset or transfer encoding leaves the body as it is.
	e, _ := gomessage.New(gomessage.Header{Header: h}, body)
	if e == nil {
		return p, nil
	}
	w := &walker{p: p, o: o, want: want}
	w.walk(e, 0)
	p.hasHTML = w.htmlSet
	switch {
	case w.plainSet:
		p.text, p.textCut = strings.ReplaceAll(w.plain, "\r\n", "\n"), w.plainCut
	case w.htmlSet:
		p.text, p.fromHTML = HTMLText(w.html), true
		p.textCut = w.htmlCut
		if len(p.text) > o.TextLimit {
			p.text, p.textCut = cutUTF8(p.text, o.TextLimit), true
		}
	}
	return p, nil
}

type walker struct {
	p        *parsed
	o        Options
	want     int
	parts    int
	plain    string
	plainSet bool
	plainCut bool
	html     string
	htmlSet  bool
	htmlCut  bool
}

func (w *walker) walk(e *gomessage.Entity, depth int) {
	w.parts++
	if depth > MaxDepth || w.parts > MaxParts {
		return
	}
	if mr := e.MultipartReader(); mr != nil {
		for {
			part, err := mr.NextPart()
			if part == nil {
				return
			}
			if err != nil && !gomessage.IsUnknownCharset(err) && !gomessage.IsUnknownEncoding(err) {
				return
			}
			w.walk(part, depth+1)
		}
	}
	ct, params, _ := e.Header.ContentType()
	if ct == "" {
		ct = "text/plain"
	}
	disp, dparams, _ := e.Header.ContentDisposition()
	filename := dparams["filename"]
	if filename == "" {
		filename = params["name"]
	}
	filename = CleanFilename(filename)
	isText := strings.HasPrefix(ct, "text/")
	attachment := disp == "attachment" || filename != "" || !isText
	if !attachment && ct == "text/plain" && !w.plainSet {
		buf, cut := readAll(e.Body, w.o.TextLimit)
		s := toUTF8(string(buf)) // replacement characters may make it longer
		if len(s) > w.o.TextLimit {
			s, cut = cutUTF8(s, w.o.TextLimit), true
		}
		w.plain, w.plainSet, w.plainCut = s, true, cut
		return
	}
	if !attachment && ct == "text/html" && !w.htmlSet {
		// HTML shrinks when turned into text; a snippet needs only the start.
		keep := min(maxHTMLBytes, w.o.TextLimit*htmlPerText)
		buf, cut := readAll(e.Body, keep)
		w.html, w.htmlSet, w.htmlCut = toUTF8(cutUTF8(string(buf), keep)), true, cut
		return
	}
	if !attachment {
		// Another text part (an alternative already read).
		io.Copy(io.Discard, e.Body)
		return
	}
	idx := len(w.p.atts) + 1
	a := Attachment{Index: idx, Filename: filename, ContentType: ct, Inline: disp == "inline" || (disp == "" && e.Header.Get("Content-Id") != "")}
	if idx == w.want {
		buf, cut := readAll(e.Body, MaxAttachmentBytes)
		a.Size = int64(len(buf))
		if cut {
			n, _ := io.Copy(io.Discard, e.Body)
			a.Size += n
			buf = nil
		}
		w.p.capture, w.p.captureOK, w.p.tooLarge = buf, true, cut
	} else {
		a.Size, _ = io.Copy(io.Discard, e.Body)
	}
	w.p.atts = append(w.p.atts, a)
}

// readAll reads up to limit+1 bytes of r; cut tells whether there were
// more than limit (the extra byte lets cutUTF8 see a character's end).
// Text parts read the rest of r to keep the reading order of parts.
func readAll(r io.Reader, limit int) ([]byte, bool) {
	buf, _ := io.ReadAll(io.LimitReader(r, int64(max(limit, 0))+1))
	return buf, len(buf) > limit
}

// cutUTF8 cuts s to at most n bytes without splitting a character.
func cutUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// toUTF8 makes s valid UTF-8 (go-message decodes known charsets; anything
// left is replaced).
func toUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return strings.ToValidUTF8(s, "�")
}

// CleanFilename decodes a file name (RFC 2047 words) and strips paths and
// control characters; at most 255 bytes.
func CleanFilename(s string) string {
	if d, err := mimeDecoder.DecodeHeader(s); err == nil {
		s = d
	}
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		s = s[i+1:]
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, toUTF8(s))
	return cutUTF8(strings.TrimSpace(s), 255)
}

// mimeDecoder decodes RFC 2047 words in the charsets go-message knows.
var mimeDecoder = &mime.WordDecoder{CharsetReader: func(charset string, input io.Reader) (io.Reader, error) {
	return gomessage.CharsetReader(charset, input)
}}

// Snippet is the start of a text on one line, at most SnippetRunes
// characters (with "…" when cut).
func Snippet(text string) string {
	var b strings.Builder
	n := 0
	for _, w := range strings.Fields(text) {
		if b.Len() > 0 {
			b.WriteByte(' ')
			n++
		}
		b.WriteString(w)
		n += utf8.RuneCountInString(w)
		if n >= SnippetRunes {
			break
		}
	}
	s := toUTF8(b.String())
	if utf8.RuneCountInString(s) > SnippetRunes {
		s = string([]rune(s)[:SnippetRunes]) + "…"
	}
	return s
}

// addresses reads an address header field; unparsable values are kept as
// a name.
func addresses(h mail.Header, key string) []Address {
	out := []Address{}
	list, err := h.AddressList(key)
	if err != nil {
		if v := headerText(h, key); v != "" {
			out = append(out, Address{Name: v})
		}
		return out
	}
	for _, a := range list {
		out = append(out, Address{Name: oneLine(a.Name), Email: oneLine(a.Address)})
	}
	return out
}

// headerText is a header field decoded, on one line.
func headerText(h mail.Header, key string) string {
	v, err := h.Text(key)
	if err != nil {
		v = h.Get(key)
	}
	return oneLine(v)
}

// oneLine is s as valid UTF-8 on one line without control characters, at
// most maxField bytes.
func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, toUTF8(s))
	return cutUTF8(strings.Join(strings.Fields(s), " "), maxField)
}

// messageIDs reads the ids of a Message-ID, In-Reply-To or References
// field (the last maxIDs).
func messageIDs(h mail.Header, key string) []string {
	ids, err := h.MsgIDList(key)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id = oneLine(id); id != "" && !strings.ContainsAny(id, " <>") {
			out = append(out, id)
		}
	}
	if len(out) > maxIDs {
		out = out[len(out)-maxIDs:]
	}
	return out
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
