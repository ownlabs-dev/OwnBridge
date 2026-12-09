package imap

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	goimap "github.com/emersion/go-imap/v2"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// Bounds of what NAMESPACE may describe (more is ignored).
const (
	maxNamespaces = 16  // per class (personal, other users, shared)
	maxPrefixLen  = 255 // bytes of one prefix
)

// NamespaceDescriptor is one namespace: the prefix its folder names
// start with (e.g. "INBOX.", "Other Users/", "user.", "Shared/") and its
// hierarchy delimiter (0: flat).
type NamespaceDescriptor struct {
	Prefix string
	Delim  rune
}

// NamespaceSet are the server's namespaces (RFC 2342).
type NamespaceSet struct {
	Personal []NamespaceDescriptor // the signed-in user's own folders
	Other    []NamespaceDescriptor // other users' folders shared with the user
	Shared   []NamespaceDescriptor // folders shared by everyone (public)
	// FromServer tells whether the server answered NAMESPACE. Without it
	// Personal is one namespace with an empty prefix and the delimiter
	// of LIST "" "", and Other and Shared are empty.
	FromServer bool
}

// Namespaces asks the server for its namespaces when it announces
// NAMESPACE (or IMAP4rev2). When it does not, or answers NO or BAD, the
// result is the fallback described at NamespaceSet.FromServer. Prefixes
// that are not valid UTF-8, contain control characters or IMAP
// wildcards, are longer than 255 bytes, or come after the first 16 of a
// class are left out. Errors (a broken connection, an answer over the
// byte budget) are *remote.Error.
func Namespaces(ctx context.Context, conn *Conn) (NamespaceSet, error) {
	stop := conn.Watch(ctx)
	defer stop()
	if conn.Caps().Has(goimap.CapNamespace) {
		conn.AllowControl()
		data, err := conn.Client().Namespace().Wait()
		switch {
		case err == nil:
			return NamespaceSet{
				Personal:   cleanNamespaces(data.Personal),
				Other:      cleanNamespaces(data.Other),
				Shared:     cleanNamespaces(data.Shared),
				FromServer: true,
			}, nil
		case lost(err):
			return NamespaceSet{}, conn.Err(err)
		}
		// NO or BAD: as if NAMESPACE were not there.
	}
	delim, err := hierarchyDelim(conn)
	if err != nil {
		return NamespaceSet{}, err
	}
	return NamespaceSet{Personal: []NamespaceDescriptor{{Prefix: "", Delim: delim}}}, nil
}

// hierarchyDelim asks LIST "" "" for the delimiter of the root (0 when
// the server answers NO or gives none).
func hierarchyDelim(conn *Conn) (rune, error) {
	conn.AllowControl()
	cmd := conn.Client().List("", "", nil)
	var delim rune
	n := 0
	for l := cmd.Next(); l != nil; l = cmd.Next() {
		if n == 0 && validDelim(l.Delim) {
			delim = l.Delim
		}
		n++
		if n > MaxListed {
			conn.abort()
			return 0, remote.Fail(remote.CodeTooLarge, "the server lists too many folders")
		}
	}
	if err := cmd.Close(); err != nil {
		if lost(err) {
			return 0, conn.Err(err)
		}
		return 0, nil
	}
	return delim, nil
}

// cleanNamespaces keeps the descriptors that can be used safely.
func cleanNamespaces(in []goimap.NamespaceDescriptor) []NamespaceDescriptor {
	var out []NamespaceDescriptor
	for _, d := range in {
		if len(out) >= maxNamespaces {
			break
		}
		if !validPrefix(d.Prefix) || (d.Delim != 0 && !validDelim(d.Delim)) {
			continue
		}
		out = append(out, NamespaceDescriptor{Prefix: d.Prefix, Delim: d.Delim})
	}
	return out
}

// validPrefix: a namespace prefix usable in a LIST pattern and output.
// "&" is refused because prefixes come undecoded (modified UTF-7) while
// listed names come decoded.
func validPrefix(p string) bool {
	return len(p) <= maxPrefixLen && utf8.ValidString(p) &&
		!strings.ContainsFunc(p, unicode.IsControl) && !strings.ContainsAny(p, "*%&\"\\")
}

// validDelim: a hierarchy delimiter that is a printable ASCII character
// other than an IMAP wildcard.
func validDelim(r rune) bool {
	return r > ' ' && r < 0x7f && r != '*' && r != '%'
}
