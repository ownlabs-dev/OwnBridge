package calendar

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/mail"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
	"github.com/teambition/rrule-go"

	"github.com/ownlabs-dev/ownbridge/internal/calendar/davcore"
)

// Bounds of what may be written.
const (
	maxTitle       = 1000
	maxLocation    = 1000
	maxDescription = 100 << 10
	maxAttendees   = 100
	maxRule        = 500
)

const prodID = "-//OwnBridge//Calendar//EN"

// EventInput is a new event. For all-day events only the dates of Start
// and End count (End exclusive; zero or not after Start means one day).
// TimeZone is an IANA name; "" writes the times in UTC. Attendees are
// stored only: no invitations are sent.
type EventInput struct {
	Title       string
	Start, End  time.Time
	AllDay      bool
	TimeZone    string
	Location    string
	Description string
	Attendees   []Attendee
	Recurrence  string // RRULE, with or without "RRULE:"
}

// EventPatch changes the fields that are not nil.
type EventPatch struct {
	Title       *string
	Start, End  *time.Time
	AllDay      *bool
	TimeZone    *string
	Location    *string
	Description *string
	Attendees   *[]Attendee
	Recurrence  *string // "" removes the rule
}

// Create stores a new event in a calendar and returns its id and etag.
func Create(ctx context.Context, a Account, calendarID string, in EventInput) (id, etag string, err error) {
	s, c, err := open(ctx, a)
	if err != nil {
		return "", "", err
	}
	path, err := collection(ctx, s, c, calendarID)
	if err != nil {
		return "", "", err
	}
	tm, err := checkTimes(in.Start, in.End, in.AllDay, in.TimeZone)
	if err != nil {
		return "", "", err
	}
	if err := checkText(in.Title, in.Location, in.Description); err != nil {
		return "", "", err
	}
	if strings.TrimSpace(in.Title) == "" {
		return "", "", davcore.Invalid("the title is missing")
	}
	rule, err := checkRule(in.Recurrence)
	if err != nil {
		return "", "", err
	}
	if err := checkAttendees(in.Attendees); err != nil {
		return "", "", err
	}
	if info, err := c.FindCalendar(ctx, path); err != nil {
		return "", "", s.Classify(err, false)
	} else if info.ReadOnly {
		return "", "", ErrReadOnly
	}

	uid := newUID()
	now := time.Now().UTC()
	ev := ical.NewEvent()
	ev.Props.SetText(ical.PropUID, uid)
	ev.Props.SetDateTime(ical.PropDateTimeStamp, now)
	ev.Props.SetDateTime(ical.PropCreated, now)
	ev.Props.SetDateTime(ical.PropLastModified, now)
	ev.Props.SetText(ical.PropSummary, strings.TrimSpace(in.Title))
	if in.Location != "" {
		ev.Props.SetText(ical.PropLocation, in.Location)
	}
	if in.Description != "" {
		ev.Props.SetText(ical.PropDescription, in.Description)
	}
	setTimes(ev.Component, tm)
	if rule != "" {
		ev.Props.Set(ruleProp(rule))
	}
	setAttendees(ev.Component, in.Attendees, a.Address)

	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropProductID, prodID)
	cal.Props.SetText(ical.PropVersion, "2.0")
	if tm.loc != nil && tm.loc != time.UTC && !tm.allDay {
		cal.Children = append(cal.Children, buildVTimezone(tm.loc, tm.start))
	}
	cal.Children = append(cal.Children, ev.Component)

	oid := davcore.ID{Account: a.Address, Collection: path, Object: uid + ".ics"}
	etag, err = put(ctx, s, c, oid, cal, webdav.ConditionalMatch("*"), "")
	if err != nil {
		return "", "", err
	}
	return oid.String(), etag, nil
}

// Update changes an event series (or a single event) when its etag is
// still etag. Properties OwnBridge does not know stay as they are.
func Update(ctx context.Context, a Account, id, etag string, p EventPatch) (newEtag string, err error) {
	s, c, err := open(ctx, a)
	if err != nil {
		return "", err
	}
	oid, err := object(ctx, s, c, id)
	if err != nil {
		return "", err
	}
	if !oid.Recurrence.IsZero() {
		return "", davcore.Invalid("a single occurrence cannot be changed; change the whole series (use the id without the part after '#')")
	}
	if err := checkEtag(etag); err != nil {
		return "", err
	}
	cal, current, err := fetch(ctx, s, c, oid)
	if err != nil {
		return "", err
	}
	if current != "" && current != etag {
		return "", ErrConflict
	}
	m := master(cal)
	if m == nil {
		return "", ErrNotFound
	}
	if err := applyPatch(cal, m, p, a.Address); err != nil {
		return "", err
	}
	return put(ctx, s, c, oid, cal, "", etag)
}

