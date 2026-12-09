// Package compose builds the messages OwnBridge sends or stores as drafts:
// drafts, replies and forwards. It builds every message itself (Date,
// Message-ID, MIME, encoded header fields); callers never hand in raw
// header fields, and a line break in any value that becomes a header field
// is refused.
//
// From ownmail internal/mail/client/compose.go and the building parts of
// send.go (67b3447), adapted: no mailbox or directory (the caller decides
// the sender), Build returns the envelope recipients and the Message-ID,
// line breaks in header values are refused instead of replaced, addresses
// are checked strictly and international domains are sent as punycode.
package compose

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-message/mail"
	"golang.org/x/net/idna"

	"github.com/ownlabs-dev/ownbridge/internal/msgtext"
)

// Limits of a composed message.
const (
	MaxSubjectRunes = 998
	// MaxTextBytes bounds Text and HTML each.
	MaxTextBytes = 4 << 20
	// MaxAttachmentBytes bounds the decoded attachments of one message
	// together (OwnMail's MaxSendAttachmentBytes).
	MaxAttachmentBytes = 20 << 20
	// MaxForwardBytes bounds a message attached when forwarding.
	MaxForwardBytes = MaxAttachmentBytes
	// DefaultMaxRecipients is Options.MaxRecipients when it is 0 (OwnMail's
	// default limit).
	DefaultMaxRecipients = 100
	// maxReplyTo bounds the Reply-To addresses.
	maxReplyTo = 10
	// maxReferences is the most ids kept in References.
	maxReferences = 100
	// maxNameRunes bounds a display name.
	maxNameRunes = 200
)

// InvalidError is a mistake in the caller's input, with a text for people.
type InvalidError struct{ Msg string }

func (e *InvalidError) Error() string { return e.Msg }

func invalid(format string, args ...any) error {
	return &InvalidError{Msg: fmt.Sprintf(format, args...)}
}

// Draft is a message being written. Addresses are "ann@example.com" or
// "Ann <ann@example.com>".
type Draft struct {
	// From is the sender address, checked by the caller.
	From string
	To   []string
	Cc   []string
	Bcc  []string
	// ReplyTo are the addresses replies should go to (none: the sender).
	ReplyTo []string
	Subject string
	Text    string
	// HTML is an optional HTML version of Text.
	HTML string
	// InReplyTo and References are message ids (with or without angle
	// brackets), for replies.
	InReplyTo  string
	References []string
}

// OutAttachment is a file attached to a message.
type OutAttachment struct {
	Filename    string
	ContentType string
	Data        []byte
	// Verbatim: a whole message attached as it is (message/rfc822, 8bit),
	// only for forwarding. Attachments callers hand in that claim to be
	// messages go as files (base64) instead.
	Verbatim bool
}

// Options are what the caller decides about a message beyond the Draft.
type Options struct {
	// MessageIDDomain names the host in the Message-ID (required).
	MessageIDDomain string
	// Date is the Date header; zero means now.
	Date time.Time
	// KeepBcc keeps the Bcc header (a draft); sent messages leave it out.
	KeepBcc bool
	// DraftFlag: the message is a draft, which may have no recipients yet.
	DraftFlag bool
	// FromName, when set, is the name shown with the sender address.
	FromName string
	// Sender, when set, is the Sender header (sending on behalf).
	Sender string
	// MaxRecipients bounds To, Cc and Bcc together; 0 means
	// DefaultMaxRecipients.
	MaxRecipients int
	// MaxBytes, when above 0, bounds the size of the built message (the
	// server's limit).
	MaxBytes int64
}

