package calendar

import (
	"errors"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/teambition/rrule-go"
)

// Limits of reading calendar objects.
const (
	// MaxObjectBytes is the largest calendar object read or written.
	MaxObjectBytes = 1 << 20
	// MaxObjects is the most objects of one query answer looked at.
	MaxObjects = 5000
	// MaxInstances is the most instances of one recurring event returned
	// for one range.
	MaxInstances = 1000
	// maxSteps bounds the occurrences a recurrence rule may produce
	// before and within the range.
	maxSteps = 100000
	// maxPeriods bounds the rule periods (days, weeks …) between the
	// first occurrence and the end of the range.
	maxPeriods = 200000
	// maxDates bounds RDATE and EXDATE values per event.
	maxDates = 1000
)

var errNoStart = errors.New("the event has no start")

// times are where one event (or instance) lies.
type times struct {
	start, end time.Time // absolute; for all-day events midnight UTC of the dates
	allDay     bool
	zone       zone
	startWall  time.Time // DTSTART's wall clock (as UTC)
	dur        time.Duration
	days       int // all-day length in days
}

// value reads a DATE or DATE-TIME property: its wall clock (as UTC), its
// zone and whether it is a date.
func (zs *zones) value(p *ical.Prop) (w time.Time, z zone, date bool, ok bool) {
	if p == nil {
		return time.Time{}, z, false, false
	}
	v := strings.TrimSpace(p.Value)
	isDate := strings.EqualFold(p.Params.Get(ical.ParamValue), string(ical.ValueDate)) || len(v) == 8
	if isDate {
		t, err := time.ParseInLocation("20060102", v, time.UTC)
		if err != nil {
			return time.Time{}, z, false, false
		}
		return t, utcZone, true, true
	}
	if strings.HasSuffix(v, "Z") {
		t, err := time.ParseInLocation("20060102T150405Z", v, time.UTC)
		if err != nil {
			return time.Time{}, z, false, false
		}
		return t, utcZone, false, true
	}
	t, err := time.ParseInLocation("20060102T150405", v, time.UTC)
	if err != nil {
		return time.Time{}, z, false, false
	}
	return t, zs.get(p.Params.Get(ical.PropTimezoneID)), false, true
}

// abs reads a DATE or DATE-TIME property as an absolute time (dates as
// midnight UTC).
func (zs *zones) abs(p *ical.Prop) (time.Time, bool, bool) {
	w, z, date, ok := zs.value(p)
	if !ok {
		return time.Time{}, false, false
	}
	if date {
		return w, true, true
	}
	return z.at(w), false, true
}

// eventTimes reads DTSTART, DTEND or DURATION of an event.
func (zs *zones) eventTimes(c *ical.Component) (times, error) {
	w, z, date, ok := zs.value(c.Props.Get(ical.PropDateTimeStart))
	if !ok {
		return times{}, errNoStart
	}
	t := times{allDay: date, zone: z, startWall: w}
	if date {
		t.start = w
		t.days = 1
		if e, edate, ok := zs.abs(c.Props.Get(ical.PropDateTimeEnd)); ok && edate {
			if d := int(e.Sub(w).Hours() / 24); d > 0 {
				t.days = d
			}
		} else if p := c.Props.Get(ical.PropDuration); p != nil {
			if d, err := p.Duration(); err == nil && d >= 24*time.Hour {
				t.days = int(d.Hours() / 24)
			}
		}
		t.end = w.AddDate(0, 0, t.days)
		return t, nil
	}
	t.start = z.at(w)
	t.end = t.start
	if e, _, ok := zs.abs(c.Props.Get(ical.PropDateTimeEnd)); ok {
		t.end = e
	} else if p := c.Props.Get(ical.PropDuration); p != nil {
		if d, err := p.Duration(); err == nil {
			t.end = t.start.Add(d)
		}
	}
	if t.end.Before(t.start) {
		t.end = t.start
	}
	t.dur = t.end.Sub(t.start)
	return t, nil
}

