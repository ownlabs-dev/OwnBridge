package imap

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	goimap "github.com/emersion/go-imap/v2"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

func connectFake(t *testing.T, f *fakeIMAP) *Conn {
	t.Helper()
	f.start(t)
	conn, err := dialer().Connect(context.Background(), f.creds())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func folderNames(mb SharedMailbox) []string {
	var out []string
	for _, f := range mb.Folders {
		out = append(out, f.Name)
	}
	return out
}

func codeOf(err error) string {
	var re *remote.Error
	if errors.As(err, &re) {
		return re.Code
	}
	return ""
}

func TestFeatures(t *testing.T) {
	f := FeaturesOf(goimap.CapSet{"IMAP4rev1": {}, "ACL": {}, "QUOTA": {}, "THREAD=REFERENCES": {}, "QRESYNC": {}, "SPECIAL-USE": {}})
	want := Features{ACL: true, Quota: true, ThreadReferences: true, CondStore: true, SpecialUse: true}
	if f != want {
		t.Fatalf("features = %+v", f)
	}
	f = FeaturesOf(goimap.CapSet{"IMAP4rev2": {}, "THREAD=ORDEREDSUBJECT": {}})
	want = Features{Namespace: true, Move: true, UIDPlus: true}
	if f != want {
		t.Fatalf("rev2 features = %+v", f)
	}
}

func TestParseRights(t *testing.T) {
	for _, c := range []struct {
		in, letters string
		access      []string
	}{
		{"lrswipkxtea", "lrswipkxtea", []string{"read", "write"}},
		{"aetxkpiwsrl", "lrswipkxtea", []string{"read", "write"}},
		{"lr", "lr", []string{"read"}},
		{"lrswi", "lrswi", []string{"read"}}, // no deleting: not write
		{"lrswicd", "lrswikte", []string{"read", "write"}},
		{"l", "l", nil},
		{"", "", nil},
		{"zz9lr\x00", "lr", []string{"read"}},
	} {
		r := ParseRights(c.in)
		if !r.Known || r.Letters != c.letters || !reflect.DeepEqual(r.Access(), c.access) {
			t.Errorf("ParseRights(%q) = %+v, access %v", c.in, r, r.Access())
		}
	}
	if (Rights{}).CanRead() || (Rights{}).Access() != nil {
		t.Fatal("unknown rights grant something")
	}
	long := strings.Repeat("x", 100) + "lr"
	if r := ParseRights(long); r.Read {
		t.Fatal("rights beyond 64 bytes were read")
	}
}

// dovecotFake is a server laid out like Dovecot with a shared namespace
// "shared/" for other users and a public one "Public/".
func dovecotFake() *fakeIMAP {
	return &fakeIMAP{
		caps:      "NAMESPACE ACL QUOTA SPECIAL-USE MOVE UIDPLUS THREAD=REFERENCES CONDSTORE",
		namespace: `(("" "/")) (("shared/" "/")) (("Public/" "/"))`,
		lists: map[string][]string{
			"shared/*": {
				listLine(`\Noselect \HasChildren`, '/', "shared"),
				listLine(`\Noselect \HasChildren`, '/', "shared/bob@example.com"),
				listLine(`\HasNoChildren`, '/', "shared/bob@example.com/INBOX"),
				listLine(`\HasNoChildren`, '/', "shared/bob@example.com/Sent"),
				listLine(`\HasNoChildren`, '/', "shared/bob@example.com/Projects/2024"),
				listLine(`\HasNoChildren`, '/', "shared/carol@example.com/INBOX"),
				listLine(`\HasNoChildren`, '/', "shared/Bob@Example.com/INBOX"), // same key, other owner
				listLine(`\NonExistent`, '/', "shared/dave@example.com/INBOX"),
			},
			"Public/*": {
				listLine(`\HasChildren`, '/', "Public/team"),
				listLine(`\HasNoChildren`, '/', "Public/team/&ANw-bung"),
			},
		},
		rights: map[string]string{
			"shared/bob@example.com/INBOX":         "lrswipkxtea",
			"shared/bob@example.com/Sent":          "lr",
			"shared/carol@example.com/INBOX":       "lrs",
			"Public/team":                          "lrswite",
			"Public/team/Übung":                    "lr",
			"shared/bob@example.com/Projects/2024": "l",
		},
	}
}

func TestSharedMailboxesDovecot(t *testing.T) {
	f := dovecotFake()
	conn := connectFake(t, f)
	if Caps(conn) != (Features{ACL: true, Namespace: true, Quota: true, Move: true, UIDPlus: true, SpecialUse: true, ThreadReferences: true, CondStore: true}) {
		t.Fatalf("caps = %+v", Caps(conn))
	}
	got, err := SharedMailboxes(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	if !got.OK || !got.ACL || got.Truncated || len(got.Mailboxes) != 3 {
		t.Fatalf("shared = %+v", got)
	}
	bob, carol, team := got.Mailboxes[0], got.Mailboxes[1], got.Mailboxes[2]
	if bob.Key != "bob@example.com" || bob.Owner != "bob@example.com" || bob.Kind != SharedKindUser {
		t.Fatalf("bob = %+v", bob)
	}
	if !slices.Equal(folderNames(bob), []string{"INBOX", "Projects/2024", "Sent"}) {
		t.Fatalf("bob folders = %v", folderNames(bob))
	}
	if bob.Folders[0].Server != "shared/bob@example.com/INBOX" || !bob.Folders[0].Rights.CanWrite() {
		t.Fatalf("bob INBOX = %+v", bob.Folders[0])
	}
	if bob.Folders[2].Rights.Access() == nil || bob.Folders[2].Rights.CanWrite() {
		t.Fatalf("bob Sent = %+v", bob.Folders[2])
	}
	if !bob.Rights.CanWrite() {
		t.Fatalf("bob rights = %+v", bob.Rights)
	}
	if carol.Key != "carol@example.com" || !slices.Equal(carol.Rights.Access(), []string{"read"}) {
		t.Fatalf("carol = %+v", carol)
	}
	if team.Key != "shared/team" || team.Kind != SharedKindPublic || !slices.Equal(folderNames(team), []string{"INBOX", "Übung"}) {
		t.Fatalf("team = %+v", team)
	}
	if team.Folders[0].Server != "Public/team" || team.Folders[0].Rights.Letters != "lrswite" {
		t.Fatalf("team root = %+v", team.Folders[0])
	}
	// The NAMESPACE, two LISTs and one MYRIGHTS per folder.
	n := 0
	for _, c := range f.commands() {
		if strings.HasPrefix(c, "MYRIGHTS") {
			n++
		}
	}
	if n != 6 {
		t.Fatalf("MYRIGHTS sent %d times: %v", n, f.commands())
	}
}

func TestSharedMailboxesCyrus(t *testing.T) {
	f := &fakeIMAP{
		caps:      "NAMESPACE ACL",
		namespace: `(("INBOX." ".")) (("user." ".")) (("" "."))`,
		lists: map[string][]string{
			"user.*": {
				listLine(`\HasChildren`, '.', "user.bob"),
				listLine(``, '.', "user.bob.Sent"),
				listLine(``, '.', "user.bob.Sent.2024"),
				listLine(``, '.', "user.carol^smith@example^com"),
			},
			"*": {
				listLine(``, '.', "INBOX"),
				listLine(``, '.', "INBOX.Drafts"),
				listLine(``, '.', "user.bob"),
				listLine(``, '.', "user.bob.Sent"),
				listLine(`\HasChildren`, '.', "news"),
				listLine(``, '.', "news.tech"),
				listLine(`\Noselect`, '.', "archive"),
			},
		},
		rights: map[string]string{
			"user.bob":                     "lrswipkxtecd",
			"user.bob.Sent":                "lrs",
			"user.carol^smith@example^com": "lr",
			"news":                         "lrp",
		},
		// A server that answers for another folder: ignored.
		answerAs: map[string]string{"user.bob.Sent": "user.bob"},
	}
	conn := connectFake(t, f)
	got, err := SharedMailboxes(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, mb := range got.Mailboxes {
		keys = append(keys, mb.Key)
	}
	if !got.OK || !slices.Equal(keys, []string{"bob", "carol.smith@example.com", "shared/news"}) {
		t.Fatalf("shared = %+v", got)
	}
	bob, carol, news := got.Mailboxes[0], got.Mailboxes[1], got.Mailboxes[2]
	if !slices.Equal(folderNames(bob), []string{"INBOX", "Sent", "Sent/2024"}) || bob.Folders[0].Server != "user.bob" || bob.Folders[0].Delim != '.' {
		t.Fatalf("bob = %+v", bob)
	}
	if !bob.Folders[0].Rights.CanWrite() || bob.Folders[1].Rights.Known || bob.Folders[2].Rights.Known {
		t.Fatalf("bob rights = %+v", bob.Folders)
	}
	if carol.Owner != "carol.smith@example.com" || carol.Folders[0].Server != "user.carol^smith@example^com" {
		t.Fatalf("carol = %+v", carol)
	}
	if !slices.Equal(folderNames(news), []string{"INBOX", "tech"}) || !news.Folders[0].Rights.Post {
		t.Fatalf("news = %+v", news)
	}
}

func TestSharedMailboxesWithoutACL(t *testing.T) {
	f := dovecotFake()
	f.caps = "NAMESPACE"
	conn := connectFake(t, f)
	got, err := SharedMailboxes(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	if !got.OK || got.ACL || len(got.Mailboxes) != 3 || got.Mailboxes[0].Rights.Known || got.Mailboxes[0].Folders[0].Rights.Known {
		t.Fatalf("shared = %+v", got)
	}
	for _, c := range f.commands() {
		if strings.HasPrefix(c, "MYRIGHTS") {
			t.Fatalf("MYRIGHTS without ACL: %v", f.commands())
		}
	}
}

func TestSharedMailboxesUnsupported(t *testing.T) {
	// No NAMESPACE (ACL alone does not tell where others' folders are).
	f := dovecotFake()
	f.caps = "ACL"
	f.lists[""] = []string{listLine(`\Noselect`, '.', "")}
	conn := connectFake(t, f)
	got, err := SharedMailboxes(context.Background(), conn)
	if err != nil || got.OK || got.Mailboxes != nil {
		t.Fatalf("shared = %+v, %v", got, err)
	}
	ns, err := Namespaces(context.Background(), conn)
	if err != nil || ns.FromServer || !reflect.DeepEqual(ns.Personal, []NamespaceDescriptor{{Prefix: "", Delim: '.'}}) || ns.Other != nil {
		t.Fatalf("namespaces = %+v, %v", ns, err)
	}
	q, err := Quota(context.Background(), conn)
	if err != nil || q.Known {
		t.Fatalf("quota = %+v, %v", q, err)
	}
	for _, c := range f.commands() {
		if strings.HasPrefix(c, "NAMESPACE") || strings.HasPrefix(c, "GETQUOTAROOT") {
			t.Fatalf("sent %q though not announced", c)
		}
	}

	// NAMESPACE announced but refused: the fallback, and no shared list.
	f2 := dovecotFake()
	f2.namespace = ""
	conn2 := connectFake(t, f2)
	got, err = SharedMailboxes(context.Background(), conn2)
	if err != nil || got.OK {
		t.Fatalf("shared after BAD = %+v, %v", got, err)
	}
	ns, err = Namespaces(context.Background(), conn2)
	if err != nil || ns.FromServer || len(ns.Personal) != 1 || ns.Personal[0].Delim != 0 {
		t.Fatalf("namespaces after BAD = %+v, %v", ns, err)
	}
}

func TestNamespacesCleaned(t *testing.T) {
	long := strings.Repeat("a", 300) + "/"
	var many []string
	for i := range 20 {
		many = append(many, fmt.Sprintf(`("o%d/" "/")`, i))
	}
	f := &fakeIMAP{
		caps:      "NAMESPACE",
		namespace: `(("INBOX." ".")("*bad." ".")) (` + strings.Join(many, "") + `) (("` + long + `" "/")("Shared/" "/" "X-PARAM" ("a")))`,
	}
	conn := connectFake(t, f)
	ns, err := Namespaces(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	if !ns.FromServer || !reflect.DeepEqual(ns.Personal, []NamespaceDescriptor{{"INBOX.", '.'}}) ||
		len(ns.Other) != 16 || !reflect.DeepEqual(ns.Shared, []NamespaceDescriptor{{"Shared/", '/'}}) {
		t.Fatalf("namespaces = %+v", ns)
	}
}

func TestSharedMailboxesBounded(t *testing.T) {
	defer func(m, f int) { MaxSharedMailboxes, MaxSharedFolders = m, f }(MaxSharedMailboxes, MaxSharedFolders)
	MaxSharedMailboxes, MaxSharedFolders = 3, 5
	var lines []string
	for i := range 10 {
		lines = append(lines, listLine(``, '/', fmt.Sprintf("shared/u%02d@example.com/INBOX", i)),
			listLine(``, '/', fmt.Sprintf("shared/u%02d@example.com/Sent", i)))
	}
	f := &fakeIMAP{caps: "NAMESPACE", namespace: `(("" "/")) (("shared/" "/")) NIL`, lists: map[string][]string{"shared/*": lines}}
	conn := connectFake(t, f)
	got, err := SharedMailboxes(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, mb := range got.Mailboxes {
		total += len(mb.Folders)
	}
	if !got.Truncated || len(got.Mailboxes) != 3 || total != 5 {
		t.Fatalf("shared = %+v", got)
	}
	// The connection is still usable.
	if _, err := Namespaces(context.Background(), conn); err != nil {
		t.Fatal(err)
	}
}

func TestSharedMailboxesTooManyListed(t *testing.T) {
	defer func(n int) { MaxListed = n }(MaxListed)
	MaxListed = 10
	var lines []string
	for i := range 11 {
		lines = append(lines, listLine(``, '/', fmt.Sprintf("shared/u%d/INBOX", i)))
	}
	f := &fakeIMAP{caps: "NAMESPACE", namespace: `(("" "/")) (("shared/" "/")) NIL`, lists: map[string][]string{"shared/*": lines}}
	conn := connectFake(t, f)
	_, err := SharedMailboxes(context.Background(), conn)
	if codeOf(err) != remote.CodeTooLarge || !conn.Closed() {
		t.Fatalf("err = %v, closed %v", err, conn.Closed())
	}
}

func TestSharedMailboxesOverBudget(t *testing.T) {
	f := &fakeIMAP{caps: "NAMESPACE ACL", namespace: `(("" "/")) (("shared/" "/")) NIL`, lists: map[string][]string{}}
	var lines []string
	for i := range 2000 {
		lines = append(lines, listLine(``, '/', fmt.Sprintf("shared/user%04d@example.com/%s", i, strings.Repeat("x", 100))))
	}
	f.lists["shared/*"] = lines
	defer func(n int64) { ControlBytes = n }(ControlBytes)
	ControlBytes = 64 << 10 // the answer is about 270 KiB
	conn := connectFake(t, f)
	_, err := SharedMailboxes(context.Background(), conn)
	if codeOf(err) != remote.CodeTooLarge {
		t.Fatalf("err = %v", err)
	}
}

func TestSharedMailboxesManyRights(t *testing.T) {
	// More folders than one MYRIGHTS batch, all within the budget.
	f := &fakeIMAP{caps: "NAMESPACE ACL", namespace: `(("" "/")) (("shared/" "/")) NIL`, lists: map[string][]string{}, rights: map[string]string{}}
	var lines []string
	for i := range 130 {
		name := fmt.Sprintf("shared/u%d/INBOX", i)
		lines = append(lines, listLine(``, '/', name))
		f.rights[name] = "lr"
	}
	f.lists["shared/*"] = lines
	conn := connectFake(t, f)
	got, err := SharedMailboxes(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Mailboxes) != 130 {
		t.Fatalf("%d mailboxes", len(got.Mailboxes))
	}
	for _, mb := range got.Mailboxes {
		if !mb.Folders[0].Rights.CanRead() {
			t.Fatalf("%s: rights %+v", mb.Key, mb.Folders[0].Rights)
		}
	}
}

func TestQuota(t *testing.T) {
	for _, c := range []struct {
		name  string
		lines []string
		want  QuotaUsage
	}{
		{"one root", []string{`* QUOTAROOT INBOX "User quota"`, `* QUOTA "User quota" (STORAGE 512 1024 MESSAGE 10 1000)`},
			QuotaUsage{UsedBytes: 512 << 10, LimitBytes: 1 << 20, UsedMessages: 10, LimitMessages: 1000, Known: true}},
		{"tightest root", []string{`* QUOTAROOT INBOX "user" "domain"`, `* QUOTA "user" (STORAGE 100 100000)`, `* QUOTA "domain" (STORAGE 900 1000 MESSAGE 5 50)`},
			QuotaUsage{UsedBytes: 900 << 10, LimitBytes: 1000 << 10, UsedMessages: 5, LimitMessages: 50, Known: true}},
		{"other resources", []string{`* QUOTAROOT INBOX "x"`, `* QUOTA "x" (MAILBOX 3 10)`}, QuotaUsage{}},
		{"no root", []string{`* QUOTAROOT INBOX`}, QuotaUsage{}},
		{"huge", []string{`* QUOTAROOT INBOX "x"`, `* QUOTA "x" (STORAGE 1 9223372036854775807)`},
			QuotaUsage{UsedBytes: 1024, LimitBytes: 9223372036854775807, Known: true}},
		{"NO", nil, QuotaUsage{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeIMAP{caps: "QUOTA", quota: c.lines}
			conn := connectFake(t, f)
			q, err := Quota(context.Background(), conn)
			if err != nil || q != c.want {
				t.Fatalf("quota = %+v, %v", q, err)
			}
		})
	}
}

func TestSharedCancelled(t *testing.T) {
	f := dovecotFake()
	conn := connectFake(t, f)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := SharedMailboxes(ctx, conn); err == nil {
		t.Fatal("no error after cancel")
	}
}

// A mailbox is "write" only when one folder allows all of it by itself.
func TestSharedMailboxAccess(t *testing.T) {
	mb := func(rights ...string) SharedMailbox {
		var m SharedMailbox
		for _, r := range rights {
			f := SharedFolder{Name: r}
			if r != "?" {
				f.Rights = ParseRights(r)
			}
			m.Folders = append(m.Folders, f)
			m.Rights = m.Rights.union(f.Rights)
		}
		return m
	}
	for _, c := range []struct {
		m    SharedMailbox
		want []string
	}{
		{mb("lrswi", "lrte"), []string{"read"}},
		{mb("lr", "lrswite"), []string{"read", "write"}},
		{mb("l", "?"), nil},
		{mb("l", "lr"), []string{"read"}},
	} {
		if got := c.m.Access(); !slices.Equal(got, c.want) {
			t.Errorf("%v: access %v, want %v (union %v)", folderNames(c.m), got, c.want, c.m.Rights.Access())
		}
	}
}
