package calendar

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/calendar/davcore"
	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/dav"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

// A weekly meeting in Europe/Berlin across the DST change of 29 March
// 2026, without 16 March and with 23 March moved to 11:00.
const weekly = `BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//test//EN
BEGIN:VEVENT
UID:weekly-1
DTSTAMP:20260101T000000Z
DTSTART;TZID=Europe/Berlin:20260302T090000
DTEND;TZID=Europe/Berlin:20260302T093000
RRULE:FREQ=WEEKLY;BYDAY=MO
EXDATE;TZID=Europe/Berlin:20260316T090000
SUMMARY:Standup
LOCATION:Room 1
X-CUSTOM-THING;X-P=1:keep me
BEGIN:VALARM
ACTION:DISPLAY
DESCRIPTION:Reminder
TRIGGER:-PT10M
END:VALARM
END:VEVENT
BEGIN:VEVENT
UID:weekly-1
DTSTAMP:20260101T000000Z
RECURRENCE-ID;TZID=Europe/Berlin:20260323T090000
DTSTART;TZID=Europe/Berlin:20260323T110000
DTEND;TZID=Europe/Berlin:20260323T113000
SUMMARY:Standup (moved)
END:VEVENT
END:VCALENDAR
`

const allDay = `BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//test//EN
BEGIN:VEVENT
UID:holiday-1
DTSTAMP:20260101T000000Z
DTSTART;VALUE=DATE:20260310
DTEND;VALUE=DATE:20260312
SUMMARY:Trip
DESCRIPTION:To the sea
END:VEVENT
END:VCALENDAR
`

// A zone only defined by its VTIMEZONE (not an IANA name).
const customZone = `BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//test//EN
BEGIN:VTIMEZONE
TZID:My Office Zone
BEGIN:STANDARD
DTSTART:19701025T030000
TZOFFSETFROM:+0200
TZOFFSETTO:+0100
RRULE:FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU
END:STANDARD
BEGIN:DAYLIGHT
DTSTART:19700329T020000
TZOFFSETFROM:+0100
TZOFFSETTO:+0200
RRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU
END:DAYLIGHT
END:VTIMEZONE
BEGIN:VEVENT
UID:custom-1
DTSTAMP:20260101T000000Z
DTSTART;TZID=My Office Zone:20260327T100000
DTEND;TZID=My Office Zone:20260327T110000
RRULE:FREQ=DAILY;COUNT=4
SUMMARY:Office hour
END:VEVENT
END:VCALENDAR
`

// Yearly all-day birthday with an RDATE and a UTC event.
const yearly = `BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//test//EN
BEGIN:VEVENT
UID:bday-1
DTSTAMP:20260101T000000Z
DTSTART;VALUE=DATE:20000320
RRULE:FREQ=YEARLY
SUMMARY:Birthday
END:VEVENT
END:VCALENDAR
`

const rdate = `BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//test//EN
BEGIN:VEVENT
UID:rdate-1
DTSTAMP:20260101T000000Z
DTSTART:20260305T150000Z
DURATION:PT2H
RDATE:20260312T150000Z,20260402T150000Z
SUMMARY:Review
END:VEVENT
END:VCALENDAR
`

func seed(t *testing.T, ts *testServer) {
	ts.b.add(t, work+"weekly.ics", weekly)
	ts.b.add(t, work+"allday.ics", allDay)
	ts.b.add(t, work+"custom.ics", customZone)
	ts.b.add(t, shared+"bday.ics", yearly)
	ts.b.add(t, work+"rdate.ics", rdate)
}

func TestCalendars(t *testing.T) {
	ts := startServer(t)
	cals, err := Calendars(ctx(), ts.account(testPass))
	if err != nil {
		t.Fatal(err)
	}
	if len(cals) != 2 {
		t.Fatalf("calendars %+v", cals)
	}
	w, s := cals[0], cals[1]
	if w.Name == "Shared" {
		w, s = s, w
	}
	if w.ID != calID(work) || w.Name != "Work" || w.Description != "Job" || w.Color != "#ff0000" || w.ReadOnly {
		t.Fatalf("work %+v", w)
	}
	if s.ID != calID(shared) || !s.ReadOnly {
		t.Fatalf("shared %+v", s)
	}
}