// span is a query range.
type span struct{ start, end time.Time }

// overlaps tells whether an event lies in the range: all-day dates are
// taken in the range's time zone.
func (s span) overlaps(t times) bool {
	start, end := t.start, t.end
	if t.allDay {
		loc := s.start.Location()
		start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, loc)
		end = time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, loc)
	}
	if !start.Before(s.end) {
		return false
	}
	if end.Equal(start) {
		return !start.Before(s.start)
	}
	return end.After(s.start)
}

// instance is one event or occurrence found in an object.
type instance struct {
	comp       *ical.Component
	t          times
	recurrence time.Time // original start for an occurrence of a series
	rrule      string    // the series' rule
}

// expand finds the events and occurrences of an object in the range.
// stopped is set when a limit cut the result.
func expand(cal *ical.Calendar, s span) (out []instance, stopped bool) {
	defer func() {
		// Malformed data must never take the process down.
		if recover() != nil {
			stopped = true
		}
	}()
	zs := newZones(cal)
	masters := map[string]*ical.Component{}
	overrides := map[string][]*ical.Component{}
	var uids []string
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent {
			continue
		}
		uid, _ := c.Props.Text(ical.PropUID)
		if _, seen := masters[uid]; !seen && overrides[uid] == nil {
			uids = append(uids, uid)
		}
		if c.Props.Get(ical.PropRecurrenceID) != nil {
			overrides[uid] = append(overrides[uid], c)
		} else if masters[uid] == nil {
			masters[uid] = c
		}
	}
	for _, uid := range uids {
		m := masters[uid]
		if m == nil {
			// Only single occurrences (an invitation to one of them).
			for _, o := range overrides[uid] {
				if inst, ok := zs.override(o, s, ""); ok {
					out = append(out, inst)
				}
			}
			continue
		}
		insts, stop := zs.series(m, overrides[uid], s)
		out = append(out, insts...)
		stopped = stopped || stop
	}
	return out, stopped
}

// override reads an overridden occurrence when it lies in the range.
func (zs *zones) override(o *ical.Component, s span, rule string) (instance, bool) {
	t, err := zs.eventTimes(o)
	if err != nil || !s.overlaps(t) {
		return instance{}, false
	}
	rid, _, ok := zs.abs(o.Props.Get(ical.PropRecurrenceID))
	if !ok {
		return instance{}, false
	}
	return instance{comp: o, t: t, recurrence: rid.UTC(), rrule: rule}, true
}

func isRecurring(c *ical.Component) bool {
	return c.Props.Get(ical.PropRecurrenceRule) != nil || c.Props.Get(ical.PropRecurrenceDates) != nil
}

