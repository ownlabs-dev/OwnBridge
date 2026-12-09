// From ownmail internal/mail/msgtext/extract.go (67b3447), adapted: unchanged.

package msgtext

import (
	"io"
	"strings"

	gomessage "github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
)

// Extracted is the searchable text of a message: the header fields people
// search by (subject, addresses, attachment names) and the text of its
// text parts (HTML as text).
type Extracted struct {
	Head string
	Body string
}

// headFields are the header fields searched as text.
var headFields = []string{"Subject", "From", "To", "Cc", "Bcc", "Reply-To", "Sender"}

// Extract reads the searchable text of a message from r (bounded by the
// caller), keeping at most maxBody bytes of body text. Parts beyond
// MaxDepth and MaxParts are skipped, as when searching.
func Extract(r io.Reader, maxBody int) Extracted {
	var out Extracted
	h, body, err := ReadHeader(r)
	if err != nil && h.Len() == 0 {
		return out
	}
	mh := mail.Header{Header: gomessage.Header{Header: h}}
	var head strings.Builder
	for _, k := range headFields {
		v, err := mh.Text(k)
		if err != nil {
			v = h.Get(k)
		}
		if v != "" {
			head.WriteString(v)
			head.WriteByte('\n')
		}
	}
	e, _ := gomessage.New(gomessage.Header{Header: h}, body)
	var b strings.Builder
	if e != nil {
		x := &extractor{max: maxBody, head: &head, body: &b}
		x.walk(e, 0)
	}
	out.Head = strings.ToValidUTF8(cutRunes(head.String(), 64<<10), " ")
	out.Body = strings.ToValidUTF8(b.String(), " ")
	return out
}

type extractor struct {
	max   int
	parts int
	head  *strings.Builder
	body  *strings.Builder
}

func (x *extractor) walk(e *gomessage.Entity, depth int) {
	x.parts++
	if depth > MaxDepth || x.parts > MaxParts {
		return
	}
	_, params, _ := e.Header.ContentDisposition()
	name := params["filename"]
	if name == "" {
		_, cp, _ := e.Header.ContentType()
		name = cp["name"]
	}
	if name != "" {
		x.head.WriteString(name)
		x.head.WriteByte('\n')
	}
	if mr := e.MultipartReader(); mr != nil {
		for x.parts < MaxParts {
			p, _ := mr.NextPart()
			if p == nil {
				return
			}
			x.walk(p, depth+1)
		}
		return
	}
	t, _, _ := e.Header.ContentType()
	disp, _, _ := e.Header.ContentDisposition()
	if (t != "" && t != "text/plain" && t != "text/html") || disp == "attachment" {
		return
	}
	left := x.max - x.body.Len()
	if left <= 0 {
		return
	}
	limit := int64(left)
	if t == "text/html" {
		limit *= 4 // markup is dropped
	}
	buf, _ := io.ReadAll(io.LimitReader(e.Body, limit))
	s := string(buf)
	if t == "text/html" {
		s = HTMLText(s)
	}
	x.body.WriteString(cutRunes(s, left))
	x.body.WriteByte('\n')
}
