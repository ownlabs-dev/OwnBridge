package imap

import (
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// Bounds of SharedMailboxes (tests shorten them). What lies beyond is
// left out and SharedList.Truncated is set.
var (
	MaxSharedMailboxes = 200
	MaxSharedFolders   = 2000
)

// Kinds of shared mailboxes.
const (
	SharedKindUser   = "user"   // another user's folders (NAMESPACE "other users")
	SharedKindPublic = "public" // folders shared by everyone (NAMESPACE "shared")
)

// maxSharedName bounds a folder name from the server (as mail's folder
// names: half of an id).
const maxSharedName = 512

// myRightsBatch is how many MYRIGHTS commands are sent before their
// answers are read.
const myRightsBatch = 50

// SharedFolder is one folder of a shared mailbox.
type SharedFolder struct {
	// Name is the folder's name within the mailbox with "/" between
	// levels; the mailbox's top folder (Cyrus "user.bob", Dovecot 2.4
	// "shared/bob", older layouts "shared/bob/INBOX") is "INBOX".
	Name string
	// Server is the full name as the server knows it, for commands.
	Server string
	Delim  rune
	Rights Rights
}

// SharedMailbox is another user's mailbox or a public one, as far as the
// signed-in user may see it.
type SharedMailbox struct {
	// Key identifies the mailbox stably and looks like an address: the
	// owner as the server names it, in lower case ("bob@example.com",
	// "bob"), or "shared/<name>" for public folders.
	Key string
	// Owner is the user or public folder name as the server shows it
	// (Cyrus' "^" for "." in user names turned back into ".").
	Owner string
	Kind  string // SharedKindUser or SharedKindPublic
	// Folders are the folders that can be opened, INBOX first, then by
	// name.
	Folders []SharedFolder
	// Rights are what is granted in at least one of the folders (for
	// display); check a folder's own Rights before acting in it, and use
	// Access for what the mailbox as a whole allows.
	Rights Rights
}

// Access is the mailbox's rights in OwnMail's terms, from its folders'
// own rights: "read" when at least one folder can be read, "write" only
// when at least one folder allows all of "write" by itself (rights
// granted in different folders do not add up).
func (m SharedMailbox) Access() []string {
	var out []string
	for _, f := range m.Folders {
		if a := f.Rights.Access(); len(a) > len(out) {
			out = a
		}
	}
	return out
}

// SharedList is what SharedMailboxes found.
type SharedList struct {
	Mailboxes []SharedMailbox
	// OK tells whether the server can show shared folders at all (it
	// announces NAMESPACE). Without it Mailboxes is empty.
	OK bool
	// ACL tells whether rights are known (the server announces ACL).
	ACL bool
	// Truncated is set when more mailboxes or folders were listed than
	// MaxSharedMailboxes or MaxSharedFolders.
	Truncated bool
}

// sharedScan is one namespace to list.
type sharedScan struct {
	ns   NamespaceDescriptor
	kind string
}

// SharedMailboxes lists the folders in the "other users" and "shared"
// namespaces and groups them into mailboxes the way servers present
// them: the first level below the namespace prefix is the owner (Dovecot
// "Other Users/bob@example.com/Sent", "Shared/team/INBOX", Cyrus
// "user.bob.Sent" and "user.bob" for bob's INBOX). With ACL, each
// folder's rights come from MYRIGHTS. Folders that cannot be opened and
// names that are not valid UTF-8, contain control characters or are
// longer than 512 bytes are left out. Without NAMESPACE the result is
// empty with OK false. Errors are *remote.Error; the connection is
// given up when a server lists more than MaxListed names.
func SharedMailboxes(ctx context.Context, conn *Conn) (SharedList, error) {
	feat := Caps(conn)
	if !feat.Namespace {
		return SharedList{}, nil
	}
	ns, err := Namespaces(ctx, conn)
	if err != nil {
		return SharedList{}, err
	}
	if !ns.FromServer {
		return SharedList{}, nil
	}
	stop := conn.Watch(ctx)
	defer stop()

	out := SharedList{OK: true, ACL: feat.ACL}
	scans := sharedScans(ns)
	g := grouper{byKey: map[string]*sharedGroup{}}
	listed := 0
	for _, s := range scans {
		conn.AllowControl()
		cmd := conn.Client().List("", s.ns.Prefix+"*", nil)
		for l := cmd.Next(); l != nil; l = cmd.Next() {
			listed++
			if listed > MaxListed {
				conn.abort()
				return SharedList{}, remote.Fail(remote.CodeTooLarge, "the server lists too many folders")
			}
			if s.ns.Prefix == "" && !inPublicRoot(l.Mailbox, ns) {
				continue
			}
			g.add(s, l)
		}
		if err := cmd.Close(); err != nil {
			if lost(err) {
				return SharedList{}, conn.Err(err)
			}
			// NO for one namespace: the others may still answer.
		}
	}
	out.Truncated = g.truncated

	if feat.ACL {
		if err := myRights(conn, g.order); err != nil {
			return SharedList{}, err
		}
	}
	for _, sg := range g.order {
		mb := sg.mb
		slices.SortStableFunc(mb.Folders, func(a, b SharedFolder) int {
			ai, bi := a.Name == "INBOX", b.Name == "INBOX"
			switch {
			case ai && !bi:
				return -1
			case bi && !ai:
				return 1
			}
			return strings.Compare(a.Name, b.Name)
		})
		for _, f := range mb.Folders {
			mb.Rights = mb.Rights.union(f.Rights)
		}
		out.Mailboxes = append(out.Mailboxes, *mb)
	}
	slices.SortStableFunc(out.Mailboxes, func(a, b SharedMailbox) int { return strings.Compare(a.Key, b.Key) })
	return out, nil
}

// sharedScans are the namespaces to list: other users' with a prefix,
// shared ones with a prefix, and a shared one with the empty prefix
// (Cyrus) only when every personal namespace has a prefix, so the
// personal folders can be told apart. Prefixes are listed once.
func sharedScans(ns NamespaceSet) []sharedScan {
	var scans []sharedScan
	seen := map[string]bool{}
	add := func(d NamespaceDescriptor, kind string) {
		k := strings.ToLower(d.Prefix)
		if seen[k] {
			return
		}
		seen[k] = true
		scans = append(scans, sharedScan{ns: d, kind: kind})
	}
	for _, d := range ns.Other {
		if d.Prefix != "" {
			add(d, SharedKindUser)
		}
	}
	personalPrefixed := len(ns.Personal) > 0
	for _, p := range ns.Personal {
		if p.Prefix == "" {
			personalPrefixed = false
		}
		seen[strings.ToLower(p.Prefix)] = true
	}
	for _, d := range ns.Shared {
		if d.Prefix != "" || personalPrefixed {
			add(d, SharedKindPublic)
		}
	}
	return scans
}

// inPublicRoot tells whether a name listed for a shared namespace with
// the empty prefix belongs to it: not INBOX, not personal, not in any
// other namespace with a prefix.
func inPublicRoot(name string, ns NamespaceSet) bool {
	if strings.EqualFold(name, "INBOX") {
		return false
	}
	for _, list := range [][]NamespaceDescriptor{ns.Personal, ns.Other, ns.Shared} {
		if inNamespace(name, toGoimap(list)) {
			return false
		}
	}
	return true
}

func toGoimap(list []NamespaceDescriptor) []goimap.NamespaceDescriptor {
	out := make([]goimap.NamespaceDescriptor, len(list))
	for i, d := range list {
		out[i] = goimap.NamespaceDescriptor{Prefix: d.Prefix, Delim: d.Delim}
	}
	return out
}

// sharedGroup is a mailbox being built, with where its names start.
type sharedGroup struct {
	mb    *SharedMailbox
	root  string          // prefix + owner as listed, e.g. "user.bob" or "Shared/team"
	names map[string]bool // folder names within the mailbox
}

type grouper struct {
	byKey     map[string]*sharedGroup
	order     []*sharedGroup
	folders   int
	truncated bool
}

// add files one listed name under its mailbox.
func (g *grouper) add(s sharedScan, l *goimap.ListData) {
	name := l.Mailbox
	if !validSharedName(name) || len(name) <= len(s.ns.Prefix) || !strings.EqualFold(name[:len(s.ns.Prefix)], s.ns.Prefix) {
		return
	}
	for _, a := range l.Attrs {
		if strings.EqualFold(string(a), string(goimap.MailboxAttrNoSelect)) ||
			strings.EqualFold(string(a), string(goimap.MailboxAttrNonExistent)) {
			return
		}
	}
	delim := s.ns.Delim
	if delim == 0 {
		delim = l.Delim
	}
	rest := name[len(s.ns.Prefix):]
	rawOwner, sub := rest, ""
	if delim != 0 {
		rawOwner, sub, _ = strings.Cut(rest, string(delim))
	}
	if rawOwner == "" {
		return
	}
	owner := rawOwner
	if delim == '.' {
		owner = strings.ReplaceAll(owner, "^", ".") // Cyrus virtual domains
	}
	key := strings.ToLower(owner)
	if s.kind == SharedKindPublic {
		key = "shared/" + key
	}
	root := name[:len(s.ns.Prefix)+len(rawOwner)]

	sg := g.byKey[key]
	if sg == nil {
		if len(g.byKey) >= MaxSharedMailboxes {
			g.truncated = true
			return
		}
		sg = &sharedGroup{
			mb:    &SharedMailbox{Key: key, Owner: owner, Kind: s.kind},
			root:  root,
			names: map[string]bool{},
		}
		g.byKey[key] = sg
		g.order = append(g.order, sg)
	} else if sg.root != root {
		return // two owners whose names differ only in case: the first wins
	}

	folder := "INBOX"
	if sub != "" && !strings.EqualFold(sub, "INBOX") {
		folder = sub
		if delim != '/' {
			folder = strings.ReplaceAll(sub, string(delim), "/")
		}
	}
	if sg.names[folder] {
		return
	}
	if g.folders >= MaxSharedFolders {
		g.truncated = true
		return
	}
	g.folders++
	sg.names[folder] = true
	sg.mb.Folders = append(sg.mb.Folders, SharedFolder{Name: folder, Server: name, Delim: delim})
}

// validSharedName: a listed name that can be shown and used safely.
func validSharedName(s string) bool {
	return s != "" && len(s) <= maxSharedName && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// myRights asks MYRIGHTS for every folder, myRightsBatch commands at a
// time. A NO leaves the folder's rights unknown; an answer for another
// folder than asked is ignored.
func myRights(conn *Conn, groups []*sharedGroup) error {
	var all []*SharedFolder
	for _, sg := range groups {
		for i := range sg.mb.Folders {
			all = append(all, &sg.mb.Folders[i])
		}
	}
	c := conn.Client()
	for start := 0; start < len(all); start += myRightsBatch {
		batch := all[start:min(start+myRightsBatch, len(all))]
		conn.AllowControl()
		cmds := make([]*imapclient.MyRightsCommand, len(batch))
		for i, f := range batch {
			cmds[i] = c.MyRights(f.Server)
		}
		var lostErr error
		for i, cmd := range cmds {
			data, err := cmd.Wait()
			switch {
			case err == nil:
				if data.Mailbox == batch[i].Server || (strings.EqualFold(data.Mailbox, "INBOX") && strings.EqualFold(batch[i].Server, "INBOX")) {
					batch[i].Rights = ParseRights(string(data.Rights))
				}
			case lost(err) && lostErr == nil:
				lostErr = err
			}
		}
		if lostErr != nil {
			return conn.Err(lostErr)
		}
	}
	return nil
}