// Delete removes an event (the whole series). With an etag it is removed
// only while it is unchanged. The object is read first and must be an
// event; the delete is conditional on the etag read (never a blind
// delete of whatever is at the address).
func Delete(ctx context.Context, a Account, id, etag string) error {
	s, c, err := open(ctx, a)
	if err != nil {
		return err
	}
	oid, err := object(ctx, s, c, id)
	if err != nil {
		return err
	}
	if !oid.Recurrence.IsZero() {
		return davcore.Invalid("a single occurrence cannot be deleted; delete the whole series (use the id without the part after '#')")
	}
	if etag != "" {
		if err := checkEtag(etag); err != nil {
			return err
		}
	}
	_, current, err := fetch(ctx, s, c, oid)
	if err != nil {
		return err
	}
	if etag != "" && current != "" && current != etag {
		return ErrConflict
	}
	match := etag
	if match == "" {
		match = current
	}
	if match == "" {
		return davcore.Invalid("the server names no version of this event, so it cannot be deleted safely")
	}
	opts := &webdav.RemoveAllOptions{IfMatch: webdav.ConditionalMatch(strconv.Quote(match))}
	if err := c.RemoveAll(ctx, oid.Path(), opts); err != nil {
		return s.Classify(err, true)
	}
	return nil
}

func checkEtag(etag string) error {
	if etag == "" || len(etag) > 1024 || strings.ContainsAny(etag, "\"\r\n\x00") {
		return davcore.Invalid("the etag is missing or not valid; read the event again")
	}
	return nil
}

// put writes an object with If-None-Match (create) or If-Match (update)
// and returns its new etag.
func put(ctx context.Context, s *davcore.Session, c *caldav.Client, oid davcore.ID, cal *ical.Calendar, noneMatch webdav.ConditionalMatch, etag string) (string, error) {
	if encodedSize(cal, MaxObjectBytes) > MaxObjectBytes {
		return "", davcore.Invalid("the event would be larger than %d bytes", MaxObjectBytes)
	}
	opts := &caldav.PutCalendarObjectOptions{IfNoneMatch: noneMatch}
	if etag != "" {
		opts.IfMatch = webdav.ConditionalMatch(strconv.Quote(etag))
	}
	co, err := c.PutCalendarObject(ctx, oid.Path(), cal, opts)
	if err != nil {
		if strings.HasPrefix(err.Error(), "ical: failed to encode") {
			return "", davcore.Invalid("the stored event is not valid and cannot be written back")
		}
		return "", s.Classify(err, true)
	}
	if co.ETag != "" {
		return co.ETag, nil
	}
	// Servers that change what they store send no etag: read it.
	got, err := c.GetCalendarObject(ctx, oid.Path())
	if err != nil {
		return "", s.Classify(err, false)
	}
	return got.ETag, nil
}

func newUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// eventTimes are checked times to write.
type eventTimes struct {
	start, end time.Time
	allDay     bool
	loc        *time.Location // nil for all-day
}

func checkTimes(start, end time.Time, allDay bool, tz string) (eventTimes, error) {
	if start.IsZero() {
		return eventTimes{}, davcore.Invalid("the start is missing")
	}
	if start.Year() < 1900 || start.Year() > 2200 || (!end.IsZero() && (end.Year() < 1900 || end.Year() > 2200)) {
		return eventTimes{}, davcore.Invalid("the dates must lie between 1900 and 2200")
	}
	if allDay {
		sd := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
		ed := sd.AddDate(0, 0, 1)
		if !end.IsZero() {
			if d := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, time.UTC); d.After(sd) {
				ed = d
			}
		}
		return eventTimes{start: sd, end: ed, allDay: true}, nil
	}
	if end.IsZero() {
		return eventTimes{}, davcore.Invalid("the end is missing (or make it an all-day event)")
	}
	if end.Before(start) {
		return eventTimes{}, davcore.Invalid("the end must not be before the start")
	}
	loc := time.UTC
	if tz != "" {
		loc = ianaLocation(tz)
		if loc == nil || len(tz) > 100 {
			return eventTimes{}, davcore.Invalid("the time zone %q is not known; use a name like Europe/Berlin", truncate(tz, 100))
		}
	}
	return eventTimes{start: start.In(loc), end: end.In(loc), loc: loc}, nil
}

