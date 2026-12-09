package mail

import (
	"context"
	"slices"
	"strconv"
	"strings"

	goimap "github.com/emersion/go-imap/v2"

	"github.com/ownlabs-dev/ownbridge/internal/mail/mailid"
)

// Result tells what a change did with each id.
type Result struct {
	// Done are the ids changed; for copies and moves Moved maps them to
	// their new ids (where the server tells them, COPYUID).
	Done     []string
	Moved    map[string]string
	NotFound []string
	// Flags are the flags afterwards (SetFlags), by id.
	Flags map[string][]string
	// Warning says what could not be done fully ("" when everything was).
	Warning string
}

func newResult() Result { return Result{Done: []string{}, NotFound: []string{}} }

func (r *Result) warn(w string) {
	if w == "" || strings.Contains(r.Warning, w) {
		return
	}
	if r.Warning != "" {
		r.Warning += "; "
	}
	r.Warning += w
}

// warnNoExpunge: without UIDPLUS a server can only remove all messages
// marked deleted in a folder at once, including those other mail programs
// marked; OwnBridge does not do that.
const warnNoExpunge = "the mail server cannot remove single messages, so they are marked as deleted and disappear when a mail program empties the folder"

// group is the messages of one folder (with one UIDVALIDITY) a call names.
type group struct {
	f    folderInfo
	uv   uint32
	uids []uint32
	ids  map[uint32]string // uid → the id as given
}

// groups sorts ids into folders. Ids of another account or of folders that
// are gone are not found.
func (x *session) groups(ctx context.Context, ids []string, res *Result) ([]*group, error) {
	if len(ids) == 0 {
		return nil, invalid("give at least one message id")
	}
	if len(ids) > MaxIDs {
		return nil, invalid("at most %d message ids per call", MaxIDs)
	}
	parsed := make([]mailid.ID, len(ids))
	for i, s := range ids {
		id, err := mailid.Parse(s)
		if err != nil {
			return nil, &InvalidError{Msg: err.Error()}
		}
		parsed[i] = id
	}
	fl, err := x.list(ctx)
	if err != nil {
		return nil, err
	}
	var out []*group
	byKey := map[string]*group{}
	for i, id := range parsed {
		f, ok := fl.byServer(id.Folder)
		if id.Account != x.a.accountAddr() || !ok || f.noSelect {
			res.NotFound = append(res.NotFound, ids[i])
			continue
		}
		key := f.server + "\x00" + strconv.FormatUint(uint64(id.UIDValidity), 10)
		g := byKey[key]
		if g == nil {
			g = &group{f: f, uv: id.UIDValidity, ids: map[uint32]string{}}
			byKey[key] = g
			out = append(out, g)
		}
		if _, dup := g.ids[id.UID]; !dup {
			g.ids[id.UID] = ids[i]
			g.uids = append(g.uids, id.UID)
		}
	}
	return out, nil
}

// settle records the uids of g that a change reached as done and the rest
// as not found.
func (g *group) settle(res *Result, reached []uint32) {
	for _, u := range g.uids {
		if slices.Contains(reached, u) {
			res.Done = append(res.Done, g.ids[u])
		} else {
			res.NotFound = append(res.NotFound, g.ids[u])
		}
	}
}

// openGroup selects the folder of g and returns the uids of g that exist
// there (none when its UIDVALIDITY changed).
func (x *session) openGroup(g *group) ([]uint32, error) {
	uv, err := x.open(g.f.server)
	if err == ErrNotFound {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	if uv != g.uv {
		return nil, nil
	}
	return x.searchUIDs(&goimap.SearchCriteria{UID: []goimap.UIDSet{uidSet(g.uids)}})
}

// FlagChange changes flags; nil leaves a flag as it is.
type FlagChange struct {
	Read           *bool
	Flagged        *bool
	Answered       *bool
	AddKeywords    []string
	RemoveKeywords []string
}

// validKeyword: letters, digits and $_-. only, at most 100 bytes (what
// every server takes as an atom), not a system flag.
func validKeyword(k string) bool {
	if k == "" || len(k) > 100 {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("$_-.", c) >= 0) {
			return false
		}
	}
	return true
}