// series expands one event with its overridden occurrences.
func (zs *zones) series(m *ical.Component, ovs []*ical.Component, s span) (out []instance, stopped bool) {
	t, err := zs.eventTimes(m)
	if err != nil {
		return nil, false
	}
	rule := ""
	if p := m.Props.Get(ical.PropRecurrenceRule); p != nil {
		rule = p.Value
	}
	if !isRecurring(m) {
		if s.overlaps(t) {
			out = append(out, instance{comp: m, t: t})
		}
		return out, false
	}
	z := t.zone
	// Occurrences as wall clock of the start's zone.
	toWall := func(p ical.Prop) []time.Time {
		var ws []time.Time
		for i, v := range strings.Split(p.Value, ",") {
			if i >= maxDates {
				stopped = true
				break
			}
			if j := strings.IndexByte(v, '/'); j >= 0 { // PERIOD
				v = v[:j]
			}
			q := ical.Prop{Name: p.Name, Params: p.Params, Value: v}
			if strings.EqualFold(p.Params.Get(ical.ParamValue), "PERIOD") {
				q.Params = ical.Params{}
				for k, vs := range p.Params {
					if !strings.EqualFold(k, ical.ParamValue) {
						q.Params[k] = vs
					}
				}
			}
			w, wz, date, ok := zs.value(&q)
			switch {
			case !ok:
				continue
			case t.allDay && date:
				ws = append(ws, w)
			case t.allDay || date:
				// A date for a timed event or the other way round: the
				// date part.
				ws = append(ws, time.Date(w.Year(), w.Month(), w.Day(), t.startWall.Hour(), t.startWall.Minute(), t.startWall.Second(), 0, time.UTC))
			default:
				ws = append(ws, z.wallOf(wz.at(w)))
			}
		}
		return ws
	}
	key := func(w time.Time) time.Time {
		if t.allDay {
			return w
		}
		return z.at(w).UTC()
	}
	var set rrule.Set
	set.DTStart(t.startWall)
	set.RDate(t.startWall)
	endWall := z.wallOf(s.end)
	if t.allDay {
		endWall = time.Date(s.end.Year(), s.end.Month(), s.end.Day(), 0, 0, 0, 0, time.UTC)
	}
	endWall = endWall.Add(48 * time.Hour)
	if p := m.Props.Get(ical.PropRecurrenceRule); p != nil {
		if r, stop := buildRule(p.Value, t, z, endWall); r != nil {
			set.RRule(r)
		} else if stop {
			stopped = true
		}
	}
	for _, p := range m.Props.Values(ical.PropRecurrenceDates) {
		for _, w := range toWall(p) {
			set.RDate(w)
		}
	}
	for _, p := range m.Props.Values(ical.PropExceptionDates) {
		for _, w := range toWall(p) {
			set.ExDate(w)
		}
	}
	overridden := map[time.Time]bool{}
	for _, o := range ovs {
		if rid, _, ok := zs.abs(o.Props.Get(ical.PropRecurrenceID)); ok {
			overridden[rid.UTC()] = true
			if inst, ok := zs.override(o, s, rule); ok {
				out = append(out, inst)
			}
		}
	}
	next := set.Iterator()
	n := 0
	for steps := 0; ; steps++ {
		if steps >= maxSteps {
			stopped = true
			break
		}
		w, ok := next()
		if !ok || w.After(endWall) {
			break
		}
		k := key(w)
		if overridden[k] {
			continue
		}
		it := t
		if t.allDay {
			it.start = w
			it.end = w.AddDate(0, 0, t.days)
		} else {
			it.start = z.at(w)
			it.end = it.start.Add(t.dur)
		}
		if !s.overlaps(it) {
			if it.start.After(s.end) {
				break
			}
			continue
		}
		if n >= MaxInstances {
			stopped = true
			break
		}
		n++
		out = append(out, instance{comp: m, t: it, recurrence: k, rrule: rule})
	}
	return out, stopped
}

// buildRule makes the rule of a series, ending at endWall at the latest.
// stop tells that a rule was left out because it would take too long.
func buildRule(value string, t times, z zone, endWall time.Time) (r *rrule.RRule, stop bool) {
	opt, err := rrule.StrToROption(value)
	if err != nil {
		return nil, false
	}
	var unit time.Duration
	switch opt.Freq {
	case rrule.YEARLY:
		unit = 365 * 24 * time.Hour
	case rrule.MONTHLY:
		unit = 28 * 24 * time.Hour
	case rrule.WEEKLY:
		unit = 7 * 24 * time.Hour
	case rrule.DAILY:
		unit = 24 * time.Hour
	default:
		// Hourly and finer rules are not expanded: a rule that matches
		// nothing would iterate for very long.
		return nil, true
	}
	interval := max(opt.Interval, 1)
	if endWall.Sub(t.startWall)/unit/time.Duration(interval) > maxPeriods {
		return nil, true
	}
	if !opt.Until.IsZero() {
		if untilIsUTC(value) && !t.allDay {
			opt.Until = z.wallOf(opt.Until)
		}
		if t.allDay {
			opt.Until = time.Date(opt.Until.Year(), opt.Until.Month(), opt.Until.Day(), 0, 0, 0, 0, time.UTC)
		}
	}
	if opt.Until.IsZero() || opt.Until.After(endWall) {
		// Stops the rule after the range (when it matches anything); with
		// COUNT the occurrences before it stay the same.
		opt.Until = endWall
	}
	opt.Dtstart = t.startWall
	r, err = rrule.NewRRule(*opt)
	if err != nil {
		return nil, false
	}
	return r, false
}

