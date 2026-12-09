package jmapdriver

import (
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/mail/mailid"
	"github.com/ownlabs-dev/ownbridge/internal/remote/jmap"
)

var shownRoles = []string{mail.RoleInbox, mail.RoleSent, mail.RoleDrafts, mail.RoleTrash, mail.RoleJunk, mail.RoleArchive}

// maxDepth bounds the nesting of mailboxes followed.
const maxDepth = 50

// box is a listed mailbox.
type box struct {
	id     string
	name   string // the path with "/" between levels; the inbox is "INBOX"
	role   string // one of shownRoles or ""
	total  int
	unread int
}

// boxList is the account's mailboxes, INBOX first, then by name.
type boxList struct {
	all   []box
	roles map[string]string // role → id
}

// listBoxes builds the folder list of mailboxes: names joined along
// their parents, mailboxes whose name cannot be shown or used as a path
// (empty, with "/" or control characters, too long, or below such a one)
// left out, then the account's role overrides.
func listBoxes(raw []jmap.Mailbox, a *mail.Account) *boxList {
	byID := make(map[string]*jmap.Mailbox, len(raw))
	for i := range raw {
		byID[raw[i].ID] = &raw[i]
	}
	paths := map[string]string{}
	var path func(id string, depth int) (string, bool)
	path = func(id string, depth int) (string, bool) {
		if p, ok := paths[id]; ok {
			return p, p != ""
		}
		m := byID[id]
		if m == nil || depth > maxDepth || !validName(m.Name) {
			paths[id] = ""
			return "", false
		}
		paths[id] = "" // a cycle ends here
		name := m.Name
		if m.Role == mail.RoleInbox && m.ParentID == "" {
			name = "INBOX"
		}
		if m.ParentID != "" {
			parent, ok := path(m.ParentID, depth+1)
			if !ok {
				return "", false
			}
			name = parent + "/" + name
		}
		if len(name) > mailid.MaxIDLen/2 {
			return "", false
		}
		paths[id] = name
		return name, true
	}
	bl := &boxList{roles: map[string]string{}}
	for _, m := range raw {
		p, ok := path(m.ID, 0)
		if !ok {
			continue
		}
		b := box{id: m.ID, name: p, total: max(m.TotalEmails, 0), unread: max(m.UnreadEmails, 0)}
		if slices.Contains(shownRoles, m.Role) {
			b.role = m.Role
		}
		bl.all = append(bl.all, b)
	}
	// Only one mailbox per role: the first by name.
	slices.SortStableFunc(bl.all, func(x, y box) int {
		xi, yi := x.name == "INBOX", y.name == "INBOX"
		switch {
		case xi && !yi:
			return -1
		case yi && !xi:
			return 1
		}
		return strings.Compare(x.name, y.name)
	})
	seen := map[string]bool{}
	for i := range bl.all {
		r := bl.all[i].role
		if r == "" {
			continue
		}
		if seen[r] {
			bl.all[i].role = ""
			continue
		}
		seen[r] = true
	}
	if a != nil {
		for role, override := range map[string]string{mail.RoleSent: a.SentFolder, mail.RoleDrafts: a.DraftsFolder, mail.RoleTrash: a.TrashFolder} {
			if override == "" {
				continue
			}
			i := bl.index(override)
			if i < 0 || bl.all[i].role == mail.RoleInbox {
				continue // not there (any more): keep what the server says
			}
			for j := range bl.all {
				if bl.all[j].role == role {
					bl.all[j].role = ""
				}
			}
			bl.all[i].role = role
		}
	}
	for _, b := range bl.all {
		if b.role != "" {
			bl.roles[b.role] = b.id
		}
	}
	return bl
}

// validName: a mailbox name from the server that can be one level of a
// path (valid UTF-8, no "/" or control characters, not too long).
func validName(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= mail.MaxFolderName && utf8.ValidString(s) &&
		!strings.ContainsFunc(s, unicode.IsControl) && !strings.Contains(s, "/")
}