func TestSearchRecurrence(t *testing.T) {
	ts := startServer(t)
	seed(t, ts)
	a := ts.account(testPass)
	evs, stopped, err := Search(ctx(), a, Query{
		CalendarID: calID(work),
		Start:      mustTime(t, "2026-03-01T00:00:00Z"),
		End:        mustTime(t, "2026-04-07T00:00:00Z"),
		Text:       "STANDUP",
	})
	if err != nil || stopped {
		t.Fatal(err, stopped)
	}
	want := []string{
		"Standup 2026-03-02T08:00:00Z-2026-03-02T08:30:00Z false",
		"Standup 2026-03-09T08:00:00Z-2026-03-09T08:30:00Z false",
		// 16 March is excluded; 23 March was moved to 11:00.
		"Standup (moved) 2026-03-23T10:00:00Z-2026-03-23T10:30:00Z false",
		// After the change to summer time, 09:00 Berlin is 07:00 UTC.
		"Standup 2026-03-30T07:00:00Z-2026-03-30T07:30:00Z false",
		"Standup 2026-04-06T07:00:00Z-2026-04-06T07:30:00Z false",
	}
	if got := fmtEvents(evs); got != strings.Join(want, "\n")+"\n" {
		t.Fatalf("got\n%s", got)
	}
	e := evs[3]
	if e.TimeZone != "Europe/Berlin" || e.Start.Location().String() != "Europe/Berlin" || e.Start.Hour() != 9 {
		t.Fatalf("zone %+v", e)
	}
	if e.Recurrence != "FREQ=WEEKLY;BYDAY=MO" || e.Location != "Room 1" || e.ETag == "" || e.CalendarID != calID(work) {
		t.Fatalf("fields %+v", e)
	}
	if !strings.HasSuffix(e.ID, "#2026-03-30T07:00:00Z") || !strings.HasSuffix(evs[2].ID, "#2026-03-23T08:00:00Z") {
		t.Fatalf("ids %q %q", e.ID, evs[2].ID)
	}

	// Get an occurrence, the moved one, the series and a removed one.
	got, err := Get(ctx(), a, e.ID)
	if err != nil || !got.Start.Equal(e.Start) || got.Title != "Standup" || got.ETag != e.ETag {
		t.Fatalf("get occurrence %+v %v", got, err)
	}
	got, err = Get(ctx(), a, evs[2].ID)
	if err != nil || got.Title != "Standup (moved)" || got.Start.UTC().Hour() != 10 {
		t.Fatalf("get moved %+v %v", got, err)
	}
	got, err = Get(ctx(), a, objID(work, "weekly.ics"))
	if err != nil || got.Title != "Standup" || got.Start.UTC().Format(time.RFC3339) != "2026-03-02T08:00:00Z" || got.Recurrence == "" {
		t.Fatalf("get series %+v %v", got, err)
	}
	if _, err := Get(ctx(), a, objID(work, "weekly.ics")+"#2026-03-16T08:00:00Z"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("excluded = %v", err)
	}
}

