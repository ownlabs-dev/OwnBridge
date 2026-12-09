package calendar

import (
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

// FuzzICalendar feeds malformed iCalendar through everything that reads
// events: it must never panic or hang.
func FuzzICalendar(f *testing.F) {
	for _, s := range []string{weekly, allDay, customZone, yearly, rdate} {
		f.Add(strings.ReplaceAll(s, "\n", "\r\n"))
	}
	f.Add("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nDTSTART:20260101T000000\r\nRRULE:FREQ=DAILY;BYMONTH=2;BYMONTHDAY=30\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	f.Add("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nDTSTART;TZID=X:20260101T000000\r\nRRULE:FREQ=SECONDLY\r\nEXDATE;VALUE=PERIOD:20260101T000000/PT1H\r\nEND:VEVENT\r\nBEGIN:VTIMEZONE\r\nTZID:X\r\nBEGIN:STANDARD\r\nDTSTART:x\r\nTZOFFSETTO:+9999\r\nEND:STANDARD\r\nEND:VTIMEZONE\r\nEND:VCALENDAR\r\n")
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, s string) {
		cal, err := ical.NewDecoder(strings.NewReader(s)).Decode()
		if err != nil || cal == nil || cal.Component == nil {
			return
		}
		insts, _ := expand(cal, span{start: start, end: start.AddDate(0, 2, 0)})
		if len(insts) > 5*MaxInstances {
			t.Fatalf("%d instances", len(insts))
		}
		for _, in := range insts {
			_ = toEvent(in)
		}
		if in, ok := find(cal, time.Time{}); ok {
			_ = toEvent(in)
		}
		_, _ = find(cal, start.AddDate(0, 0, 7))
		_ = tooLarge(cal)
	})
}

func TestHugeRules(t *testing.T) {
	// Rules that match nothing or produce very many occurrences finish
	// quickly and are cut.
	for _, rule := range []string{
		"FREQ=DAILY;BYMONTH=2;BYMONTHDAY=30",
		"FREQ=SECONDLY",
		"FREQ=YEARLY;BYHOUR=0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23;BYMINUTE=0,5,10,15,20,25,30,35,40,45,50,55",
		"FREQ=DAILY;INTERVAL=1",
	} {
		cal, err := ical.NewDecoder(strings.NewReader("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:x\r\nDTSTART:19700101T000000Z\r\nDURATION:PT1M\r\nRRULE:" + rule + "\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")).Decode()
		if err != nil {
			t.Fatal(err)
		}
		begin := time.Now()
		insts, _ := expand(cal, span{start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), end: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)})
		if d := time.Since(begin); d > 5*time.Second {
			t.Fatalf("%s took %v", rule, d)
		}
		if len(insts) > MaxInstances {
			t.Fatalf("%s: %d instances", rule, len(insts))
		}
		t.Logf("%s: %d instances in %v", rule, len(insts), time.Since(begin))
	}
}