func (fc FlagChange) split() (add, remove []goimap.Flag, err error) {
	set := func(on *bool, flag goimap.Flag) {
		if on == nil {
			return
		}
		if *on {
			add = append(add, flag)
		} else {
			remove = append(remove, flag)
		}
	}
	set(fc.Read, goimap.FlagSeen)
	set(fc.Flagged, goimap.FlagFlagged)
	set(fc.Answered, goimap.FlagAnswered)
	for _, list := range []struct {
		keys []string
		to   *[]goimap.Flag
	}{{fc.AddKeywords, &add}, {fc.RemoveKeywords, &remove}} {
		for _, k := range list.keys {
			if strings.HasPrefix(k, `\`) {
				return nil, nil, invalid("keywords cannot start with a backslash; use read, flagged and answered for those")
			}
			if !validKeyword(k) {
				return nil, nil, invalid("a keyword is not valid: use letters, digits and $_-. only")
			}
			*list.to = append(*list.to, goimap.Flag(k))
		}
	}
	if len(add) == 0 && len(remove) == 0 {
		return nil, nil, invalid("say which flags to change")
	}
	if len(add)+len(remove) > 100 {
		return nil, nil, invalid("at most 100 flags per call")
	}
	return add, remove, nil
}

// SetFlags changes flags of messages.
func (s *Service) SetFlags(ctx context.Context, a *Account, ids []string, fc FlagChange) (Result, error) {
	add, remove, err := fc.split()
	if err != nil {
		return Result{}, err
	}
	res := newResult()
	res.Flags = map[string][]string{}
	err = s.with(ctx, a, func(x *session) error {
		gs, err := x.groups(ctx, ids, &res)
		if err != nil {
			return err
		}
		for _, g := range gs {
			existing, err := x.openGroup(g)
			if err != nil {
				return err
			}
			if len(existing) == 0 {
				g.settle(&res, nil)
				continue
			}
			flags := map[uint32][]string{}
			for _, step := range []struct {
				op    goimap.StoreFlagsOp
				flags []goimap.Flag
			}{{goimap.StoreFlagsAdd, add}, {goimap.StoreFlagsDel, remove}} {
				if len(step.flags) == 0 {
					continue
				}
				x.conn.AllowControl()
				bufs, err := x.c.Store(uidSet(existing), &goimap.StoreFlags{Op: step.op, Flags: step.flags}, nil).Collect()
				if err != nil {
					return x.fail(err)
				}
				for _, b := range bufs {
					if u := uint32(b.UID); g.ids[u] != "" && b.Flags != nil {
						flags[u] = flagNames(b.Flags)
					}
				}
			}
			g.settle(&res, existing)
			for _, u := range existing {
				if fl, ok := flags[u]; ok {
					res.Flags[g.ids[u]] = fl
				}
			}
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	return res, nil
}

// Move moves messages into a folder of the same account; Copy copies them.
// With the MOVE extension a move is one command; otherwise it is COPY,
// then \Deleted and UID EXPUNGE of exactly these messages (UIDPLUS).
// Without UIDPLUS they stay marked deleted (Result.Warning says so).
func (s *Service) Move(ctx context.Context, a *Account, ids []string, folder string) (Result, error) {
	return s.copyOrMove(ctx, a, ids, folder, true)
}

// Copy copies messages, see Move.
func (s *Service) Copy(ctx context.Context, a *Account, ids []string, folder string) (Result, error) {
	return s.copyOrMove(ctx, a, ids, folder, false)
}

func (s *Service) copyOrMove(ctx context.Context, a *Account, ids []string, folder string, move bool) (Result, error) {
	res := newResult()
	res.Moved = map[string]string{}
	err := s.with(ctx, a, func(x *session) error {
		fl, err := x.list(ctx)
		if err != nil {
			return err
		}
		dst, err := fl.find(folder)
		if err != nil {
			return err
		}
		gs, err := x.groups(ctx, ids, &res)
		if err != nil {
			return err
		}
		for _, g := range gs {
			if g.f.server == dst.server {
				if move {
					return invalid("the messages are in that folder already")
				}
				return invalid("copy to another folder; the messages are in that folder already")
			}
		}
		for _, g := range gs {
			if err := x.transfer(g, dst, move, &res); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	return res, nil
}

// transfer copies or moves the messages of g to dst.
func (x *session) transfer(g *group, dst folderInfo, move bool, res *Result) error {
	existing, err := x.openGroup(g)
	if err != nil {
		return err
	}
	if len(existing) == 0 {
		g.settle(res, nil)
		return nil
	}
	set := uidSet(existing)
	var data *goimap.CopyData
	x.conn.AllowControl()
	if move && x.conn.Caps().Has(goimap.CapMove) {
		md, err := x.c.Move(set, dst.server).Wait()
		if err != nil {
			return x.fail(err)
		}
		if md.UIDValidity != 0 {
			src, _ := md.SourceUIDs.(goimap.UIDSet)
			dest, _ := md.DestUIDs.(goimap.UIDSet)
			data = &goimap.CopyData{UIDValidity: md.UIDValidity, SourceUIDs: src, DestUIDs: dest}
		}
	} else {
		cd, err := x.c.Copy(set, dst.server).Wait()
		if err != nil {
			return x.fail(err)
		}
		data = cd
		if move {
			if err := x.expunge(existing, res); err != nil {
				return err
			}
		}
	}
	// COPY and MOVE take all messages or none (RFC 3501, 6851).
	g.settle(res, existing)
	if data != nil && data.UIDValidity != 0 {
		src, ok1 := data.SourceUIDs.Nums()
		dest, ok2 := data.DestUIDs.Nums()
		if ok1 && ok2 && len(src) == len(dest) {
			for i, u := range src {
				if id := g.ids[uint32(u)]; id != "" && dest[i] != 0 {
					res.Moved[id] = mailid.Format(mailid.ID{Account: x.a.accountAddr(), Folder: dst.server, UIDValidity: data.UIDValidity, UID: uint32(dest[i])})
				}
			}
		}
	}
	return nil
}

// expunge removes the messages uids of the selected folder for good:
// \Deleted, then UID EXPUNGE of exactly them. Without UIDPLUS they stay
// marked (a plain EXPUNGE would also remove messages other programs only
// marked) and res gets a warning.
func (x *session) expunge(uids []uint32, res *Result) error {
	set := uidSet(uids)
	x.conn.AllowControl()
	if err := x.c.Store(set, &goimap.StoreFlags{Op: goimap.StoreFlagsAdd, Silent: true, Flags: []goimap.Flag{goimap.FlagDeleted}}, nil).Close(); err != nil {
		return x.fail(err)
	}
	if !x.conn.Caps().Has(goimap.CapUIDPlus) {
		if res != nil {
			res.warn(warnNoExpunge)
		}
		return nil
	}
	x.conn.AllowControl()
	if err := x.c.UIDExpunge(set).Close(); err != nil {
		return x.fail(err)
	}
	return nil
}

// Delete moves messages to the account's trash folder, or removes them
// for good when permanent is set or they are in the trash already.
func (s *Service) Delete(ctx context.Context, a *Account, ids []string, permanent bool) (Result, error) {
	res := newResult()
	res.Moved = map[string]string{}
	err := s.with(ctx, a, func(x *session) error {
		fl, err := x.list(ctx)
		if err != nil {
			return err
		}
		gs, err := x.groups(ctx, ids, &res)
		if err != nil {
			return err
		}
		trash, hasTrash := fl.role(RoleTrash)
		for _, g := range gs {
			if !permanent && g.f.role != RoleTrash && !hasTrash {
				return invalid("the account has no trash folder; delete permanently instead")
			}
		}
		for _, g := range gs {
			if !permanent && g.f.role != RoleTrash && g.f.server != trash.server {
				if err := x.transfer(g, trash, true, &res); err != nil {
					return err
				}
				continue
			}
			existing, err := x.openGroup(g)
			if err != nil {
				return err
			}
			if len(existing) > 0 {
				if err := x.expunge(existing, &res); err != nil {
					return err
				}
			}
			g.settle(&res, existing)
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	return res, nil
}
