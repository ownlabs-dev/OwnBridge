package calendar

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // time zones also where the system has none (containers)

	"github.com/emersion/go-ical"
	"github.com/teambition/rrule-go"
)

// Bounds of what a VTIMEZONE may make OwnBridge compute.
const (
	maxObservances = 64
	maxTZDates     = 512
)

// zone is the time zone of a date-time value: an IANA location, the
// rules of a VTIMEZONE, or UTC. Wall-clock times are carried as UTC
// times with the same fields (so recurrence rules expand without DST
// surprises) and turned into absolute times at the end.
type zone struct {
	name string         // TZID as written ("" for UTC and floating times)
	loc  *time.Location // IANA or UTC; nil when vtz is set
	vtz  *vtimezone
}

var utcZone = zone{loc: time.UTC}

// wallOf turns an absolute time into the zone's wall clock (as UTC).
func (z zone) wallOf(t time.Time) time.Time {
	if z.vtz != nil {
		return z.vtz.wallOf(t)
	}
	w := t.In(z.loc)
	return time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), w.Nanosecond(), time.UTC)
}

// at turns a wall-clock time (as UTC) into an absolute time, in a
// location that shows the zone.
func (z zone) at(w time.Time) time.Time {
	if z.vtz != nil {
		off := z.vtz.offsetAt(w)
		return time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), w.Nanosecond(), time.FixedZone(z.name, off))
	}
	return time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), w.Nanosecond(), z.loc)
}

// label is the zone's name for people: the IANA name when known.
func (z zone) label() string {
	if z.loc != nil && z.loc != time.UTC {
		return z.loc.String()
	}
	if z.vtz != nil {
		return z.name
	}
	return ""
}

// zones resolves TZIDs of one calendar object.
type zones struct {
	defs  map[string]*ical.Component
	cache map[string]zone
}

func newZones(cal *ical.Calendar) *zones {
	zs := &zones{defs: map[string]*ical.Component{}, cache: map[string]zone{}}
	if cal == nil || cal.Component == nil {
		return zs
	}
	for _, c := range cal.Children {
		if c.Name == ical.CompTimezone {
			if id, err := c.Props.Text(ical.PropTimezoneID); err == nil && id != "" {
				zs.defs[id] = c
			}
		}
	}
	return zs
}

// get resolves a TZID: an IANA name (also at the end of a longer id such
// as "/mozilla.org/20070129_1/Europe/Berlin", or a common Windows name),
// else the object's VTIMEZONE, else UTC.
func (zs *zones) get(tzid string) zone {
	if tzid == "" {
		return utcZone
	}
	if z, ok := zs.cache[tzid]; ok {
		return z
	}
	z := utcZone
	if loc := ianaLocation(tzid); loc != nil {
		z = zone{name: tzid, loc: loc}
	} else if def := zs.defs[tzid]; def != nil {
		if v := parseVTimezone(def); v != nil {
			z = zone{name: tzid, vtz: v}
		}
	}
	zs.cache[tzid] = z
	return z
}

