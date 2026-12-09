// Package mailid formats and reads the opaque message ids and search
// cursors OwnBridge hands to programs.
//
// A message id is "<account address>/<folder>/<uidvalidity>/<uid>": the
// account's primary address (lowercase), the folder's name in unpadded
// URL-safe base64, and the folder's UIDVALIDITY and the message's UID in
// decimal. A renamed folder or a new UIDVALIDITY makes an old id name no
// message instead of another one.
//
// Both come back from programs and are untrusted: Parse and DecodeCursor
// accept only what Format and EncodeCursor make.
//
// From ownmail internal/mail/client/folders.go (ID, ParseID) and search.go
// (cursor) (67b3447), adapted: the account address instead of the mailbox,
// IMAP folder names instead of stored ones, strict canonical parsing, and a
// cursor for OwnBridge's search over IMAP.
package mailid

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits.
const (
	// MaxIDLen is the longest message id accepted.
	MaxIDLen = 1024
	// MaxCursorLen is the longest cursor accepted.
	MaxCursorLen = 1024
	// MaxFolderIndex is the largest folder index a cursor may carry.
	MaxFolderIndex = 100000
)

// Errors; their texts are for people.
var (
	ErrInvalidID     = errors.New("this is not a message id; use the ids search_messages and get_message return")
	ErrInvalidCursor = errors.New("the cursor is not valid; start the search again without it")
)

// ID names one message.
type ID struct {
	// Account is the account's primary address.
	Account string
	// Folder is the IMAP folder's name (UTF-8).
	Folder      string
	UIDValidity uint32
	UID         uint32
}

// String is Format(id).
func (id ID) String() string { return Format(id) }

// FolderID is the opaque form of a folder name in ids.
func FolderID(name string) string { return enc.EncodeToString([]byte(name)) }

var enc = base64.RawURLEncoding.Strict()

// Format is the opaque form of id. The account is lowercased.
func Format(id ID) string {
	return strings.ToLower(id.Account) + "/" + FolderID(id.Folder) + "/" +
		strconv.FormatUint(uint64(id.UIDValidity), 10) + "/" + strconv.FormatUint(uint64(id.UID), 10)
}

// Parse reads an id made by Format. The last three parts are taken from
// the right (an address may contain "/"). It accepts only the canonical
// form: a lowercase address with exactly one "@", canonical base64url of a
// non-empty folder name, and decimal numbers above 0 without leading
// zeros.
func Parse(s string) (ID, error) {
	if len(s) > MaxIDLen {
		return ID{}, ErrInvalidID
	}
	parts := strings.Split(s, "/")
	n := len(parts)
	if n < 4 {
		return ID{}, ErrInvalidID
	}
	account := strings.Join(parts[:n-3], "/")
	folder, ok := decodeFolder(parts[n-3])
	uv, ok2 := number(parts[n-2])
	uid, ok3 := number(parts[n-1])
	if !ok || !ok2 || !ok3 || !validAccount(account) {
		return ID{}, ErrInvalidID
	}
	return ID{Account: account, Folder: folder, UIDValidity: uv, UID: uid}, nil
}

// decodeFolder reads a folder id: canonical, non-empty, valid UTF-8
// without control characters.
func decodeFolder(s string) (string, bool) {
	b, err := enc.DecodeString(s)
	if err != nil || len(b) == 0 || !utf8.Valid(b) || enc.EncodeToString(b) != s {
		return "", false
	}
	if strings.IndexFunc(string(b), unicode.IsControl) >= 0 {
		return "", false
	}
	return string(b), true
}

// number reads a decimal uint32 above 0 without sign or leading zeros.
func number(s string) (uint32, bool) {
	if s == "" || s[0] == '0' || len(s) > 10 {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0, false
	}
	return uint32(v), true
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

// Cursor is where a search continues: in the account's folder with this
// index (in the order the search goes through them), below UID Before
// while the folder's UIDVALIDITY is still UIDValidity.
type Cursor struct {
	Account     string `json:"a"`
	Folder      int    `json:"f"`
	UIDValidity uint32 `json:"v"`
	// Before is the exclusive upper bound of the UIDs still to look at.
	Before uint32 `json:"u"`
}

// EncodeCursor is the opaque form of c.
func EncodeCursor(c Cursor) string {
	c.Account = strings.ToLower(c.Account)
	b, _ := json.Marshal(c)
	return enc.EncodeToString(b)
}

// DecodeCursor reads a cursor made by EncodeCursor and accepts nothing
// else: canonical base64url of exactly the JSON EncodeCursor writes, a
// valid account, a folder index from 0 to MaxFolderIndex, and UIDVALIDITY
// and Before above 0.
func DecodeCursor(s string) (Cursor, error) {
	if s == "" || len(s) > MaxCursorLen {
		return Cursor{}, ErrInvalidCursor
	}
	b, err := enc.DecodeString(s)
	if err != nil {
		return Cursor{}, ErrInvalidCursor
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var c Cursor
	if err := d.Decode(&c); err != nil {
		return Cursor{}, ErrInvalidCursor
	}
	if c.Folder < 0 || c.Folder > MaxFolderIndex || c.UIDValidity == 0 || c.Before == 0 || !validAccount(c.Account) {
		return Cursor{}, ErrInvalidCursor
	}
	// Only the exact bytes EncodeCursor makes: no other spelling, order,
	// repeated keys or trailing data.
	if EncodeCursor(c) != s {
		return Cursor{}, ErrInvalidCursor
	}
	return c, nil
}
