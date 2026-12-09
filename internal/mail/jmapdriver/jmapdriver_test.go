package jmapdriver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/mail/mailid"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/jmap"
)

func TestIDs(t *testing.T) {
	id := FormatID("Ann@Example.org", "M1a-_Z")
	if id != "ann@example.org/j/M1a-_Z" {
		t.Fatalf("FormatID = %q", id)
	}
	addr, eid, err := ParseID(id)
	if err != nil || addr != "ann@example.org" || eid != "M1a-_Z" {
		t.Fatalf("ParseID = %q %q %v", addr, eid, err)
	}
	// An address with "/" in its local part.
	if a, e, err := ParseID("a/b@example.org/j/x"); err != nil || a != "a/b@example.org" || e != "x" {
		t.Fatalf("slash address: %q %q %v", a, e, err)
	}
	for _, bad := range []string{
		"", "j/x", "ann@example.org/x", "ann@example.org/j/", "ann@example.org/k/x", "Ann@example.org/j/x",
		"ann@example.org/j/x y", "ann@example.org/j/x.y", "ann@example.org/j/x/", "@example.org/j/x", "ann@/j/x",
		"ann@example.org/j/" + strings.Repeat("a", 256), "ann@example.org/INBOX/1/2",
		mailid.Format(mailid.ID{Account: "ann@example.org", Folder: "INBOX", UIDValidity: 1, UID: 2}),
		"ann@ex ample.org/j/x", "ann@example.org/j/\x00",
	} {
		if _, _, err := ParseID(bad); !errors.Is(err, mailid.ErrInvalidID) {
			t.Errorf("ParseID(%q) = %v, want ErrInvalidID", bad, err)
		}
	}
}

func FuzzParseID(f *testing.F) {
	for _, s := range []string{"ann@example.org/j/abc", "a/b@x/j/Z_9-", "x@y/j/", "x@y/i/a", "/j/a", "a@b/j/a/j/b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		addr, eid, err := ParseID(s)
		if err != nil {
			return
		}
		// Only canonical ids are accepted: formatting them again gives
		// the same string.
		if FormatID(addr, eid) != s {
			t.Fatalf("ParseID(%q) = %q %q, which formats to %q", s, addr, eid, FormatID(addr, eid))
		}
		if !validAccount(addr) || !validJMAPID(eid) {
			t.Fatalf("ParseID(%q) accepted %q %q", s, addr, eid)
		}
	})
}

func TestCursor(t *testing.T) {
	c := cursor{Account: "ann@example.org", Position: 50, Last: "Mx1"}
	s := encodeCursor(c)
	got, err := decodeCursor(s)
	if err != nil || got != c {
		t.Fatalf("decodeCursor = %+v %v", got, err)
	}
	for _, bad := range []string{
		"", "x", encodeCursor(cursor{Account: "ann@example.org", Position: 0, Last: "a"}),
		encodeCursor(cursor{Account: "ann@example.org", Position: 1, Last: "a b"}),
		encodeCursor(cursor{Account: "Ann", Position: 1, Last: "a"}),
		enc.EncodeToString([]byte(`{"a":"ann@example.org","p":1,"l":"a","x":1}`)),
		enc.EncodeToString([]byte(`{"p":1,"a":"ann@example.org","l":"a"}`)),
	} {
		if _, err := decodeCursor(bad); !errors.Is(err, mailid.ErrInvalidCursor) {
			t.Errorf("decodeCursor(%q) = %v", bad, err)
		}
	}
}

func FuzzDecodeCursor(f *testing.F) {
	f.Add(encodeCursor(cursor{Account: "a@b", Position: 3, Last: "x"}))
	f.Add("e30")
	f.Fuzz(func(t *testing.T, s string) {
		c, err := decodeCursor(s)
		if err == nil && encodeCursor(c) != s {
			t.Fatalf("decodeCursor(%q) accepted a non-canonical cursor", s)
		}
	})
}

