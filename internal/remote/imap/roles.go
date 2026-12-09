package imap

import (
	"context"
	"errors"
	"strings"

	goimap "github.com/emersion/go-imap/v2"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// Folder roles (keys of the map Roles returns).
const (
	RoleInbox   = "inbox"
	RoleSent    = "sent"
	RoleDrafts  = "drafts"
	RoleTrash   = "trash"
	RoleJunk    = "junk"
	RoleArchive = "archive"
	RoleAll     = "all"     // only from SPECIAL-USE
	RoleFlagged = "flagged" // only from SPECIAL-USE
)

// MaxListed is the most LIST entries read; a server listing more is
// treated as sending too much.
var MaxListed = 10000

// FolderInfo is one listed folder.
type FolderInfo struct {
	Name     string   // full name as the server knows it, e.g. "INBOX.Sent"
	Delim    rune     // hierarchy delimiter (0: flat)
	Attrs    []string // attributes as listed, e.g. "\\Sent", "\\HasNoChildren"
	NoSelect bool     // cannot be opened (\Noselect or \NonExistent)
	Role     string   // role found by Roles ("" for none)
}

// specialUse maps SPECIAL-USE attributes (RFC 6154) to roles.
var specialUse = map[goimap.MailboxAttr]string{
	goimap.MailboxAttrSent:    RoleSent,
	goimap.MailboxAttrDrafts:  RoleDrafts,
	goimap.MailboxAttrTrash:   RoleTrash,
	goimap.MailboxAttrJunk:    RoleJunk,
	goimap.MailboxAttrArchive: RoleArchive,
	goimap.MailboxAttrAll:     RoleAll,
	goimap.MailboxAttrFlagged: RoleFlagged,
}

// roleNames are the folder names common providers and mail programs use,
// in English, German, French and Spanish, compared case-insensitively
// with the name below the personal namespace. Earlier names win.
var roleNames = map[string][]string{
	RoleSent: {"Sent", "Sent Items", "Sent Messages", "Sent Mail", "Gesendet", "Gesendete Objekte",
		"Gesendete Elemente", "Gesendete Nachrichten", "Envoyés", "Éléments envoyés", "Messages envoyés",
		"Enviados", "Elementos enviados"},
	RoleDrafts: {"Drafts", "Draft", "Entwürfe", "Brouillons", "Borradores"},
	RoleTrash: {"Trash", "Deleted Items", "Deleted Messages", "Deleted", "Bin", "Papierkorb",
		"Gelöschte Elemente", "Gelöschte Objekte", "Corbeille", "Éléments supprimés", "Papelera",
		"Elementos eliminados"},
	RoleJunk:    {"Junk", "Spam", "Junk-E-Mail", "Junk E-Mail", "Junk Email", "Bulk Mail", "Courrier indésirable", "Correo no deseado"},
	RoleArchive: {"Archive", "Archives", "Archiv", "Archivo", "Archivé"},
}

// heuristicRoles are the roles found by name, in the order they are
// looked for.
var heuristicRoles = []string{RoleSent, RoleDrafts, RoleTrash, RoleJunk, RoleArchive}

// Roles lists the folders and finds the special ones: from SPECIAL-USE
// attributes where the server has them, else by common names below the
// personal namespace (e.g. "INBOX.Sent" on servers that put everything
// below INBOX). Folders of other users and shared namespaces are left
// out. The map is role → full folder name.
func Roles(ctx context.Context, conn *Conn) (map[string]string, []FolderInfo, error) {
	stop := conn.Watch(ctx)
	defer stop()
	c := conn.Client()
	caps := conn.Caps()

	var personal string
	var others []goimap.NamespaceDescriptor
	if caps.Has(goimap.CapNamespace) || caps.Has(goimap.CapIMAP4rev2) {
		conn.AllowControl()
		ns, err := c.Namespace().Wait()
		if err != nil {
			if lost(err) {
				return nil, nil, conn.Err(err)
			}
		} else {
			if len(ns.Personal) > 0 {
				personal = ns.Personal[0].Prefix
			}
			others = append(append(others, ns.Other...), ns.Shared...)
		}
	}

	conn.AllowControl()
	var opts *goimap.ListOptions
	if caps.Has(goimap.CapSpecialUse) {
		opts = &goimap.ListOptions{ReturnSpecialUse: true}
	}
	cmd := c.List("", "*", opts)
	var list []FolderInfo
	for l := cmd.Next(); l != nil; l = cmd.Next() {
		if len(list) >= MaxListed {
			// Not read to its end: the connection is given up.
			conn.abort()
			return nil, nil, remote.Fail(remote.CodeTooLarge, "the server lists too many folders")
		}
		if inNamespace(l.Mailbox, others) {
			continue
		}
		f := FolderInfo{Name: l.Mailbox, Delim: l.Delim}
		for _, a := range l.Attrs {
			f.Attrs = append(f.Attrs, string(a))
			if strings.EqualFold(string(a), string(goimap.MailboxAttrNoSelect)) ||
				strings.EqualFold(string(a), string(goimap.MailboxAttrNonExistent)) {
				f.NoSelect = true
			}
		}
		list = append(list, f)
	}
	if err := cmd.Close(); err != nil {
		return nil, nil, conn.Err(err)
	}
	roles := FindRoles(list, personal)
	return roles, list, nil
}

// FindRoles assigns roles to the folders of list (setting Role) and
// returns role → name. personal is the personal namespace prefix (may be
// ""; "INBOX." style prefixes are also recognised without it).
func FindRoles(list []FolderInfo, personal string) map[string]string {
	roles := map[string]string{}
	set := func(i int, role string) {
		if _, ok := roles[role]; ok || list[i].Role != "" {
			return
		}
		roles[role] = list[i].Name
		list[i].Role = role
	}
	for i, f := range list {
		if strings.EqualFold(f.Name, "INBOX") {
			set(i, RoleInbox)
		}
	}
	// SPECIAL-USE first: the server knows best.
	for i, f := range list {
		if f.NoSelect {
			continue
		}
		for _, a := range f.Attrs {
			for attr, role := range specialUse {
				if strings.EqualFold(a, string(attr)) {
					set(i, role)
				}
			}
		}
	}
	for _, role := range heuristicRoles {
		if _, ok := roles[role]; ok {
			continue
		}
	names:
		for _, want := range roleNames[role] {
			for i, f := range list {
				if f.NoSelect || f.Role != "" {
					continue
				}
				if strings.EqualFold(relativeName(f, personal), want) {
					set(i, role)
					break names
				}
			}
		}
	}
	return roles
}

// relativeName is the folder name below the personal namespace, or below
// INBOX on servers that keep every folder there.
func relativeName(f FolderInfo, personal string) string {
	name := f.Name
	prefixes := []string{personal}
	if f.Delim != 0 {
		prefixes = append(prefixes, "INBOX"+string(f.Delim))
	}
	for _, p := range prefixes {
		if p != "" && len(name) > len(p) && strings.EqualFold(name[:len(p)], p) {
			return name[len(p):]
		}
	}
	return name
}

// From ownmail internal/mail/transfer/imap.go inNamespace (67b3447),
// unchanged.

// inNamespace tells whether a folder name lies in one of the namespaces
// (its prefix, or the prefix's own root folder such as "Shared").
func inNamespace(name string, namespaces []goimap.NamespaceDescriptor) bool {
	for _, n := range namespaces {
		if n.Prefix == "" {
			continue
		}
		root := n.Prefix
		if n.Delim != 0 {
			root = strings.TrimSuffix(root, string(n.Delim))
		}
		if strings.HasPrefix(strings.ToLower(name), strings.ToLower(n.Prefix)) || strings.EqualFold(name, root) {
			return true
		}
	}
	return false
}

// lost tells whether err means the connection broke (not an answer of
// the server).
func lost(err error) bool {
	var ie *goimap.Error
	return err != nil && !errors.As(err, &ie)
}
