// From ownmail internal/mail/msgtext/msgtext_test.go (67b3447), adapted: unchanged.

package msgtext

import (
	"fmt"
	"strings"
	"testing"

	gomessage "github.com/emersion/go-message"
)

func entity(t *testing.T, raw string) *gomessage.Entity {
	t.Helper()
	h, body, err := ReadHeader(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	e, _ := gomessage.New(gomessage.Header{Header: h}, body)
	if e == nil {
		t.Fatal("no entity")
	}
	return e
}

// nested wraps a text part with word in depth multipart levels.
func nested(depth int, word string) string {
	var b strings.Builder
	b.WriteString("From: x@example.org\r\n")
	for i := 0; i < depth; i++ {
		fmt.Fprintf(&b, "Content-Type: multipart/mixed; boundary=b%d\r\n\r\n--b%d\r\n", i, i)
	}
	b.WriteString("Content-Type: text/plain\r\n\r\n" + word + "\r\n")
	for i := depth - 1; i >= 0; i-- {
		fmt.Fprintf(&b, "--b%d--\r\n", i)
	}
	return b.String()
}

// flat has n text parts, word only in the last one.
func flat(n int, word string) string {
	var b strings.Builder
	b.WriteString("From: x@example.org\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n")
	for i := 1; i <= n; i++ {
		text := "filler"
		if i == n {
			text = word
		}
		b.WriteString("--b\r\nContent-Type: text/plain\r\n\r\n" + text + "\r\n")
	}
	b.WriteString("--b--\r\n")
	return b.String()
}

// Searching follows MIME nesting only MaxDepth levels deep and looks at
// most at MaxParts parts: a deeply nested message costs no more than a
// bounded one (the cost of nesting grows with its square).
func TestMatchEntityBounds(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want bool
	}{
		{"shallow", nested(3, "needle"), true},
		{"at depth limit", nested(MaxDepth, "needle"), true},
		{"beyond depth limit", nested(MaxDepth+1, "needle"), false},
		{"deep", nested(200, "needle"), false},
		{"within part limit", flat(MaxParts-1, "needle"), true},
		{"beyond part limit", flat(MaxParts+50, "needle"), false},
	} {
		if got := MatchEntity(entity(t, tc.raw), "needle", false); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
