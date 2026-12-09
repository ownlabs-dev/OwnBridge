package imapdriver

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"

	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/imap"
)

const (
	bobInbox    = otherUsers + "bob/INBOX"
	bobProjects = otherUsers + "bob/Projects"
)

// sharedEnv is an account with shared folders on the test server:
// bob's INBOX and Projects below "Other Users/". The scan is replaced by
// scan (counted in scans); the clock is *now.
func sharedEnv(t *testing.T, scan func(context.Context, *imap.Conn) (imap.SharedList, error)) (e *env, scans *atomic.Int32, now *time.Time) {
	t.Helper()
	e = newEnv(t, true, append(slices.Clone(stdFolders), bobInbox, bobProjects)...)
	e.acc.Caps.Shared = true
	scans = &atomic.Int32{}
	old := scanShared
	scanShared = func(ctx context.Context, c *imap.Conn) (imap.SharedList, error) {
		scans.Add(1)
		return scan(ctx, c)
	}
	t.Cleanup(func() { scanShared = old })
	t0 := day0
	now = &t0
	e.svc.Now = func() time.Time { return *now }
	return e, scans, now
}

// bobsList is what a server with ACL tells about bob's folders: INBOX
// rights, then Projects rights.
func bobsList(inbox, projects string) imap.SharedList {
	return imap.SharedList{OK: true, ACL: true, Mailboxes: []imap.SharedMailbox{{
		Key: "bob", Owner: "bob", Kind: imap.SharedKindUser,
		Folders: []imap.SharedFolder{
			{Name: "INBOX", Server: bobInbox, Delim: '/', Rights: imap.ParseRights(inbox)},
			{Name: "Projects", Server: bobProjects, Delim: '/', Rights: imap.ParseRights(projects)},
		},
	}}}
}

func folderNamesOf(fs []mail.Folder) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Name)
	}
	return out
}

// A shared scan that fails (here as when the server lists too many names:
// the connection is given up) leaves the shared folders out; the
// account's own folders keep working, and the failure is kept for
// SharedTTL instead of being repeated on every call.
func TestSharedScanFailureKeepsOwnFolders(t *testing.T) {
	e, scans, now := sharedEnv(t, func(_ context.Context, c *imap.Conn) (imap.SharedList, error) {
		c.Close()
		return imap.SharedList{}, remote.Fail(remote.CodeTooLarge, "the server lists too many folders")
	})
	ids := seedSearch(t, e)
	c := ctx(t)

	fs, err := e.svc.Folders(c, e.acc)
	if err != nil {
		t.Fatalf("folders with a failing shared scan: %v", err)
	}
	if names := folderNamesOf(fs); len(names) != 6 || names[0] != "INBOX" || slices.Contains(names, bobInbox) {
		t.Fatalf("folders = %v", names)
	}
	if p, err := e.svc.Search(c, e.acc, mail.Query{}); err != nil || len(p.Messages) != 4 {
		t.Fatalf("search = %+v, %v", p, err)
	}
	if n := scans.Load(); n != 1 {
		t.Fatalf("scans = %d, want 1 (the failure is kept)", n)
	}
	// A named folder of the account's own: no scan needed.
	if res, err := e.svc.Move(c, e.acc, []string{ids["m1"]}, "Archive"); err != nil || len(res.Done) != 1 {
		t.Fatalf("move = %+v, %v", res, err)
	}
	// An id in a folder that is not the account's: the shared folders
	// are needed, cannot be listed, and the result says so.
	res, err := e.svc.SetFlags(c, e.acc, []string{idOf(e, bobInbox, 1, 1), ids["m2"]}, mail.FlagChange{Read: new(true)})
	if err != nil || len(res.Done) != 1 || len(res.NotFound) != 1 || res.Warning != warnShared {
		t.Fatalf("set flags = %+v, %v", res, err)
	}
	if n := scans.Load(); n != 1 {
		t.Fatalf("scans = %d, want 1", n)
	}
	*now = now.Add(DefaultSharedTTL)
	if _, err := e.svc.Folders(c, e.acc); err != nil {
		t.Fatal(err)
	}
	if n := scans.Load(); n != 2 {
		t.Fatalf("scans after SharedTTL = %d, want 2", n)
	}
}

