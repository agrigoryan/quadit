package core

import (
	"slices"
	"strings"
	"testing"
)

func TestALevelIsHeldToWhatTheModelTakes(t *testing.T) {
	t.Parallel()
	models := []Model{
		{ID: "opus", Same: "claude-opus-5-6", Default: true, Levels: []string{"low", "medium", "high", "max"}},
		{ID: "small", Levels: []string{"medium", "high"}},
		{ID: "fixed"},
	}
	for _, c := range []struct{ model, level, want string }{
		{"opus", "high", "high"},
		{"opus", "xhigh", "high"},
		{"claude-opus-5-6", "xhigh", "high"},
		{"", "xhigh", "high"}, // the default's
		{"opus", "ultra", "max"},
		{"opus", "", ""},
		{"small", "low", ""}, // nothing below it: the program's own
		{"small", "newest", ""},
		{"fixed", "high", ""},
		{"typed-by-hand", "xhigh", "xhigh"},
	} {
		if got := LevelFor(models, c.model, c.level); got != c.want {
			t.Errorf("%s at %s: %q, want %q", c.model, c.level, got, c.want)
		}
	}
	if got := LevelFor(nil, "", "max"); got != "max" {
		t.Errorf("with no list read: %q", got)
	}
}

func TestAListIsKeptWithoutWhatNoAgentCouldBeGiven(t *testing.T) {
	t.Parallel()
	got := CleanModels([]Model{
		{ID: "a", Name: " Model\n A ", Levels: []string{"low", "Very High", "", "high"}},
		{ID: "a", Name: "again"}, {ID: ""}, {ID: "-flag"}, {ID: "b", Name: strings.Repeat("x", 101)},
	})
	if len(got) != 2 || got[0].Name != "Model A" || !slices.Equal(got[0].Levels, []string{"low", "high"}) || got[1].Name != "b" {
		t.Fatalf("%+v", got)
	}
}

// An account of its own may have another default, so a level is given as it
// is where the default is meant, and still held to a model that is named.
func TestAnAccountsDefaultIsNotKnown(t *testing.T) {
	t.Parallel()
	models := []Model{{ID: "a", Default: true, Levels: []string{"low", "high"}}}
	theirs := WithoutDefault(models)
	if LevelFor(theirs, "", "max") != "max" || LevelFor(theirs, "a", "max") != "high" || LevelFor(models, "", "max") != "high" {
		t.Errorf("levels for %+v", theirs)
	}
}
