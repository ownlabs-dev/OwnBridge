package calendar

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownbridge/internal/calendar/davcore"
	"github.com/ownlabs-dev/ownbridge/internal/remote/dav"
)

const todo = `BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//test//EN
BEGIN:VTODO
UID:todo-1
DTSTAMP:20260101T000000Z
SUMMARY:Task
END:VTODO
END:VCALENDAR
`

// Ids are made by OwnBridge but come back from programs: a forged id
// must not reach anything that is not an event in a calendar the server
// lists for the account, and nothing is deleted without reading it first.
func TestForgedIDsReachOnlyEvents(t *testing.T) {
	ts := startServer(t)
	seed(t, ts)
	ts.b.add(t, home+"tasks/t1.ics", todo)
	ts.b.add(t, work+"todo.ics", todo)
	ts.setHook(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != work+"card.vcf" {
			return false
		}
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "text/vcard")
			w.Header().Set("ETag", `"c1"`)
			w.Write([]byte("BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Bob\r\nEND:VCARD\r\n"))
			return true
		}
		w.WriteHeader(http.StatusNoContent)
		return true
	})
	a := ts.account(testPass)
	a.ID = "forged-ids"
	t.Cleanup(func() { davcore.ForgetHomes(a.ID) })

	for name, id := range map[string]string{
		"a task list":             objID(home+"tasks/", "t1.ics"),
		"a task in a calendar":    objID(work, "todo.ics"),
		"a contact in a calendar": objID(work, "card.vcf"),
		"a calendar itself":       objID(home, "work"),
	} {
		if err := Delete(ctx(), a, id, ""); !errors.Is(err, ErrNotFound) {
			t.Errorf("delete %s: %v", name, err)
		}
		if _, err := Update(ctx(), a, id, "e1", EventPatch{Title: new(string)}); !errors.Is(err, ErrNotFound) {
			t.Errorf("update %s: %v", name, err)
		}
	}
	if _, _, err := Search(ctx(), a, Query{CalendarID: calID(home + "tasks/"), Start: mustTime(t, "2026-01-01T00:00:00Z"), End: mustTime(t, "2026-02-01T00:00:00Z")}); !errors.Is(err, ErrNotFound) {
		t.Errorf("search in a task list: %v", err)
	}
	if d := ts.deleted(); len(d) != 0 {
		t.Fatalf("deletes sent: %q", d)
	}
	if ts.b.get(home+"tasks/t1.ics") == nil || ts.b.get(work+"todo.ics") == nil {
		t.Fatal("a task was deleted")
	}

	// A delete without an etag is still conditional on the etag read.
	o := ts.b.get(work + "weekly.ics")
	if err := Delete(ctx(), a, objID(work, "weekly.ics"), ""); err != nil {
		t.Fatal(err)
	}
	if d := ts.deleted(); len(d) != 1 || d[0] != work+"weekly.ics \""+o.etag+"\"" {
		t.Fatalf("deletes sent: %q", d)
	}
	// A stale etag is refused before anything is sent.
	if err := Delete(ctx(), a, objID(work, "allday.ics"), "stale"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale: %v", err)
	}
	if d := ts.deleted(); len(d) != 1 {
		t.Fatalf("deletes sent: %q", d)
	}
}

// With a home at "/" (an autodetected https://dav.mailbox.org/) or a
// base shared by calendars and address books, a calendar id may not name
// an address book: the program may have no right to contacts.
func TestCalendarIDCannotNameAddressBook(t *testing.T) {
	ts := startServer(t)
	ts.setHook(func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.URL.Path, "/card/") {
			return false
		}
		w.WriteHeader(http.StatusNoContent)
		return true
	})
	old := davcore.ResolveHome
	// The stored base is the home (as dav.Home answers when the server
	// names no better one).
	davcore.ResolveHome = func(_ context.Context, _ dav.Account, stored, _ string) (string, error) { return stored, nil }
	t.Cleanup(func() { davcore.ResolveHome = old })
	a := ts.account(testPass)
	a.ID = "home-at-root"
	a.CalendarHome = ts.URL + "/"
	t.Cleanup(func() { davcore.ForgetHomes(a.ID) })

	book := "/card/ann/books/contacts/"
	if err := Delete(ctx(), a, objID(book, "bob.vcf"), ""); err == nil {
		t.Fatal("deleted a contact through the calendar tools")
	}
	if _, _, err := Create(ctx(), a, calID(book), EventInput{Title: "x", Start: mustTime(t, "2026-01-01T10:00:00Z"), End: mustTime(t, "2026-01-01T11:00:00Z")}); err == nil {
		t.Fatal("created an event in an address book")
	}
	if d := ts.deleted(); len(d) != 0 {
		t.Fatalf("deletes sent: %q", d)
	}
}