// list lists the mailboxes once per call.
func (x *session) list(ctx context.Context) (*boxList, error) {
	if x.boxes != nil {
		return x.boxes, nil
	}
	raw, err := x.c.Mailboxes(ctx, x.acct)
	if err != nil {
		return nil, mapErr(err)
	}
	x.boxes = listBoxes(raw, x.a)
	return x.boxes, nil
}

// index finds a folder by its name ("INBOX" in any case).
func (bl *boxList) index(name string) int {
	if strings.EqualFold(name, "INBOX") {
		name = "INBOX"
	} else if len(name) > 6 && strings.EqualFold(name[:6], "INBOX/") {
		name = "INBOX" + name[5:]
	}
	return slices.IndexFunc(bl.all, func(b box) bool { return b.name == name })
}

// byID finds a folder by its mailbox id.
func (bl *boxList) byID(id string) (box, bool) {
	i := slices.IndexFunc(bl.all, func(b box) bool { return b.id == id })
	if i < 0 {
		return box{}, false
	}
	return bl.all[i], true
}

// find is a folder by name, or ErrNotFound.
func (bl *boxList) find(name string) (box, error) {
	if err := checkFolderName(name); err != nil {
		return box{}, err
	}
	i := bl.index(name)
	if i < 0 {
		return box{}, mail.ErrNotFound
	}
	return bl.all[i], nil
}

// role is the folder with a role, if there is one.
func (bl *boxList) role(role string) (box, bool) {
	id, ok := bl.roles[role]
	if !ok {
		return box{}, false
	}
	return bl.byID(id)
}

// folderOf is the folder a message is shown in: want when the message is
// there, else the first of its mailboxes in list order ("" when none is
// listed).
func (bl *boxList) folderOf(mailboxIDs map[string]bool, want string) string {
	if want != "" && mailboxIDs[want] {
		if b, ok := bl.byID(want); ok {
			return b.name
		}
	}
	for _, b := range bl.all {
		if mailboxIDs[b.id] {
			return b.name
		}
	}
	return ""
}

// in tells whether a message in mailboxIDs is in the folder with role.
func (bl *boxList) in(mailboxIDs map[string]bool, role string) bool {
	id, ok := bl.roles[role]
	return ok && mailboxIDs[id]
}

// checkFolderName checks a folder name given by a program: valid UTF-8,
// not empty, at most MaxFolderName bytes, no control characters or IMAP
// wildcards, and no empty level ("a//b", "/a", "a/"), as the IMAP
// driver's.
func checkFolderName(name string) error {
	if name == "" {
		return invalid("give a folder name")
	}
	if len(name) > mail.MaxFolderName {
		return invalid("folder names are at most %d bytes", mail.MaxFolderName)
	}
	if !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) || strings.ContainsAny(name, "*%") {
		return invalid("this folder name is not allowed")
	}
	for _, seg := range strings.Split(name, "/") {
		if strings.TrimSpace(seg) == "" {
			return invalid("folder names cannot have empty levels (use / only between names)")
		}
	}
	return nil
}

