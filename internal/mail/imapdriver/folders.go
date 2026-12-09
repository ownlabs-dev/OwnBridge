package mail

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/ownlabs-dev/ownbridge/internal/mail/mailid"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/imap"
)

// Folder roles (OwnMail's; the IMAP roles "all" and "flagged" are not
// shown).
const (
	RoleInbox   = imap.RoleInbox
	RoleSent    = imap.RoleSent
	RoleDrafts  = imap.RoleDrafts
	RoleTrash   = imap.RoleTrash
	RoleJunk    = imap.RoleJunk
	RoleArchive = imap.RoleArchive
)

var shownRoles = []string{RoleInbox, RoleSent, RoleDrafts, RoleTrash, RoleJunk, RoleArchive}

// Folder is one folder of an account with its counts.
type Folder struct {
	// ID is the opaque folder id (mailid.FolderID of the server's name).
	ID string
	// Name is the folder's name with "/" between levels, whatever the
	// server's delimiter is.
	Name   string
	Role   string // "" or one of the Role constants
	Total  int
	Unread int
}

// folderInfo is a listed folder.
type folderInfo struct {
	server   string // the server's name, as in message ids
	name     string // with "/" between levels
	role     string
	noSelect bool
}

// folderList is the account's folders, INBOX first, then by name.
type folderList struct {
	all   []folderInfo
	roles map[string]string // role → server name
	delim rune              // the delimiter of new names (0: flat)
}

// programName is a server name with "/" for the delimiter.
func programName(server string, delim rune) string {
	if delim == 0 || delim == '/' {
		return server
	}
	return strings.ReplaceAll(server, string(delim), "/")
}

// list lists the folders once per call, with roles (SPECIAL-USE or names,
// then the account's overrides).
func (x *session) list(ctx context.Context) (*folderList, error) {
	if x.folders != nil {
		return x.folders, nil
	}
	_, infos, err := imap.Roles(ctx, x.conn)
	if err != nil {
		x.broken = true
		var re *remote.Error
		if errors.As(err, &re) {
			return nil, &unavailableError{re: re}
		}
		return nil, &unavailableError{re: remote.Classify(err, nil, remote.CodeProtocol)}
	}
	fl := &folderList{roles: map[string]string{}, delim: '/'}
	delimSet := false
	for _, f := range infos {
		if !validServerName(f.Name) {
			// A name that could not come back in an id or be shown safely.
			continue
		}
		if strings.EqualFold(f.Name, "INBOX") || !delimSet {
			fl.delim, delimSet = f.Delim, f.Delim != 0 || strings.EqualFold(f.Name, "INBOX")
		}
		name := programName(f.Name, f.Delim)
		if strings.EqualFold(f.Name, "INBOX") {
			name = "INBOX"
		}
		fi := folderInfo{server: f.Name, name: name, noSelect: f.NoSelect}
		if slices.Contains(shownRoles, f.Role) && !f.NoSelect {
			fi.role = f.Role
		}
		fl.all = append(fl.all, fi)
	}
	slices.SortStableFunc(fl.all, func(a, b folderInfo) int {
		ai, bi := strings.EqualFold(a.server, "INBOX"), strings.EqualFold(b.server, "INBOX")
		switch {
		case ai && !bi:
			return -1
		case bi && !ai:
			return 1
		}
		return strings.Compare(a.name, b.name)
	})
	for role, override := range map[string]string{RoleSent: x.a.SentFolder, RoleDrafts: x.a.DraftsFolder, RoleTrash: x.a.TrashFolder} {
		if override == "" {
			continue
		}
		i := fl.index(override)
		if i < 0 || fl.all[i].noSelect || fl.all[i].role == RoleInbox {
			continue // not there (any more): keep what was detected
		}
		for j := range fl.all {
			if fl.all[j].role == role {
				fl.all[j].role = ""
			}
		}
		fl.all[i].role = role
	}
	for _, f := range fl.all {
		if f.role != "" {
			fl.roles[f.role] = f.server
		}
	}
	x.folders = fl
	return fl, nil
}