func untilIsUTC(rule string) bool {
	for _, part := range strings.Split(strings.ToUpper(rule), ";") {
		if v, ok := strings.CutPrefix(part, "UNTIL="); ok {
			return strings.HasSuffix(v, "Z")
		}
	}
	return false
}

// toEvent turns an instance into an Event.
func toEvent(inst instance) Event {
	c := inst.comp
	e := Event{
		Start:       inst.t.start,
		End:         inst.t.end,
		AllDay:      inst.t.allDay,
		TimeZone:    inst.t.zone.label(),
		Title:       text(c, ical.PropSummary),
		Location:    text(c, ical.PropLocation),
		Description: text(c, ical.PropDescription),
		Recurrence:  inst.rrule,
	}
	if e.Recurrence == "" {
		if p := c.Props.Get(ical.PropRecurrenceRule); p != nil {
			e.Recurrence = p.Value
		}
	}
	if p := c.Props.Get(ical.PropOrganizer); p != nil {
		e.Organizer = calAddress(p.Value)
		if e.Organizer == "" {
			e.Organizer = p.Params.Get(ical.ParamCommonName)
		}
	}
	for _, p := range c.Props.Values(ical.PropAttendee) {
		st := strings.ToLower(p.Params.Get(ical.ParamParticipationStatus))
		if st == "" {
			st = "needs-action"
		}
		e.Attendees = append(e.Attendees, Attendee{
			Email:  calAddress(p.Value),
			Name:   p.Params.Get(ical.ParamCommonName),
			Status: st,
		})
	}
	return e
}

func text(c *ical.Component, name string) string {
	s, err := c.Props.Text(name)
	if err != nil {
		if p := c.Props.Get(name); p != nil {
			return p.Value
		}
	}
	return s
}

// calAddress is the address of a "mailto:" URI.
func calAddress(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 7 && strings.EqualFold(v[:7], "mailto:") {
		return v[7:]
	}
	return v
}

// sortEvents orders by start, then title.
func sortEvents(es []Event) {
	sort.SliceStable(es, func(i, j int) bool {
		if !es[i].Start.Equal(es[j].Start) {
			return es[i].Start.Before(es[j].Start)
		}
		return es[i].Title < es[j].Title
	})
}

// countWriter counts bytes and fails beyond a limit.
type countWriter struct{ n, limit int }

var errTooLarge = errors.New("too large")

func (w *countWriter) Write(p []byte) (int, error) {
	w.n += len(p)
	if w.n > w.limit {
		return 0, errTooLarge
	}
	return len(p), nil
}

// tooLarge tells whether cal encodes to more than MaxObjectBytes.
func tooLarge(cal *ical.Calendar) bool {
	return encodedSize(cal, MaxObjectBytes) > MaxObjectBytes
}

func encodedSize(cal *ical.Calendar, limit int) (n int) {
	defer func() {
		if recover() != nil {
			n = limit + 1
		}
	}()
	w := &countWriter{limit: limit}
	if err := ical.NewEncoder(w).Encode(cal); err != nil {
		if errors.Is(err, errTooLarge) {
			return limit + 1
		}
		// Not encodable as it is: count roughly by its properties.
		return roughSize(cal.Component)
	}
	return w.n
}

func roughSize(c *ical.Component) int {
	n := len(c.Name) + 20
	for _, ps := range c.Props {
		for _, p := range ps {
			n += len(p.Name) + len(p.Value) + 2
			for k, vs := range p.Params {
				n += len(k)
				for _, v := range vs {
					n += len(v) + 2
				}
			}
		}
	}
	for _, ch := range c.Children {
		n += roughSize(ch)
	}
	return n
}

var _ io.Writer = (*countWriter)(nil)