func TestSearchAllDayZonesLimit(t *testing.T) {
	ts := startServer(t)
	seed(t, ts)
	a := ts.account(testPass)
	berlin, _ := time.LoadLocation("Europe/Berlin")
	// All calendars of the account; the range in Berlin time.
	evs, stopped, err := Search(ctx(), a, Query{
		Start: time.Date(2026, 3, 1, 0, 0, 0, 0, berlin),
		End:   time.Date(2026, 4, 3, 0, 0, 0, 0, berlin),
		Limit: 200,
	})
	if err != nil || stopped {
		t.Fatal(err, stopped)
	}
	byTitle := map[string][]Event{}
	for _, e := range evs {
		byTitle[e.Title] = append(byTitle[e.Title], e)
	}
	trip := byTitle["Trip"]
	if len(trip) != 1 || !trip[0].AllDay || trip[0].Start.Format("2006-01-02") != "2026-03-10" || trip[0].End.Format("2006-01-02") != "2026-03-12" || trip[0].Description != "To the sea" {
		t.Fatalf("trip %+v", trip)
	}
	if strings.Contains(trip[0].ID, "#") {
		t.Fatalf("single event with recurrence id %q", trip[0].ID)
	}
	bday := byTitle["Birthday"]
	if len(bday) != 1 || !bday[0].AllDay || bday[0].Start.Format("2006-01-02") != "2026-03-20" || !strings.HasSuffix(bday[0].ID, "#2026-03-20T00:00:00Z") {
		t.Fatalf("birthday %+v", bday)
	}
	// VTIMEZONE only: 27 and 28 March at +01:00, 29 and 30 at +02:00.
	office := byTitle["Office hour"]
	want := "Office hour 2026-03-27T09:00:00Z-2026-03-27T10:00:00Z false\n" +
		"Office hour 2026-03-28T09:00:00Z-2026-03-28T10:00:00Z false\n" +
		"Office hour 2026-03-29T08:00:00Z-2026-03-29T09:00:00Z false\n" +
		"Office hour 2026-03-30T08:00:00Z-2026-03-30T09:00:00Z false\n"
	if got := fmtEvents(office); got != want {
		t.Fatalf("office\n%s", got)
	}
	if office[0].TimeZone != "My Office Zone" {
		t.Fatalf("zone %q", office[0].TimeZone)
	}
	review := byTitle["Review"]
	if len(review) != 3 || review[1].Start.Format(time.RFC3339) != "2026-03-12T15:00:00Z" || review[2].End.Format(time.RFC3339) != "2026-04-02T17:00:00Z" {
		t.Fatalf("review %s", fmtEvents(review))
	}
	for i := 1; i < len(evs); i++ {
		if evs[i].Start.Before(evs[i-1].Start) {
			t.Fatalf("not sorted:\n%s", fmtEvents(evs))
		}
	}

	evs, stopped, err = Search(ctx(), a, Query{Start: time.Date(2026, 3, 1, 0, 0, 0, 0, berlin), End: time.Date(2026, 4, 3, 0, 0, 0, 0, berlin), Limit: 2})
	if err != nil || !stopped || len(evs) != 2 {
		t.Fatalf("limit %d %v %v", len(evs), stopped, err)
	}

	for _, q := range []Query{
		{Start: time.Now()},
		{Start: time.Now(), End: time.Now().Add(-time.Hour)},
		{Start: time.Now(), End: time.Now().Add(367 * 24 * time.Hour)},
		{Start: time.Now(), End: time.Now().Add(time.Hour), Limit: 201},
		{Start: time.Now(), End: time.Now().Add(time.Hour), CalendarID: "nonsense"},
	} {
		var ie *InvalidError
		if _, _, err := Search(ctx(), a, q); !errors.As(err, &ie) {
			t.Fatalf("%+v: %v", q, err)
		}
	}
	// Another account's calendar, or one outside the home.
	for _, id := range []string{davcore.FormatCollection("bob@example.org", work), calID("/other/")} {
		if _, _, err := Search(ctx(), a, Query{Start: time.Now(), End: time.Now().Add(time.Hour), CalendarID: id}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s: %v", id, err)
		}
	}
}

