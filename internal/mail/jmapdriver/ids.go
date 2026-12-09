package jmapdriver

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ownlabs-dev/ownbridge/internal/mail/mailid"
)

// Message ids of this driver are "<account address>/j/<JMAP Email id>":
// the account's primary address (lowercase), the fixed marker "j" (so an
// id can never be read as an IMAP id, which has four parts with numbers),
// and the server's Email id. JMAP keeps an Email's id when it moves
// between mailboxes or its mailbox is renamed, so the id stays valid
// where an IMAP id would name nothing any more.
//
// Ids come back from programs and are untrusted: ParseID accepts only
// what FormatID makes, with an Email id of 1 to 255 characters of the
// URL-safe base64 alphabet (RFC 8620 1.2).

// idMarker separates the account from the Email id.
const idMarker = "j"

// maxJMAPID is the longest JMAP id (RFC 8620 1.2).
const maxJMAPID = 255

// FormatID is the opaque id of Email emailID of the account address.
func FormatID(address, emailID string) string {
	return strings.ToLower(address) + "/" + idMarker + "/" + emailID
}

// ParseID reads an id made by FormatID and returns the account address
// and the Email id; mailid.ErrInvalidID for anything else.
func ParseID(s string) (address, emailID string, err error) {
	if len(s) > mailid.MaxIDLen {
		return "", "", mailid.ErrInvalidID
	}
	i := strings.LastIndexByte(s, '/')
	if i < 0 {
		return "", "", mailid.ErrInvalidID
	}
	emailID = s[i+1:]
	rest := s[:i]
	j := strings.LastIndexByte(rest, '/')
	if j < 0 || rest[j+1:] != idMarker {
		return "", "", mailid.ErrInvalidID
	}
	address = rest[:j]
	if !validJMAPID(emailID) || !validAccount(address) {
		return "", "", mailid.ErrInvalidID
	}
	return address, emailID, nil
}

// validJMAPID: 1 to 255 characters of A-Z a-z 0-9 - _ (RFC 8620 1.2).
func validJMAPID(s string) bool {
	if s == "" || len(s) > maxJMAPID {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// validAccount: lowercase, valid UTF-8, exactly one "@" with something on
// both sides, no spaces or control characters (as mailid's).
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

// cursor is where a search continues: after Email Last, which was at
// Position (the number of messages before the next page). The server
// finds Last again (anchor), so messages arriving meanwhile do not shift
// the page; when Last is gone, Position is used.
type cursor struct {
	Account  string `json:"a"`
	Position int    `json:"p"`
	Last     string `json:"l"`
}

// maxPosition bounds the position a cursor may carry.
const maxPosition = 10_000_000

var enc = base64.RawURLEncoding.Strict()

// encodeCursor is the opaque form of c.
func encodeCursor(c cursor) string {
	c.Account = strings.ToLower(c.Account)
	b, _ := json.Marshal(c)
	return enc.EncodeToString(b)
}

// decodeCursor reads a cursor made by encodeCursor and nothing else:
// canonical base64url of exactly the JSON encodeCursor writes, a valid
// account, a position from 1 to maxPosition and a valid Email id.
func decodeCursor(s string) (cursor, error) {
	if s == "" || len(s) > mailid.MaxCursorLen {
		return cursor{}, mailid.ErrInvalidCursor
	}
	b, err := enc.DecodeString(s)
	if err != nil {
		return cursor{}, mailid.ErrInvalidCursor
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var c cursor
	if err := d.Decode(&c); err != nil {
		return cursor{}, mailid.ErrInvalidCursor
	}
	if c.Position < 1 || c.Position > maxPosition || !validJMAPID(c.Last) || !validAccount(c.Account) {
		return cursor{}, mailid.ErrInvalidCursor
	}
	if encodeCursor(c) != s {
		return cursor{}, mailid.ErrInvalidCursor
	}
	return c, nil
}
