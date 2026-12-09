// Package msgtext reads messages fetched from a mail server: the header
// with a size cap, the summary fields, the text (HTML as text), the list of
// attachments and one attachment's content. It works on raw RFC 5322
// messages and knows nothing about IMAP.
//
// Messages are untrusted input: headers are read at most MaxHeaderBytes,
// a message at most MaxScanBytes, MIME nesting and parts are bounded, and
// broken parts are skipped.
//
// From ownmail internal/mail/msgtext/msgtext.go (67b3447), adapted: package
// comment; the parsing of internal/mail/client/parse.go lives in parse.go.
package msgtext

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strings"

	gomessage "github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset" // decode the usual charsets
	"github.com/emersion/go-message/textproto"
)

// MaxHeaderBytes bounds how much of a message's header is read. A message
// whose header is longer matches no header criterion.
const MaxHeaderBytes = 1 << 20

// ErrHeaderTooLong: the header did not end within MaxHeaderBytes.
var ErrHeaderTooLong = errors.New("header too long")

// headerCap passes reads through, but while capped fails once more than n
// bytes were read: the header of a message must end within them.
type headerCap struct {
	r      io.Reader
	n      int64
	capped bool
}

func (h *headerCap) Read(p []byte) (int, error) {
	if !h.capped {
		return h.r.Read(p)
	}
	if h.n <= 0 {
		return 0, ErrHeaderTooLong
	}
	if int64(len(p)) > h.n {
		p = p[:h.n]
	}
	n, err := h.r.Read(p)
	h.n -= int64(n)
	return n, err
}

// ReadHeader reads the header of a message from r, at most MaxHeaderBytes
// of it, and returns it with a reader of the body.
func ReadHeader(r io.Reader) (textproto.Header, io.Reader, error) {
	hc := &headerCap{r: r, n: MaxHeaderBytes, capped: true}
	br := bufio.NewReader(hc)
	h, err := textproto.ReadHeader(br)
	hc.capped = false
	return h, br, err
}

// MatchHeaderFields tells whether one of fields contains pattern, without
// case; "" matches when there is at least one field.
func MatchHeaderFields(fields gomessage.HeaderFields, pattern string) bool {
	if pattern == "" {
		return fields.Len() > 0
	}
	pattern = strings.ToLower(pattern)
	for fields.Next() {
		v, _ := fields.Text()
		if strings.Contains(strings.ToLower(v), pattern) {
			return true
		}
	}
	return false
}

// MaxDepth and MaxParts bound how much of a message's MIME structure is
// looked at: parts nested deeper than MaxDepth, and parts after the first
// MaxParts, are skipped. Every part nested in another reads through the
// readers of all its ancestors, so without a bound the cost of a deeply
// nested message grows with the square of its nesting. Parse uses the same
// bounds.
const (
	MaxDepth = 20
	MaxParts = 500
)

// MatchEntity tells whether pattern (lowercase) is in a text part of e,
// or with includeHeader in one of its header fields. Parts beyond MaxDepth
// and MaxParts are not searched.
func MatchEntity(e *gomessage.Entity, pattern string, includeHeader bool) bool {
	parts := 0
	return matchEntity(e, pattern, includeHeader, 0, &parts)
}

func matchEntity(e *gomessage.Entity, pattern string, includeHeader bool, depth int, parts *int) bool {
	*parts++
	if depth > MaxDepth || *parts > MaxParts {
		return false
	}
	if includeHeader && MatchHeaderFields(e.Header.Fields(), pattern) {
		return true
	}
	if mr := e.MultipartReader(); mr != nil {
		for *parts < MaxParts {
			part, err := mr.NextPart()
			if err != nil {
				return false
			}
			if matchEntity(part, pattern, includeHeader, depth+1, parts) {
				return true
			}
		}
		return false
	}
	t, _, _ := e.Header.ContentType()
	if t != "" && !strings.HasPrefix(t, "text/") && !strings.HasPrefix(t, "message/") {
		return false
	}
	buf, err := io.ReadAll(e.Body)
	if err != nil && len(buf) == 0 {
		return false
	}
	return bytes.Contains(bytes.ToLower(buf), []byte(pattern))
}
