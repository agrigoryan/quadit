// The schedule commands: messages Quadit posts in a chat at set times.

package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
)

const scheduleUsage = `schedule [add CHAT TEXT WHEN | edit ID [body=TEXT] [WHEN] | pause ID | resume ID | delete ID]
  WHEN is one of every=2h, daily=09:00 [days=mon,fri], monthly=1 time=09:00, once="2026-01-31 09:00", with zone=Europe/Berlin
  program=NAME, model=ID and effort=LEVEL say what it is answered with (quadit models lists them)`

// schedule lists the schedules of the chats one reads, or makes, changes,
// pauses, resumes or deletes one.
func (r *runner) schedule(in input) error {
	if len(in.pos) == 0 {
		return readsWithFilters("/schedules")(r, in)
	}
	timing, err := timingFrom(in.f)
	if err != nil {
		return err
	}
	a, err := argsFrom(in.f, timingFields...)
	if err != nil {
		return err
	}
	if timing != nil {
		a["timing"] = timing
	}
	verb, words := in.pos[0], in.pos[1:]
	if verb == "add" && len(words) >= 2 && timing != nil {
		a["chat"], a["body"] = words[0], strings.Join(words[1:], " ")
		return r.change("schedule.create", a, in.approval)
	}
	if len(words) != 1 {
		return errors.New("usage: quadit " + scheduleUsage)
	}
	a["id"] = words[0]
	switch verb {
	case "edit":
		return r.change("schedule.update", a, in.approval)
	case "pause", "resume":
		a["paused"] = verb == "pause"
		return r.change("schedule.update", a, in.approval)
	case "delete":
		return r.change("schedule.delete", a, in.approval)
	}
	return errors.New("usage: quadit " + scheduleUsage)
}

// timingFields are the fields that say when a schedule posts: the first
// four each name a kind of timing.
var timingFields = []string{"every", "daily", "monthly", "once", "days", "time", "zone"}

// timingFrom reads when a schedule posts, nil when the fields say nothing
// of it. What the words come to is the server's to check.
func timingFrom(f map[string][]string) (*core.Timing, error) {
	given := map[string]string{}
	kinds := 0
	for i, name := range timingFields {
		if vs := f[name]; len(vs) > 0 {
			given[name] = vs[len(vs)-1]
			if i < 4 {
				kinds++
			}
		}
	}
	if len(given) == 0 {
		return nil, nil
	}
	if kinds != 1 {
		return nil, errors.New("say when with one of every=, daily=, monthly= or once=")
	}
	t := &core.Timing{Time: given["time"], Zone: given["zone"]}
	if days := given["days"]; days != "" {
		t.Days = strings.Split(strings.ToLower(days), ",")
	}
	switch {
	case given["every"] != "":
		d, err := time.ParseDuration(given["every"])
		if err != nil || d%time.Minute != 0 {
			return nil, fmt.Errorf("every=%s: write minutes or hours, such as 30m or 2h", given["every"])
		}
		t.Kind, t.Minutes = core.TimingEvery, int(d/time.Minute)
	case given["daily"] != "":
		t.Kind, t.Time = core.TimingDaily, given["daily"]
	case given["monthly"] != "":
		day, err := strconv.Atoi(given["monthly"])
		if err != nil {
			return nil, fmt.Errorf("monthly=%s: give the day of the month, and time=HH:MM", given["monthly"])
		}
		t.Kind, t.Day = core.TimingMonthly, day
	default:
		t.Kind = core.TimingOnce
		date, at, both := strings.Cut(strings.Replace(given["once"], "T", " ", 1), " ")
		t.Date = date
		if both {
			t.Time = at
		}
	}
	return t, nil
}