// validServerName: a folder name from the server that fits in ids and
// output (valid UTF-8, no control characters, not too long).
func validServerName(s string) bool {
	return s != "" && len(s) <= mailid.MaxIDLen/2 && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// index finds a folder by its name with "/" or its server name.
func (fl *folderList) index(name string) int {
	if strings.EqualFold(name, "INBOX") {
		return slices.IndexFunc(fl.all, func(f folderInfo) bool { return strings.EqualFold(f.server, "INBOX") })
	}
	if i := slices.IndexFunc(fl.all, func(f folderInfo) bool { return f.name == name }); i >= 0 {
		return i
	}
	return slices.IndexFunc(fl.all, func(f folderInfo) bool { return f.server == name })
}

// byServer finds a folder by its server name.
func (fl *folderList) byServer(server string) (folderInfo, bool) {
	i := slices.IndexFunc(fl.all, func(f folderInfo) bool { return f.server == server })
	if i < 0 {
		return folderInfo{}, false
	}
	return fl.all[i], true
}

// find is a selectable folder by name, or ErrNotFound.
func (fl *folderList) find(name string) (folderInfo, error) {
	if err := checkFolderName(name); err != nil {
		return folderInfo{}, err
	}
	i := fl.index(name)
	if i < 0 || fl.all[i].noSelect {
		return folderInfo{}, ErrNotFound
	}
	return fl.all[i], nil
}

// role is the folder with a role, if there is one.
func (fl *folderList) role(role string) (folderInfo, bool) {
	server, ok := fl.roles[role]
	if !ok {
		return folderInfo{}, false
	}
	return fl.byServer(server)
}

// selectable are the folders that can be opened, in list order.
func (fl *folderList) selectable() []folderInfo {
	var out []folderInfo
	for _, f := range fl.all {
		if !f.noSelect {
			out = append(out, f)
		}
	}
	return out
}

// checkFolderName checks a folder name given by a program: valid UTF-8,
// not empty, at most MaxFolderName bytes, no control characters, no IMAP
// wildcards, and no empty level ("a//b", "/a", "a/").
func checkFolderName(name string) error {
	if name == "" {
		return invalid("give a folder name")
	}
	if len(name) > MaxFolderName {
		return invalid("folder names are at most %d bytes", MaxFolderName)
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

// serverName maps a new folder name with "/" to the server's delimiter.
func (fl *folderList) serverName(name string) (string, error) {
	if err := checkFolderName(name); err != nil {
		return "", err
	}
	switch {
	case fl.delim == 0:
		if strings.Contains(name, "/") {
			return "", invalid("this mail server has no subfolders; use a name without /")
		}
		return name, nil
	case fl.delim == '/':
		return name, nil
	case strings.ContainsRune(name, fl.delim):
		return "", invalid("folder names cannot contain %q on this mail server; use / between levels", fl.delim)
	}
	return strings.ReplaceAll(name, "/", string(fl.delim)), nil
}

// open selects a folder (read-write) and returns its UIDVALIDITY. Within
// one call the folder stays selected.
func (x *session) open(server string) (uint32, error) {
	if x.selected == server && x.uidValidity != 0 {
		return x.uidValidity, nil
	}
	x.selected, x.uidValidity = "", 0
	x.conn.AllowControl()
	data, err := x.c.Select(server, nil).Wait()
	if err != nil {
		var ie *goimap.Error
		if errors.As(err, &ie) && !x.conn.TooMuch() {
			return 0, ErrNotFound
		}
		return 0, x.fail(err)
	}
	if data.UIDValidity == 0 {
		return 0, ErrNotFound
	}
	x.selected, x.uidValidity = server, data.UIDValidity
	return data.UIDValidity, nil
}

// Folders lists the account's folders, INBOX first, with their message
// counts (STATUS MESSAGES UNSEEN). Folders that cannot be opened
// (\Noselect) are left out.
func (s *Service) Folders(ctx context.Context, a *Account) ([]Folder, error) {
	var out []Folder
	err := s.with(ctx, a, func(x *session) error {
		fl, err := x.list(ctx)
		if err != nil {
			return err
		}
		sel := fl.selectable()
		out = make([]Folder, 0, len(sel))
		// Pipelined in batches: one round trip per batch, not per folder.
		const batch = 100
		for i := 0; i < len(sel); i += batch {
			part := sel[i:min(i+batch, len(sel))]
			x.conn.AllowControl()
			cmds := make([]*imapclient.StatusCommand, len(part))
			for j, f := range part {
				cmds[j] = x.c.Status(f.server, &goimap.StatusOptions{NumMessages: true, NumUnseen: true})
			}
			var failed error
			for j, cmd := range cmds {
				data, err := cmd.Wait()
				if err != nil {
					var ie *goimap.Error
					if errors.As(err, &ie) && !x.conn.TooMuch() {
						continue // deleted meanwhile, or not allowed
					}
					if failed == nil {
						failed = x.fail(err)
					}
					continue
				}
				f := Folder{ID: mailid.FolderID(part[j].server), Name: part[j].name, Role: part[j].role}
				if data.NumMessages != nil {
					f.Total = int(*data.NumMessages)
				}
				if data.NumUnseen != nil {
					f.Unread = int(*data.NumUnseen)
				}
				out = append(out, f)
			}
			if failed != nil {
				return failed
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// CreateFolder creates a folder ("/" between levels).
func (s *Service) CreateFolder(ctx context.Context, a *Account, name string) error {
	return s.with(ctx, a, func(x *session) error {
		fl, err := x.list(ctx)
		if err != nil {
			return err
		}
		server, err := fl.serverName(name)
		if err != nil {
			return err
		}
		if fl.index(name) >= 0 || fl.index(server) >= 0 {
			return ErrExists
		}
		x.conn.AllowControl()
		return x.fail(x.c.Create(server, nil).Wait())
	})
}

// RenameFolder renames a folder (and those below it, as IMAP RENAME).
func (s *Service) RenameFolder(ctx context.Context, a *Account, from, to string) error {
	return s.with(ctx, a, func(x *session) error {
		fl, err := x.list(ctx)
		if err != nil {
			return err
		}
		if err := checkFolderName(from); err != nil {
			return err
		}
		i := fl.index(from)
		if i < 0 {
			return ErrNotFound
		}
		server, err := fl.serverName(to)
		if err != nil {
			return err
		}
		if fl.index(to) >= 0 || fl.index(server) >= 0 {
			return ErrExists
		}
		x.selected = ""
		x.conn.AllowControl()
		return x.fail(x.c.Rename(fl.all[i].server, server, nil).Wait())
	})
}

// DeleteFolder deletes a folder with its messages. INBOX cannot be
// deleted.
func (s *Service) DeleteFolder(ctx context.Context, a *Account, name string) error {
	return s.with(ctx, a, func(x *session) error {
		fl, err := x.list(ctx)
		if err != nil {
			return err
		}
		if err := checkFolderName(name); err != nil {
			return err
		}
		i := fl.index(name)
		if i < 0 {
			return ErrNotFound
		}
		if strings.EqualFold(fl.all[i].server, "INBOX") {
			return invalid("INBOX cannot be deleted")
		}
		x.selected = ""
		if x.c.Mailbox() != nil && x.c.Mailbox().Name == fl.all[i].server {
			// Some servers refuse to delete the selected folder.
			x.conn.AllowControl()
			if err := x.c.Unselect().Wait(); err != nil {
				if err := x.fail(err); errors.Is(err, ErrUnavailable) {
					return err
				}
			}
		}
		x.conn.AllowControl()
		return x.fail(x.c.Delete(fl.all[i].server).Wait())
	})
}
