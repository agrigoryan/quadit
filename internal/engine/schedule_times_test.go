package engine

import (
	"errors"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
)

// TestNextTime: a schedule's next time is on its own zone's clocks,
// whatever they do.
func TestNextTime(t *testing.T) {
	t.Parallel()
	const berlin = "Europe/Berlin" // clocks jump 02:00→03:00 on 2026-03-29, and back 03:00→02:00 on 2026-10-25
	for _, c := range []struct {
		name   string
		timing core.Timing
		last   string
		now    string
		want   string // "" for none left
	}{
		{"once", core.Timing{Kind: "once", Date: "2026-01-05", Time: "09:00", Zone: berlin}, "", "2026-01-01T00:00:00Z", "2026-01-05T08:00:00Z"},
		{"once, passed", core.Timing{Kind: "once", Date: "2026-01-05", Time: "09:00", Zone: berlin}, "", "2026-01-05T08:00:00Z", ""},
		{"every, on its beat", core.Timing{Kind: "every", Minutes: 30}, "2026-01-01T10:00:00Z", "2026-01-01T10:00:09Z", "2026-01-01T10:30:00Z"},
		{"every, after a sleep: one time ahead, on the same beat", core.Timing{Kind: "every", Minutes: 30}, "2026-01-01T10:00:00Z", "2026-01-01T17:10:00Z", "2026-01-01T17:30:00Z"},
		{"daily, later today", core.Timing{Kind: "daily", Time: "09:00", Zone: berlin}, "", "2026-01-01T07:59:00Z", "2026-01-01T08:00:00Z"},
		{"daily, its own time gives the next day", core.Timing{Kind: "daily", Time: "09:00", Zone: berlin}, "", "2026-01-01T08:00:00Z", "2026-01-02T08:00:00Z"},
		{"daily, the zone's day and not UTC's", core.Timing{Kind: "daily", Time: "00:30", Zone: "Asia/Tokyo"}, "", "2026-01-01T15:00:00Z", "2026-01-01T15:30:00Z"},
		{"daily, the same clock time in summer", core.Timing{Kind: "daily", Time: "09:00", Zone: berlin}, "", "2026-03-28T08:00:00Z", "2026-03-29T07:00:00Z"},
		{"daily, a time the clocks skip: when they jump", core.Timing{Kind: "daily", Time: "02:30", Zone: berlin}, "", "2026-03-28T12:00:00Z", "2026-03-29T01:00:00Z"},
		{"daily, a time shown twice: the first", core.Timing{Kind: "daily", Time: "02:30", Zone: berlin}, "", "2026-10-24T12:00:00Z", "2026-10-25T00:30:00Z"},
		{"daily, a time shown twice: only once", core.Timing{Kind: "daily", Time: "02:30", Zone: berlin}, "", "2026-10-25T00:30:00Z", "2026-10-26T01:30:00Z"},
		{"daily, midnight skipped", core.Timing{Kind: "daily", Time: "00:00", Zone: "Africa/Cairo"}, "", "2026-04-23T12:00:00Z", "2026-04-23T22:00:00Z"},
		{"weekdays, over a weekend", core.Timing{Kind: "daily", Time: "09:00", Days: []string{"mon", "fri"}, Zone: berlin}, "", "2026-01-02T08:00:00Z", "2026-01-05T08:00:00Z"},
		{"monthly", core.Timing{Kind: "monthly", Day: 1, Time: "09:00", Zone: berlin}, "", "2026-01-01T08:00:00Z", "2026-02-01T08:00:00Z"},
		{"monthly, a shorter month's last day", core.Timing{Kind: "monthly", Day: 31, Time: "09:00", Zone: berlin}, "", "2026-01-31T08:00:00Z", "2026-02-28T08:00:00Z"},
		{"monthly, over the year", core.Timing{Kind: "monthly", Day: 31, Time: "09:00", Zone: berlin}, "", "2026-12-31T08:00:00Z", "2027-01-31T08:00:00Z"},
	} {
		checked, err := checkTiming(c.timing)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		at, err := nextTime(checked, when(t, c.last), when(t, c.now))
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if !at.IsZero() {
			got = at.UTC().Format(time.RFC3339)
		}
		if got != c.want {
			t.Errorf("%s: next is %q, want %q", c.name, got, c.want)
		}
	}
}

func when(t *testing.T, s string) time.Time {
	t.Helper()
	if s == "" {
		return time.Time{}
	}
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// TestATimingIsOfItsKind: a timing that names no time, or fields of
// another kind, is refused by the field that is wrong.
func TestATimingIsOfItsKind(t *testing.T) {
	t.Parallel()
	for field, timing := range map[string]core.Timing{
		"timing.kind":    {Kind: "hourly"},
		"timing.minutes": {Kind: "every", Minutes: 5},
		"timing.time":    {Kind: "daily", Time: "9:00", Zone: "UTC"},
		"timing.zone":    {Kind: "daily", Time: "09:00", Zone: "Berlin"},
		"timing.days":    {Kind: "daily", Time: "09:00", Zone: "UTC", Days: []string{"monday"}},
		"timing.day":     {Kind: "monthly", Time: "09:00", Zone: "UTC"},
		"timing.date":    {Kind: "daily", Time: "09:00", Zone: "UTC", Date: "2026-01-01"},
	} {
		_, err := checkTiming(timing)
		var e *Error
		if !errors.As(err, &e) || e.Field != field {
			t.Errorf("%+v: refused with %v, want field %s", timing, err, field)
		}
	}
	all, err := checkTiming(core.Timing{Kind: "daily", Time: "09:00", Zone: "UTC", Days: []string{"sat", "fri", "thu", "wed", "tue", "mon", "sun"}})
	if err != nil || all.Days != nil {
		t.Errorf("all seven days are every day: %v, %v", all.Days, err)
	}
}

// A server that does not know a schedule's time zone says so: the schedule
// is not over.
func TestNextTimeOfAnUnknownZone(t *testing.T) {
	if at, err := nextTime(core.Timing{Kind: "daily", Time: "09:00", Zone: "Nowhere/Known"}, time.Now(), time.Now()); err == nil {
		t.Fatalf("answered %v", at)
	}
}
