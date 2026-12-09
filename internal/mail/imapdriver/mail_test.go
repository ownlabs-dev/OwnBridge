package imapdriver

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"

	"github.com/ownlabs-dev/ownbridge/internal/compose"
	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/mail/mailid"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

func idOf(e *env, folder string, uv, uid uint32) string {
	return mailid.Format(mailid.ID{Account: "ann@example.org", Folder: folder, UIDValidity: uv, UID: uid})
}

// uvOf is the UIDVALIDITY of a folder on the test server.
func (e *env) uvOf(t *testing.T, folder string) uint32 {
	t.Helper()
	st, err := e.imap.user.Status(folder, &goimap.StatusOptions{UIDValidity: true})
	if err != nil {
		t.Fatal(err)
	}
	return st.UIDValidity
}

func TestFolders(t *testing.T) {
	e := newEnv(t, true, "Sent", "Outbox", "Drafts", "Trash", "Junk", "Archive", "Projects", "Projects/2026")
	e.imap.add(t, "INBOX", plainMsg("bob@example.com", testUser, "a", "a@x", "a"), day0)
	e.imap.add(t, "INBOX", plainMsg("bob@example.com", testUser, "b", "b@x", "b"), day0, goimap.FlagSeen)
	e.acc.SentFolder = "Outbox"
	fs, err := e.svc.Folders(ctx(t), e.acc)
	if err != nil {
		t.Fatal(err)
	}
	if fs[0].Name != "INBOX" || fs[0].Role != mail.RoleInbox || fs[0].Total != 2 || fs[0].Unread != 1 {
		t.Fatalf("inbox = %+v", fs[0])
	}
	roles := map[string]string{}
	var names []string
	for _, f := range fs {
		names = append(names, f.Name)
		if f.Role != "" {
			roles[f.Role] = f.Name
		}
		if f.ID != mailid.FolderID(f.Name) {
			t.Fatalf("id of %q = %q", f.Name, f.ID)
		}
	}
	want := map[string]string{mail.RoleInbox: "INBOX", mail.RoleSent: "Outbox", mail.RoleDrafts: "Drafts", mail.RoleTrash: "Trash", mail.RoleJunk: "Junk", mail.RoleArchive: "Archive"}
	for r, n := range want {
		if roles[r] != n {
			t.Fatalf("roles = %v", roles)
		}
	}
	if !slices.IsSorted(names[1:]) || !slices.Contains(names, "Projects/2026") {
		t.Fatalf("names = %v", names)
	}
}

