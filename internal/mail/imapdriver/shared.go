package imapdriver

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/imap"
)

// DefaultSharedTTL is how long the shared folders found for an account
// are reused. Listing them costs NAMESPACE, a LIST per namespace and a
// MYRIGHTS per folder; without reuse every call that needs them would pay
// that again.
const DefaultSharedTTL = 60 * time.Second

// warnShared is the warning of a call that needed the shared folders
// when they could not be listed.
const warnShared = "the shared folders could not be listed, so only the account's own folders were looked at"

// scanShared lists the shared folders (a variable for tests).
var scanShared = imap.SharedMailboxes

// sharedCache keeps the shared folder scan of each account for a short
// time, a failed one too, so a server that lists too many is not asked
// again on every call.
type sharedCache struct {
	mu sync.Mutex
	m  map[string]sharedEntry // account id → last scan
}

type sharedEntry struct {
	at   time.Time
	list imap.SharedList
	err  error
}

func (s *Service) sharedTTL() time.Duration {
	if s.SharedTTL > 0 {
		return s.SharedTTL
	}
	return DefaultSharedTTL
}

func (c *sharedCache) get(id string, now time.Time, ttl time.Duration) (sharedEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[id]
	if !ok || now.Sub(e.at) >= ttl || now.Before(e.at) {
		return sharedEntry{}, false
	}
	return e, true
}

func (c *sharedCache) put(id string, e sharedEntry, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]sharedEntry{}
	}
	for k, old := range c.m {
		if e.at.Sub(old.at) >= ttl {
			delete(c.m, k)
		}
	}
	c.m[id] = e
}

// sharedList is the account's shared folders: from the cache when the
// last scan is younger than SharedTTL, else scanned on the session's
// connection. A failed scan is an error (*remote.Error) and is kept like a
// successful one; when it broke the connection, the session goes on with
// a new one, so the call can still work on the account's own folders.
func (x *session) sharedList(ctx context.Context) (imap.SharedList, error) {
	s := x.s
	if e, ok := s.shared.get(x.a.ID, s.now(), s.sharedTTL()); ok {
		return e.list, e.err
	}
	list, err := scanShared(ctx, x.conn)
	if err != nil && ctx.Err() != nil {
		x.broken = true
		return imap.SharedList{}, ctx.Err()
	}
	if err != nil {
		var re *remote.Error
		if !errors.As(err, &re) {
			re = remote.Classify(err, nil, remote.CodeProtocol)
		}
		err = re
	}
	s.shared.put(x.a.ID, sharedEntry{at: s.now(), list: list, err: err}, s.sharedTTL())
	if err != nil && (x.conn.Closed() || x.conn.TooMuch()) {
		if rerr := x.reconnect(ctx); rerr != nil {
			return imap.SharedList{}, rerr
		}
	}
	return list, err
}

// listAll is the account's folders with the shared ones it may read after
// them (when the account has shared folders). A failed scan of the shared
// folders leaves them out and sets x.sharedWarn; only a lost connection
// that cannot be replaced fails the call.
func (x *session) listAll(ctx context.Context) (*folderList, error) {
	fl, err := x.list(ctx)
	if err != nil || x.sharedDone || !x.a.Caps.Shared {
		return fl, err
	}
	x.sharedDone = true
	list, err := x.sharedList(ctx)
	if err != nil {
		if ctx.Err() != nil || !x.held {
			x.folders = nil
			return nil, mapScanErr(ctx, err)
		}
		x.sharedWarn = warnShared
		// A new connection has nothing selected.
		return fl, nil
	}
	fl.addShared(list)
	return fl, nil
}

// mapScanErr maps the error of a shared scan whose call cannot go on.
func mapScanErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var re *remote.Error
	if errors.As(err, &re) {
		return mail.Unavailable(re)
	}
	return err
}

// folderByServer finds a folder by its server name (as in message ids):
// among the account's own first, and only when it is not one of them
// among the shared ones.
func (x *session) folderByServer(ctx context.Context, server string) (folderInfo, bool, error) {
	fl, err := x.list(ctx)
	if err != nil {
		return folderInfo{}, false, err
	}
	if f, ok := fl.byServer(server); ok {
		return f, true, nil
	}
	if !x.a.Caps.Shared {
		return folderInfo{}, false, nil
	}
	if fl, err = x.listAll(ctx); err != nil {
		return folderInfo{}, false, err
	}
	f, ok := fl.byServer(server)
	return f, ok, nil
}

// findFolder is a selectable folder named by a program, looked up as
// folderByServer does (ErrNotFound when there is none).
func (x *session) findFolder(ctx context.Context, name string) (folderInfo, error) {
	if err := checkFolderName(name); err != nil {
		return folderInfo{}, err
	}
	fl, err := x.list(ctx)
	if err != nil {
		return folderInfo{}, err
	}
	if fl.index(name) < 0 && x.a.Caps.Shared {
		if fl, err = x.listAll(ctx); err != nil {
			return folderInfo{}, err
		}
	}
	return fl.find(name)
}

// folderIndex is fl.index over the account's own folders, then the
// shared ones.
func (x *session) folderIndex(ctx context.Context, name string) (*folderList, int, error) {
	fl, err := x.list(ctx)
	if err != nil {
		return nil, -1, err
	}
	if i := fl.index(name); i >= 0 || !x.a.Caps.Shared {
		return fl, i, nil
	}
	if fl, err = x.listAll(ctx); err != nil {
		return nil, -1, err
	}
	return fl, fl.index(name), nil
}

// warnTo adds the shared folder warning, if there is one, to res.
func (x *session) warnTo(res *mail.Result) {
	if x.sharedWarn != "" {
		res.Warn(x.sharedWarn)
	}
}

// Rights a call needs in a folder (checked only where the server told
// them, i.e. for shared folders on servers with ACL).
func (f folderInfo) allows(need func(imap.Rights) bool) bool {
	return !f.rights.Known || need(f.rights)
}

func canInsert(r imap.Rights) bool { return r.Insert }
func canRemove(r imap.Rights) bool { return r.DeleteMessages && r.Expunge }
func canDeleteFolder(r imap.Rights) bool {
	return r.DeleteFolder
}

// errNoRight is the error of a change the folder's rights do not allow;
// the server is not asked.
var errNoRight = mail.ErrForbidden
