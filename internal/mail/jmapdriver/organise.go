package jmapdriver

import (
	"context"
	"strings"

	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/remote/jmap"
)

// idSet is the message ids a call names, sorted by Email id.
type idSet struct {
	eids []string          // Email ids of this account, without repeats
	ids  map[string]string // Email id → the id as given
}

// parseIDs checks ids (all must be valid) and keeps those of this account;
// the others are not found.
func (x *session) parseIDs(ids []string, res *mail.Result) (*idSet, error) {
	if len(ids) == 0 {
		return nil, invalid("give at least one message id")
	}
	if len(ids) > mail.MaxIDs {
		return nil, invalid("at most %d message ids per call", mail.MaxIDs)
	}
	set := &idSet{ids: map[string]string{}}
	for _, s := range ids {
		addr, eid, err := ParseID(s)
		if err != nil {
			return nil, &mail.InvalidError{Msg: err.Error()}
		}
		if addr != x.a.Addr() {
			res.NotFound = append(res.NotFound, s)
			continue
		}
		if _, dup := set.ids[eid]; !dup {
			set.ids[eid] = s
			set.eids = append(set.eids, eid)
		}
	}
	return set, nil
}

// existing reads the mailboxes of the named messages; the missing ones
// are recorded as not found.
func (x *session) existing(ctx context.Context, set *idSet, res *mail.Result, props []string) ([]jmap.Email, error) {
	if len(set.eids) == 0 {
		return nil, nil
	}
	es, err := x.emails(ctx, set.eids, props)
	if err != nil {
		return nil, err
	}
	var out []jmap.Email
	for _, eid := range set.eids {
		if e, ok := es[eid]; ok {
			out = append(out, e)
		} else {
			res.NotFound = append(res.NotFound, set.ids[eid])
		}
	}
	return out, nil
}

// settle records the outcome of a /set of Email updates or destroys of
// set: done, not found, or the first other failure as the error.
// asSet is the ids of a server's list as a set. The list cannot be longer
// than what was asked for (want) in a correct answer; more is not looked
// at, so a server cannot make the work grow beyond the request.
func asSet(list []string, want int) map[string]bool {
	if len(list) > 10*want {
		list = list[:10*want]
	}
	out := make(map[string]bool, len(list))
	for _, id := range list {
		out[id] = true
	}
	return out
}

func settle(set *idSet, done []string, failed map[string]*jmap.SetError, res *mail.Result) error {
	var firstErr error
	isDone := asSet(done, len(set.eids))
	for _, eid := range set.eids {
		if isDone[eid] {
			res.Done = append(res.Done, set.ids[eid])
			continue
		}
		e, ok := failed[eid]
		if !ok {
			continue // not asked for (not found before)
		}
		if e.Type == jmap.SetNotFound {
			res.NotFound = append(res.NotFound, set.ids[eid])
		} else if firstErr == nil {
			firstErr = setErr(e)
		}
	}
	return firstErr
}