// Folders lists the account's folders, INBOX first, with their message
// counts (totalEmails, unreadEmails).
func (s *Service) Folders(ctx context.Context, a *mail.Account) ([]mail.Folder, error) {
	var out []mail.Folder
	err := s.with(ctx, a, func(x *session) error {
		bl, err := x.list(ctx)
		if err != nil {
			return err
		}
		out = make([]mail.Folder, 0, len(bl.all))
		for _, b := range bl.all {
			out = append(out, mail.Folder{ID: b.id, Name: b.name, Role: b.role, Total: b.total, Unread: b.unread})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// parent makes sure the folder above name exists (creating the missing
// levels, as IMAP CREATE does) and returns its id ("" for the top) and
// the last level of name.
func (x *session) parent(ctx context.Context, bl *boxList, name string) (string, string, error) {
	i := strings.LastIndexByte(name, '/')
	if i < 0 {
		return "", name, nil
	}
	dir, base := name[:i], name[i+1:]
	if j := bl.index(dir); j >= 0 {
		return bl.all[j].id, base, nil
	}
	pid, pbase, err := x.parent(ctx, bl, dir)
	if err != nil {
		return "", "", err
	}
	id, err := x.c.CreateMailbox(ctx, x.acct, pbase, pid)
	if err != nil {
		return "", "", mapErr(err)
	}
	bl.all = append(bl.all, box{id: id, name: dir})
	return id, base, nil
}

// CreateFolder creates a folder ("/" between levels; missing levels
// above it are created too).
func (s *Service) CreateFolder(ctx context.Context, a *mail.Account, name string) error {
	if err := checkFolderName(name); err != nil {
		return err
	}
	return s.with(ctx, a, func(x *session) error {
		bl, err := x.list(ctx)
		if err != nil {
			return err
		}
		if bl.index(name) >= 0 {
			return mail.ErrExists
		}
		pid, base, err := x.parent(ctx, bl, name)
		if err != nil {
			return err
		}
		_, err = x.c.CreateMailbox(ctx, x.acct, base, pid)
		return mapErr(err)
	})
}

// RenameFolder renames a folder (with those below it); a new level above
// it is created when missing.
func (s *Service) RenameFolder(ctx context.Context, a *mail.Account, from, to string) error {
	if err := checkFolderName(from); err != nil {
		return err
	}
	if err := checkFolderName(to); err != nil {
		return err
	}
	return s.with(ctx, a, func(x *session) error {
		bl, err := x.list(ctx)
		if err != nil {
			return err
		}
		i := bl.index(from)
		if i < 0 {
			return mail.ErrNotFound
		}
		src := bl.all[i]
		if src.role == mail.RoleInbox {
			return invalid("INBOX cannot be renamed")
		}
		if bl.index(to) >= 0 {
			return mail.ErrExists
		}
		if strings.HasPrefix(to, src.name+"/") {
			return invalid("a folder cannot be moved into itself")
		}
		pid, base, err := x.parent(ctx, bl, to)
		if err != nil {
			return err
		}
		if err := x.c.RenameMailbox(ctx, x.acct, src.id, base, true, pid); err != nil {
			return mapErr(err)
		}
		// Some servers rename but keep the folder where it was (they
		// ignore a new parentId): say so instead of reporting success.
		raw, err := x.c.Mailboxes(ctx, x.acct)
		if err != nil {
			return mapErr(err)
		}
		for _, m := range raw {
			if m.ID == src.id && m.ParentID != pid {
				now := base
				if p := parentName(bl, m.ParentID); p != "" {
					now = p + "/" + base
				}
				return invalid("the mail server renamed the folder but did not move it to another level; it is now %s", now)
			}
		}
		return nil
	})
}

// parentName is the name of the folder with id ("" for the top).
func parentName(bl *boxList, id string) string {
	if b, ok := bl.byID(id); ok {
		return b.name
	}
	return ""
}

// DeleteFolder deletes a folder with its messages. INBOX cannot be
// deleted; a folder with folders inside is refused.
func (s *Service) DeleteFolder(ctx context.Context, a *mail.Account, name string) error {
	if err := checkFolderName(name); err != nil {
		return err
	}
	return s.with(ctx, a, func(x *session) error {
		bl, err := x.list(ctx)
		if err != nil {
			return err
		}
		i := bl.index(name)
		if i < 0 {
			return mail.ErrNotFound
		}
		if bl.all[i].role == mail.RoleInbox {
			return invalid("INBOX cannot be deleted")
		}
		return mapErr(x.c.DestroyMailbox(ctx, x.acct, bl.all[i].id, true))
	})
}