func TestCreateUpdateDelete(t *testing.T) {
	ts := startServer(t)
	seed(t, ts)
	a := ts.account(testPass)
	berlin, _ := time.LoadLocation("Europe/Berlin")
	id, etag, err := Create(ctx(), a, calID(work), EventInput{
		Title:       "Planning",
		Start:       time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC),
		End:         time.Date(2026, 10, 24, 11, 0, 0, 0, time.UTC),
		TimeZone:    "Europe/Berlin",
		Location:    "Room 2",
		Description: "Line one\nline two, with comma; and semicolon",
		Attendees:   []Attendee{{Email: "bob@example.org", Name: "Bob", Status: "accepted"}, {Email: "eve@example.org"}},
		Recurrence:  "RRULE:FREQ=DAILY;COUNT=3",
	})
	if err != nil {
		t.Fatal(err)
	}
	if etag == "" || !strings.HasPrefix(id, calID(work)+"/") {
		t.Fatalf("id %q etag %q", id, etag)
	}
	e, err := Get(ctx(), a, id)
	if err != nil {
		t.Fatal(err)
	}
	if e.Title != "Planning" || e.TimeZone != "Europe/Berlin" || e.Start.In(berlin).Hour() != 12 || e.End.Sub(e.Start) != time.Hour ||
		e.Description != "Line one\nline two, with comma; and semicolon" || e.Recurrence != "FREQ=DAILY;COUNT=3" ||
		e.Organizer != "Ann@Example.org" || len(e.Attendees) != 2 || e.Attendees[0] != (Attendee{Email: "bob@example.org", Name: "Bob", Status: "accepted"}) ||
		e.Attendees[1].Status != "needs-action" || e.ETag != etag {
		t.Fatalf("created %+v", e)
	}
	// The DST change on 25 October: the third day is still 12:00 Berlin.
	evs, _, err := Search(ctx(), a, Query{CalendarID: calID(work), Start: time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC), Text: "plan"})
	if err != nil || len(evs) != 3 || evs[2].Start.In(berlin).Hour() != 12 || evs[2].Start.UTC().Hour() != 11 {
		t.Fatalf("series %s %v", fmtEvents(evs), err)
	}
	stored := ts.b.get(strings.TrimPrefix(work, "") + objectName(t, id))
	if stored == nil || len(stored.data.Children) != 2 || stored.data.Children[0].Name != "VTIMEZONE" {
		t.Fatalf("stored %+v", stored)
	}
	if p := stored.data.Children[1].Props.Get("ATTENDEE"); p == nil || p.Params.Get("SCHEDULE-AGENT") != "CLIENT" {
		t.Fatalf("attendee %+v", p)
	}

	// All-day event.
	aid, _, err := Create(ctx(), a, calID(work), EventInput{Title: "Holiday", Start: time.Date(2026, 8, 3, 15, 0, 0, 0, berlin), AllDay: true})
	if err != nil {
		t.Fatal(err)
	}
	ae, err := Get(ctx(), a, aid)
	if err != nil || !ae.AllDay || ae.Start.Format("2006-01-02") != "2026-08-03" || ae.End.Format("2006-01-02") != "2026-08-04" {
		t.Fatalf("all-day %+v %v", ae, err)
	}

	// Bad input.
	for _, in := range []EventInput{
		{Title: "", Start: time.Now(), End: time.Now()},
		{Title: "x", Start: time.Now()},
		{Title: "x", Start: time.Now(), End: time.Now().Add(-time.Hour)},
		{Title: "x", Start: time.Now(), End: time.Now(), TimeZone: "Mars/Olympus"},
		{Title: "x", Start: time.Now(), End: time.Now(), Recurrence: "FREQ=SOMETIMES"},
		{Title: "x", Start: time.Now(), End: time.Now(), Attendees: []Attendee{{Email: "not an address"}}},
		{Title: "x", Start: time.Now(), End: time.Now(), Attendees: []Attendee{{Email: "a@b.org", Status: "maybe"}}},
	} {
		var ie *InvalidError
		if _, _, err := Create(ctx(), a, calID(work), in); !errors.As(err, &ie) {
			t.Fatalf("%+v: %v", in, err)
		}
	}
	if _, _, err := Create(ctx(), a, calID(shared), EventInput{Title: "x", Start: time.Now(), AllDay: true}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only = %v", err)
	}
	if _, _, err := Create(ctx(), a, calID(home+"nope/"), EventInput{Title: "x", Start: time.Now(), AllDay: true}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing calendar = %v", err)
	}

	// Update keeps what OwnBridge does not know.
	wid := objID(work, "weekly.ics")
	we, err := Get(ctx(), a, wid)
	if err != nil {
		t.Fatal(err)
	}
	title := "Daily standup"
	newStart := time.Date(2026, 3, 2, 9, 30, 0, 0, berlin)
	etag2, err := Update(ctx(), a, wid, we.ETag, EventPatch{Title: &title, Start: &newStart})
	if err != nil {
		t.Fatal(err)
	}
	if etag2 == we.ETag {
		t.Fatal("etag unchanged")
	}
	obj := ts.b.get(work + "weekly.ics")
	m := master(obj.data)
	if p := m.Props.Get("X-CUSTOM-THING"); p == nil || p.Value != "keep me" || p.Params.Get("X-P") != "1" {
		t.Fatalf("unknown property lost: %+v", m.Props)
	}
	// The time zone was added in front of the event and its override.
	if len(m.Children) != 1 || m.Children[0].Name != "VALARM" || len(obj.data.Children) != 3 || obj.data.Children[0].Name != "VTIMEZONE" {
		t.Fatalf("alarm or override lost")
	}
	if p := m.Props.Get("EXDATE"); p == nil {
		t.Fatal("exdate lost")
	}
	if p := m.Props.Get("SEQUENCE"); p == nil || p.Value != "1" {
		t.Fatalf("sequence %+v", p)
	}
	ue, err := Get(ctx(), a, wid)
	if err != nil || ue.Title != title || ue.Location != "Room 1" || ue.Start.In(berlin).Format("15:04") != "09:30" || ue.End.Sub(ue.Start) != 30*time.Minute || ue.TimeZone != "Europe/Berlin" {
		t.Fatalf("updated %+v %v", ue, err)
	}
	// The old etag is out of date now.
	if _, err := Update(ctx(), a, wid, we.ETag, EventPatch{Title: &title}); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflict = %v", err)
	}
	// A change between reading and writing: the server's 412.
	ts.b.onPut = func(path string) { ts.b.objs[path].etag = "changed" }
	if _, err := Update(ctx(), a, wid, etag2, EventPatch{Title: &title}); !errors.Is(err, ErrConflict) {
		t.Fatalf("server conflict = %v", err)
	}
	if _, err := Update(ctx(), a, wid, "changed", EventPatch{Title: &title}); err != nil {
		t.Fatalf("after server change: %v", err)
	}
	var ie *InvalidError
	if _, err := Update(ctx(), a, ue.ID+"#2026-03-30T07:30:00Z", "e1", EventPatch{Title: &title}); !errors.As(err, &ie) || !strings.Contains(err.Error(), "whole series") {
		t.Fatalf("occurrence = %v", err)
	}
	if _, err := Update(ctx(), a, wid, "", EventPatch{Title: &title}); !errors.As(err, &ie) {
		t.Fatalf("no etag = %v", err)
	}
	empty := ""
	cur, _ := Get(ctx(), a, wid)
	if _, err := Update(ctx(), a, wid, cur.ETag, EventPatch{Recurrence: &empty, Location: &empty}); err != nil {
		t.Fatal(err)
	}
	cur, _ = Get(ctx(), a, wid)
	if cur.Recurrence != "" || cur.Location != "" {
		t.Fatalf("cleared %+v", cur)
	}

	// Delete with etags.
	if err := Delete(ctx(), a, aid, "wrong"); !errors.Is(err, ErrConflict) {
		t.Fatalf("delete conflict = %v", err)
	}
	ae, _ = Get(ctx(), a, aid)
	if err := Delete(ctx(), a, aid, ae.ETag); err != nil {
		t.Fatal(err)
	}
	if _, err := Get(ctx(), a, aid); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted = %v", err)
	}
	if err := Delete(ctx(), a, aid, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete again = %v", err)
	}
	if err := Delete(ctx(), a, objID(shared, "bday.ics"), ""); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("delete read-only = %v", err)
	}
}

