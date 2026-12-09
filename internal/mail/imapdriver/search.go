package mail

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/ownlabs-dev/ownbridge/internal/mail/mailid"
)

// Query is a search in one folder or all folders of an account. Empty
// fields do not restrict; text fields match without case (as the server
// matches).
type Query struct {
	Folder  string // "" for all folders
	From    string
	To      string // To or Cc
	Subject string
	Text    string // anywhere: header fields and text
	// Since and Before compare the day the message arrived: Since from that
	// day on, Before up to the day before.
	Since, Before time.Time
	Unread        bool
	Flagged       bool
	HasAttachment bool
	// Cursor continues an earlier search with the same query.
	Cursor string
	// Limit is the page size, at most PageSize (0: PageSize).
	Limit int
}

// Page is one page of a search.
type Page struct {
	Messages []Summary
	// Cursor continues the search; "" when it is complete.
	Cursor string
	// Stopped: the search ended this page early because it read as much as
	// one call may (SearchBytes, SearchTime); Cursor goes on from there.
	Stopped bool
}

// maxSearchText bounds each text criterion.
const maxSearchText = 1000

// criteria turns a query into IMAP SEARCH criteria. HasAttachment is not
// among them (IMAP cannot search for it); it is checked on BODYSTRUCTURE.
func (q Query) criteria() (*goimap.SearchCriteria, error) {
	c := &goimap.SearchCriteria{}
	for _, t := range []struct{ what, v string }{{"from", q.From}, {"to", q.To}, {"subject", q.Subject}, {"text", q.Text}} {
		if len(t.v) > maxSearchText || strings.ContainsFunc(t.v, unicode.IsControl) {
			return nil, invalid("%s must be one line of at most %d bytes", t.what, maxSearchText)
		}
	}
	if q.From != "" {
		c.Header = append(c.Header, goimap.SearchCriteriaHeaderField{Key: "From", Value: q.From})
	}
	if q.To != "" {
		c.Or = append(c.Or, [2]goimap.SearchCriteria{
			{Header: []goimap.SearchCriteriaHeaderField{{Key: "To", Value: q.To}}},
			{Header: []goimap.SearchCriteriaHeaderField{{Key: "Cc", Value: q.To}}},
		})
	}
	if q.Subject != "" {
		c.Header = append(c.Header, goimap.SearchCriteriaHeaderField{Key: "Subject", Value: q.Subject})
	}
	if q.Text != "" {
		c.Text = append(c.Text, q.Text)
	}
	if !q.Since.IsZero() {
		c.Since = day(q.Since)
	}
	if !q.Before.IsZero() {
		c.Before = day(q.Before)
	}
	if q.Unread {
		c.NotFlag = append(c.NotFlag, goimap.FlagSeen)
	}
	if q.Flagged {
		c.Flag = append(c.Flag, goimap.FlagFlagged)
	}
	return c, nil
}