// ianaLocation finds the IANA zone a TZID names, or nil.
func ianaLocation(tzid string) *time.Location {
	tzid = strings.TrimSpace(tzid)
	if tzid == "" || len(tzid) > 200 || strings.ContainsAny(tzid, "\\\x00") || strings.Contains(tzid, "..") {
		return nil
	}
	if strings.EqualFold(tzid, "UTC") || strings.EqualFold(tzid, "GMT") || tzid == "Z" || strings.EqualFold(tzid, "Etc/UTC") {
		return time.UTC
	}
	if name, ok := windowsZones[tzid]; ok {
		tzid = name
	}
	parts := strings.Split(strings.Trim(tzid, "/"), "/")
	// "Europe/Berlin", then shorter tails of longer ids.
	for i := range parts {
		name := strings.Join(parts[i:], "/")
		if name == "" || strings.ToLower(name) == "local" {
			continue
		}
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	return nil
}

// windowsZones maps common Windows (Exchange, Outlook) zone names.
var windowsZones = map[string]string{
	"W. Europe Standard Time":         "Europe/Berlin",
	"Central Europe Standard Time":    "Europe/Budapest",
	"Romance Standard Time":           "Europe/Paris",
	"Central European Standard Time":  "Europe/Warsaw",
	"GMT Standard Time":               "Europe/London",
	"Greenwich Standard Time":         "Atlantic/Reykjavik",
	"E. Europe Standard Time":         "Europe/Chisinau",
	"FLE Standard Time":               "Europe/Kiev",
	"GTB Standard Time":               "Europe/Bucharest",
	"Russian Standard Time":           "Europe/Moscow",
	"Eastern Standard Time":           "America/New_York",
	"Central Standard Time":           "America/Chicago",
	"Mountain Standard Time":          "America/Denver",
	"Pacific Standard Time":           "America/Los_Angeles",
	"US Mountain Standard Time":       "America/Phoenix",
	"Alaskan Standard Time":           "America/Anchorage",
	"Hawaiian Standard Time":          "Pacific/Honolulu",
	"Atlantic Standard Time":          "America/Halifax",
	"E. South America Standard Time":  "America/Sao_Paulo",
	"India Standard Time":             "Asia/Kolkata",
	"China Standard Time":             "Asia/Shanghai",
	"Tokyo Standard Time":             "Asia/Tokyo",
	"Korea Standard Time":             "Asia/Seoul",
	"Singapore Standard Time":         "Asia/Singapore",
	"AUS Eastern Standard Time":       "Australia/Sydney",
	"New Zealand Standard Time":       "Pacific/Auckland",
	"South Africa Standard Time":      "Africa/Johannesburg",
	"Arabian Standard Time":           "Asia/Dubai",
	"Israel Standard Time":            "Asia/Jerusalem",
	"Turkey Standard Time":            "Europe/Istanbul",
	"UTC":                             "UTC",
	"Coordinated Universal Time":      "UTC",
	"W. Central Africa Standard Time": "Africa/Lagos",
}

// vtimezone is the rules of a VTIMEZONE: observances that start at
// onsets (wall clock in the offset before) and switch to an offset.
type vtimezone struct {
	obs []observance
}

type observance struct {
	start  time.Time // first onset (wall clock as UTC)
	from   int       // seconds east of UTC before the onset
	to     int       // after
	rule   *rrule.RRule
	rdates []time.Time
}

func parseVTimezone(c *ical.Component) *vtimezone {
	v := &vtimezone{}
	for _, sub := range c.Children {
		if len(v.obs) >= maxObservances {
			break
		}
		if sub.Name != "STANDARD" && sub.Name != "DAYLIGHT" {
			continue
		}
		o, ok := parseObservance(sub)
		if ok {
			v.obs = append(v.obs, o)
		}
	}
	if len(v.obs) == 0 {
		return nil
	}
	return v
}

func parseObservance(c *ical.Component) (o observance, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	start, ok := wallValue(c.Props.Get(ical.PropDateTimeStart))
	if !ok {
		return o, false
	}
	to, ok1 := parseOffset(c.Props.Get("TZOFFSETTO"))
	from, ok2 := parseOffset(c.Props.Get("TZOFFSETFROM"))
	if !ok1 {
		return o, false
	}
	if !ok2 {
		from = to
	}
	o = observance{start: start, from: from, to: to}
	if p := c.Props.Get(ical.PropRecurrenceRule); p != nil {
		opt, err := rrule.StrToROption(p.Value)
		// Only yearly and monthly rules: others could make finding an
		// offset iterate for very long.
		if err == nil && (opt.Freq == rrule.YEARLY || opt.Freq == rrule.MONTHLY) {
			if !opt.Until.IsZero() && strings.HasSuffix(strings.ToUpper(p.Value), "Z") {
				opt.Until = opt.Until.Add(time.Duration(from) * time.Second)
			}
			opt.Dtstart = start
			if r, err := rrule.NewRRule(*opt); err == nil {
				o.rule = r
			}
		}
	}
	for _, p := range c.Props.Values(ical.PropRecurrenceDates) {
		for _, v := range strings.Split(p.Value, ",") {
			if len(o.rdates) >= maxTZDates {
				break
			}
			q := ical.Prop{Name: p.Name, Params: p.Params, Value: v}
			if t, ok := wallValue(&q); ok {
				o.rdates = append(o.rdates, t)
			}
		}
	}
	return o, true
}

// wallValue reads a DATE-TIME (or DATE) value's fields, ignoring zones.
func wallValue(p *ical.Prop) (time.Time, bool) {
	if p == nil {
		return time.Time{}, false
	}
	v := strings.TrimSuffix(strings.TrimSpace(p.Value), "Z")
	for _, layout := range []string{"20060102T150405", "20060102"} {
		if t, err := time.ParseInLocation(layout, v, time.UTC); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// parseOffset reads "+0100", "-0530" or "+013045".
func parseOffset(p *ical.Prop) (int, bool) {
	if p == nil {
		return 0, false
	}
	v := strings.TrimSpace(p.Value)
	if len(v) != 5 && len(v) != 7 {
		return 0, false
	}
	sign := 1
	switch v[0] {
	case '+':
	case '-':
		sign = -1
	default:
		return 0, false
	}
	n := 0
	parts := []string{v[1:3], v[3:5]}
	if len(v) == 7 {
		parts = append(parts, v[5:7])
	}
	mult := []int{3600, 60, 1}
	for i, s := range parts {
		x, err := strconv.Atoi(s)
		if err != nil || x < 0 || x > 59 {
			return 0, false
		}
		n += x * mult[i]
	}
	if n > 18*3600 {
		return 0, false
	}
	return sign * n, true
}

// lastOnset is the latest onset of o at or before w.
func (o observance) lastOnset(w time.Time) (time.Time, bool) {
	var best time.Time
	found := false
	if !o.start.After(w) {
		best, found = o.start, true
	}
	if o.rule != nil {
		if t := o.rule.Before(w, true); !t.IsZero() && (!found || t.After(best)) {
			best, found = t, true
		}
	}
	for _, t := range o.rdates {
		if !t.After(w) && (!found || t.After(best)) {
			best, found = t, true
		}
	}
	return best, found
}

// offsetAt is the UTC offset at wall clock w.
func (v *vtimezone) offsetAt(w time.Time) int {
	var best time.Time
	off, found := 0, false
	for _, o := range v.obs {
		if t, ok := o.lastOnset(w); ok && (!found || t.After(best)) {
			best, off, found = t, o.to, true
		}
	}
	if found {
		return off
	}
	// Before every onset: the offset before the earliest.
	first := v.obs[0]
	for _, o := range v.obs[1:] {
		if o.start.Before(first.start) {
			first = o
		}
	}
	return first.from
}

// wallOf turns an absolute time into wall clock: the offset whose wall
// time maps back to it.
func (v *vtimezone) wallOf(t time.Time) time.Time {
	t = t.UTC()
	offs := []int{}
	for _, o := range v.obs {
		offs = append(offs, o.to, o.from)
	}
	slices.Sort(offs)
	offs = slices.Compact(offs)
	for _, off := range offs {
		w := t.Add(time.Duration(off) * time.Second)
		if v.offsetAt(w) == off {
			return w
		}
	}
	return t.Add(time.Duration(v.offsetAt(t)) * time.Second)
}

// buildVTimezone writes a VTIMEZONE for an IANA location with the
// transitions from a year before t to ten years after (RFC 5545 wants
// one for every TZID used; servers and clients mostly go by the name).
func buildVTimezone(loc *time.Location, t time.Time) *ical.Component {
	c := ical.NewComponent(ical.CompTimezone)
	c.Props.SetText(ical.PropTimezoneID, loc.String())
	from := time.Date(t.Year()-1, 1, 1, 0, 0, 0, 0, loc)
	until := time.Date(t.Year()+10, 12, 31, 0, 0, 0, 0, loc)
	type key struct {
		daylight bool
		from, to int
		name     string
	}
	groups := map[key][]time.Time{}
	var order []key
	cur := from
	for range 64 {
		_, end := cur.ZoneBounds()
		if end.IsZero() || end.After(until) {
			break
		}
		_, before := end.Add(-time.Second).Zone()
		name, after := end.Zone()
		k := key{daylight: end.IsDST(), from: before, to: after, name: name}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		// The onset in the wall clock of the offset before.
		groups[k] = append(groups[k], end.UTC().Add(time.Duration(before)*time.Second))
		cur = end
	}
	if len(order) == 0 {
		name, off := t.In(loc).Zone()
		sub := ical.NewComponent("STANDARD")
		sub.Props.Set(&ical.Prop{Name: ical.PropDateTimeStart, Params: ical.Params{}, Value: "19700101T000000"})
		sub.Props.Set(&ical.Prop{Name: "TZOFFSETFROM", Params: ical.Params{}, Value: formatOffset(off)})
		sub.Props.Set(&ical.Prop{Name: "TZOFFSETTO", Params: ical.Params{}, Value: formatOffset(off)})
		sub.Props.SetText("TZNAME", name)
		c.Children = append(c.Children, sub)
		return c
	}
	for _, k := range order {
		name := "STANDARD"
		if k.daylight {
			name = "DAYLIGHT"
		}
		sub := ical.NewComponent(name)
		ts := groups[k]
		sub.Props.Set(&ical.Prop{Name: ical.PropDateTimeStart, Params: ical.Params{}, Value: ts[0].Format("20060102T150405")})
		sub.Props.Set(&ical.Prop{Name: "TZOFFSETFROM", Params: ical.Params{}, Value: formatOffset(k.from)})
		sub.Props.Set(&ical.Prop{Name: "TZOFFSETTO", Params: ical.Params{}, Value: formatOffset(k.to)})
		if k.name != "" {
			sub.Props.SetText("TZNAME", k.name)
		}
		for _, r := range ts[1:] {
			sub.Props.Add(&ical.Prop{Name: ical.PropRecurrenceDates, Params: ical.Params{}, Value: r.Format("20060102T150405")})
		}
		c.Children = append(c.Children, sub)
	}
	return c
}

func formatOffset(off int) string {
	sign := '+'
	if off < 0 {
		sign, off = '-', -off
	}
	s := fmt.Sprintf("%c%02d%02d", sign, off/3600, off/60%60)
	if off%60 != 0 {
		s += fmt.Sprintf("%02d", off%60)
	}
	return s
}
