// Package calendar has the calendar operations of OwnBridge over CalDAV:
// listing calendars, searching events in a range (with recurring events
// expanded), reading, creating, changing and deleting events. It checks
// no rights: the caller (internal/control) decides what an actor may do.
//
// Everything from the server is untrusted: objects larger than
// MaxObjectBytes are skipped, at most MaxObjects objects of one answer
// are looked at and a recurring event yields at most MaxInstances
// occurrences per range. Malformed data never panics.
package calendar

import (
	"context"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav/caldav"

	"github.com/ownlabs-dev/ownbridge/internal/calendar/davcore"
)

// Account is the account the operations work on.
type Account = davcore.Account

// InvalidError is input that cannot be used.
type InvalidError = davcore.InvalidError

// UnavailableError is a failed connection or unexpected answer; it is
// ErrUnavailable and keeps the remote error code.
type UnavailableError = davcore.UnavailableError

// Errors.
var (
	ErrNotFound    = davcore.ErrNotFound
	ErrConflict    = davcore.ErrConflict // 412 or etag mismatch: read it again
	ErrReadOnly    = davcore.ErrReadOnly
	ErrUnavailable = davcore.ErrUnavailable
)

// Limits of a search.
const (
	MaxRange     = 366 * 24 * time.Hour
	DefaultLimit = 50
	MaxLimit     = 200
)

// Calendar is one calendar of an account.
type Calendar struct {
	ID          string
	Name        string
	Description string
	Color       string
	ReadOnly    bool
}

// Attendee is a participant of an event. Status is lowercase:
// "needs-action", "accepted", "declined", "tentative", "delegated".
type Attendee struct {
	Email  string
	Name   string
	Status string
}

// Event is an event or one occurrence of a recurring event.
//
// For timed events Start and End are absolute times in the event's zone
// (an IANA location, or a fixed offset named after the TZID). For
// all-day events they are midnight UTC of the first day and of the day
// after the last one (End is exclusive).
type Event struct {
	ID          string
	CalendarID  string
	Title       string
	Start, End  time.Time
	AllDay      bool
	TimeZone    string // IANA name or the TZID as written; "" for UTC
	Location    string
	Description string
	Organizer   string
	Attendees   []Attendee
	Recurrence  string // RRULE of the series
	ETag        string
}

// Query is a search in a time range.
type Query struct {
	CalendarID string // "" for all calendars of the account
	Start, End time.Time
	Text       string // in title, location or description; case-insensitive
	Limit      int    // ≤ MaxLimit; 0 means DefaultLimit
}

func open(ctx context.Context, a Account) (*davcore.Session, *caldav.Client, error) {
	s, err := davcore.Open(ctx, a, davcore.Calendars)
	if err != nil {
		return nil, nil, err
	}
	c, err := s.DAV.CalDAV(s.Endpoint())
	if err != nil {
		return nil, nil, s.Classify(err, false)
	}
	return s, c, nil
}

func supportsEvents(c caldav.Calendar) bool {
	if len(c.SupportedComponentSet) == 0 {
		return true
	}
	for _, n := range c.SupportedComponentSet {
		if strings.EqualFold(n, ical.CompEvent) {
			return true
		}
	}
	return false
}

// Calendars lists the account's calendars that hold events.
func Calendars(ctx context.Context, a Account) ([]Calendar, error) {
	s, c, err := open(ctx, a)
	if err != nil {
		return nil, err
	}
	return listCalendars(ctx, s, c)
}

// eventCalendars are the calendars in the home that hold events. They
// are remembered as the collections ids may name.
func eventCalendars(ctx context.Context, s *davcore.Session, c *caldav.Client) ([]caldav.Calendar, error) {
	cals, err := c.FindCalendars(ctx, s.HomePath)
	if err != nil && cals == nil {
		return nil, s.Classify(err, false)
	}
	out := []caldav.Calendar{}
	paths := []string{}
	for _, cal := range cals {
		if !supportsEvents(cal) || !davcore.ValidCollection(cal.Path) || !s.Owns(cal.Path) {
			continue
		}
		out = append(out, cal)
		paths = append(paths, cal.Path)
	}
	s.Remember(paths)
	return out, nil
}