func TestListBoxes(t *testing.T) {
	raw := []jmap.Mailbox{
		{ID: "a", Name: "Inbox", Role: "inbox", TotalEmails: 3, UnreadEmails: 1},
		{ID: "b", Name: "Deleted Items", Role: "trash"},
		{ID: "c", Name: "Projects"},
		{ID: "d", Name: "2026", ParentID: "c"},
		{ID: "e", Name: "bad/name"},
		{ID: "f", Name: "below bad", ParentID: "e"},
		{ID: "g", Name: "loop1", ParentID: "h"},
		{ID: "h", Name: "loop2", ParentID: "g"},
		{ID: "i", Name: "Sub", ParentID: "a"},
		{ID: "j", Name: "Sent Items", Role: "sent"},
		{ID: "k", Name: "Archive old", Role: "sent"},
		{ID: "l", Name: "My Sent"},
	}
	bl := listBoxes(raw, &mail.Account{SentFolder: "My Sent"})
	var names []string
	for _, b := range bl.all {
		names = append(names, b.name+":"+b.role)
	}
	want := []string{"INBOX:inbox", "Archive old:", "Deleted Items:trash", "INBOX/Sub:", "My Sent:sent", "Projects:", "Projects/2026:", "Sent Items:"}
	if !slices.Equal(names, want) {
		t.Fatalf("folders = %v, want %v", names, want)
	}
	if i := bl.index("inbox"); i != 0 {
		t.Errorf("index(inbox) = %d", i)
	}
	if i := bl.index("inbox/Sub"); i < 0 || bl.all[i].id != "i" {
		t.Errorf("index(inbox/Sub) = %d", i)
	}
	if _, err := bl.find("Projects/2026"); err != nil {
		t.Errorf("find: %v", err)
	}
	if _, err := bl.find("Nope"); !errors.Is(err, mail.ErrNotFound) {
		t.Errorf("find(Nope) = %v", err)
	}
	if _, err := bl.find("a//b"); err == nil {
		t.Error("find(a//b) accepted")
	}
	if got := bl.folderOf(map[string]bool{"c": true, "b": true}, ""); got != "Deleted Items" {
		t.Errorf("folderOf = %q", got)
	}
	if got := bl.folderOf(map[string]bool{"c": true, "b": true}, "c"); got != "Projects" {
		t.Errorf("folderOf(want c) = %q", got)
	}
	if !bl.in(map[string]bool{"b": true}, mail.RoleTrash) || bl.in(map[string]bool{"a": true}, mail.RoleTrash) {
		t.Error("in(trash) wrong")
	}
}

func TestFilter(t *testing.T) {
	if f, err := filter(mail.Query{}, ""); err != nil || f != nil {
		t.Fatalf("empty filter = %v %v", f, err)
	}
	since := time.Date(2026, 12, 1, 15, 4, 5, 0, time.FixedZone("", 3600))
	f, err := filter(mail.Query{From: "bob", Since: since, Unread: true, Flagged: true, HasAttachment: true}, "box")
	if err != nil {
		t.Fatal(err)
	}
	ef, ok := f.(jmap.EmailFilter)
	if !ok || ef.InMailbox != "box" || ef.From != "bob" || ef.NotKeyword != "$seen" || ef.HasKeyword != "$flagged" ||
		ef.HasAttachment == nil || !*ef.HasAttachment || ef.After == nil || !ef.After.Time().Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("filter = %+v", f)
	}
	f, _ = filter(mail.Query{To: "carol"}, "")
	if op, ok := f.(jmap.FilterOperator); !ok || op.Operator != "AND" || len(op.Conditions) != 2 {
		t.Fatalf("to filter = %+v", f)
	}
	if _, err := filter(mail.Query{Subject: "a\nb"}, ""); err == nil {
		t.Fatal("control characters accepted")
	}
}

func TestKeywordChange(t *testing.T) {
	yes, no := true, false
	add, remove, err := keywordChange(mail.FlagChange{Read: &yes, Flagged: &no, AddKeywords: []string{"$Label1"}})
	if err != nil || !slices.Equal(add, []string{"$seen", "$label1"}) || !slices.Equal(remove, []string{"$flagged"}) {
		t.Fatalf("keywordChange = %v %v %v", add, remove, err)
	}
	for _, fc := range []mail.FlagChange{{}, {AddKeywords: []string{`\Seen`}}, {AddKeywords: []string{"a b"}}} {
		if _, _, err := keywordChange(fc); err == nil {
			t.Errorf("keywordChange(%+v) accepted", fc)
		}
	}
	if got := flagNames(map[string]bool{"$seen": true, "$flagged": true, "$draft": false, "custom": true, "bad key": true}); !slices.Equal(got, []string{`\Flagged`, `\Seen`, "custom"}) {
		t.Fatalf("flagNames = %v", got)
	}
}

