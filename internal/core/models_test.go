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

// What a run works with is the nearest choice there is: of one program, the
// one chosen or the agent's own, whose model is not taken for another's.
func TestTheNearestChoiceCounts(t *testing.T) {
	t.Parallel()
	models := []Model{{ID: "big", Name: "Big One", Levels: []string{"low", "high", "max"}}, {ID: "mid", Levels: []string{"low", "high"}}}
	offers := map[string][]Model{ProgramClaude: models, ProgramCodex: {{ID: "astra", Default: true, Levels: []string{"low", "high"}}, {ID: "big", Levels: []string{"low"}}}}
	agent := Member{Program: ProgramClaude, Model: "mid", Effort: "max"}
	for _, c := range []struct {
		schedule, chat, want ModelChoice
	}{
		{ModelChoice{}, ModelChoice{}, ModelChoice{"claude", "mid", "high"}},
		{ModelChoice{}, ModelChoice{"claude", "big", ""}, ModelChoice{"claude", "big", "max"}},
		{ModelChoice{"", "", "low"}, ModelChoice{"claude", "big", "high"}, ModelChoice{"claude", "big", "low"}},
		{ModelChoice{"claude", "gone", ""}, ModelChoice{"claude", "big", ""}, ModelChoice{"claude", "big", "max"}},
		{ModelChoice{"claude", "gone", ""}, ModelChoice{"claude", "gone", ""}, ModelChoice{"claude", "mid", "high"}},
		// Another program: nothing of the agent's own, nor of a choice for its own.
		{ModelChoice{}, ModelChoice{"codex", "", ""}, ModelChoice{"codex", "", ""}},
		{ModelChoice{"codex", "", ""}, ModelChoice{"claude", "big", "max"}, ModelChoice{"codex", "", ""}},
		{ModelChoice{"codex", "big", ""}, ModelChoice{"", "", "high"}, ModelChoice{"codex", "big", "low"}},
		{ModelChoice{"claude", "", ""}, ModelChoice{"codex", "astra", "low"}, ModelChoice{"claude", "mid", "high"}},
	} {
		if got := Works(offers, agent, c.schedule, c.chat); got != c.want {
			t.Errorf("%+v over %+v: %+v, want %+v", c.schedule, c.chat, got, c.want)
		}
	}
	// An account of its own is for its own program: only there is the default not known.
	agent.AccountID = "a"
	if got := Works(offers, agent, ModelChoice{"codex", "", "max"}); got.Effort != "high" {
		t.Errorf("another program's default: %+v", got)
	}
	if m, ok := ModelNamed(models, "big one"); !ok || m.ID != "big" {
		t.Errorf("by its name: %+v", m)
	}
}
