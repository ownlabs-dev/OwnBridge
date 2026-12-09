package compose

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/msgtext"
)

var opts = Options{MessageIDDomain: "bridge.example.net", Date: time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)}

func header(msg []byte) string { return string(bytes.SplitN(msg, []byte("\r\n\r\n"), 2)[0]) }

func parsed(t *testing.T, msg []byte) msgtext.Message {
	t.Helper()
	m, err := msgtext.Parse(bytes.NewReader(msg), msgtext.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func isInvalid(err error) bool {
	var ie *InvalidError
	return errors.As(err, &ie)
}

func TestBuildPlain(t *testing.T) {
	d := Draft{From: "Alice <alice@example.org>", To: []string{"Bob <bob@example.org>", "carol@Example.ORG"},
		Cc: []string{"=?utf-8?q?J=C3=B6rg?= <joerg@example.net>"}, Bcc: []string{"secret@example.net", "BOB@example.org"},
		ReplyTo: []string{"list@example.org"}, Subject: "Grüße", Text: "Hello\nthere", InReplyTo: "<prev@example.net>",
		References: []string{"first@example.net", " <prev@example.net> ", ""}}
	msg, rcpt, id, err := Build(d, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rcpt, []string{"bob@example.org", "carol@example.org", "joerg@example.net", "secret@example.net"}) {
		t.Fatalf("envelope %v", rcpt)
	}
	if !strings.HasSuffix(id, "@bridge.example.net") || len(id) < 32 {
		t.Fatalf("message id %q", id)
	}
	h := header(msg)
	if strings.Contains(h, "Bcc") || strings.Contains(h, "secret@") {
		t.Fatalf("Bcc in a sent message:\n%s", h)
	}
	m := parsed(t, msg)
	if m.Subject != "Grüße" || m.Text != "Hello\nthere" || m.MessageID != id || m.InReplyTo[0] != "prev@example.net" ||
		!slices.Equal(m.References, []string{"first@example.net", "prev@example.net"}) || !m.Date.Equal(opts.Date) ||
		!slices.Equal(m.From, []msgtext.Address{{Name: "Alice", Email: "alice@example.org"}}) || len(m.To) != 2 ||
		!slices.Equal(m.Cc, []msgtext.Address{{Name: "Jörg", Email: "joerg@example.net"}}) || m.ReplyTo[0].Email != "list@example.org" {
		t.Fatalf("parsed %+v", m)
	}
}

// A draft keeps Bcc in the header; a sent message never has it; both have
// it in the envelope.
func TestBccDraftAndSent(t *testing.T) {
	d := Draft{From: "alice@example.org", Bcc: []string{"hidden@example.net"}, Subject: "s", Text: "t"}
	sent, rcpt, _, err := Build(d, nil, opts)
	if err != nil || strings.Contains(string(sent), "hidden@") || !slices.Equal(rcpt, []string{"hidden@example.net"}) {
		t.Fatalf("sent: %v %v\n%s", rcpt, err, sent)
	}
	o := opts
	o.KeepBcc, o.DraftFlag = true, true
	draft, rcpt, _, err := Build(d, nil, o)
	if err != nil || !slices.Equal(rcpt, []string{"hidden@example.net"}) {
		t.Fatal(err)
	}
	if m := parsed(t, draft); !slices.Equal(m.Bcc, []msgtext.Address{{Name: "", Email: "hidden@example.net"}}) {
		t.Fatalf("draft bcc %+v", m.Bcc)
	}
	// A draft may have no recipient yet; a message to send must have one.
	if _, _, _, err := Build(Draft{From: "alice@example.org"}, nil, o); err != nil {
		t.Fatalf("empty draft: %v", err)
	}
	if _, _, _, err := Build(Draft{From: "alice@example.org"}, nil, opts); !isInvalid(err) {
		t.Fatalf("no recipient: %v", err)
	}
}

// No value that becomes a header field may carry a line break.
func TestHeaderInjection(t *testing.T) {
	base := Draft{From: "alice@example.org", To: []string{"bob@example.org"}, Subject: "ok", Text: "line\r\nbreaks are fine here"}
	if _, _, _, err := Build(base, nil, opts); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Draft, *[]OutAttachment, *Options){
		"subject":    func(d *Draft, _ *[]OutAttachment, _ *Options) { d.Subject = "plan\r\nBcc: evil@example.net" },
		"subject lf": func(d *Draft, _ *[]OutAttachment, _ *Options) { d.Subject = "plan\nX-Evil: 1" },
		"subject cr": func(d *Draft, _ *[]OutAttachment, _ *Options) { d.Subject = "plan\rX-Evil: 1" },
		"from":       func(d *Draft, _ *[]OutAttachment, _ *Options) { d.From = "alice@example.org\r\nBcc: evil@example.net" },
		"to": func(d *Draft, _ *[]OutAttachment, _ *Options) {
			d.To = []string{"Bob\r\nBcc: evil@example.net <bob@example.org>"}
		},
		"cc":       func(d *Draft, _ *[]OutAttachment, _ *Options) { d.Cc = []string{"bob@example.org\n"} },
		"bcc":      func(d *Draft, _ *[]OutAttachment, _ *Options) { d.Bcc = []string{"\nbob@example.org"} },
		"reply-to": func(d *Draft, _ *[]OutAttachment, _ *Options) { d.ReplyTo = []string{"a@example.org\r\nX: y"} },
		"in-reply-to": func(d *Draft, _ *[]OutAttachment, _ *Options) {
			d.InReplyTo = "<a@example.org>\r\nBcc: evil@example.net"
		},
		"references": func(d *Draft, _ *[]OutAttachment, _ *Options) { d.References = []string{"a@b\r\nX: y"} },
		"filename": func(_ *Draft, a *[]OutAttachment, _ *Options) {
			*a = []OutAttachment{{Filename: "a.txt\r\nX-Evil: 1", ContentType: "text/plain", Data: []byte("x")}}
		},
		"content type": func(_ *Draft, a *[]OutAttachment, _ *Options) {
			*a = []OutAttachment{{Filename: "a.txt", ContentType: "text/plain\r\nX-Evil: 1", Data: []byte("x")}}
		},
		"from name": func(_ *Draft, _ *[]OutAttachment, o *Options) { o.FromName = "Alice\r\nBcc: evil@example.net" },
		"sender":    func(_ *Draft, _ *[]OutAttachment, o *Options) { o.Sender = "a@example.org\r\nX: y" },
		"nul":       func(d *Draft, _ *[]OutAttachment, _ *Options) { d.Subject = "a\x00b" },
		"control":   func(d *Draft, _ *[]OutAttachment, _ *Options) { d.Subject = "a\x1bb" },
	} {
		d, o := base, opts
		var atts []OutAttachment
		change(&d, &atts, &o)
		msg, _, _, err := Build(d, atts, o)
		if !isInvalid(err) {
			t.Errorf("%s: accepted (%v)\n%s", name, err, msg)
		}
	}
	// A bad Message-ID domain is the caller's mistake, not the person's.
	for _, dom := range []string{"", "x\r\ny", "a b"} {
		o := opts
		o.MessageIDDomain = dom
		if _, _, _, err := Build(base, nil, o); err == nil || isInvalid(err) {
			t.Errorf("domain %q: %v", dom, err)
		}
	}
}

func TestAddresses(t *testing.T) {
	for in, want := range map[string]string{
		"ann@example.com":                  "ann@example.com",
		"Ann <ann@example.com>":            "ann@example.com",
		"  Ann Example <Ann@EXAMPLE.com>":  "Ann@example.com",
		"ann@bücher.de":                    "ann@xn--bcher-kva.de",
		"\"Müller, Ann\" <ann@münchen.de>": "ann@xn--mnchen-3ya.de",
		"a.b+tag@example.com":              "a.b+tag@example.com",
		"root@localhost":                   "root@localhost",
	} {
		a, err := ParseAddress(in)
		if err != nil || a.Address != want {
			t.Errorf("%q: %v %v", in, a, err)
		}
	}
	if a, _ := ParseAddress("\"Müller, Ann\" <ann@example.com>"); a.Name != "Müller, Ann" {
		t.Errorf("name %q", a.Name)
	}
	for _, bad := range []string{"", "not an address", "a@", "@b.c", "a@b@c.d", "jörg@example.com", "a..b@example.com",
		".a@example.com", "a@[1.2.3.4]", "\"a b\"@example.com", "a@nodot", "a@-x.com", strings.Repeat("a", 65) + "@example.com",
		"a@" + strings.Repeat("b", 250) + ".com"} {
		if a, err := ParseAddress(bad); !isInvalid(err) {
			t.Errorf("%q accepted: %v", bad, a)
		}
	}
	if NormalizeAddress("Ann <Ann@Bücher.DE>") != "ann@xn--bcher-kva.de" || NormalizeAddress("x") != "" {
		t.Fatal("normalize")
	}
	// Recipient limits.
	many := make([]string, 6)
	for i := range many {
		many[i] = string(rune('a'+i)) + "@example.org"
	}
	o := opts
	o.MaxRecipients = 5
	if _, _, _, err := Build(Draft{From: "x@example.org", To: many[:3], Cc: many[3:]}, nil, o); !isInvalid(err) {
		t.Fatalf("too many recipients: %v", err)
	}
	if _, _, _, err := Build(Draft{From: "x@example.org", To: many[:3], Cc: many[2:5]}, nil, o); err != nil {
		t.Fatalf("repeats count once: %v", err)
	}
}

// From ownmail's send tests (67b3447), adapted: the parts of a message
// with HTML and attachments.
func TestBuildAttachments(t *testing.T) {
	d := Draft{From: "alice@example.org", To: []string{"bob@example.org"}, Subject: "files", Text: "see attached", HTML: "<p>see <b>attached</b></p>"}
	atts := []OutAttachment{
		{Filename: "../report.pdf", ContentType: "application/pdf; name=x", Data: []byte("%PDF-1.7")},
		{Filename: "evil.eml", ContentType: "message/rfc822", Data: []byte("From: x\r\n\r\ny")},
		{Filename: "", ContentType: "multipart/mixed", Data: []byte("zz")},
	}
	msg, _, _, err := Build(d, atts, opts)
	if err != nil {
		t.Fatal(err)
	}
	m := parsed(t, msg)
	if m.Text != "see attached" || m.FromHTML || len(m.Attachments) != 3 {
		t.Fatalf("parsed %+v", m)
	}
	want := []msgtext.Attachment{
		{Index: 1, Filename: "report.pdf", ContentType: "application/pdf", Size: 8},
		{Index: 2, Filename: "evil.eml", ContentType: "application/octet-stream", Size: 12},
		{Index: 3, Filename: "", ContentType: "application/octet-stream", Size: 2},
	}
	if !slices.Equal(m.Attachments, want) {
		t.Fatalf("attachments %+v", m.Attachments)
	}
	a, err := msgtext.ReadAttachment(bytes.NewReader(msg), 1)
	if err != nil || string(a.Data) != "%PDF-1.7" {
		t.Fatalf("attachment %v %v", a, err)
	}
	// Size caps.
	o := opts
	o.MaxBytes = 1000
	big := []OutAttachment{{Filename: "a.bin", Data: make([]byte, 2000)}}
	if _, _, _, err := Build(d, big, o); !isInvalid(err) {
		t.Fatalf("attachments over the cap: %v", err)
	}
	if _, _, _, err := Build(Draft{From: "a@example.org", To: []string{"b@example.org"}, Text: strings.Repeat("x", 2000)}, nil, o); !isInvalid(err) {
		t.Fatalf("message over the cap: %v", err)
	}
	if _, _, _, err := Build(d, []OutAttachment{{Data: make([]byte, MaxAttachmentBytes+1)}}, opts); !isInvalid(err) {
		t.Fatalf("attachments over the limit: %v", err)
	}
	if _, _, _, err := Build(Draft{From: "a@example.org", To: []string{"b@example.org"}, Text: strings.Repeat("x", MaxTextBytes+1)}, nil, opts); !isInvalid(err) {
		t.Fatalf("text over the limit: %v", err)
	}
	if _, _, _, err := Build(Draft{From: "a@example.org", To: []string{"b@example.org"}, Subject: strings.Repeat("ü", MaxSubjectRunes+1)}, nil, opts); !isInvalid(err) {
		t.Fatalf("long subject: %v", err)
	}
}

// From ownmail internal/mail/mcpd/send_test.go TestSendDraftAndReplyAndForward
// (67b3447), adapted: Reply and Forward on the raw message, without sending.
func TestReplyAndForward(t *testing.T) {
	orig := []byte("From: Carol <carol@example.org>\r\nTo: alice@example.org, Bob <bob@example.org>\r\nCc: friend@remote.test, ALICE@Example.org\r\n" +
		"Subject: Lunch\r\nDate: Fri, 02 Jan 2026 10:00:00 +0000\r\nMessage-ID: <lunch@example.org>\r\nReferences: <start@example.org>\r\n\r\nShall we?\r\n> earlier\r\n")
	self := []string{"Alice <alice@example.org>", "alias@example.org"}
	d, err := Reply(orig, true, self)
	if err != nil {
		t.Fatal(err)
	}
	if d.Subject != "Re: Lunch" || d.InReplyTo != "lunch@example.org" || !slices.Equal(d.References, []string{"start@example.org", "lunch@example.org"}) ||
		!slices.Equal(d.To, []string{`"Carol" <carol@example.org>`}) || !slices.Equal(d.Cc, []string{`"Bob" <bob@example.org>`, "<friend@remote.test>"}) {
		t.Fatalf("reply all %+v", d)
	}
	if want := "\n\nOn Fri, 2 Jan 2026 at 10:00 UTC, Carol wrote:\n> Shall we?\n>> earlier\n"; d.Text != want {
		t.Fatalf("quote %q", d.Text)
	}
	d.From, d.Text = "alice@example.org", "Yes!"+d.Text
	msg, rcpt, _, err := Build(d, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	h := header(msg)
	for _, want := range []string{"Subject: Re: Lunch", "In-Reply-To: <lunch@example.org>", "References: <start@example.org> <lunch@example.org>"} {
		if !strings.Contains(h, want) {
			t.Errorf("reply lacks %q:\n%s", want, h)
		}
	}
	if slices.Contains(rcpt, "alice@example.org") || len(rcpt) != 3 {
		t.Fatalf("reply all includes the own address: %v", rcpt)
	}
	// Reply to the sender only, to Reply-To when there is one.
	d, _ = Reply(orig, false, self)
	if !slices.Equal(d.To, []string{`"Carol" <carol@example.org>`}) || len(d.Cc) != 0 {
		t.Fatalf("reply %+v", d)
	}
	withReplyTo := append([]byte("Reply-To: list@example.org\r\n"), orig...)
	if d, _ := Reply(withReplyTo, false, self); !slices.Equal(d.To, []string{"<list@example.org>"}) {
		t.Fatalf("reply-to %+v", d)
	}
	// Answering one's own message goes to its recipients; "Re: " is not doubled.
	own := []byte("From: alice@example.org\r\nTo: bob@example.org\r\nSubject: RE: plan\r\nIn-Reply-To: <x@example.org>\r\n\r\nhi\r\n")
	d, _ = Reply(own, false, self)
	if !slices.Equal(d.To, []string{"<bob@example.org>"}) || d.Subject != "RE: plan" || !slices.Equal(d.References, []string{"x@example.org"}) ||
		d.InReplyTo != "" || !strings.HasPrefix(d.Text, "\n\nalice@example.org wrote:\n> hi") {
		t.Fatalf("own %+v", d)
	}
	if _, err := Reply([]byte("Subject: "+strings.Repeat("x", msgtext.MaxHeaderBytes)), false, nil); !isInvalid(err) {
		t.Fatalf("broken message: %v", err)
	}

	// Forward: the original goes along whole.
	fd, att, err := Forward(orig)
	if err != nil {
		t.Fatal(err)
	}
	if fd.Subject != "Fwd: Lunch" || att.Filename != "Lunch.eml" || att.ContentType != "message/rfc822" || !att.Verbatim || !bytes.Equal(att.Data, orig) {
		t.Fatalf("forward %+v %+v", fd, att.Filename)
	}
	fd.From, fd.To, fd.Text = "alice@example.org", []string{"carol@example.org"}, "FYI"
	msg, _, _, err = Build(fd, []OutAttachment{att}, opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Subject: Fwd: Lunch", "Content-Type: message/rfc822", "FYI", "Message-ID: <lunch@example.org>"} {
		if !strings.Contains(string(msg), want) {
			t.Errorf("forward lacks %q:\n%s", want, msg)
		}
	}
	if _, _, err := Forward(make([]byte, MaxForwardBytes+1)); !isInvalid(err) {
		t.Fatalf("large forward: %v", err)
	}
	if _, att, _ := Forward([]byte("Subject: a/b\\c\r\n\r\nx")); att.Filename != "c.eml" {
		t.Fatalf("forward name %q", att.Filename)
	}
	if _, att, _ := Forward([]byte("\r\nx")); att.Filename != "message.eml" {
		t.Fatalf("forward name %q", att.Filename)
	}
}

// FuzzReply: malformed messages never panic Reply or Forward, and a reply
// to valid addresses always builds.
func FuzzReply(f *testing.F) {
	f.Add([]byte("From: =?utf-8?q?J=C3=B6rg_=22x=22?= <j@example.org>\r\nTo: a@example.org, \"B, C\" <b@example.org>\r\nSubject: hi\r\nMessage-ID: <m@x>\r\n\r\nbody\r\n"))
	f.Add([]byte("From: a@b\r\nReferences: <a> <b> junk\r\nIn-Reply-To: <\r\n\r\n"))
	f.Add([]byte("Content-Type: multipart/mixed; boundary=b\r\nFrom: x@example.org\r\n\r\n--b\r\n\r\n>quoted\r\n--b--"))
	f.Fuzz(func(t *testing.T, raw []byte) {
		Forward(raw)
		d, err := Reply(raw, true, []string{"a@example.org"})
		if err != nil {
			return
		}
		d.From = "a@example.org"
		o := opts
		o.DraftFlag = true
		if _, _, _, err := Build(d, nil, o); err != nil {
			t.Fatalf("reply does not build: %v\n%+v", err, d)
		}
	})
}