// The real scan over the test server's other users' namespace finds bob's
// folders (no ACL: rights unknown), once per SharedTTL, and only when a
// call needs a folder that is not the account's own.
func TestSharedScanOnlyWhenNeeded(t *testing.T) {
	e, scans, _ := sharedEnv(t, imap.SharedMailboxes)
	ids := seedSearch(t, e)
	uid := e.imap.add(t, bobProjects, plainMsg("Bob <bob@example.com>", testUser, "Plan", "p1@x", "The plan."), day0)
	c := ctx(t)

	if _, err := e.svc.Move(c, e.acc, []string{ids["m1"]}, "Archive"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Message(c, e.acc, ids["m2"], false); err != nil {
		t.Fatal(err)
	}
	if n := scans.Load(); n != 0 {
		t.Fatalf("scans for own folders = %d", n)
	}
	m, err := e.svc.Message(c, e.acc, idOf(e, bobProjects, e.uvOf(t, bobProjects), uid), false)
	if err != nil || m.Subject != "Plan" {
		t.Fatalf("shared message = %+v, %v", m, err)
	}
	fs, err := e.svc.Folders(c, e.acc)
	if err != nil || !slices.Contains(folderNamesOf(fs), bobProjects) {
		t.Fatalf("folders = %v, %v", folderNamesOf(fs), err)
	}
	if n := scans.Load(); n != 1 {
		t.Fatalf("scans = %d, want 1", n)
	}
}

// Writes into or out of a shared folder whose rights do not allow them
// are refused before the server is asked (imapmemserver has no rights
// and would do them).
func TestSharedReadOnlyRefused(t *testing.T) {
	e, _, _ := sharedEnv(t, func(context.Context, *imap.Conn) (imap.SharedList, error) {
		return bobsList("lr", "lrswite"), nil
	})
	ids := seedSearch(t, e)
	c := ctx(t)
	uid := e.imap.add(t, bobInbox, plainMsg("Bob <bob@example.com>", testUser, "Memo", "b1@x", "Read only."), day0)
	bobID := idOf(e, bobInbox, e.uvOf(t, bobInbox), uid)

	if _, err := e.svc.Move(c, e.acc, []string{ids["m1"]}, bobInbox); !errors.Is(err, mail.ErrForbidden) {
		t.Fatalf("move into read-only: %v", err)
	}
	if _, err := e.svc.Copy(c, e.acc, []string{ids["m1"]}, bobInbox); !errors.Is(err, mail.ErrForbidden) {
		t.Fatalf("copy into read-only: %v", err)
	}
	if _, err := e.svc.SetFlags(c, e.acc, []string{bobID}, mail.FlagChange{Flagged: new(true)}); !errors.Is(err, mail.ErrForbidden) {
		t.Fatalf("flag in read-only: %v", err)
	}
	if _, err := e.svc.Delete(c, e.acc, []string{bobID}, true); !errors.Is(err, mail.ErrForbidden) {
		t.Fatalf("delete in read-only: %v", err)
	}
	if _, err := e.svc.Move(c, e.acc, []string{bobID}, "Archive"); !errors.Is(err, mail.ErrForbidden) {
		t.Fatalf("move out of read-only: %v", err)
	}
	if err := e.svc.DeleteFolder(c, e.acc, bobInbox); !errors.Is(err, mail.ErrForbidden) {
		t.Fatalf("delete read-only folder: %v", err)
	}
	if e.imap.count(t, bobInbox) != 1 || e.imap.count(t, "INBOX") != 3 {
		t.Fatalf("counts %d %d", e.imap.count(t, bobInbox), e.imap.count(t, "INBOX"))
	}
	st, err := e.imap.user.Status(bobInbox, &goimap.StatusOptions{NumMessages: true})
	if err != nil || *st.NumMessages != 1 {
		t.Fatalf("status %v %v", st, err)
	}
	// Reading still works, and a folder with the rights takes the move.
	if m, err := e.svc.Message(c, e.acc, bobID, false); err != nil || m.Subject != "Memo" {
		t.Fatalf("read: %+v %v", m, err)
	}
	if res, err := e.svc.Move(c, e.acc, []string{ids["m1"]}, bobProjects); err != nil || len(res.Done) != 1 {
		t.Fatalf("move into writable: %+v %v", res, err)
	}
}

// A mailbox is "write" only when one of its folders allows all of it; rights
// spread over different folders do not add up.
func TestMailboxesWriteNeedsOneFolder(t *testing.T) {
	for _, c := range []struct {
		inbox, projects string
		want            []string
	}{
		{"lrswi", "lrte", []string{"read"}},
		{"lr", "lrswite", []string{"read", "write"}},
		{"lr", "l", []string{"read"}},
	} {
		e, _, _ := sharedEnv(t, func(context.Context, *imap.Conn) (imap.SharedList, error) {
			return bobsList(c.inbox, c.projects), nil
		})
		mbs, err := e.svc.Backend(e.acc).Mailboxes(ctx(t))
		if err != nil || len(mbs) != 1 || !slices.Equal(mbs[0].Rights, c.want) {
			t.Fatalf("%s + %s: mailboxes = %+v, %v", c.inbox, c.projects, mbs, err)
		}
	}
}
