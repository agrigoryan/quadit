package cli

import (
	"reflect"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
)

func TestTimingFrom(t *testing.T) {
	for _, c := range []struct {
		fields map[string][]string
		want   *core.Timing
	}{
		{map[string][]string{"body": {"x"}}, nil},
		{map[string][]string{"every": {"2h"}}, &core.Timing{Kind: "every", Minutes: 120}},
		{map[string][]string{"daily": {"09:00"}, "days": {"Mon,fri"}, "zone": {"UTC"}}, &core.Timing{Kind: "daily", Time: "09:00", Days: []string{"mon", "fri"}, Zone: "UTC"}},
		{map[string][]string{"monthly": {"1"}, "time": {"09:00"}}, &core.Timing{Kind: "monthly", Day: 1, Time: "09:00"}},
		{map[string][]string{"once": {"2026-01-31 09:00"}}, &core.Timing{Kind: "once", Date: "2026-01-31", Time: "09:00"}},
		{map[string][]string{"once": {"2026-01-31T09:00"}}, &core.Timing{Kind: "once", Date: "2026-01-31", Time: "09:00"}},
	} {
		if got, err := timingFrom(c.fields); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v: %+v, %v, want %+v", c.fields, got, err, c.want)
		}
	}
	for _, bad := range []map[string][]string{{"every": {"90s"}}, {"every": {"2h"}, "daily": {"09:00"}}, {"zone": {"UTC"}}, {"monthly": {"first"}, "time": {"09:00"}}} {
		if got, err := timingFrom(bad); err == nil {
			t.Errorf("%v is taken as %+v", bad, got)
		}
	}
}