// Build makes the message for d with the attachments. It returns the
// message, the envelope recipients (To, Cc and Bcc, lowercased, without
// repeats; Bcc is among them even when it is left out of the header) and
// the Message-ID without angle brackets.
func Build(d Draft, atts []OutAttachment, o Options) (msg []byte, envelopeRcpt []string, messageID string, err error) {
	host, err := hostname(o.MessageIDDomain)
	if err != nil {
		return nil, nil, "", err
	}
	maxRcpt := o.MaxRecipients
	if maxRcpt <= 0 {
		maxRcpt = DefaultMaxRecipients
	}
	var h mail.Header
	date := o.Date
	if date.IsZero() {
		date = time.Now()
	}
	h.SetDate(date)
	messageID = newMessageID(host)
	h.SetMessageID(messageID)

	if err := oneLine("the sender address", d.From); err != nil {
		return nil, nil, "", err
	}
	from, err := ParseAddress(d.From)
	if err != nil {
		return nil, nil, "", invalid("the sender address is not valid")
	}
	if o.FromName != "" {
		if err := checkName(o.FromName); err != nil {
			return nil, nil, "", err
		}
		from.Name = strings.TrimSpace(o.FromName)
	}
	h.SetAddressList("From", []*mail.Address{from})
	if o.Sender != "" {
		s, err := ParseAddress(o.Sender)
		if err != nil {
			return nil, nil, "", invalid("the sender address is not valid")
		}
		h.SetAddressList("Sender", []*mail.Address{{Address: s.Address}})
	}

	for _, f := range []struct {
		key  string
		list []string
	}{{"To", d.To}, {"Cc", d.Cc}, {"Bcc", d.Bcc}} {
		l, err := ParseAddresses(f.list, maxRcpt)
		if err != nil {
			return nil, nil, "", err
		}
		for _, a := range l {
			if addr := strings.ToLower(a.Address); !slices.Contains(envelopeRcpt, addr) {
				envelopeRcpt = append(envelopeRcpt, addr)
			}
		}
		if len(l) > 0 && (f.key != "Bcc" || o.KeepBcc) {
			h.SetAddressList(f.key, l)
		}
	}
	if len(envelopeRcpt) > maxRcpt {
		return nil, nil, "", invalid("at most %d recipients", maxRcpt)
	}
	if len(envelopeRcpt) == 0 && !o.DraftFlag {
		return nil, nil, "", invalid("name at least one recipient in to, cc or bcc")
	}
	if len(d.ReplyTo) > 0 {
		l, err := ParseAddresses(d.ReplyTo, maxReplyTo)
		if err != nil {
			return nil, nil, "", err
		}
		h.SetAddressList("Reply-To", l)
	}

	if err := oneLine("the subject", d.Subject); err != nil {
		return nil, nil, "", err
	}
	subject := strings.TrimSpace(toUTF8(d.Subject))
	if utf8.RuneCountInString(subject) > MaxSubjectRunes {
		return nil, nil, "", invalid("the subject is too long")
	}
	if strings.ContainsFunc(subject, isControl) {
		return nil, nil, "", invalid("the subject must not contain control characters")
	}
	h.SetSubject(subject)
	if strings.TrimSpace(d.InReplyTo) != "" {
		id, err := msgID(d.InReplyTo)
		if err != nil {
			return nil, nil, "", err
		}
		h.SetMsgIDList("In-Reply-To", []string{id})
	}
	var refs []string
	for _, r := range d.References {
		if strings.TrimSpace(r) == "" {
			continue
		}
		id, err := msgID(r)
		if err != nil {
			return nil, nil, "", err
		}
		refs = append(refs, id)
	}
	if len(refs) > maxReferences {
		refs = refs[len(refs)-maxReferences:]
	}
	h.SetMsgIDList("References", refs)

	if len(d.Text) > MaxTextBytes || len(d.HTML) > MaxTextBytes {
		return nil, nil, "", invalid("the text is too long")
	}
	total := 0
	for _, a := range atts {
		if err := oneLine("an attachment's file name", a.Filename); err != nil {
			return nil, nil, "", err
		}
		if err := oneLine("an attachment's content type", a.ContentType); err != nil {
			return nil, nil, "", err
		}
		total += len(a.Data)
	}
	if total > MaxAttachmentBytes || (o.MaxBytes > 0 && int64(total) > o.MaxBytes) {
		return nil, nil, "", invalid("the attachments are larger than %s together", sizeText(min(int64(MaxAttachmentBytes), positiveOr(o.MaxBytes, MaxAttachmentBytes))))
	}

	var buf bytes.Buffer
	if err := write(&buf, h, d, atts); err != nil {
		return nil, nil, "", err
	}
	if o.MaxBytes > 0 && int64(buf.Len()) > o.MaxBytes {
		return nil, nil, "", invalid("the message is larger than the %s the mail server accepts", sizeText(o.MaxBytes))
	}
	return buf.Bytes(), envelopeRcpt, messageID, nil
}

// write writes the message: text only, text and HTML as alternatives, or
// multipart/mixed with the attachments.
func write(buf *bytes.Buffer, h mail.Header, d Draft, atts []OutAttachment) error {
	if len(atts) == 0 && d.HTML == "" {
		h.SetContentType("text/plain", map[string]string{"charset": "utf-8"})
		w, err := mail.CreateSingleInlineWriter(buf, h)
		if err != nil {
			return err
		}
		io.WriteString(w, toUTF8(d.Text))
		return w.Close()
	}
	mw, err := mail.CreateWriter(buf, h)
	if err != nil {
		return err
	}
	if err := writeText(mw, d); err != nil {
		return err
	}
	for _, a := range atts {
		if err := writeAttachment(mw, a); err != nil {
			return err
		}
	}
	return mw.Close()
}