func TestVacation(t *testing.T) {
	o := mail.OutOfOffice{Enabled: true, Subject: "Away", Text: "Back soon", Start: "2026-12-24", End: "2026-12-31", Zone: "+0100"}
	if err := mail.CheckOutOfOffice(&o); err != nil {
		t.Fatal(err)
	}
	v, err := vacationOf(o)
	if err != nil {
		t.Fatal(err)
	}
	// Whole UTC days: the zone is not kept.
	if !v.FromDate.Time().Equal(time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)) || !v.ToDate.Time().Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("dates = %v %v", v.FromDate.Time(), v.ToDate.Time())
	}
	back := vacationFrom(v, time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC))
	if back.Start != o.Start || back.End != o.End || back.Zone != "" || !back.On || back.Subject != "Away" || back.Text != "Back soon" {
		t.Fatalf("back = %+v", back)
	}
	// A reply another program wrote at midnight in its zone is read in it.
	from, to := jmap.UTCDate(time.Date(2026, 12, 23, 23, 0, 0, 0, time.UTC)), jmap.UTCDate(time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC))
	if back := vacationFrom(jmap.VacationResponse{IsEnabled: true, FromDate: &from, ToDate: &to, HTMLBody: "<p>Hi</p>"}, time.Now()); back.Start != "2026-12-24" || back.End != "2026-12-31" || back.Zone != "+0100" || back.Text != "Hi" {
		t.Fatalf("zoned back = %+v", back)
	}
	o.Days = 3
	if _, err := vacationOf(o); err == nil {
		t.Fatal("days accepted")
	}
	if v, _ := vacationOf(mail.OutOfOffice{}); v.IsEnabled {
		t.Fatal("off is on")
	}
	if z := zoneOf(time.Date(2026, 1, 1, 8, 30, 0, 0, time.UTC)); z != "-0830" {
		t.Errorf("zoneOf(08:30Z) = %q", z)
	}
	if z := zoneOf(time.Date(2026, 1, 1, 10, 7, 0, 0, time.UTC)); z != "" {
		t.Errorf("zoneOf(10:07Z) = %q", z)
	}
	if z := zoneOf(time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)); z != "+1400" {
		t.Errorf("zoneOf(10:00Z) = %q", z)
	}
}

func TestQuotaOf(t *testing.T) {
	q, ok := quotaOf([]jmap.Quota{
		{ResourceType: "octets", Scope: "domain", Used: 1, HardLimit: 1000},
		{ResourceType: "octets", Scope: "account", Used: 10, HardLimit: 100, Types: []string{"Email"}},
		{ResourceType: "octets", Scope: "account", Used: 99, HardLimit: 99, Types: []string{"Calendar"}},
		{ResourceType: "count", Scope: "account", Used: 2, HardLimit: 50},
	})
	if !ok || q != (mail.Quota{UsedBytes: 10, LimitBytes: 100, UsedMessages: 2, LimitMessages: 50}) {
		t.Fatalf("quotaOf = %+v %v", q, ok)
	}
	if _, ok := quotaOf(nil); ok {
		t.Fatal("no quotas found one")
	}
}

func TestIdentityFor(t *testing.T) {
	ids := []jmap.Identity{{ID: "1", Email: "ann@example.org"}, {ID: "2", Email: "*@example.com"}}
	if id, ok, _ := identityFor(ids, "Ann@example.org"); !ok || id.ID != "1" {
		t.Fatalf("exact = %+v %v", id, ok)
	}
	if id, ok, _ := identityFor(ids, "x@example.com"); !ok || id.ID != "2" {
		t.Fatalf("wildcard = %+v %v", id, ok)
	}
	if _, ok, hasAny := identityFor(ids, "x@other.org"); ok || !hasAny {
		t.Fatal("other address matched")
	}
	if _, ok, hasAny := identityFor(nil, "x@other.org"); ok || hasAny {
		t.Fatal("no identities")
	}
}

func TestMapErr(t *testing.T) {
	for _, c := range []struct {
		err  error
		want error
	}{
		{&jmap.SetError{Type: jmap.SetNotFound}, mail.ErrNotFound},
		{&jmap.SetError{Type: jmap.SetOverQuota}, mail.ErrOverQuota},
		{&jmap.SetError{Type: jmap.SetAlreadyExists}, mail.ErrExists},
		{&jmap.MethodError{Type: jmap.ErrForbidden}, mail.ErrForbidden},
		{&jmap.MethodError{Type: jmap.ErrServerFail}, mail.ErrUnavailable},
		{&jmap.RequestError{Type: jmap.ErrLimit}, mail.ErrTooLarge},
		{remote.Fail(remote.CodeAuth, "no"), mail.ErrUnavailable},
		{remote.Fail(remote.CodeTooLarge, "big"), mail.ErrTooLarge},
	} {
		if got := mapErr(c.err); !errors.Is(got, c.want) {
			t.Errorf("mapErr(%v) = %v, want %v", c.err, got, c.want)
		}
	}
	var se *mail.ServerError
	if !errors.As(mapErr(&jmap.MethodError{Type: jmap.ErrInvalidArguments, Description: "x"}), &se) {
		t.Error("invalidArguments is not a ServerError")
	}
	var send *mail.SendError
	if !errors.As(sendErr(&jmap.SetError{Type: jmap.SetForbiddenFrom}), &send) || send.Temporary {
		t.Errorf("sendErr(forbiddenFrom) = %v", send)
	}
	if !errors.As(sendErr(remote.Fail(remote.CodeAuth, "x")), &send) || send.Reason != remote.CodeAuth {
		t.Errorf("sendErr(auth) = %+v", send)
	}
}

