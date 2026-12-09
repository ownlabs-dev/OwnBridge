package contacts

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownbridge/internal/calendar/davcore"
	"github.com/ownlabs-dev/ownbridge/internal/remote/dav"
)

// Ids are made by OwnBridge but come back from programs: a forged id
// must not reach anything that is not a card in an address book the
// server lists for the account, and nothing is deleted without reading
// it first.
func TestForgedIDsReachOnlyContacts(t *testing.T) {
	ts := startServer(t)
	seed(t, ts)
	ts.setHook(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != mine+"event.ics" && !strings.HasPrefix(r.URL.Path, home+"cal/") {
			return false
		}
		if r.Method == http.MethodGet && r.URL.Path == mine+"event.ics" {
			w.Header().Set("Content-Type", "text/calendar")
			w.Header().Set("ETag", `"x1"`)
			w.Write([]byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nBEGIN:VEVENT\r\nUID:x\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:20260101T000000Z\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"))
			return true
		}
		w.WriteHeader(http.StatusNoContent)
		return true
	})
	a := ts.account(testPass)
	a.ID = "forged-contact-ids"
	t.Cleanup(func() { davcore.ForgetHomes(a.ID) })

	for name, id := range map[string]string{
		"a calendar below the home": objID(home+"cal/", "e.ics"),
		"an event in a book":        objID(mine, "event.ics"),
		"an address book itself":    objID(home, "contacts"),
	} {
		if err := Delete(ctx(), a, id, ""); !errors.Is(err, ErrNotFound) {
			t.Errorf("delete %s: %v", name, err)
		}
		if _, err := Update(ctx(), a, id, "x1", ContactPatch{}); !errors.Is(err, ErrNotFound) {
			t.Errorf("update %s: %v", name, err)
		}
	}
	if d := ts.deleted(); len(d) != 0 {
		t.Fatalf("deletes sent: %q", d)
	}

	// A delete without an etag is still conditional on the etag read.
	o := ts.b.get(mine + "bob.vcf")
	if err := Delete(ctx(), a, objID(mine, "bob.vcf"), ""); err != nil {
		t.Fatal(err)
	}
	if d := ts.deleted(); len(d) != 1 || d[0] != mine+"bob.vcf \""+o.etag+"\"" {
		t.Fatalf("deletes sent: %q", d)
	}
	if err := Delete(ctx(), a, objID(mine, "carla.vcf"), "stale"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale: %v", err)
	}
	if d := ts.deleted(); len(d) != 1 {
		t.Fatalf("deletes sent: %q", d)
	}
}

// With a home at "/" (an autodetected https://posteo.de:8443/) or a base
// shared by calendars and address books, a contact id may not name a
// calendar: the program may have no right to calendars.
func TestContactIDCannotNameCalendar(t *testing.T) {
	ts := startServer(t)
	ts.setHook(func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.URL.Path, "/cal/") {
			return false
		}
		w.WriteHeader(http.StatusNoContent)
		return true
	})
	old := davcore.ResolveHome
	davcore.ResolveHome = func(_ context.Context, _ dav.Account, stored, _ string) (string, error) { return stored, nil }
	t.Cleanup(func() { davcore.ResolveHome = old })
	a := ts.account(testPass)
	a.ID = "contacts-home-at-root"
	a.ContactsHome = ts.URL + "/"
	t.Cleanup(func() { davcore.ForgetHomes(a.ID) })

	if err := Delete(ctx(), a, objID("/cal/ann/calendars/work/", "e.ics"), ""); err == nil {
		t.Fatal("deleted an event through the contact tools")
	}
	if d := ts.deleted(); len(d) != 0 {
		t.Fatalf("deletes sent: %q", d)
	}
}
