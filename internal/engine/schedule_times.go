// When a schedule posts: a timing (core.Timing) checked, and the times it
// comes to on the clocks of its time zone.

package engine

import (
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
)

// timingMinutesLeast is the shortest time a schedule waits between two of
// its messages, timingMinutesMost the longest an every may name (a year).
const (
	timingMinutesLeast = 15
	timingMinutesMost  = 366 * 24 * 60
)

const (
	dateForm = "2006-01-02"
	timeForm = "15:04"
)

// checkTiming is t as it is kept: its kind's own fields, each of its form,
// its days in the week's order. A field of another kind is refused.
func checkTiming(t core.Timing) (core.Timing, error) {
	used := map[string][]string{
		core.TimingOnce:    {"date", "time", "zone"},
		core.TimingEvery:   {"minutes"},
		core.TimingDaily:   {"time", "days", "zone"},
		core.TimingMonthly: {"day", "time", "zone"},
	}[t.Kind]
	if used == nil {
		return t, oneOf("timing.kind", "kind", t.Kind, core.TimingKinds)
	}
	for _, f := range []struct {
		name  string
		given bool
	}{{"date", t.Date != ""}, {"time", t.Time != ""}, {"minutes", t.Minutes != 0}, {"days", len(t.Days) > 0}, {"day", t.Day != 0}} {
		if f.given && !slices.Contains(used, f.name) {
			return t, invalid("timing."+f.name, "a timing of kind %s takes %s: leave %s out", t.Kind, strings.Join(used, ", "), f.name)
		}
	}
	if t.Kind == core.TimingEvery {
		t.Zone = "" // it counts minutes, on no zone's clocks
		if t.Minutes < timingMinutesLeast || t.Minutes > timingMinutesMost {
			return t, invalid("timing.minutes", "minutes is from %d to %d", timingMinutesLeast, timingMinutesMost)
		}
		return t, nil
	}
	if _, err := time.Parse(timeForm, t.Time); err != nil || len(t.Time) != len(timeForm) {
		return t, invalid("timing.time", "%q is not a time of day: write HH:MM, such as 09:00", t.Time)
	}
	if _, err := time.LoadLocation(t.Zone); err != nil || t.Zone == "" || t.Zone == "Local" {
		return t, invalid("timing.zone", "%q is not a time zone: use a name like Europe/Berlin", t.Zone)
	}
	switch t.Kind {
	case core.TimingOnce:
		if _, err := time.Parse(dateForm, t.Date); err != nil {
			return t, invalid("timing.date", "%q is not a date: write YYYY-MM-DD", t.Date)
		}
	case core.TimingMonthly:
		if t.Day < 1 || t.Day > 31 {
			return t, invalid("timing.day", "day is a day of the month, 1 to 31")
		}
	case core.TimingDaily:
		for _, d := range t.Days {
			if !slices.Contains(core.Weekdays, d) {
				return t, oneOf("timing.days", "day", d, core.Weekdays)
			}
		}
		given := t.Days
		t.Days = slices.DeleteFunc(slices.Clone(core.Weekdays), func(d string) bool { return !slices.Contains(given, d) })
		if len(t.Days) == 0 || len(t.Days) == len(core.Weekdays) {
			t.Days = nil
		}
	}
	return t, nil
}

// nextTime is the first time of t after now, the zero time when it has none
// left (a once whose time has passed). An every counts its minutes from
// last. t was checked (checkTiming), maybe by a server that knows more time
// zones than this one: an unknown one is an error here, not an end.
func nextTime(t core.Timing, last, now time.Time) (time.Time, error) {
	if t.Kind == core.TimingEvery {
		step := time.Duration(t.Minutes) * time.Minute
		if now.Before(last) {
			return last, nil
		}
		return now.Add(step - now.Sub(last)%step), nil
	}
	zone, err := time.LoadLocation(t.Zone)
	if err != nil {
		return time.Time{}, err
	}
	clock, _ := time.Parse(timeForm, t.Time)
	on := func(day time.Time) time.Time { return onClock(day, clock.Hour(), clock.Minute(), zone) }
	y, m, d := now.In(zone).Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	switch t.Kind {
	case core.TimingOnce:
		day, _ := time.Parse(dateForm, t.Date)
		if at := on(day); at.After(now) {
			return at, nil
		}
		return time.Time{}, nil
	case core.TimingMonthly:
		for month := time.Date(y, m, 1, 0, 0, 0, 0, time.UTC); ; month = month.AddDate(0, 1, 0) {
			last := month.AddDate(0, 1, -1).Day()
			if at := on(month.AddDate(0, 0, min(t.Day, last)-1)); at.After(now) {
				return at, nil
			}
		}
	}
	for day := today; ; day = day.AddDate(0, 0, 1) {
		if len(t.Days) > 0 && !slices.Contains(t.Days, core.Weekdays[day.Weekday()]) {
			continue
		}
		if at := on(day); at.After(now) {
			return at, nil
		}
	}
}

// onClock is when zone's clocks show hour:minute on day's date: the first
// time they do, on a day they are set back over it, and the moment they
// jump, on a day they skip it.
func onClock(day time.Time, hour, minute int, zone *time.Location) time.Time {
	y, m, d := day.Date()
	at := time.Date(y, m, d, hour, minute, 0, 0, zone)
	since, until := at.ZoneBounds()
	if at.Hour() != hour || at.Minute() != minute {
		// Skipped: Date answers from one side of the jump or the other.
		if !until.IsZero() && until.Sub(at) < at.Sub(since) {
			return until
		}
		return since
	}
	if !since.IsZero() {
		_, now := at.Zone()
		_, before := since.Add(-time.Second).Zone()
		if first := at.Add(-time.Duration(before-now) * time.Second); before > now && first.Before(since) {
			return first
		}
	}
	return at
}