// keywordChange splits a flag change into the keywords to add and remove
// (JMAP keywords are lowercase), with the IMAP driver's checks.
func keywordChange(fc mail.FlagChange) (add, remove []string, err error) {
	set := func(on *bool, k string) {
		if on == nil {
			return
		}
		if *on {
			add = append(add, k)
		} else {
			remove = append(remove, k)
		}
	}
	set(fc.Read, jmap.KeywordSeen)
	set(fc.Flagged, jmap.KeywordFlagged)
	set(fc.Answered, jmap.KeywordAnswered)
	for _, list := range []struct {
		keys []string
		to   *[]string
	}{{fc.AddKeywords, &add}, {fc.RemoveKeywords, &remove}} {
		for _, k := range list.keys {
			if strings.HasPrefix(k, `\`) {
				return nil, nil, invalid("keywords cannot start with a backslash; use read, flagged and answered for those")
			}
			if !mail.ValidKeyword(k) || !jmap.ValidKeyword(strings.ToLower(k)) {
				return nil, nil, invalid("a keyword is not valid: use letters, digits and $_-. only")
			}
			*list.to = append(*list.to, strings.ToLower(k))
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

// SetFlags changes keywords of messages. Result.Flags are the keywords
// afterwards with the IMAP names of the system flags (\Seen, \Flagged …).
func (s *Service) SetFlags(ctx context.Context, a *mail.Account, ids []string, fc mail.FlagChange) (mail.Result, error) {
	add, remove, err := keywordChange(fc)
	if err != nil {
		return mail.Result{}, err
	}
	res := mail.NewResult()
	res.Flags = map[string][]string{}
	err = s.with(ctx, a, func(x *session) error {
		set, err := x.parseIDs(ids, &res)
		if err != nil {
			return err
		}
		if len(set.eids) == 0 {
			return nil
		}
		patch := map[string]any{}
		for _, k := range remove {
			patch["keywords/"+pointer(k)] = nil
		}
		for _, k := range add {
			patch["keywords/"+pointer(k)] = true
		}
		patches := make(map[string]map[string]any, len(set.eids))
		for _, eid := range set.eids {
			patches[eid] = patch
		}
		r, err := x.c.UpdateEmails(ctx, x.acct, patches)
		if err != nil {
			return mapErr(err)
		}
		if err := settle(set, r.Updated, r.NotUpdated, &res); err != nil {
			return err
		}
		var done []string
		updated := asSet(r.Updated, len(set.eids))
		for _, eid := range set.eids {
			if updated[eid] {
				done = append(done, eid)
			}
		}
		if len(done) == 0 {
			return nil
		}
		es, err := x.emails(ctx, done, []string{"id", "keywords"})
		if err != nil {
			return err
		}
		for eid, e := range es {
			res.Flags[set.ids[eid]] = flagNames(e.Keywords)
		}
		return nil
	})
	if err != nil {
		return mail.Result{}, err
	}
	return res, nil
}

// pointer escapes a JSON pointer segment (RFC 6901) for a patch path.
func pointer(s string) string {
	return strings.NewReplacer("~", "~0", "/", "~1").Replace(s)
}

// Move moves messages into a folder of the same account: each ends up in
// exactly that mailbox. JMAP keeps their ids, so Result.Moved maps every
// id to itself.
func (s *Service) Move(ctx context.Context, a *mail.Account, ids []string, folder string) (mail.Result, error) {
	return s.copyOrMove(ctx, a, ids, folder, true)
}

// Copy copies messages into a folder: each is imported again from its raw
// form (Email/import with its blob, keywords and arrival time), so the
// copy is a message of its own with a new id, as with IMAP.
func (s *Service) Copy(ctx context.Context, a *mail.Account, ids []string, folder string) (mail.Result, error) {
	return s.copyOrMove(ctx, a, ids, folder, false)
}

func (s *Service) copyOrMove(ctx context.Context, a *mail.Account, ids []string, folder string, move bool) (mail.Result, error) {
	res := mail.NewResult()
	res.Moved = map[string]string{}
	err := s.with(ctx, a, func(x *session) error {
		bl, err := x.list(ctx)
		if err != nil {
			return err
		}
		dst, err := bl.find(folder)
		if err != nil {
			return err
		}
		set, err := x.parseIDs(ids, &res)
		if err != nil {
			return err
		}
		es, err := x.existing(ctx, set, &res, []string{"id", "blobId", "mailboxIds", "keywords", "receivedAt"})
		if err != nil {
			return err
		}
		for _, e := range es {
			if e.MailboxIDs[dst.id] && (!move || len(e.MailboxIDs) == 1) {
				if move {
					return invalid("the messages are in that folder already")
				}
				return invalid("copy to another folder; the messages are in that folder already")
			}
		}
		if move {
			var eids []string
			for _, e := range es {
				eids = append(eids, e.ID)
			}
			if len(eids) == 0 {
				return nil
			}
			r, err := x.c.MoveEmails(ctx, x.acct, eids, dst.id)
			if err != nil {
				return mapErr(err)
			}
			err = settle(set, r.Updated, r.NotUpdated, &res)
			for _, eid := range r.Updated {
				if id := set.ids[eid]; id != "" {
					res.Moved[id] = id
				}
			}
			return err
		}
		for _, e := range es {
			var kw []string
			for _, k := range sortedKeywords(e.Keywords) {
				if jmap.ValidKeyword(k) {
					kw = append(kw, k)
				}
			}
			im, err := x.c.ImportEmail(ctx, x.acct, e.BlobID, []string{dst.id}, kw, e.ReceivedAt)
			if jmap.IsType(err, jmap.SetBlobNotFound) {
				res.NotFound = append(res.NotFound, set.ids[e.ID])
				continue
			}
			if err != nil {
				return mapErr(err)
			}
			res.Done = append(res.Done, set.ids[e.ID])
			if validJMAPID(im.ID) {
				res.Moved[set.ids[e.ID]] = FormatID(x.a.Addr(), im.ID)
			}
		}
		return nil
	})
	if err != nil {
		return mail.Result{}, err
	}
	return res, nil
}

// Delete moves messages to the account's trash folder, or removes them
// for good when permanent is set or they are in the trash already.
func (s *Service) Delete(ctx context.Context, a *mail.Account, ids []string, permanent bool) (mail.Result, error) {
	res := mail.NewResult()
	res.Moved = map[string]string{}
	err := s.with(ctx, a, func(x *session) error {
		bl, err := x.list(ctx)
		if err != nil {
			return err
		}
		set, err := x.parseIDs(ids, &res)
		if err != nil {
			return err
		}
		es, err := x.existing(ctx, set, &res, []string{"id", "mailboxIds"})
		if err != nil {
			return err
		}
		trash, hasTrash := bl.role(mail.RoleTrash)
		var toTrash, destroy []string
		for _, e := range es {
			if permanent || bl.in(e.MailboxIDs, mail.RoleTrash) {
				destroy = append(destroy, e.ID)
			} else {
				toTrash = append(toTrash, e.ID)
			}
		}
		if len(toTrash) > 0 && !hasTrash {
			return invalid("the account has no trash folder; delete permanently instead")
		}
		var firstErr error
		if len(toTrash) > 0 {
			r, err := x.c.MoveEmails(ctx, x.acct, toTrash, trash.id)
			if err != nil {
				return mapErr(err)
			}
			firstErr = settle(set, r.Updated, r.NotUpdated, &res)
			for _, eid := range r.Updated {
				if id := set.ids[eid]; id != "" {
					res.Moved[id] = id
				}
			}
		}
		if len(destroy) > 0 {
			r, err := x.c.DestroyEmails(ctx, x.acct, destroy)
			if err != nil {
				return mapErr(err)
			}
			if err := settle(set, r.Destroyed, r.NotDestroyed, &res); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		return firstErr
	})
	if err != nil {
		return mail.Result{}, err
	}
	return res, nil
}
