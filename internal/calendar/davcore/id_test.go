package davcore

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

func TestIDs(t *testing.T) {
	rid := time.Date(2026, 3, 30, 7, 0, 0, 0, time.UTC)
	for _, id := range []ID{
		{Account: "ann@example.org", Collection: "/cal/ann/work/", Object: "a.ics"},
		{Account: "a/b#c@example.org", Collection: "/dav/Kalender für alle/", Object: "x y+z.ics", Recurrence: rid},
		{Account: "ann@example.org", Collection: "/", Object: "1"},
	} {
		s := Format(id)
		got, err := Parse(s, true)
		if err != nil || got != id || id.String() != s {
			t.Fatalf("%q: %+v %v", s, got, err)
		}
		acct, coll, err := ParseCollection(id.CollectionID())
		if err != nil || acct != id.Account || coll != id.Collection {
			t.Fatalf("collection %q: %v", id.CollectionID(), err)
		}
		if id.Recurrence.IsZero() {
			if _, err := Parse(s, false); err != nil {
				t.Fatalf("without recurrence %q: %v", s, err)
			}
		} else if _, err := Parse(s, false); err == nil {
			t.Fatalf("recurrence accepted: %q", s)
		}
	}
	if s := Format(ID{Account: "Ann@Example.org", Collection: "/c/", Object: "o"}); s != "ann@example.org/L2Mv/bw" {
		t.Fatalf("format %q", s)
	}
	good := "ann@example.org/L2Mv/bw"
	for _, bad := range []string{
		"", "ann@example.org", "ann@example.org/L2Mv", "/L2Mv/bw", "Ann@example.org/L2Mv/bw",
		"ann@example.org/L2Mv/bw=", "ann@example.org/L2Mv/", "ann@example.org//bw",
		"ann@example.org/Yw/bw",                      // "c": not absolute
		"ann@example.org/L2M/bw",                     // "/c": no trailing slash
		"ann@example.org/Ly4uLw/bw",                  // "/../"
		"ann@example.org/L2EvL2Iv/bw",                // "/a//b/" empty segment
		"ann@example.org/L2Mv/Lg",                    // "."
		"ann@example.org/L2Mv/YS9i",                  // "a/b"
		"ann@example.org/L2Mv/AA",                    // NUL
		good + "#2026-03-30T09:00:00+02:00",          // not UTC
		good + "#2026-03-30T07:00:00.5Z",             // fractions
		good + "#2026-03-30",                         // date only
		good + "#",                                   // empty
		"ann example@example.org/L2Mv/bw",            // space
		"annexample.org/L2Mv/bw",                     // no @
		good + "#0001-01-01T00:00:00Z",               // zero time
		strings.Repeat("a", MaxIDLen) + "@x/L2Mv/bw", // too long
	} {
		if _, err := Parse(bad, true); !errors.Is(err, ErrInvalidID) {
			t.Fatalf("%q accepted: %v", bad, err)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add("ann@example.org/L2Mv/bw")
	f.Add("ann@example.org/L2Mv/bw#2026-03-30T07:00:00Z")
	f.Add("a/b#c@example.org/L2Mv/bw#2026-03-30T07:00:00Z")
	f.Add("ann@example.org/L2Mv")
	f.Fuzz(func(t *testing.T, s string) {
		id, err := Parse(s, true)
		if err == nil {
			// Only canonical ids are accepted: they format back to s.
			if Format(id) != s {
				t.Fatalf("%q parsed to %+v, formats to %q", s, id, Format(id))
			}
			if !ValidCollection(id.Collection) || !ValidObject(id.Object) {
				t.Fatalf("%q: invalid parts %+v", s, id)
			}
		}
		if acct, coll, err := ParseCollection(s); err == nil {
			if FormatCollection(acct, coll) != s {
				t.Fatalf("collection %q", s)
			}
		}
	})
}

func TestClassify(t *testing.T) {
	err := Classify(errors.New("dial tcp: secret-pass refused"), false, "secret-pass")
	var ue *UnavailableError
	if !errors.Is(err, ErrUnavailable) || !errors.As(err, &ue) || strings.Contains(err.Error(), "secret-pass") || remote.Code(err) != remote.CodeProtocol {
		t.Fatalf("err = %v", err)
	}
	if Classify(ErrConflict, true) != ErrConflict {
		t.Fatal("conflict changed")
	}
}