func TestFolderOps(t *testing.T) {
	e := newEnv(t, true)
	c := ctx(t)
	if err := e.svc.CreateFolder(c, e.acc, "Projects/Q1"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CreateFolder(c, e.acc, "Projects/Q1"); !errors.Is(err, mail.ErrExists) {
		t.Fatalf("again: %v", err)
	}
	for _, bad := range []string{"", "/a", "a/", "a//b", "a\nb", "a*", strings.Repeat("x", mail.MaxFolderName+1)} {
		var ie *mail.InvalidError
		if err := e.svc.CreateFolder(c, e.acc, bad); !errors.As(err, &ie) {
			t.Fatalf("create %q: %v", bad, err)
		}
	}
	if err := e.svc.RenameFolder(c, e.acc, "Projects/Q1", "Projects/Q2"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RenameFolder(c, e.acc, "Nope", "Other"); !errors.Is(err, mail.ErrNotFound) {
		t.Fatalf("rename missing: %v", err)
	}
	if err := e.svc.RenameFolder(c, e.acc, "Projects/Q2", "Trash"); !errors.Is(err, mail.ErrExists) {
		t.Fatalf("rename onto existing: %v", err)
	}
	var ie *mail.InvalidError
	if err := e.svc.DeleteFolder(c, e.acc, "INBOX"); !errors.As(err, &ie) {
		t.Fatalf("delete inbox: %v", err)
	}
	if err := e.svc.DeleteFolder(c, e.acc, "Projects/Q2"); err != nil {
		t.Fatal(err)
	}
	fs, err := e.svc.Folders(c, e.acc)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fs {
		if strings.HasPrefix(f.Name, "Projects/Q") {
			t.Fatalf("still there: %+v", fs)
		}
	}
	if err := e.svc.DeleteFolder(c, e.acc, "Projects/Q2"); !errors.Is(err, mail.ErrNotFound) {
		t.Fatalf("delete again: %v", err)
	}
}

func TestServerNameMapping(t *testing.T) {
	fl := &folderList{delim: '.'}
	if got, err := fl.serverName("INBOX/Projects/Q1"); err != nil || got != "INBOX.Projects.Q1" {
		t.Fatalf("got %q %v", got, err)
	}
	if _, err := fl.serverName("v1.2"); err == nil {
		t.Fatal("delimiter in a name accepted")
	}
	flat := &folderList{delim: 0}
	if _, err := flat.serverName("a/b"); err == nil {
		t.Fatal("level on a flat server accepted")
	}
	if programName("INBOX.Sent.2026", '.') != "INBOX/Sent/2026" {
		t.Fatal("program name")
	}
}

func seedSearch(t *testing.T, e *env) (ids map[string]string) {
	t.Helper()
	ids = map[string]string{}
	inUV, arUV := e.uvOf(t, "INBOX"), e.uvOf(t, "Archive")
	u := e.imap.add(t, "INBOX", plainMsg("Bob <bob@example.com>", testUser, "Hello Ann", "m1@x", "Hi Ann, the first message."), day0, goimap.FlagSeen)
	ids["m1"] = idOf(e, "INBOX", inUV, u)
	u = e.imap.add(t, "INBOX", "From: Carol <carol@example.net>\nTo: ann@example.org\nCc: dave@example.com\n"+
		"Subject: =?iso-8859-1?q?Gr=FC=DFe?=\nDate: Mon, 2 Mar 2026 10:00:00 +0000\nMessage-ID: <m2@x>\n"+
		"Content-Type: text/plain; charset=iso-8859-1\nContent-Transfer-Encoding: quoted-printable\n\nSch=F6ne Gr=FC=DFe aus Berlin\n",
		day0.Add(24*time.Hour), goimap.FlagFlagged)
	ids["m2"] = idOf(e, "INBOX", inUV, u)
	u = e.imap.add(t, "INBOX", "From: Bob <bob@example.com>\nTo: ann@example.org\nSubject: Report\nDate: Tue, 3 Mar 2026 10:00:00 +0000\nMessage-ID: <m3@x>\n"+
		"MIME-Version: 1.0\nContent-Type: multipart/mixed; boundary=XX\n\n--XX\nContent-Type: text/plain; charset=utf-8\nContent-Transfer-Encoding: base64\n\n"+
		"SGVyZSBpcyB0aGUgcmVwb3J0IHlvdSBhc2tlZCBmb3Iu\n--XX\nContent-Type: application/pdf\nContent-Disposition: attachment; filename=report.pdf\nContent-Transfer-Encoding: base64\n\nJVBERi0xLjQK\n--XX--\n",
		day0.Add(48*time.Hour))
	ids["m3"] = idOf(e, "INBOX", inUV, u)
	u = e.imap.add(t, "Archive", plainMsg("Bob <bob@example.com>", testUser, "Old news", "m4@x", "Something old."), time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), goimap.FlagSeen)
	ids["m4"] = idOf(e, "Archive", arUV, u)
	return ids
}

func pageIDs(p mail.Page) []string {
	var out []string
	for _, m := range p.Messages {
		out = append(out, m.ID)
	}
	return out
}

func TestSearch(t *testing.T) {
	e := newEnv(t, true)
	ids := seedSearch(t, e)
	c := ctx(t)
	all, err := e.svc.Search(c, e.acc, mail.Query{})
	if err != nil {
		t.Fatal(err)
	}
	// INBOX first, newest UID first, then the other folders by name.
	if got, want := pageIDs(all), []string{ids["m3"], ids["m2"], ids["m1"], ids["m4"]}; !slices.Equal(got, want) || all.Cursor != "" || all.Stopped {
		t.Fatalf("all = %v (cursor %q)", got, all.Cursor)
	}
	m2 := all.Messages[1]
	if m2.Subject != "Grüße" || m2.Snippet != "Schöne Grüße aus Berlin" || !m2.Flagged || !m2.Unread || m2.Folder != "INBOX" ||
		len(m2.From) != 1 || m2.From[0].Email != "carol@example.net" || len(m2.Cc) != 1 || m2.Mailbox != "ann@example.org" {
		t.Fatalf("m2 = %+v", m2)
	}
	if m3 := all.Messages[0]; !m3.HasAttachments || m3.Snippet != "Here is the report you asked for." {
		t.Fatalf("m3 = %+v", m3)
	}
	if m4 := all.Messages[3]; !m4.Received.Equal(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)) || m4.Unread {
		t.Fatalf("m4 = %+v", m4)
	}

	cases := []struct {
		name string
		q    mail.Query
		want []string
	}{
		{"from", mail.Query{From: "carol"}, []string{ids["m2"]}},
		{"to or cc", mail.Query{To: "dave@"}, []string{ids["m2"]}},
		{"subject", mail.Query{Subject: "news"}, []string{ids["m4"]}},
		{"text", mail.Query{Text: "first message"}, []string{ids["m1"]}},
		{"unread", mail.Query{Unread: true}, []string{ids["m3"], ids["m2"]}},
		{"flagged", mail.Query{Flagged: true}, []string{ids["m2"]}},
		{"attachment", mail.Query{HasAttachment: true}, []string{ids["m3"]}},
		{"since", mail.Query{Since: day0.Add(24 * time.Hour)}, []string{ids["m3"], ids["m2"]}},
		{"before", mail.Query{Before: day0}, []string{ids["m4"]}},
		{"folder", mail.Query{Folder: "Archive"}, []string{ids["m4"]}},
	}
	for _, tc := range cases {
		p, err := e.svc.Search(c, e.acc, tc.q)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := pageIDs(p); !slices.Equal(got, tc.want) {
			t.Fatalf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
	if _, err := e.svc.Search(c, e.acc, mail.Query{Folder: "Nope"}); !errors.Is(err, mail.ErrNotFound) {
		t.Fatalf("missing folder: %v", err)
	}
	var ie *mail.InvalidError
	if _, err := e.svc.Search(c, e.acc, mail.Query{Cursor: "junk"}); !errors.As(err, &ie) {
		t.Fatalf("bad cursor: %v", err)
	}
	other := mailid.EncodeCursor(mailid.Cursor{Account: "eve@example.org", Folder: 0, UIDValidity: 1, Before: 5})
	if _, err := e.svc.Search(c, e.acc, mail.Query{Cursor: other}); !errors.As(err, &ie) {
		t.Fatalf("cursor of another account: %v", err)
	}
}

func TestSearchPaging(t *testing.T) {
	e := newEnv(t, true)
	ids := seedSearch(t, e)
	c := ctx(t)
	want := []string{ids["m3"], ids["m2"], ids["m1"], ids["m4"]}
	var got []string
	q := mail.Query{Limit: 2}
	for i := 0; ; i++ {
		p, err := e.svc.Search(c, e.acc, q)
		if err != nil {
			t.Fatal(err)
		}
		if p.Stopped || len(p.Messages) > 2 {
			t.Fatalf("page %d = %+v", i, p)
		}
		got = append(got, pageIDs(p)...)
		if p.Cursor == "" {
			break
		}
		q.Cursor = p.Cursor
		if i > 5 {
			t.Fatal("no end")
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	// A tiny budget: every call stops after one message, and the cursor
	// still reaches every message once.
	e.svc.SearchBytes = 1
	got = nil
	q = mail.Query{}
	stops := 0
	for i := 0; ; i++ {
		p, err := e.svc.Search(c, e.acc, q)
		if err != nil {
			t.Fatal(err)
		}
		if p.Stopped {
			stops++
		}
		got = append(got, pageIDs(p)...)
		if p.Cursor == "" {
			break
		}
		q.Cursor = p.Cursor
		if i > 10 {
			t.Fatal("no end")
		}
	}
	if !slices.Equal(got, want) || stops < 3 {
		t.Fatalf("got %v (%d stops)", got, stops)
	}
}

func TestMessageAndAttachment(t *testing.T) {
	e := newEnv(t, true)
	ids := seedSearch(t, e)
	c := ctx(t)
	m, err := e.svc.Message(c, e.acc, ids["m2"], false)
	if err != nil {
		t.Fatal(err)
	}
	if m.Subject != "Grüße" || strings.TrimSpace(m.Text) != "Schöne Grüße aus Berlin" || m.MessageID != "m2@x" || !m.Unread || len(m.Cc) != 1 {
		t.Fatalf("m2 = %+v", m)
	}
	m, err = e.svc.Message(c, e.acc, ids["m3"], true)
	if err != nil {
		t.Fatal(err)
	}
	if m.Unread || !m.HasAttachments || len(m.Attachments) != 1 || m.Attachments[0].Filename != "report.pdf" {
		t.Fatalf("m3 = %+v", m)
	}
	p, _ := e.svc.Search(c, e.acc, mail.Query{Unread: true})
	if got := pageIDs(p); !slices.Equal(got, []string{ids["m2"]}) {
		t.Fatalf("still unread: %v", got)
	}
	at, err := e.svc.Attachment(c, e.acc, ids["m3"], 1)
	if err != nil {
		t.Fatal(err)
	}
	if string(at.Data) != "%PDF-1.4\n" || at.ContentType != "application/pdf" {
		t.Fatalf("attachment = %+v", at)
	}
	if _, err := e.svc.Attachment(c, e.acc, ids["m3"], 2); !errors.Is(err, mail.ErrNotFound) {
		t.Fatalf("attachment 2: %v", err)
	}
	var ie *mail.InvalidError
	if _, err := e.svc.Attachment(c, e.acc, ids["m3"], 0); !errors.As(err, &ie) {
		t.Fatalf("attachment 0: %v", err)
	}
}

func TestIDs(t *testing.T) {
	e := newEnv(t, true)
	ids := seedSearch(t, e)
	c := ctx(t)
	id, _ := mailid.Parse(ids["m4"])
	var ie *mail.InvalidError
	if _, err := e.svc.Message(c, e.acc, "nonsense", false); !errors.As(err, &ie) {
		t.Fatalf("bad id: %v", err)
	}
	for name, s := range map[string]string{
		"other account": mailid.Format(mailid.ID{Account: "eve@example.org", Folder: id.Folder, UIDValidity: id.UIDValidity, UID: id.UID}),
		"missing uid":   mailid.Format(mailid.ID{Account: id.Account, Folder: id.Folder, UIDValidity: id.UIDValidity, UID: 999}),
		"other uv":      mailid.Format(mailid.ID{Account: id.Account, Folder: id.Folder, UIDValidity: id.UIDValidity + 7, UID: id.UID}),
		"no folder":     mailid.Format(mailid.ID{Account: id.Account, Folder: "Gone", UIDValidity: id.UIDValidity, UID: id.UID}),
	} {
		if _, err := e.svc.Message(c, e.acc, s, false); !errors.Is(err, mail.ErrNotFound) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// A folder deleted and made again gets a new UIDVALIDITY: the old id
	// names nothing, even though a message with that UID exists again.
	if err := e.imap.user.Delete("Archive"); err != nil {
		t.Fatal(err)
	}
	if err := e.imap.user.Create("Archive", nil); err != nil {
		t.Fatal(err)
	}
	e.imap.add(t, "Archive", plainMsg("x@example.com", testUser, "new", "n@x", "new"), day0)
	if _, err := e.svc.Message(c, e.acc, ids["m4"], false); !errors.Is(err, mail.ErrNotFound) {
		t.Fatalf("stale UIDVALIDITY: %v", err)
	}
}

func TestThreadFallback(t *testing.T) {
	e := newEnv(t, true)
	inUV, sentUV := e.uvOf(t, "INBOX"), e.uvOf(t, "Sent")
	a := e.imap.add(t, "INBOX", plainMsg("bob@example.com", testUser, "Plan", "a@x", "first"), day0)
	b := e.imap.add(t, "Sent", plainMsg(testUser, "bob@example.com", "Re: Plan", "b@x", "second", "In-Reply-To: <a@x>", "References: <a@x>"), day0.Add(time.Hour))
	cc := e.imap.add(t, "INBOX", plainMsg("bob@example.com", testUser, "Re: Plan", "c@x", "third", "In-Reply-To: <b@x>", "References: <a@x> <b@x>"), day0.Add(2*time.Hour))
	e.imap.add(t, "INBOX", plainMsg("eve@example.com", testUser, "Other", "d@x", "unrelated"), day0.Add(3*time.Hour))
	// A late reply that names only b, found in the second round from a.
	d := e.imap.add(t, "INBOX", plainMsg("carol@example.com", testUser, "Re: Plan", "e@x", "fourth", "In-Reply-To: <c@x>"), day0.Add(4*time.Hour))
	want := []string{idOf(e, "INBOX", inUV, a), idOf(e, "Sent", sentUV, b), idOf(e, "INBOX", inUV, cc), idOf(e, "INBOX", inUV, d)}
	for _, start := range []string{want[0], want[2]} {
		list, stopped, err := e.svc.Thread(ctx(t), e.acc, start)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range list {
			got = append(got, s.ID)
		}
		if stopped || !slices.Equal(got, want) {
			t.Fatalf("from %s: got %v, want %v", start, got, want)
		}
		if list[1].Folder != "Sent" || list[1].Snippet != "second" {
			t.Fatalf("summary = %+v", list[1])
		}
	}
}

func TestSetFlags(t *testing.T) {
	e := newEnv(t, true)
	ids := seedSearch(t, e)
	c := ctx(t)
	yes, no := true, false
	missing := strings.TrimSuffix(ids["m1"], "/1") + "/999"
	res, err := e.svc.SetFlags(c, e.acc, []string{ids["m1"], ids["m2"], missing}, mail.FlagChange{Read: &no, Flagged: &yes, AddKeywords: []string{"$Label1"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Done) != 2 || !slices.Equal(res.NotFound, []string{missing}) {
		t.Fatalf("res = %+v", res)
	}
	fl := res.Flags[ids["m1"]]
	if !slices.Contains(fl, `\Flagged`) || slices.Contains(fl, `\Seen`) || !slices.ContainsFunc(fl, func(f string) bool { return strings.EqualFold(f, "$Label1") }) {
		t.Fatalf("flags = %v", fl)
	}
	p, _ := e.svc.Search(c, e.acc, mail.Query{Flagged: true, Folder: "INBOX"})
	if len(p.Messages) != 2 || len(p.Messages[1].Keywords) != 1 {
		t.Fatalf("flagged = %+v", p.Messages)
	}
	var ie *mail.InvalidError
	for _, fc := range []mail.FlagChange{{}, {AddKeywords: []string{`\Deleted`}}, {AddKeywords: []string{"bad word"}}} {
		if _, err := e.svc.SetFlags(c, e.acc, []string{ids["m1"]}, fc); !errors.As(err, &ie) {
			t.Fatalf("%+v: %v", fc, err)
		}
	}
	if _, err := e.svc.SetFlags(c, e.acc, nil, mail.FlagChange{Read: &yes}); !errors.As(err, &ie) {
		t.Fatalf("no ids: %v", err)
	}
	many := make([]string, mail.MaxIDs+1)
	for i := range many {
		many[i] = ids["m1"]
	}
	if _, err := e.svc.SetFlags(c, e.acc, many, mail.FlagChange{Read: &yes}); !errors.As(err, &ie) {
		t.Fatalf("too many ids: %v", err)
	}
}

func TestMoveCopy(t *testing.T) {
	e := newEnv(t, true)
	ids := seedSearch(t, e)
	c := ctx(t)
	res, err := e.svc.Copy(c, e.acc, []string{ids["m1"]}, "Archive")
	if err != nil {
		t.Fatal(err)
	}
	copied := res.Moved[ids["m1"]]
	if len(res.Done) != 1 || copied == "" {
		t.Fatalf("copy = %+v", res)
	}
	if m, err := e.svc.Message(c, e.acc, copied, false); err != nil || m.Subject != "Hello Ann" || m.Folder != "Archive" {
		t.Fatalf("copy: %+v %v", m, err)
	}
	res, err = e.svc.Move(c, e.acc, []string{ids["m1"], ids["m2"]}, "Archive")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Done) != 2 || len(res.Moved) != 2 || res.Warning != "" {
		t.Fatalf("move = %+v", res)
	}
	if m, err := e.svc.Message(c, e.acc, res.Moved[ids["m2"]], false); err != nil || m.Subject != "Grüße" {
		t.Fatalf("moved: %+v %v", m, err)
	}
	if _, err := e.svc.Message(c, e.acc, ids["m1"], false); !errors.Is(err, mail.ErrNotFound) {
		t.Fatalf("source still there: %v", err)
	}
	if e.imap.count(t, "INBOX") != 1 || e.imap.count(t, "Archive") != 4 {
		t.Fatalf("counts %d %d", e.imap.count(t, "INBOX"), e.imap.count(t, "Archive"))
	}
	var ie *mail.InvalidError
	if _, err := e.svc.Move(c, e.acc, []string{ids["m3"]}, "INBOX"); !errors.As(err, &ie) {
		t.Fatalf("same folder: %v", err)
	}
	if _, err := e.svc.Move(c, e.acc, []string{ids["m3"]}, "Nope"); !errors.Is(err, mail.ErrNotFound) {
		t.Fatalf("missing folder: %v", err)
	}
}

// Without MOVE and UIDPLUS: COPY, then the messages are only marked
// deleted (an EXPUNGE would remove others' marked messages too), and
// without COPYUID there are no new ids.
func TestMovePlainServer(t *testing.T) {
	e := newEnv(t, false)
	ids := seedSearch(t, e)
	c := ctx(t)
	// Another program's message marked deleted must survive.
	e.imap.add(t, "INBOX", plainMsg("x@example.com", testUser, "keep", "k@x", "keep"), day0, goimap.FlagDeleted)
	res, err := e.svc.Move(c, e.acc, []string{ids["m1"]}, "Archive")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Done) != 1 || len(res.Moved) != 0 || res.Warning == "" {
		t.Fatalf("move = %+v", res)
	}
	if e.imap.count(t, "INBOX") != 4 || e.imap.count(t, "Archive") != 2 {
		t.Fatalf("counts %d %d", e.imap.count(t, "INBOX"), e.imap.count(t, "Archive"))
	}
	res, err = e.svc.Delete(c, e.acc, []string{ids["m2"]}, true)
	if err != nil || len(res.Done) != 1 || res.Warning == "" {
		t.Fatalf("delete = %+v %v", res, err)
	}
	if e.imap.count(t, "INBOX") != 4 {
		t.Fatal("expunged without UIDPLUS")
	}
}

func TestDelete(t *testing.T) {
	e := newEnv(t, true)
	ids := seedSearch(t, e)
	c := ctx(t)
	res, err := e.svc.Delete(c, e.acc, []string{ids["m1"]}, false)
	if err != nil {
		t.Fatal(err)
	}
	inTrash := res.Moved[ids["m1"]]
	if len(res.Done) != 1 || inTrash == "" || e.imap.count(t, "Trash") != 1 {
		t.Fatalf("to trash = %+v", res)
	}
	// In the trash already: gone for good.
	res, err = e.svc.Delete(c, e.acc, []string{inTrash}, false)
	if err != nil || len(res.Done) != 1 || e.imap.count(t, "Trash") != 0 {
		t.Fatalf("from trash = %+v %v", res, err)
	}
	res, err = e.svc.Delete(c, e.acc, []string{ids["m2"]}, true)
	if err != nil || len(res.Done) != 1 || e.imap.count(t, "INBOX") != 1 || e.imap.count(t, "Trash") != 0 {
		t.Fatalf("permanent = %+v %v", res, err)
	}
	res, err = e.svc.Delete(c, e.acc, []string{ids["m2"]}, true)
	if err != nil || len(res.NotFound) != 1 {
		t.Fatalf("again = %+v %v", res, err)
	}

	noTrash := newEnv(t, true, "Sent")
	u := noTrash.imap.add(t, "INBOX", plainMsg("x@example.com", testUser, "s", "s@x", "s"), day0)
	var ie *mail.InvalidError
	if _, err := noTrash.svc.Delete(c, noTrash.acc, []string{idOf(noTrash, "INBOX", noTrash.uvOf(t, "INBOX"), u)}, false); !errors.As(err, &ie) {
		t.Fatalf("no trash: %v", err)
	}
}

func TestDrafts(t *testing.T) {
	for _, full := range []bool{true, false} {
		t.Run(map[bool]string{true: "uidplus", false: "plain"}[full], func(t *testing.T) {
			e := newEnv(t, full)
			c := ctx(t)
			d := compose.Draft{To: []string{"Bob <bob@example.com>"}, Bcc: []string{"secret@example.com"}, Subject: "Plan", Text: "first version"}
			id1, err := e.svc.SaveDraft(c, e.acc, d, "")
			if err != nil || id1 == "" {
				t.Fatalf("save: %q %v", id1, err)
			}
			got, atts, err := e.svc.DraftContent(c, e.acc, id1)
			if err != nil {
				t.Fatal(err)
			}
			if got.Subject != "Plan" || !strings.Contains(got.Text, "first version") || got.From != "ann@example.org" ||
				!slices.Equal(got.Bcc, []string{"secret@example.com"}) || len(got.To) != 1 || len(atts) != 0 {
				t.Fatalf("content = %+v", got)
			}
			m, err := e.svc.Message(c, e.acc, id1, false)
			if err != nil || !m.Draft || m.Unread || m.From[0].Name != "Ann Example" {
				t.Fatalf("draft message = %+v %v", m, err)
			}
			d.Text = "second version"
			id2, err := e.svc.SaveDraft(c, e.acc, d, id1)
			if err != nil || id2 == "" || id2 == id1 {
				t.Fatalf("replace: %q %v", id2, err)
			}
			if full && e.imap.count(t, "Drafts") != 1 {
				t.Fatalf("drafts = %d", e.imap.count(t, "Drafts"))
			}
			if _, err := e.svc.Message(c, e.acc, id1, false); full && !errors.Is(err, mail.ErrNotFound) {
				t.Fatalf("old draft: %v", err)
			}
			var ie *mail.InvalidError
			if _, err := e.svc.SaveDraft(c, e.acc, compose.Draft{From: "eve@example.org"}, ""); !errors.As(err, &ie) {
				t.Fatalf("foreign from: %v", err)
			}
			u := e.imap.add(t, "INBOX", plainMsg("x@example.com", testUser, "s", "s@x", "s"), day0)
			inbox := idOf(e, "INBOX", e.uvOf(t, "INBOX"), u)
			if _, err := e.svc.SaveDraft(c, e.acc, d, inbox); !errors.As(err, &ie) {
				t.Fatalf("replace a non-draft: %v", err)
			}
			if err := e.svc.DeleteDraft(c, e.acc, inbox); !errors.As(err, &ie) {
				t.Fatalf("delete a non-draft: %v", err)
			}
			if err := e.svc.DeleteDraft(c, e.acc, id2); err != nil {
				t.Fatal(err)
			}
			if full {
				if err := e.svc.DeleteDraft(c, e.acc, id2); !errors.Is(err, mail.ErrNotFound) {
					t.Fatalf("delete again: %v", err)
				}
			}
		})
	}
}

func TestPrepare(t *testing.T) {
	e := newEnv(t, true)
	c := ctx(t)
	req := mail.SendRequest{Draft: compose.Draft{To: []string{"bob@example.com"}, Bcc: []string{"Hidden <hidden@example.com>"}, Subject: "Hi", Text: "hello"}}
	p, err := e.svc.Prepare(c, e.acc, req)
	if err != nil {
		t.Fatal(err)
	}
	if p.From != "ann@example.org" || !slices.Equal(p.Rcpt, []string{"bob@example.com", "hidden@example.com"}) || p.MessageID == "" {
		t.Fatalf("prepared = %+v", p)
	}
	if strings.Contains(string(p.Msg), "hidden@example.com") || !strings.Contains(string(p.Msg), "Ann Example") {
		t.Fatalf("message:\n%s", p.Msg)
	}
	req.From = "ANN@work.example"
	if p, err = e.svc.Prepare(c, e.acc, req); err != nil || p.From != "ann@work.example" || !strings.Contains(string(p.Msg), "Ann Work") {
		t.Fatalf("identity: %+v %v", p, err)
	}
	var ie *mail.InvalidError
	for _, from := range []string{"eve@example.org", "not an address"} {
		req.From = from
		if _, err := e.svc.Prepare(c, e.acc, req); !errors.As(err, &ie) {
			t.Fatalf("from %q: %v", from, err)
		}
	}
	req.From = ""
	req.Draft.To, req.Draft.Bcc = nil, nil
	if _, err := e.svc.Prepare(c, e.acc, req); !errors.As(err, &ie) {
		t.Fatalf("no recipients: %v", err)
	}
}

func TestDeliver(t *testing.T) {
	e := newEnv(t, true)
	ids := seedSearch(t, e)
	c := ctx(t)
	reply, err := e.svc.Reply(c, e.acc, ids["m2"], true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(reply.To, []string{`"Carol" <carol@example.net>`}) || !slices.Equal(reply.Cc, []string{"<dave@example.com>"}) ||
		reply.Subject != "Re: Grüße" || reply.InReplyTo != "m2@x" {
		t.Fatalf("reply = %+v", reply)
	}
	draftID, err := e.svc.SaveDraft(c, e.acc, reply, "")
	if err != nil {
		t.Fatal(err)
	}
	reply.Bcc = []string{"boss@example.com"}
	p, err := e.svc.Prepare(c, e.acc, mail.SendRequest{Draft: reply})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := e.svc.Deliver(c, e.acc, p, mail.DeliverOpts{DraftID: draftID, Answered: ids["m2"]})
	if err != nil {
		t.Fatal(err)
	}
	if sent.Warning != "" || sent.SentID == "" || sent.MessageID != p.MessageID {
		t.Fatalf("sent = %+v", sent)
	}
	mails := e.smtp.be.mails()
	if len(mails) != 1 || mails[0].from != "ann@example.org" || len(mails[0].to) != 3 || strings.Contains(mails[0].data, "boss@example.com") {
		t.Fatalf("smtp got %+v", mails)
	}
	if e.imap.count(t, "Sent") != 1 || e.imap.count(t, "Drafts") != 0 {
		t.Fatalf("sent %d drafts %d", e.imap.count(t, "Sent"), e.imap.count(t, "Drafts"))
	}
	cp, err := e.svc.Message(c, e.acc, sent.SentID, false)
	if err != nil || cp.Unread || cp.MessageID != p.MessageID {
		t.Fatalf("sent copy = %+v %v", cp, err)
	}
	orig, err := e.svc.Message(c, e.acc, ids["m2"], false)
	if err != nil || !orig.Answered {
		t.Fatalf("original = %+v %v", orig, err)
	}

	// Forward without changes, and no sent copy.
	fwd, att, err := e.svc.Forward(c, e.acc, ids["m3"])
	if err != nil || fwd.Subject != "Fwd: Report" || att.ContentType != "message/rfc822" || !att.Verbatim {
		t.Fatalf("forward = %+v %+v %v", fwd, att.Filename, err)
	}
	fwd.To = []string{"carol@example.net"}
	p, err = e.svc.Prepare(c, e.acc, mail.SendRequest{Draft: fwd, Attachments: []compose.OutAttachment{att}})
	if err != nil {
		t.Fatal(err)
	}
	e.acc.SentCopy = mail.SentCopyOff
	sent, err = e.svc.Deliver(c, e.acc, p, mail.DeliverOpts{Forwarded: ids["m3"], NoChanges: true})
	if err != nil || sent.SentID != "" || !strings.Contains(sent.Warning, "not marked") {
		t.Fatalf("forward sent = %+v %v", sent, err)
	}
	if len(e.smtp.be.mails()) != 2 || e.imap.count(t, "Sent") != 1 {
		t.Fatal("forward not sent or copied")
	}
	var ie *mail.InvalidError
	if _, err := e.svc.Deliver(c, e.acc, p, mail.DeliverOpts{DraftID: "bad"}); !errors.As(err, &ie) {
		t.Fatalf("bad draft id: %v", err)
	}
	if len(e.smtp.be.mails()) != 2 {
		t.Fatal("sent despite a bad id")
	}
}

func TestSentCopyHeuristic(t *testing.T) {
	if wantSentCopy(mail.SentCopyAuto, "SMTP.Gmail.com.") || !wantSentCopy(mail.SentCopyAuto, "mail.example.org") ||
		!wantSentCopy(mail.SentCopyOn, "smtp.gmail.com") || wantSentCopy(mail.SentCopyOff, "mail.example.org") {
		t.Fatal("sent copy decision")
	}
}

// A wrong password never shows up in an error, and the sign-in failure
// keeps its stable code.
func TestNoSecretInErrors(t *testing.T) {
	e := newEnv(t, true)
	c := ctx(t)
	const wrong = "wr0ng-Secret-Pass"
	e.acc.IMAP = func(_ context.Context) (remote.Creds, error) {
		cr := e.imap.creds()
		cr.Password = wrong
		return cr, nil
	}
	e.acc.SMTP = func(_ context.Context) (remote.Creds, error) {
		cr := e.smtp.creds()
		cr.Password = wrong
		return cr, nil
	}
	_, err := e.svc.Folders(c, e.acc)
	var re *remote.Error
	if !errors.Is(err, mail.ErrUnavailable) || !errors.As(err, &re) || re.Code != remote.CodeAuth {
		t.Fatalf("folders: %v", err)
	}
	for _, s := range []string{err.Error(), re.Detail} {
		if strings.Contains(s, wrong) || strings.Contains(s, testPass) {
			t.Fatalf("secret in %q", s)
		}
	}
	p, err := e.svc.Prepare(c, e.acc, mail.SendRequest{Draft: compose.Draft{To: []string{"bob@example.com"}, Subject: "x"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Deliver(c, e.acc, p, mail.DeliverOpts{})
	var se *mail.SendError
	if !errors.As(err, &se) || se.Reason != remote.CodeAuth {
		t.Fatalf("deliver: %v", err)
	}
	if strings.Contains(err.Error(), wrong) || strings.Contains(se.Msg, wrong) {
		t.Fatalf("secret in %q", err.Error())
	}
	noSecret(t, err.Error())
}

func TestSnippetDecoding(t *testing.T) {
	part := &goimap.BodyStructureSinglePart{Type: "text", Subtype: "plain", Params: map[string]string{"charset": "utf-8"}, Encoding: "base64"}
	// Cut in the middle of a base64 group: the rest still decodes.
	if got := decodeSnippet([]byte("SGVsbG8g\r\nV29ybGQhIQ"), false, part); got != "Hello World!" {
		t.Fatalf("base64: %q", got)
	}
	if got := decodeSnippet([]byte("SGVsbG8gV29ybGQh\r\nSGVsbG8gV2"), true, part); got != "Hello World!" {
		t.Fatalf("base64 cut: %q", got)
	}
	qp := &goimap.BodyStructureSinglePart{Type: "text", Subtype: "html", Params: map[string]string{"charset": "iso-8859-1"}, Encoding: "quoted-printable"}
	if got := decodeSnippet([]byte("<p>Gr=FC=DFe</p>=\n<p>mehr =F"), true, qp); got != "Grüße" {
		t.Fatalf("qp: %q", got)
	}
}
