package davcore

import (
	"encoding/base64"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MaxIDLen is the longest id accepted.
const MaxIDLen = 2048

// ErrInvalidID is an id that OwnBridge did not make.
var ErrInvalidID = &InvalidError{Msg: "this is not a valid id; use the ids the list and search tools return"}

var enc = base64.RawURLEncoding.Strict()

// ID names a collection (calendar or address book) or an object in it.
//
// A collection id is "<account address>/<collection path>", an object id
// "<account address>/<collection path>/<object name>[#<recurrence id>]":
// the account's address in lowercase, the collection's path and the
// object's name in unpadded URL-safe base64, and for one instance of a
// recurring event its original start in RFC 3339 (UTC).
type ID struct {
	Account    string
	Collection string // absolute path ending in "/"
	Object     string // "" for a collection id
	// Recurrence is the original start of an instance (UTC); zero for the
	// whole object.
	Recurrence time.Time
}

// FormatCollection is the opaque id of a collection.
func FormatCollection(account, collection string) string {
	return strings.ToLower(account) + "/" + enc.EncodeToString([]byte(collection))
}

// Format is the opaque id of an object (or instance).
func Format(id ID) string {
	s := FormatCollection(id.Account, id.Collection) + "/" + enc.EncodeToString([]byte(id.Object))
	if !id.Recurrence.IsZero() {
		s += "#" + id.Recurrence.UTC().Format(time.RFC3339)
	}
	return s
}

// String is Format(id).
func (id ID) String() string { return Format(id) }

// CollectionID is the id of the object's collection.
func (id ID) CollectionID() string { return FormatCollection(id.Account, id.Collection) }

// Path is the object's path.
func (id ID) Path() string { return id.Collection + id.Object }

// ParseCollection reads a collection id made by FormatCollection.
func ParseCollection(s string) (account, collection string, err error) {
	if len(s) > MaxIDLen {
		return "", "", ErrInvalidID
	}
	i := strings.LastIndexByte(s, '/')
	if i < 0 {
		return "", "", ErrInvalidID
	}
	account = s[:i]
	collection, ok := decodeCollection(s[i+1:])
	if !ok || !validAccount(account) {
		return "", "", ErrInvalidID
	}
	return account, collection, nil
}

// Parse reads an object id made by Format. It accepts only the canonical
// form. withRecurrence allows the "#<recurrence id>" suffix.
func Parse(s string, withRecurrence bool) (ID, error) {
	if len(s) > MaxIDLen {
		return ID{}, ErrInvalidID
	}
	var id ID
	// base64url and RFC 3339 have no '#' or '/': a last '#' followed by
	// no '/' starts the recurrence id (an address may contain '#').
	if i := strings.LastIndexByte(s, '#'); i >= 0 && !strings.Contains(s[i+1:], "/") {
		if !withRecurrence {
			return ID{}, ErrInvalidID
		}
		r := s[i+1:]
		t, err := time.Parse(time.RFC3339, r)
		if err != nil || t.IsZero() || t.UTC().Format(time.RFC3339) != r {
			return ID{}, ErrInvalidID
		}
		id.Recurrence = t.UTC()
		s = s[:i]
	}
	i := strings.LastIndexByte(s, '/')
	if i < 0 {
		return ID{}, ErrInvalidID
	}
	obj, ok := decodeObject(s[i+1:])
	if !ok {
		return ID{}, ErrInvalidID
	}
	account, coll, err := ParseCollection(s[:i])
	if err != nil {
		return ID{}, err
	}
	id.Account, id.Collection, id.Object = account, coll, obj
	return id, nil
}

func decode(s string) (string, bool) {
	b, err := enc.DecodeString(s)
	if err != nil || len(b) == 0 || !utf8.Valid(b) || enc.EncodeToString(b) != s {
		return "", false
	}
	if strings.IndexFunc(string(b), unicode.IsControl) >= 0 {
		return "", false
	}
	return string(b), true
}

// decodeCollection: an absolute path ending in "/", without empty, "."
// or ".." segments, '?' or '#'.
func decodeCollection(s string) (string, bool) {
	p, ok := decode(s)
	if !ok || !strings.HasPrefix(p, "/") || !strings.HasSuffix(p, "/") || strings.ContainsAny(p, "?#\\") {
		return "", false
	}
	if p == "/" {
		return p, true
	}
	for _, seg := range strings.Split(p[1:len(p)-1], "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	return p, true
}

// ValidCollection tells whether a path from the server can be put into
// an id.
func ValidCollection(p string) bool {
	_, ok := decodeCollection(enc.EncodeToString([]byte(p)))
	return ok
}

// decodeObject: one path segment.
func decodeObject(s string) (string, bool) {
	n, ok := decode(s)
	if !ok || !ValidObject(n) {
		return "", false
	}
	return n, true
}

// ValidObject tells whether name is one usable path segment.
func ValidObject(n string) bool {
	if n == "" || n == "." || n == ".." || len(n) > 255 || strings.ContainsAny(n, "/?#\\") || !utf8.ValidString(n) {
		return false
	}
	return strings.IndexFunc(n, unicode.IsControl) < 0
}

// validAccount: lowercase, valid UTF-8, exactly one "@" with something on
// both sides, no spaces or control characters.
func validAccount(s string) bool {
	if !utf8.ValidString(s) || s != strings.ToLower(s) || strings.Count(s, "@") != 1 {
		return false
	}
	local, domain, _ := strings.Cut(s, "@")
	if local == "" || domain == "" {
		return false
	}
	return strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
}

// SameAccount tells whether an id's account is the account's address.
func SameAccount(idAccount, address string) bool {
	return idAccount == strings.ToLower(address)
}

// SplitPath splits an object path into its collection (with "/") and
// name; ok is false when it is not a valid object path.
func SplitPath(p string) (collection, name string, ok bool) {
	i := strings.LastIndexByte(p, '/')
	if i < 0 {
		return "", "", false
	}
	collection, name = p[:i+1], p[i+1:]
	if !ValidCollection(collection) || !ValidObject(name) {
		return "", "", false
	}
	return collection, name, true
}
