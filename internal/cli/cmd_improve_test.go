package cli

import (
	"reflect"
	"testing"
)

func TestLimitsFrom(t *testing.T) {
	for _, c := range []struct {
		fields map[string][]string
		want   map[string]any
	}{
		{map[string][]string{"why": {"x"}}, nil},
		{map[string][]string{"time": {"8h"}, "tries": {"50"}}, map[string]any{"minutes": 480, "tries": 50}},
		{map[string][]string{"target": {"1.5"}}, map[string]any{"target": 1.5}},
		{map[string][]string{"target": {"none"}, "endless": {"yes"}}, map[string]any{"target": nil, "endless": true}},
	} {
		if got, err := limitsFrom(c.fields); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v: %+v, %v, want %+v", c.fields, got, err, c.want)
		}
	}
	for _, bad := range []map[string][]string{{"time": {"8"}}, {"time": {"90s"}}, {"tries": {"many"}}, {"target": {"200ms"}}, {"endless": {"maybe"}}} {
		if got, err := limitsFrom(bad); err == nil {
			t.Errorf("%v is taken as %+v", bad, got)
		}
	}
}
