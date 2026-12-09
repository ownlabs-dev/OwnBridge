package compose

import (
	"bytes"
	"slices"
	"strings"

	"github.com/emersion/go-message/mail"

	"github.com/ownlabs-dev/ownbridge/internal/msgtext"
)

// Reply is a draft answering the raw message original: to its Reply-To
// (or From), with replyAll the other recipients in Cc, never one of the
// self addresses (the account's own), "Re: " subject, In-Reply-To and
// References, and the original text quoted below. Addresses of the
// original that are not valid are left out.
//
// From ownmail internal/mail/client/send.go Reply (67b3447), adapted:
// reads the raw message; own addresses are a list instead of the directory.
func Reply(original []byte, replyAll bool, self []string) (Draft, error) {
	m, err := msgtext.Parse(bytes.NewReader(original), msgtext.Options{})
	if err != nil {
		return Draft{}, invalid("the message could not be read")
	}
	mine := map[string]bool{}
	for _, s := range self {
		if n := NormalizeAddress(s); n != "" {
			mine[n] = true
		}
	}
	to := m.ReplyTo
	if len(to) == 0 {
		to = m.From
	}
	d := Draft{Subject: prefixed("Re: ", m.Subject), InReplyTo: m.MessageID}
	seen := map[string]bool{}
	addTo := func(list *[]string, as []msgtext.Address) {
		for _, a := range as {
			p, err := ParseAddress((&mail.Address{Name: a.Name, Address: a.Email}).String())
			if err != nil {
				continue
			}
			addr := strings.ToLower(p.Address)
			if seen[addr] || mine[addr] {
				continue
			}
			seen[addr] = true
			*list = append(*list, p.String())
		}
	}
	addTo(&d.To, to)
	if replyAll {
		addTo(&d.Cc, m.To)
		addTo(&d.Cc, m.Cc)
	}
	if len(d.To) == 0 && len(d.Cc) == 0 {
		// Answering one's own message: to its recipients.
		addTo(&d.To, m.To)
	}
	refs := append(slices.Clone(m.References), m.MessageID)
	if len(m.References) == 0 && len(m.InReplyTo) > 0 {
		refs = append(slices.Clone(m.InReplyTo[:1]), m.MessageID)
	}
	for _, r := range refs {
		if r != "" {
			d.References = append(d.References, r)
		}
	}
	if len(d.References) > maxReferences {
		d.References = d.References[len(d.References)-maxReferences:]
	}
	d.Text = quote(m)
	return d, nil
}

// prefixed puts p ("Re: ", "Fwd: ") in front of a subject that does not
// start with it already.
// The result stays within MaxSubjectRunes.
func prefixed(p, subject string) string {
	if !strings.HasPrefix(strings.ToLower(subject), strings.ToLower(p)) {
		subject = p + subject
	}
	if r := []rune(subject); len(r) > MaxSubjectRunes {
		subject = string(r[:MaxSubjectRunes])
	}
	return subject
}

// quote is the original text quoted for a reply.
func quote(m msgtext.Message) string {
	var b strings.Builder
	who := "the sender"
	if len(m.From) > 0 {
		who = m.From[0].Email
		if m.From[0].Name != "" {
			who = m.From[0].Name
		}
	}
	if m.Date.IsZero() {
		b.WriteString("\n\n" + who + " wrote:\n")
	} else {
		b.WriteString("\n\nOn " + m.Date.UTC().Format("Mon, 2 Jan 2006 at 15:04 MST") + ", " + who + " wrote:\n")
	}
	for _, line := range strings.Split(strings.TrimRight(m.Text, "\n"), "\n") {
		b.WriteString(">")
		if line != "" && !strings.HasPrefix(line, ">") {
			b.WriteString(" ")
		}
		b.WriteString(strings.TrimRight(line, "\r"))
		b.WriteString("\n")
	}
	return b.String()
}

// Forward is a draft forwarding the raw message original: "Fwd: " subject
// and the original attached as it is (message/rfc822), so its attachments
// and formatting go along. Messages larger than MaxForwardBytes are
// refused.
//
// From ownmail internal/mail/client/send.go Forward (67b3447), adapted:
// takes the raw message.
func Forward(original []byte) (Draft, OutAttachment, error) {
	if len(original) > MaxForwardBytes {
		return Draft{}, OutAttachment{}, invalid("the message is larger than %d MB and cannot be forwarded here", MaxForwardBytes>>20)
	}
	m, err := msgtext.Parse(bytes.NewReader(original), msgtext.Options{HeaderOnly: true})
	if err != nil {
		return Draft{}, OutAttachment{}, invalid("the message could not be read")
	}
	name := msgtext.CleanFilename(cutUTF8(strings.TrimSpace(m.Subject), 100))
	if name == "" {
		name = "message"
	}
	return Draft{Subject: prefixed("Fwd: ", m.Subject)},
		OutAttachment{Filename: name + ".eml", ContentType: "message/rfc822", Data: original, Verbatim: true}, nil
}