// writeText writes the text part (and the HTML as its alternative).
func writeText(mw *mail.Writer, d Draft) error {
	if d.HTML == "" {
		var ph mail.InlineHeader
		ph.SetContentType("text/plain", map[string]string{"charset": "utf-8"})
		pw, err := mw.CreateSingleInline(ph)
		if err != nil {
			return err
		}
		io.WriteString(pw, toUTF8(d.Text))
		return pw.Close()
	}
	tw, err := mw.CreateInline()
	if err != nil {
		return err
	}
	for _, part := range []struct{ ct, body string }{{"text/plain", d.Text}, {"text/html", d.HTML}} {
		var ph mail.InlineHeader
		ph.SetContentType(part.ct, map[string]string{"charset": "utf-8"})
		pw, err := tw.CreatePart(ph)
		if err != nil {
			return err
		}
		io.WriteString(pw, toUTF8(part.body))
		if err := pw.Close(); err != nil {
			return err
		}
	}
	return tw.Close()
}

// writeAttachment writes one attachment. A forwarded message (Verbatim)
// is kept as it is (message/rfc822, 8bit, as RFC 2046 wants); everything
// else is base64, and a message/rfc822 handed in by a caller goes as a file
// (RFC 2046 forbids base64 for message/rfc822, and its bytes are not
// checked).
func writeAttachment(mw *mail.Writer, a OutAttachment) error {
	var ah mail.AttachmentHeader
	ct := attachmentType(a.ContentType)
	if ct == "message/rfc822" && !a.Verbatim {
		ct = "application/octet-stream"
	}
	ah.SetContentType(ct, nil)
	if name := msgtext.CleanFilename(a.Filename); name != "" {
		ah.SetFilename(name)
	}
	if ct == "message/rfc822" {
		ah.Set("Content-Transfer-Encoding", "8bit")
	}
	aw, err := mw.CreateAttachment(ah)
	if err != nil {
		return err
	}
	if _, err := aw.Write(a.Data); err != nil {
		return err
	}
	return aw.Close()
}

// attachmentType is a valid media type without parameters, or
// application/octet-stream.
func attachmentType(s string) string {
	mt, _, err := mime.ParseMediaType(strings.TrimSpace(s))
	if err != nil || !strings.Contains(mt, "/") || strings.HasPrefix(mt, "multipart/") {
		return "application/octet-stream"
	}
	return mt
}

// oneLine refuses a header value with a line break (or NUL): the start of
// an injected header field.
func oneLine(what, s string) error {
	if strings.ContainsAny(s, "\r\n\x00") {
		return invalid("%s must be on one line", what)
	}
	return nil
}

// checkName checks a display name: one line, at most maxNameRunes, no
// control characters.
func checkName(s string) error {
	if err := oneLine("the sender name", s); err != nil {
		return err
	}
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > maxNameRunes || strings.ContainsFunc(s, isControl) {
		return invalid("the sender name must be one line of at most %d characters", maxNameRunes)
	}
	return nil
}

// msgID reads a message id with or without angle brackets.
func msgID(s string) (string, error) {
	if err := oneLine("a message id", s); err != nil {
		return "", err
	}
	id := strings.TrimSpace(s)
	id = strings.TrimSuffix(strings.TrimPrefix(id, "<"), ">")
	if id == "" || len(id) > 998 || strings.ContainsFunc(id, func(r rune) bool {
		return r <= ' ' || r >= 0x7f || r == '<' || r == '>'
	}) {
		return "", invalid("%q is not a message id", cut(s, 100))
	}
	return id, nil
}

// hostname checks the Message-ID domain and returns it in ASCII.
func hostname(s string) (string, error) {
	if s == "" || strings.ContainsAny(s, "\r\n\x00") {
		return "", errors.New("compose: no valid Message-ID domain")
	}
	h, err := idna.Lookup.ToASCII(strings.TrimSuffix(s, "."))
	if err != nil || h == "" {
		return "", errors.New("compose: no valid Message-ID domain")
	}
	return h, nil
}

// newMessageID is a random Message-ID at host.
func newMessageID(host string) string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b) + "@" + host
}

func isControl(r rune) bool { return r < ' ' && r != '\t' || r == 0x7f }

// toUTF8 makes s valid UTF-8.
func toUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return strings.ToValidUTF8(s, "�")
}

// cut is s cut to at most n bytes, with "…" when it was longer.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return cutUTF8(s, n) + "…"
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

func positiveOr(v, def int64) int64 {
	if v > 0 {
		return v
	}
	return def
}

// sizeText is a size for people ("20 MB", "512 KB").
func sizeText(n int64) string {
	if n >= 1<<20 {
		return fmt.Sprintf("%d MB", n>>20)
	}
	return fmt.Sprintf("%d KB", max(n>>10, 1))
}