func objectName(t *testing.T, id string) string {
	t.Helper()
	oid, err := davcore.Parse(id, true)
	if err != nil {
		t.Fatal(err)
	}
	return oid.Object
}

func TestErrorsHideSecrets(t *testing.T) {
	ts := startServer(t)
	a := ts.account("wrong-" + testPass)
	_, err := Calendars(ctx(), a)
	if !errors.Is(err, ErrUnavailable) || remote.Code(err) != remote.CodeAuth {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), testPass) {
		t.Fatalf("password in %q", err)
	}
	// Unpinned self-signed certificate.
	a = ts.account(testPass)
	a.DAV = func(context.Context) (dav.Account, error) {
		return dav.Account{Guard: remotetest.Guard(), Username: testUser, Password: testPass}, nil
	}
	_, err = Calendars(ctx(), a)
	if !errors.Is(err, ErrUnavailable) || remote.Code(err) != remote.CodeCertUntrusted || strings.Contains(err.Error(), testPass) {
		t.Fatalf("cert err = %v", err)
	}
}

func TestDiscoveryCached(t *testing.T) {
	ts := startServer(t)
	calls := 0
	old := davcore.Discover
	davcore.Discover = func(_ context.Context, _ netguard.Policy, start, user, pass, pin string) (string, string, error) {
		calls++
		if start != "Ann@Example.org" || pass != testPass {
			t.Errorf("discover %q", start)
		}
		return ts.URL + home, "", nil
	}
	t.Cleanup(func() { davcore.Discover = old })
	a := ts.account(testPass)
	a.ID = "discover-me"
	a.CalendarHome = ""
	for range 2 {
		if cals, err := Calendars(ctx(), a); err != nil || len(cals) != 2 {
			t.Fatal(cals, err)
		}
	}
	if calls != 1 {
		t.Fatalf("%d discoveries", calls)
	}
	davcore.ForgetHomes(a.ID)
}

// An account address the connection test accepts (the server finds the
// home through the principal, as OwnMail's https://host/dav/) must lead
// the tools to the same calendars.
func TestStoredAccountAddressLeadsToHome(t *testing.T) {
	ts := startServer(t)
	seed(t, ts)
	for _, start := range []string{"/cal/ann/", "/cal/"} {
		a := ts.account(testPass)
		a.ID = "account-address" + start
		a.CalendarHome = ts.URL + start
		t.Cleanup(func() { davcore.ForgetHomes(a.ID) })
		res := dav.TestCalDAV(ctx(), remotetest.Guard(), a.CalendarHome, testUser, testPass, ts.cert.Fingerprint)
		if !res.OK {
			t.Fatalf("%s: connection test %+v", start, res)
		}
		cals, err := Calendars(ctx(), a)
		if err != nil || len(cals) != 2 {
			t.Fatalf("%s: calendars %+v, %v", start, cals, err)
		}
		evs, _, err := Search(ctx(), a, Query{CalendarID: calID(work), Start: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 4, 3, 0, 0, 0, 0, time.UTC)})
		if err != nil || len(evs) == 0 {
			t.Fatalf("%s: search %d events, %v", start, len(evs), err)
		}
	}
}
