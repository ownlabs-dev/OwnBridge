package msgtext

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func plain(from, subject, body string) string {
	return "From: " + from + "\r\nTo: alice@example.org\r\nSubject: " + subject + "\r\nMessage-ID: <" +
		strings.ReplaceAll(subject, " ", ".") + "@example.net>\r\nDate: Mon, 02 Jan 2026 10:00:00 +0000\r\n\r\n" + body + "\r\n"
}

func parseString(t *testing.T, raw string) Message {
	t.Helper()
	m, err := Parse(strings.NewReader(raw), Options{})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// From ownmail internal/mail/client/client_test.go TestMessageAndAttachment
// (67b3447), adapted: parses the raw message directly.
func TestMessageAndAttachment(t *testing.T) {
	msg := "From: ann@example.net\r\nTo: alice@example.org\r\nSubject: =?utf-8?q?Gr=C3=BC=C3=9Fe?=\r\nMessage-ID: <m1@example.net>\r\n" +
		"References: <r0@example.net>\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n" +
		"--b\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<html><head><style>p{}</style></head><body><p>Hello <b>there</b></p><a href=\"https://example.com/x\">link</a><script>evil()</script></body></html>\r\n" +
		"--b\r\nContent-Type: text/plain; name=\"notes.txt\"\r\nContent-Disposition: attachment; filename=\"../../notes.txt\"\r\n\r\nsome notes\r\n--b--\r\n"
	m := parseString(t, msg)
	if m.Subject != "Grüße" || !m.FromHTML || !strings.Contains(m.Text, "Hello there") || !strings.Contains(m.Text, "(https://example.com/x)") ||
		strings.Contains(m.Text, "evil") || m.MessageID != "m1@example.net" || !slices.Equal(m.References, []string{"r0@example.net"}) {
		t.Fatalf("message %+v", m)
	}
	if len(m.Attachments) != 1 || m.Attachments[0].Filename != "notes.txt" || m.Attachments[0].Index != 1 || !m.HasAttachments ||
		m.Attachments[0].Size != int64(len("some notes")) {
		t.Fatalf("attachments %+v", m.Attachments)
	}
	if !m.Date.IsZero() {
		t.Fatalf("date without header: %v", m.Date)
	}
	a, err := ReadAttachment(strings.NewReader(msg), 1)
	if err != nil || string(a.Data) != "some notes" || a.ContentType != "text/plain" || a.Filename != "notes.txt" {
		t.Fatalf("attachment %+v %v", a, err)
	}
	for _, i := range []int{0, -1, 2} {
		if _, err := ReadAttachment(strings.NewReader(msg), i); err != ErrNoAttachment {
			t.Fatalf("attachment %d: %v", i, err)
		}
	}
	// Long text is cut with a note.
	long := parseString(t, plain("x@example.net", "long", strings.Repeat("a", MaxTextBytes+10)))
	if !long.TextCut || len(long.Text) != MaxTextBytes {
		t.Fatalf("cut %v %d", long.TextCut, len(long.Text))
	}
	// Cutting never splits a character.
	umlauts := parseString(t, "Content-Type: text/plain; charset=utf-8\r\n\r\n"+strings.Repeat("ü", MaxTextBytes))
	if !umlauts.TextCut || !utf8.ValidString(umlauts.Text) || len(umlauts.Text) > MaxTextBytes || len(umlauts.Text) < MaxTextBytes-1 {
		t.Fatalf("cut umlauts %v %d", umlauts.TextCut, len(umlauts.Text))
	}
	if short := parseString(t, plain("x@example.net", "short", "hi")); short.TextCut || short.Text != "hi\n" {
		t.Fatalf("short %q %v", short.Text, short.TextCut)
	}
}

func TestSummaryFields(t *testing.T) {
	raw := "From: \"Ann Example\" <ann@example.net>\r\nTo: alice@example.org, =?utf-8?q?B=C3=B6b?= <bob@example.org>\r\n" +
		"Cc: carol@example.org\r\nBcc: dave@example.org\r\nReply-To: list@example.net\r\nSubject: Weekly\r\n  plan\r\n" +
		"Date: Tue, 03 Feb 2026 11:12:13 +0100\r\nMessage-ID: <abc@example.net>\r\nIn-Reply-To: <prev@example.net>\r\n" +
		"References: <one@example.net> <prev@example.net>\r\n\r\n  First   line\r\nsecond line\r\n"
	m := parseString(t, raw)
	if !slices.Equal(m.From, []Address{{"Ann Example", "ann@example.net"}}) ||
		!slices.Equal(m.To, []Address{{"", "alice@example.org"}, {"Böb", "bob@example.org"}}) ||
		!slices.Equal(m.Cc, []Address{{"", "carol@example.org"}}) || !slices.Equal(m.Bcc, []Address{{"", "dave@example.org"}}) ||
		!slices.Equal(m.ReplyTo, []Address{{"", "list@example.net"}}) {
		t.Fatalf("addresses %+v", m)
	}
	if m.Subject != "Weekly plan" || m.MessageID != "abc@example.net" || !slices.Equal(m.InReplyTo, []string{"prev@example.net"}) ||
		!slices.Equal(m.References, []string{"one@example.net", "prev@example.net"}) {
		t.Fatalf("fields %+v", m)
	}
	if want := time.Date(2026, 2, 3, 10, 12, 13, 0, time.UTC); !m.Date.Equal(want) {
		t.Fatalf("date %v", m.Date)
	}
	if m.Snippet != "First line second line" || m.HasAttachments {
		t.Fatalf("snippet %q", m.Snippet)
	}
	// A broken address field is kept as a name.
	bad := parseString(t, "From: not <an address\r\n\r\nx")
	if len(bad.From) != 1 || bad.From[0].Email != "" || bad.From[0].Name == "" {
		t.Fatalf("broken from %+v", bad.From)
	}
	// Header only.
	h, err := Parse(strings.NewReader(raw), Options{HeaderOnly: true})
	if err != nil || h.Subject != "Weekly plan" || h.Text != "" || h.Snippet != "" {
		t.Fatalf("header only %+v %v", h, err)
	}
}

func TestCharsets(t *testing.T) {
	for _, tc := range []struct{ name, charset, body, want string }{
		{"latin1", "ISO-8859-1", "Gr\xfc\xdfe aus K\xf6ln", "Grüße aus Köln"},
		{"windows-1252", "windows-1252", "\x93quoted\x94 \x80 5", "“quoted” € 5"},
	} {
		raw := "Subject: =?" + tc.charset + "?q?Gr=FC=DFe?=\r\nContent-Type: text/plain; charset=" + tc.charset +
			"\r\nContent-Transfer-Encoding: 8bit\r\n\r\n" + tc.body
		m := parseString(t, raw)
		if m.Text != tc.want || m.Subject != "Grüße" {
			t.Errorf("%s: text %q subject %q", tc.name, m.Text, m.Subject)
		}
	}
	// Quoted-printable Windows-1252 in a multipart message, and a file name
	// in RFC 2047 words.
	raw := "Content-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\nContent-Type: text/plain; charset=windows-1252\r\n" +
		"Content-Transfer-Encoding: quoted-printable\r\n\r\nPreis: 5 =80\r\n--x\r\nContent-Type: application/pdf\r\n" +
		"Content-Disposition: attachment; filename=\"=?iso-8859-1?q?Rechnung_M=E4rz.pdf?=\"\r\n\r\n%PDF\r\n--x--\r\n"
	m := parseString(t, raw)
	if m.Text != "Preis: 5 €" || len(m.Attachments) != 1 || m.Attachments[0].Filename != "Rechnung März.pdf" {
		t.Fatalf("multipart %q %+v", m.Text, m.Attachments)
	}
	// An unknown charset keeps the part (made valid UTF-8) and the parts after it.
	raw = "Content-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\nContent-Type: text/plain; charset=x-unknown\r\n\r\nhell\xff\r\n" +
		"--x\r\nContent-Type: image/png\r\nContent-Disposition: attachment; filename=a.png\r\n\r\nPNG\r\n--x--\r\n"
	m = parseString(t, raw)
	if !utf8.ValidString(m.Text) || !strings.HasPrefix(m.Text, "hell") || len(m.Attachments) != 1 {
		t.Fatalf("unknown charset %q %+v", m.Text, m.Attachments)
	}
}

func TestAttachmentsInlineAndLimits(t *testing.T) {
	big := bytes.Repeat([]byte("A"), MaxAttachmentBytes+1)
	raw := "Content-Type: multipart/related; boundary=r\r\n\r\n--r\r\nContent-Type: text/html\r\n\r\n<p>pic <img src=cid:p1></p>\r\n" +
		"--r\r\nContent-Type: image/png\r\nContent-Id: <p1>\r\n\r\nPNGDATA\r\n" +
		"--r\r\nContent-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=big.bin\r\n\r\n" + string(big) + "\r\n--r--\r\n"
	m := parseString(t, raw)
	if len(m.Attachments) != 2 || !m.Attachments[0].Inline || m.Attachments[1].Inline || m.Attachments[1].Size != int64(len(big)) ||
		!m.HasAttachments || m.Text != "pic" {
		t.Fatalf("attachments %+v text %q", m.Attachments, m.Text)
	}
	if a, err := ReadAttachment(strings.NewReader(raw), 1); err != nil || string(a.Data) != "PNGDATA" || !a.Inline {
		t.Fatalf("inline %+v %v", a, err)
	}
	if _, err := ReadAttachment(strings.NewReader(raw), 2); err != ErrAttachmentTooLarge {
		t.Fatalf("big: %v", err)
	}
}

func TestHeaderTooLong(t *testing.T) {
	raw := "Subject: " + strings.Repeat("x", MaxHeaderBytes) + "\r\n\r\nbody"
	if _, err := Parse(strings.NewReader(raw), Options{}); !errors.Is(err, ErrHeaderTooLong) {
		t.Fatalf("got %v", err)
	}
}

func TestSnippet(t *testing.T) {
	if s := Snippet("  a\n\nb\tc "); s != "a b c" {
		t.Fatalf("%q", s)
	}
	long := Snippet(strings.Repeat("wörd ", 100))
	if utf8.RuneCountInString(long) != SnippetRunes+1 || !strings.HasSuffix(long, "…") {
		t.Fatalf("%q", long)
	}
	if s := Snippet("bad \xff byte"); !utf8.ValidString(s) {
		t.Fatalf("%q", s)
	}
}

func TestCleanFilename(t *testing.T) {
	for in, want := range map[string]string{
		"../../etc/passwd":          "passwd",
		`C:\x\report.doc`:           "report.doc",
		"a\x00b\nc.txt":             "abc.txt",
		"=?utf-8?q?M=C3=A4rz.pdf?=": "März.pdf",
	} {
		if got := CleanFilename(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// FuzzParse: malformed MIME never panics, and what comes out is valid UTF-8
// within the limits.
func FuzzParse(f *testing.F) {
	f.Add([]byte(plain("a@b.c", "s", "body")))
	f.Add([]byte("Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\nContent-Type: text/html\r\n\r\n<p>x\r\n--b\r\nContent-Disposition: attachment; filename==?x?q?y?=\r\n\r\nz\r\n--b--\r\n"))
	f.Add([]byte("Content-Type: multipart/alternative; boundary=\"\"\r\nContent-Transfer-Encoding: base64\r\n\r\n--\r\n"))
	f.Add([]byte("Content-Type: text/plain; charset=utf-7\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n=ZZ=\r\n"))
	f.Add([]byte("Content-Type: message/rfc822\r\n\r\nContent-Type: multipart/mixed; boundary=a\r\n\r\n--a\r\n"))
	f.Add([]byte(nested(30, "deep")))
	f.Fuzz(func(t *testing.T, raw []byte) {
		m, err := Parse(bytes.NewReader(raw), Options{TextLimit: 1000})
		if err != nil {
			return
		}
		if len(m.Text) > 1000 || !utf8.ValidString(m.Text) || !utf8.ValidString(m.Subject) || !utf8.ValidString(m.Snippet) {
			t.Fatalf("bad output %+v", m)
		}
		for _, a := range m.Attachments {
			if !utf8.ValidString(a.Filename) || strings.ContainsAny(a.Filename, "/\\\r\n") {
				t.Fatalf("bad filename %q", a.Filename)
			}
			ReadAttachment(bytes.NewReader(raw), a.Index)
		}
	})
}