func listCalendars(ctx context.Context, s *davcore.Session, c *caldav.Client) ([]Calendar, error) {
	cals, err := eventCalendars(ctx, s, c)
	if err != nil {
		return nil, err
	}
	out := []Calendar{}
	for _, cal := range cals {
		out = append(out, Calendar{
			ID:          davcore.FormatCollection(s.Account.Address, cal.Path),
			Name:        cal.Name,
			Description: cal.Description,
			Color:       cal.Color,
			ReadOnly:    cal.ReadOnly,
		})
	}
	return out, nil
}

// isCalendar tells whether path is a calendar of the session's account
// that holds events, as the server lists it. A home may be "/" or a base
// shared with address books (Nextcloud's /remote.php/dav/): an id naming
// an address book, the home or any other collection is refused.
func isCalendar(ctx context.Context, s *davcore.Session, c *caldav.Client, path string) error {
	ok, err := s.Listed(ctx, path, func(ctx context.Context) ([]string, error) {
		cals, err := eventCalendars(ctx, s, c)
		paths := make([]string, 0, len(cals))
		for _, cal := range cals {
			paths = append(paths, cal.Path)
		}
		return paths, err
	})
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

// collection reads a calendar id of the session's account.
func collection(ctx context.Context, s *davcore.Session, c *caldav.Client, id string) (string, error) {
	acct, path, err := davcore.ParseCollection(id)
	if err != nil {
		return "", err
	}
	if !davcore.SameAccount(acct, s.Account.Address) {
		return "", ErrNotFound
	}
	if err := isCalendar(ctx, s, c, path); err != nil {
		return "", err
	}
	return path, nil
}

// object reads an event id of the session's account. The name is one
// path segment (Parse checks it) in a calendar of the account.
func object(ctx context.Context, s *davcore.Session, c *caldav.Client, id string) (davcore.ID, error) {
	oid, err := davcore.Parse(id, true)
	if err != nil {
		return davcore.ID{}, err
	}
	if !davcore.SameAccount(oid.Account, s.Account.Address) {
		return davcore.ID{}, ErrNotFound
	}
	if err := isCalendar(ctx, s, c, oid.Collection); err != nil {
		return davcore.ID{}, err
	}
	return oid, nil
}

// Search finds the events in [q.Start, q.End), recurring events expanded
// to their occurrences, sorted by start. stopped tells that a limit cut
// the result (q.Limit, MaxObjects or MaxInstances).
func Search(ctx context.Context, a Account, q Query) (events []Event, stopped bool, err error) {
	if q.Start.IsZero() || q.End.IsZero() {
		return nil, false, davcore.Invalid("start and end are required")
	}
	if !q.End.After(q.Start) {
		return nil, false, davcore.Invalid("end must be after start")
	}
	if q.End.Sub(q.Start) > MaxRange {
		return nil, false, davcore.Invalid("the range may span at most 366 days")
	}
	if q.Limit < 0 || q.Limit > MaxLimit {
		return nil, false, davcore.Invalid("limit must be between 1 and %d", MaxLimit)
	}
	limit := q.Limit
	if limit == 0 {
		limit = DefaultLimit
	}
	s, c, err := open(ctx, a)
	if err != nil {
		return nil, false, err
	}
	var paths []string
	if q.CalendarID != "" {
		p, err := collection(ctx, s, c, q.CalendarID)
		if err != nil {
			return nil, false, err
		}
		paths = []string{p}
	} else {
		cals, err := listCalendars(ctx, s, c)
		if err != nil {
			return nil, false, err
		}
		for _, cal := range cals {
			_, p, _ := davcore.ParseCollection(cal.ID)
			paths = append(paths, p)
		}
	}
	text := strings.ToLower(strings.TrimSpace(q.Text))
	sp := span{start: q.Start, end: q.End}
	events = []Event{}
	for _, path := range paths {
		objs, err := c.QueryCalendar(ctx, path, &caldav.CalendarQuery{
			CompFilter: caldav.CompFilter{
				Name: ical.CompCalendar,
				// A day more on both sides: servers place all-day and
				// floating events in their own zone; the exact range is
				// checked here.
				Comps: []caldav.CompFilter{{Name: ical.CompEvent, Start: q.Start.UTC().Add(-24 * time.Hour), End: q.End.UTC().Add(24 * time.Hour)}},
			},
		})
		// A list with an error: objects that could not be read are left out.
		if err != nil && objs == nil {
			return nil, false, s.Classify(err, false)
		}
		if len(objs) > MaxObjects {
			objs, stopped = objs[:MaxObjects], true
		}
		for _, o := range objs {
			if o.Data == nil || o.Data.Component == nil || tooLarge(o.Data) {
				continue
			}
			_, name, ok := davcore.SplitPath(o.Path)
			if !ok {
				continue
			}
			insts, stop := expand(o.Data, sp)
			stopped = stopped || stop
			for _, inst := range insts {
				e := toEvent(inst)
				if text != "" && !matches(e, text) {
					continue
				}
				oid := davcore.ID{Account: s.Account.Address, Collection: path, Object: name, Recurrence: inst.recurrence}
				e.ID = oid.String()
				e.CalendarID = oid.CollectionID()
				e.ETag = o.ETag
				events = append(events, e)
			}
		}
	}
	sortEvents(events)
	if len(events) > limit {
		events, stopped = events[:limit], true
	}
	return events, stopped, nil
}

func matches(e Event, text string) bool {
	for _, s := range []string{e.Title, e.Location, e.Description} {
		if strings.Contains(strings.ToLower(s), text) {
			return true
		}
	}
	return false
}

// fetch reads an event object; etag is its current etag. Anything that
// is not an iCalendar object with an event is ErrNotFound.
func fetch(ctx context.Context, s *davcore.Session, c *caldav.Client, oid davcore.ID) (*ical.Calendar, string, error) {
	co, err := c.GetCalendarObject(ctx, oid.Path())
	if err != nil {
		// Something else than iCalendar (a contact, a collection's page).
		if strings.HasPrefix(err.Error(), "caldav: expected Content-Type") {
			return nil, "", ErrNotFound
		}
		return nil, "", s.Classify(err, false)
	}
	if co.Data == nil || co.Data.Component == nil {
		return nil, "", ErrNotFound
	}
	if co.ContentLength > MaxObjectBytes || tooLarge(co.Data) {
		return nil, "", davcore.Invalid("the event is larger than %d bytes", MaxObjectBytes)
	}
	// Only an iCalendar object with an event is one: never a task, a
	// contact or anything else at that address.
	if !strings.EqualFold(co.Data.Name, ical.CompCalendar) || master(co.Data) == nil {
		return nil, "", ErrNotFound
	}
	return co.Data, co.ETag, nil
}

// Get reads one event, or one occurrence for an id with a recurrence id.
func Get(ctx context.Context, a Account, id string) (Event, error) {
	s, c, err := open(ctx, a)
	if err != nil {
		return Event{}, err
	}
	oid, err := object(ctx, s, c, id)
	if err != nil {
		return Event{}, err
	}
	cal, etag, err := fetch(ctx, s, c, oid)
	if err != nil {
		return Event{}, err
	}
	inst, ok := find(cal, oid.Recurrence)
	if !ok {
		return Event{}, ErrNotFound
	}
	e := toEvent(inst)
	e.ID = oid.String()
	e.CalendarID = oid.CollectionID()
	e.ETag = etag
	return e, nil
}

// find returns the series (rid zero) or one of its occurrences.
func find(cal *ical.Calendar, rid time.Time) (inst instance, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	zs := newZones(cal)
	if rid.IsZero() {
		m := master(cal)
		if m == nil {
			return instance{}, false
		}
		t, err := zs.eventTimes(m)
		if err != nil {
			return instance{}, false
		}
		return instance{comp: m, t: t}, true
	}
	// An occurrence starts at its recurrence id unless it was moved:
	// look in a short range there, then at the overridden ones.
	insts, _ := expand(cal, span{start: rid, end: rid.Add(time.Second)})
	for _, in := range insts {
		if in.recurrence.Equal(rid) {
			return in, true
		}
	}
	m := master(cal)
	rule := ""
	if m != nil {
		if p := m.Props.Get(ical.PropRecurrenceRule); p != nil {
			rule = p.Value
		}
	}
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent || c.Props.Get(ical.PropRecurrenceID) == nil {
			continue
		}
		r, _, ok := zs.abs(c.Props.Get(ical.PropRecurrenceID))
		if !ok || !r.Equal(rid) {
			continue
		}
		t, err := zs.eventTimes(c)
		if err != nil {
			return instance{}, false
		}
		return instance{comp: c, t: t, recurrence: rid, rrule: rule}, true
	}
	return instance{}, false
}

// master is the event of an object that is not an overridden occurrence
// (else the first event).
func master(cal *ical.Calendar) *ical.Component {
	var first *ical.Component
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent {
			continue
		}
		if c.Props.Get(ical.PropRecurrenceID) == nil {
			return c
		}
		if first == nil {
			first = c
		}
	}
	return first
}