func setTimes(c *ical.Component, t eventTimes) {
	c.Props.Del(ical.PropDuration)
	if t.allDay {
		for name, v := range map[string]time.Time{ical.PropDateTimeStart: t.start, ical.PropDateTimeEnd: t.end} {
			p := ical.NewProp(name)
			p.SetDate(v)
			c.Props.Set(p)
		}
		return
	}
	for name, v := range map[string]time.Time{ical.PropDateTimeStart: t.start, ical.PropDateTimeEnd: t.end} {
		p := ical.NewProp(name)
		if t.loc == nil || t.loc == time.UTC {
			p.Value = v.UTC().Format("20060102T150405Z")
		} else {
			p.Params.Set(ical.PropTimezoneID, t.loc.String())
			p.Value = v.In(t.loc).Format("20060102T150405")
		}
		c.Props.Set(p)
	}
}

func checkText(title, location, description string) error {
	for _, f := range []struct {
		name, v string
		max     int
	}{{"title", title, maxTitle}, {"location", location, maxLocation}, {"description", description, maxDescription}} {
		if len(f.v) > f.max {
			return davcore.Invalid("the %s is longer than %d bytes", f.name, f.max)
		}
		if !utf8.ValidString(f.v) || strings.ContainsRune(f.v, 0) {
			return davcore.Invalid("the %s is not valid text", f.name)
		}
	}
	return nil
}

// checkRule normalises an RRULE ("" stays "").
func checkRule(r string) (string, error) {
	r = strings.TrimSpace(r)
	if r == "" {
		return "", nil
	}
	if len(r) > 7 && strings.EqualFold(r[:6], "RRULE:") {
		r = r[6:]
	}
	r = strings.ToUpper(r)
	if len(r) > maxRule || strings.ContainsAny(r, "\r\n\x00 ") {
		return "", davcore.Invalid("the recurrence is not a valid RRULE")
	}
	opt, err := rrule.StrToROption(r)
	if err != nil || !opt.Dtstart.IsZero() {
		return "", davcore.Invalid("the recurrence is not a valid RRULE (like FREQ=WEEKLY;BYDAY=MO)")
	}
	if _, err := rrule.NewRRule(*opt); err != nil {
		return "", davcore.Invalid("the recurrence is not a valid RRULE (like FREQ=WEEKLY;BYDAY=MO)")
	}
	return r, nil
}

func ruleProp(r string) *ical.Prop {
	p := ical.NewProp(ical.PropRecurrenceRule)
	p.Value = r
	return p
}

var statuses = map[string]bool{"needs-action": true, "accepted": true, "declined": true, "tentative": true, "delegated": true}

func checkAttendees(as []Attendee) error {
	if len(as) > maxAttendees {
		return davcore.Invalid("at most %d attendees", maxAttendees)
	}
	for _, at := range as {
		addr, err := mail.ParseAddress(at.Email)
		if err != nil || addr.Address != at.Email || len(at.Email) > 254 {
			return davcore.Invalid("%q is not an email address", truncate(at.Email, 100))
		}
		if len(at.Name) > 200 || !utf8.ValidString(at.Name) || strings.IndexFunc(at.Name, unicode.IsControl) >= 0 || strings.ContainsRune(at.Name, '"') {
			return davcore.Invalid("the name of %s is not valid", at.Email)
		}
		if at.Status != "" && !statuses[strings.ToLower(at.Status)] {
			return davcore.Invalid("the status of %s must be one of needs-action, accepted, declined, tentative, delegated", at.Email)
		}
	}
	return nil
}

// setAttendees replaces the attendees. SCHEDULE-AGENT=CLIENT asks servers
// with scheduling (RFC 6638) not to send invitations themselves.
func setAttendees(c *ical.Component, as []Attendee, organizer string) {
	c.Props.Del(ical.PropAttendee)
	if len(as) == 0 {
		return
	}
	if c.Props.Get(ical.PropOrganizer) == nil && organizer != "" {
		p := ical.NewProp(ical.PropOrganizer)
		p.Value = "mailto:" + organizer
		p.Params.Set("SCHEDULE-AGENT", "CLIENT")
		c.Props.Set(p)
	}
	for _, at := range as {
		p := ical.NewProp(ical.PropAttendee)
		p.Value = "mailto:" + at.Email
		if at.Name != "" {
			p.Params.Set(ical.ParamCommonName, at.Name)
		}
		st := strings.ToUpper(at.Status)
		if st == "" {
			st = "NEEDS-ACTION"
		}
		p.Params.Set(ical.ParamParticipationStatus, st)
		p.Params.Set("SCHEDULE-AGENT", "CLIENT")
		c.Props.Add(p)
	}
}