func day(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// searchUIDs runs UID SEARCH in the selected folder and returns the UIDs
// newest (highest) first.
func (x *session) searchUIDs(c *goimap.SearchCriteria) ([]uint32, error) {
	x.conn.AllowControl()
	data, err := x.c.UIDSearch(c, nil).Wait()
	if err != nil {
		return nil, x.fail(err)
	}
	set, ok := data.All.(goimap.UIDSet)
	if !ok {
		return nil, nil
	}
	nums, ok := set.Nums()
	if !ok {
		return nil, nil // a dynamic set would be a server bug
	}
	out := make([]uint32, 0, len(nums))
	for _, u := range nums {
		if u != 0 {
			out = append(out, uint32(u))
		}
	}
	slices.Sort(out)
	slices.Reverse(out)
	return slices.Compact(out), nil
}

// Search finds messages with UID SEARCH on the server: folder by folder
// (INBOX first, then by name; or the one folder asked for), newest (highest
// UID) first within each, at most Limit per page. It stops early with
// Stopped and a cursor when the call's byte or time budget is used up, but
// always moves on by at least one message or folder.
func (s *Service) Search(ctx context.Context, a *Account, q Query) (Page, error) {
	b := s.newBudget()
	limit := q.Limit
	if limit <= 0 || limit > PageSize {
		limit = PageSize
	}
	crit, err := q.criteria()
	if err != nil {
		return Page{}, err
	}
	var cur *mailid.Cursor
	if q.Cursor != "" {
		c, err := mailid.DecodeCursor(q.Cursor)
		if err != nil || c.Account != a.accountAddr() {
			return Page{}, &InvalidError{Msg: mailid.ErrInvalidCursor.Error()}
		}
		cur = &c
	}
	page := Page{Messages: []Summary{}}
	err = s.with(ctx, a, func(x *session) error {
		fl, err := x.list(ctx)
		if err != nil {
			return err
		}
		folders := fl.selectable()
		if q.Folder != "" {
			f, err := fl.find(q.Folder)
			if err != nil {
				return err
			}
			folders = []folderInfo{f}
		}
		start := 0
		if cur != nil {
			if cur.Folder >= len(folders) {
				return nil // nothing left
			}
			start = cur.Folder
		}
		// pos is where the next call goes on; moved tells that this call
		// got past its starting point.
		var pos *mailid.Cursor
		moved := false
		stopAt := func(stopped bool) {
			if pos != nil {
				page.Cursor, page.Stopped = mailid.EncodeCursor(*pos), stopped
			}
		}
		for fi := start; fi < len(folders); fi++ {
			if len(page.Messages) == limit {
				stopAt(false)
				return nil
			}
			if moved && b.spent() {
				stopAt(true)
				return nil
			}
			f := folders[fi]
			uv, err := x.open(f.server)
			if errors.Is(err, ErrNotFound) && q.Folder == "" {
				continue // deleted meanwhile
			} else if err != nil {
				return err
			}
			c := *crit
			if cur != nil && fi == cur.Folder && uv == cur.UIDValidity {
				if cur.Before <= 1 {
					pos, moved = &mailid.Cursor{Account: a.accountAddr(), Folder: fi, UIDValidity: uv, Before: 1}, true
					continue
				}
				c.UID = []goimap.UIDSet{{{Start: 1, Stop: goimap.UID(cur.Before - 1)}}}
			}
			uids, err := x.searchUIDs(&c)
			if err != nil {
				return err
			}
			for i := 0; i < len(uids); i += fetchBatch {
				part := uids[i:min(i+fetchBatch, len(uids))]
				ms, err := x.fetchMeta(part, true)
				if err != nil {
					return err
				}
				for _, u := range part {
					if len(page.Messages) == limit {
						stopAt(false)
						return nil
					}
					if moved && b.spent() {
						stopAt(true)
						return nil
					}
					if err := ctx.Err(); err != nil {
						return err
					}
					pos, moved = &mailid.Cursor{Account: a.accountAddr(), Folder: fi, UIDValidity: uv, Before: u}, true
					m := ms[u]
					if m == nil {
						continue // expunged meanwhile
					}
					b.bytes -= m.cost
					if q.HasAttachment && !m.hasAtt {
						continue
					}
					page.Messages = append(page.Messages, x.summary(f, uv, m))
				}
			}
			pos, moved = &mailid.Cursor{Account: a.accountAddr(), Folder: fi, UIDValidity: uv, Before: 1}, true
		}
		return nil
	})
	if err != nil {
		return Page{}, err
	}
	return page, nil
}

// threadSearchIDs is how many message ids one SEARCH of the thread
// fallback asks for, and threadRounds how often it follows new ids.
const (
	threadSearchIDs = 20
	threadRounds    = 5
	maxThreadIDs    = 1000
)

// threadHit is a message found for a thread.
type threadHit struct {
	f  folderInfo
	uv uint32
	m  *meta
}

// Thread lists the conversation of a message, oldest first, at most
// MaxThread: with THREAD=REFERENCES where the server has it (in the
// message's folder), else by searching Message-ID, References and
// In-Reply-To for the ids the conversation names, in the message's folder
// and the sent folder, following new ids a few rounds. stopped tells that
// the call's budget ended the lookup early.
func (s *Service) Thread(ctx context.Context, a *Account, id string) ([]Summary, bool, error) {
	b := s.newBudget()
	var out []Summary
	stopped := false
	err := s.with(ctx, a, func(x *session) error {
		mid, f, err := x.locate(ctx, id)
		if err != nil {
			return err
		}
		self, err := x.one(mid)
		if err != nil {
			return err
		}
		hits := map[string]threadHit{}
		key := func(f folderInfo, uid uint32) string { return f.server + "\x00" + strconv.FormatUint(uint64(uid), 10) }
		hits[key(f, mid.UID)] = threadHit{f: f, uv: mid.UIDValidity, m: self}

		if x.conn.Caps().Has(goimap.Cap("THREAD=REFERENCES")) {
			uids, err := x.threadReferences(mid.UID)
			if err != nil {
				return err
			}
			ms, err := x.fetchMeta(limitNewest(uids, MaxThread), false)
			if err != nil {
				return err
			}
			for u, m := range ms {
				hits[key(f, u)] = threadHit{f: f, uv: mid.UIDValidity, m: m}
			}
		} else {
			stopped, err = x.threadSearch(ctx, b, f, self, hits, key)
			if err != nil {
				return err
			}
		}

		list := make([]threadHit, 0, len(hits))
		for _, h := range hits {
			list = append(list, h)
		}
		// Newest first, so the cut keeps the latest messages.
		slices.SortFunc(list, func(p, q threadHit) int { return q.m.received.Compare(p.m.received) })
		if len(list) > MaxThread {
			list = list[:MaxThread]
		}
		// Snippets per folder.
		byFolder := map[string][]threadHit{}
		for _, h := range list {
			byFolder[h.f.server] = append(byFolder[h.f.server], h)
		}
		for server, hs := range byFolder {
			if _, err := x.open(server); err != nil {
				if errors.Is(err, ErrNotFound) {
					continue
				}
				return err
			}
			ms := map[uint32]*meta{}
			for _, h := range hs {
				ms[h.m.uid] = h.m
			}
			if err := x.fetchSnippets(ms); err != nil {
				return err
			}
			for _, h := range hs {
				out = append(out, x.summary(h.f, h.uv, h.m))
			}
		}
		slices.SortFunc(out, func(p, q Summary) int {
			if c := p.Date.Compare(q.Date); c != 0 {
				return c
			}
			if c := p.Received.Compare(q.Received); c != 0 {
				return c
			}
			return strings.Compare(p.ID, q.ID)
		})
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return out, stopped, nil
}

// limitNewest keeps the n highest UIDs.
func limitNewest(uids []uint32, n int) []uint32 {
	uids = slices.Clone(uids)
	slices.Sort(uids)
	if len(uids) > n {
		uids = uids[len(uids)-n:]
	}
	return uids
}

// threadReferences asks the server for the threads of the selected folder
// (UID THREAD REFERENCES UTF-8 ALL) and returns the UIDs of the one that
// holds uid. Only servers advertising THREAD=REFERENCES get here; the test
// server does not, so this path is kept small.
func (x *session) threadReferences(uid uint32) ([]uint32, error) {
	x.conn.AllowControl()
	data, err := x.c.UIDThread(&imapclient.ThreadOptions{Algorithm: goimap.ThreadReferences, SearchCriteria: &goimap.SearchCriteria{}}).Wait()
	if err != nil {
		return nil, x.fail(err)
	}
	for _, t := range data {
		var uids []uint32
		collectThread(t, &uids, 0)
		if slices.Contains(uids, uid) {
			return uids, nil
		}
	}
	return []uint32{uid}, nil
}

func collectThread(t imapclient.ThreadData, out *[]uint32, depth int) {
	if depth > 1000 || len(*out) > maxThreadIDs {
		return
	}
	*out = append(*out, t.Chain...)
	for _, sub := range t.SubThreads {
		collectThread(sub, out, depth+1)
	}
}

// threadSearch is the fallback without THREAD: it searches the message's
// folder and the sent folder for messages naming one of the conversation's
// ids, and follows the ids those name.
func (x *session) threadSearch(ctx context.Context, b *budget, f folderInfo, self *meta, hits map[string]threadHit, key func(folderInfo, uint32) string) (bool, error) {
	fl, err := x.list(ctx)
	if err != nil {
		return false, err
	}
	folders := []folderInfo{f}
	if sent, ok := fl.role(RoleSent); ok && sent.server != f.server && !sent.noSelect {
		folders = append(folders, sent)
	}
	known := map[string]bool{}
	var queue []string
	add := func(m *meta) {
		if !m.headerOK {
			return
		}
		for _, id := range append(append([]string{m.header.MessageID}, m.header.InReplyTo...), m.header.References...) {
			if id != "" && !known[id] && len(known) < maxThreadIDs && searchableID(id) {
				known[id] = true
				queue = append(queue, id)
			}
		}
	}
	add(self)
	for round := 0; round < threadRounds && len(queue) > 0; round++ {
		ids := queue
		queue = nil
		for _, fo := range folders {
			uv, err := x.open(fo.server)
			if errors.Is(err, ErrNotFound) {
				continue
			} else if err != nil {
				return false, err
			}
			for i := 0; i < len(ids); i += threadSearchIDs {
				if b.spent() || ctx.Err() != nil {
					return true, nil
				}
				uids, err := x.searchUIDs(threadCriteria(ids[i:min(i+threadSearchIDs, len(ids))]))
				if err != nil {
					return false, err
				}
				var fresh []uint32
				for _, u := range uids {
					if _, ok := hits[key(fo, u)]; !ok {
						fresh = append(fresh, u)
					}
				}
				if len(hits)+len(fresh) > maxThreadIDs {
					fresh = fresh[:max(maxThreadIDs-len(hits), 0)]
				}
				ms, err := x.fetchMeta(fresh, false)
				if err != nil {
					return false, err
				}
				for u, m := range ms {
					b.bytes -= m.cost
					hits[key(fo, u)] = threadHit{f: fo, uv: uv, m: m}
					add(m)
				}
			}
		}
	}
	return len(queue) > 0, nil
}

// searchableID: a message id that can go into a SEARCH string as it is.
func searchableID(id string) bool {
	return len(id) <= 998 && !strings.ContainsFunc(id, func(r rune) bool { return r <= ' ' || r >= 0x7f || r == '"' || r == '\\' })
}

// threadCriteria matches messages whose Message-ID, References or
// In-Reply-To names one of ids.
func threadCriteria(ids []string) *goimap.SearchCriteria {
	var keys []goimap.SearchCriteria
	for _, id := range ids {
		for _, h := range []string{"Message-ID", "References", "In-Reply-To"} {
			keys = append(keys, goimap.SearchCriteria{Header: []goimap.SearchCriteriaHeaderField{{Key: h, Value: "<" + id + ">"}}})
		}
	}
	// OR is binary: fold the keys into a balanced tree.
	var fold func(k []goimap.SearchCriteria) goimap.SearchCriteria
	fold = func(k []goimap.SearchCriteria) goimap.SearchCriteria {
		if len(k) == 1 {
			return k[0]
		}
		mid := len(k) / 2
		return goimap.SearchCriteria{Or: [][2]goimap.SearchCriteria{{fold(k[:mid]), fold(k[mid:])}}}
	}
	c := fold(keys)
	return &c
}
