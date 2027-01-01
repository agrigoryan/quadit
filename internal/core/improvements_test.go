package core

import "testing"

func TestAnImprovementEndsAtTheFirstLimitItMeets(t *testing.T) {
	target := 50.0
	const hour = 3_600_000
	with := ImproveLimits{Target: &target, Tries: 30, Minutes: 8 * 60}
	for name, c := range map[string]struct {
		limits ImproveLimits
		better Better
		p      ImproveProgress
		want   string
	}{
		"under way":                    {with, LowerIsBetter, ImproveProgress{Best: 60, Tries: 29, Stale: 9, WorkedMS: 8*hour - 1}, ""},
		"at its target":                {with, LowerIsBetter, ImproveProgress{Best: 50, Tries: 30}, ImproveReached},
		"past a target that goes up":   {with, HigherIsBetter, ImproveProgress{Best: 51}, ImproveReached},
		"short of one that goes up":    {with, HigherIsBetter, ImproveProgress{Best: 49}, ""},
		"out of tries":                 {with, LowerIsBetter, ImproveProgress{Best: 60, Tries: 30}, ImproveNoTries},
		"out of time":                  {with, LowerIsBetter, ImproveProgress{Best: 60, Tries: 3, WorkedMS: 8 * hour}, ImproveNoTime},
		"out of ideas":                 {with, LowerIsBetter, ImproveProgress{Best: 60, Tries: 12, Stale: 10}, ImproveNoGain},
		"without a target":             {ImproveLimits{Tries: 30, Minutes: 60}, LowerIsBetter, ImproveProgress{Best: 0}, ""},
		"endless, whatever else holds": {ImproveLimits{Endless: true, Target: &target, Tries: 1, Minutes: 1}, LowerIsBetter, ImproveProgress{Best: 1, Tries: 5000, Stale: 400, WorkedMS: 900 * hour}, ""},
	} {
		if got := c.limits.Over(c.better, c.p); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