// applyPatch changes the series m of cal.
func applyPatch(cal *ical.Calendar, m *ical.Component, p EventPatch, address string) error {
	title, location, description := text(m, ical.PropSummary), text(m, ical.PropLocation), text(m, ical.PropDescription)
	if p.Title != nil {
		title = strings.TrimSpace(*p.Title)
		if title == "" {
			return davcore.Invalid("the title must not be empty")
		}
	}
	if p.Location != nil {
		location = *p.Location
	}
	if p.Description != nil {
		description = *p.Description
	}
	if err := checkText(title, location, description); err != nil {
		return err
	}
	if p.Attendees != nil {
		if err := checkAttendees(*p.Attendees); err != nil {
			return err
		}
	}
	var rule string
	if p.Recurrence != nil {
		r, err := checkRule(*p.Recurrence)
		if err != nil {
			return err
		}
		rule = r
	}
	if p.Start != nil || p.End != nil || p.AllDay != nil || p.TimeZone != nil {
		zs := newZones(cal)
		cur, err := zs.eventTimes(m)
		if err != nil {
			return davcore.Invalid("the stored event has no valid start")
		}
		allDay := cur.allDay
		if p.AllDay != nil {
			allDay = *p.AllDay
		}
		tz := ""
		if cur.zone.loc != nil && cur.zone.loc != time.UTC {
			tz = cur.zone.loc.String()
		}
		if p.TimeZone != nil {
			tz = *p.TimeZone
		}
		start, end := cur.start, cur.end
		if allDay != cur.allDay && p.End == nil {
			end = time.Time{} // one day, or the end must be given
		}
		if p.Start != nil {
			start = *p.Start
			if p.End == nil && !end.IsZero() {
				if allDay {
					end = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, cur.days)
				} else {
					end = start.Add(cur.dur)
				}
			}
		}
		if p.End != nil {
			end = *p.End
		}
		if !allDay && cur.allDay && p.End == nil {
			end = start.Add(time.Hour)
		}
		tm, err := checkTimes(start, end, allDay, tz)
		if err != nil {
			return err
		}
		setTimes(m, tm)
		if tm.loc != nil && tm.loc != time.UTC && !hasTimezone(cal, tm.loc.String()) {
			cal.Children = append([]*ical.Component{buildVTimezone(tm.loc, tm.start)}, cal.Children...)
		}
	}
	setOrDel(m, ical.PropSummary, title)
	setOrDel(m, ical.PropLocation, location)
	setOrDel(m, ical.PropDescription, description)
	if p.Attendees != nil {
		setAttendees(m, *p.Attendees, address)
	}
	if p.Recurrence != nil {
		if rule == "" {
			m.Props.Del(ical.PropRecurrenceRule)
		} else {
			m.Props.Set(ruleProp(rule))
		}
	}
	now := time.Now().UTC()
	m.Props.SetDateTime(ical.PropDateTimeStamp, now)
	m.Props.SetDateTime(ical.PropLastModified, now)
	seq := 0
	if sp := m.Props.Get(ical.PropSequence); sp != nil {
		if n, err := sp.Int(); err == nil && n >= 0 && n < 1<<30 {
			seq = n
		}
	}
	sq := ical.NewProp(ical.PropSequence)
	sq.Value = strconv.Itoa(seq + 1)
	m.Props.Set(sq)
	return nil
}

func hasTimezone(cal *ical.Calendar, tzid string) bool {
	for _, c := range cal.Children {
		if c.Name == ical.CompTimezone {
			if id, _ := c.Props.Text(ical.PropTimezoneID); id == tzid {
				return true
			}
		}
	}
	return false
}

func setOrDel(c *ical.Component, name, v string) {
	if v == "" {
		c.Props.Del(name)
		return
	}
	if old := c.Props.Get(name); old != nil {
		if cur, err := old.Text(); err == nil && cur == v {
			return // unchanged: keep its parameters
		}
	}
	c.Props.SetText(name, v)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
