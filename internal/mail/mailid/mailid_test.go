package mailid

import (
	"encoding/base64"
	"strings"
	"testing"
)

// From ownmail internal/mail/client/client_test.go TestIDs (67b3447),
// adapted: account addresses, strict parsing.
func TestIDs(t *testing.T) {
	for _, id := range []ID{
		{Account: "a/b@example.org", Folder: "Projects/2026", UIDValidity: 7, UID: 42},
		{Account: "ann@example.org", Folder: "INBOX", UIDValidity: 4294967295, UID: 1},
		{Account: "ann@example.org", Folder: "Entwürfe", UIDValidity: 1, UID: 4294967295},
	} {
		s := Format(id)
		got, err := Parse(s)
		if err != nil || got != id || id.String() != s {
			t.Fatalf("%q: %+v %v", s, got, err)
		}
	}
	if s := Format(ID{Account: "Ann@Example.org", Folder: "INBOX", UIDValidity: 1, UID: 2}); s != "ann@example.org/SU5CT1g/1/2" {
		t.Fatalf("format %q", s)
	}
	f := FolderID("INBOX")
	for _, bad := range []string{
		"", "x", "a@b/Zm9v/1", "a@b/!!/1/2", "a@b/Zm9v/1/0", "a@b/Zm9v/x/2", "/Zm9v/1/2",
		"A@b/" + f + "/1/2",     // uppercase
		"ab/" + f + "/1/2",      // no @
		"a@b@c/" + f + "/1/2",   // two @
		"@b/" + f + "/1/2",      // empty local part
		"a@/" + f + "/1/2",      // empty domain
		"a b@c/" + f + "/1/2",   // space
		"a@b//1/2",              // empty folder
		"a@b/" + f + "=/1/2",    // padding
		"a@b/Zm9=/1/2",          // padding
		"a@b/Zm9w/1/2x",         // not a number
		"a@b/Zm9w/0/2",          // uidvalidity 0
		"a@b/Zm9w/01/2",         // leading zero
		"a@b/Zm9w/+1/2",         // sign
		"a@b/Zm9w/1/4294967296", // beyond uint32
		"a@b/Zm9vYh/1/2",        // non-canonical base64 (trailing bits)
		"a@b/" + FolderID("a\nb") + "/1/2",
		"a@b/" + base64.RawURLEncoding.EncodeToString([]byte{0xff}) + "/1/2",
		"a@b/" + base64.RawStdEncoding.EncodeToString([]byte("??>")) + "/1/2", // standard alphabet
		strings.Repeat("a", MaxIDLen) + "@b/" + f + "/1/2",
	} {
		if id, err := Parse(bad); err == nil {
			t.Errorf("%q parsed as %+v", bad, id)
		}
	}
}

func TestCursor(t *testing.T) {
	c := Cursor{Account: "ann@example.org", Folder: 3, UIDValidity: 9, Before: 100}
	s := EncodeCursor(c)
	got, err := DecodeCursor(s)
	if err != nil || got != c {
		t.Fatalf("%+v %v", got, err)
	}
	b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for _, bad := range []string{
		"", "!!", s + "=", strings.Repeat("A", MaxCursorLen+1),
		b64(`{"a":"ann@example.org","f":3,"v":9,"u":100,"x":1}`), // unknown field
		b64(`{"f":3,"a":"ann@example.org","v":9,"u":100}`),       // other order
		b64(`{"a":"ann@example.org","f":3,"v":9,"u":100} `),      // trailing data
		b64(`{"a":"ann@example.org","f":3,"v":9,"u":100}{}`),     // two values
		b64(`{"a":"ann@example.org","a":"bob@example.org","f":3,"v":9,"u":100}`),
		b64(`{"a":"ann@example.org","f":-1,"v":9,"u":100}`),       // negative folder
		b64(`{"a":"ann@example.org","f":100001,"v":9,"u":100}`),   // folder too large
		b64(`{"a":"ann@example.org","f":3,"v":0,"u":100}`),        // uidvalidity 0
		b64(`{"a":"ann@example.org","f":3,"v":9,"u":0}`),          // before 0
		b64(`{"a":"ann@example.org","f":3,"v":9,"u":4294967296}`), // beyond uint32
		b64(`{"a":"ANN@example.org","f":3,"v":9,"u":100}`),        // uppercase
		b64(`{"a":"annexample.org","f":3,"v":9,"u":100}`),         // no @
		b64(`{"a":"ann@example.org","f":3.5,"v":9,"u":100}`),      // not an integer
		b64(`null`), b64(`[]`), b64(`{}`),
	} {
		if c, err := DecodeCursor(bad); err == nil {
			t.Errorf("%q decoded as %+v", bad, c)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(Format(ID{Account: "ann@example.org", Folder: "INBOX", UIDValidity: 1, UID: 2}))
	f.Add(Format(ID{Account: "a/b@example.org", Folder: "Archiv/2026", UIDValidity: 4294967295, UID: 4294967295}))
	f.Add("a@b/Zm9v/01/2")
	f.Add("a@b//1/2")
	f.Fuzz(func(t *testing.T, s string) {
		id, err := Parse(s)
		if err != nil {
			return
		}
		if Format(id) != s || id.UID == 0 || id.UIDValidity == 0 || id.Folder == "" {
			t.Fatalf("%q parsed as %+v (formats as %q)", s, id, Format(id))
		}
	})
}

func FuzzDecodeCursor(f *testing.F) {
	f.Add(EncodeCursor(Cursor{Account: "ann@example.org", Folder: 0, UIDValidity: 1, Before: 2}))
	f.Add(EncodeCursor(Cursor{Account: "a@b", Folder: MaxFolderIndex, UIDValidity: 4294967295, Before: 4294967295}))
	f.Add("eyJhIjoiYUBiIn0")
	f.Fuzz(func(t *testing.T, s string) {
		c, err := DecodeCursor(s)
		if err != nil {
			return
		}
		if EncodeCursor(c) != s || c.UIDValidity == 0 || c.Before == 0 || c.Folder < 0 || c.Folder > MaxFolderIndex {
			t.Fatalf("%q decoded as %+v", s, c)
		}
	})
}