func TestCreds(t *testing.T) {
	c := Creds("https://api.fastmail.com/jmap/session", remote.Creds{Endpoint: remote.Endpoint{Username: "ann"}, Password: "tok"})
	if c.Auth != jmap.AuthBearer {
		t.Errorf("fastmail auth = %q", c.Auth)
	}
	c = Creds("https://mail.example.org/jmap/session", remote.Creds{Endpoint: remote.Endpoint{Username: "ann"}, Password: "pw"})
	if c.Auth != jmap.AuthBasic || c.Username != "ann" || c.Secret != "pw" {
		t.Errorf("basic creds = %+v", c)
	}
}

// The session's further accounts are not offered as shared mailboxes:
// their folders cannot be reached through the account, so they are not
// listed even when an account was stored with the shared capability.
func TestNoSharedMailboxes(t *testing.T) {
	b := (&Service{}).Backend(&mail.Account{Caps: mail.Capabilities{Shared: true, Quota: true}})
	if c := b.Capabilities(); c.Shared || !c.Quota {
		t.Fatalf("capabilities = %+v", c)
	}
	if mbs, err := b.Mailboxes(context.Background()); !errors.Is(err, mail.ErrNotSupported) || mbs != nil {
		t.Fatalf("mailboxes = %+v, %v", mbs, err)
	}
}

// A server's Thread with a huge list (here a million ids, many repeated
// or invalid) is looked at only up to 10 × MaxThread from its newest end,
// in linear time.
func TestThreadIDs(t *testing.T) {
	huge := make([]string, 0, 1_000_000)
	for i := range 1_000_000 {
		huge = append(huge, fmt.Sprintf("M%d", i))
	}
	start := time.Now()
	ids, err := threadIDs(context.Background(), huge)
	if err != nil || len(ids) != mail.MaxThread || ids[0] != fmt.Sprintf("M%d", 1_000_000-mail.MaxThread) || ids[len(ids)-1] != "M999999" {
		t.Fatalf("ids = %d %v…, %v", len(ids), ids[:min(3, len(ids))], err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %v", d)
	}
	ids, err = threadIDs(context.Background(), []string{"a", "b", "a", "bad id", "c", "b"})
	if err != nil || !slices.Equal(ids, []string{"a", "c", "b"}) {
		t.Fatalf("dedupe = %v, %v", ids, err)
	}
	// Repeats only: nothing beyond the last 10 × MaxThread entries counts.
	rep := slices.Repeat([]string{"x"}, 1_000_000)
	rep[0] = "first"
	if ids, err := threadIDs(context.Background(), rep); err != nil || !slices.Equal(ids, []string{"x"}) {
		t.Fatalf("repeats = %v, %v", ids, err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := threadIDs(cancelled, huge); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

// A set result of a server is looked at only up to ten times what was
// asked for.
func TestAsSet(t *testing.T) {
	list := slices.Repeat([]string{"a"}, 100)
	list = append(list, "late")
	if s := asSet(list, 2); len(s) != 1 || s["late"] {
		t.Fatalf("asSet = %v", s)
	}
	if s := asSet([]string{"a", "b"}, 2); !s["a"] || !s["b"] {
		t.Fatalf("asSet = %v", s)
	}
	set := &idSet{eids: []string{"a", "b"}, ids: map[string]string{"a": "A", "b": "B"}}
	res := mail.NewResult()
	if err := settle(set, append(slices.Repeat([]string{"z"}, 1000), "a"), map[string]*jmap.SetError{"b": {Type: jmap.SetNotFound}}, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Done) != 0 || !slices.Equal(res.NotFound, []string{"B"}) {
		t.Fatalf("settle = %+v", res)
	}
}
