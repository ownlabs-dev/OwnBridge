package imap

import "strings"

// Access levels in OwnMail's terms (the rights of a space or an access).
const (
	AccessRead  = "read"
	AccessWrite = "write"
)

// maxRightsLen bounds the rights string read from a server.
const maxRightsLen = 64

// Rights are what the signed-in user may do in a folder, from MYRIGHTS
// (RFC 4314). The obsolete RFC 2086 rights are mapped as RFC 4314
// section 2.1.1 suggests: "c" to "k", "d" to "t" and "e".
type Rights struct {
	// Known is false when the server has no ACL or did not answer
	// MYRIGHTS for the folder; every other field is then false.
	Known bool
	// Letters are the granted rights in RFC 4314 order (a subset of
	// "lrswipkxtea"), for display and logs.
	Letters string

	Lookup         bool // l: the folder is listed
	Read           bool // r: open it, read and search messages
	Seen           bool // s: keep the read state (\Seen)
	Flags          bool // w: set other flags and keywords
	Insert         bool // i: append and copy into it (drafts, moving in)
	Post           bool // p: send mail to the folder's submission address
	CreateFolders  bool // k: create folders below it
	DeleteFolder   bool // x: delete or rename it
	DeleteMessages bool // t: mark messages deleted (\Deleted)
	Expunge        bool // e: remove deleted messages (deleting, moving out)
	Admin          bool // a: change the folder's rights
}

// rightsOrder is the canonical order of the RFC 4314 rights.
const rightsOrder = "lrswipkxtea"

// ParseRights reads a MYRIGHTS rights string. Letters it does not know
// are ignored; only the first 64 bytes are looked at.
func ParseRights(s string) Rights {
	if len(s) > maxRightsLen {
		s = s[:maxRightsLen]
	}
	granted := map[byte]bool{}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case 'c':
			granted['k'] = true
		case 'd':
			granted['t'], granted['e'] = true, true
		default:
			if strings.IndexByte(rightsOrder, c) >= 0 {
				granted[c] = true
			}
		}
	}
	var b strings.Builder
	for i := 0; i < len(rightsOrder); i++ {
		if granted[rightsOrder[i]] {
			b.WriteByte(rightsOrder[i])
		}
	}
	return Rights{
		Known:          true,
		Letters:        b.String(),
		Lookup:         granted['l'],
		Read:           granted['r'],
		Seen:           granted['s'],
		Flags:          granted['w'],
		Insert:         granted['i'],
		Post:           granted['p'],
		CreateFolders:  granted['k'],
		DeleteFolder:   granted['x'],
		DeleteMessages: granted['t'],
		Expunge:        granted['e'],
		Admin:          granted['a'],
	}
}

// CanRead tells whether messages in the folder can be read (OwnMail's
// "read").
func (r Rights) CanRead() bool { return r.Known && r.Read }

// CanWrite tells whether everything OwnMail's "write" covers works in the
// folder: marking read and flagging (s, w), saving drafts and moving
// messages in (i), deleting and moving out (t, e). Creating folders (k)
// is not part of it.
func (r Rights) CanWrite() bool {
	return r.CanRead() && r.Seen && r.Flags && r.Insert && r.DeleteMessages && r.Expunge
}

// Access is the rights in OwnMail's terms: nil, ["read"] or
// ["read", "write"].
func (r Rights) Access() []string {
	switch {
	case r.CanWrite():
		return []string{AccessRead, AccessWrite}
	case r.CanRead():
		return []string{AccessRead}
	}
	return nil
}

// union is what is granted in a or b.
func (r Rights) union(o Rights) Rights {
	if !r.Known {
		return o
	}
	if !o.Known {
		return r
	}
	return ParseRights(r.Letters + o.Letters)
}
