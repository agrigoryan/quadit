package runner

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

// askedModels are the models prog names when it answers as env says.
func askedModels(t *testing.T, prog agent.Program, env []string) ([]core.Model, error) {
	t.Helper()
	groups, err := system.OpenGroups(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	models, _, err := agent.ReadModels(t.Context(), prog, self, agent.Prober{Dir: dir, Within: 20 * time.Second, Groups: groups, Owner: "probe",
		Env: func(p agent.Program) []string { return append(os.Environ(), append(env, "FAKEAGENT="+p.Name())...) }})
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("%s left %v behind", prog.Title(), left)
	}
	return models, err
}

// Each program's own recorded answer, read: the models by the ids a run
// gives it, their names, the default, and the levels each takes.
func TestEachProgramsModelsAreReadFromItsOwnAnswer(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]struct {
		count int
		some  []core.Model
	}{
		core.ProgramClaude: {14, []core.Model{
			{ID: "opus", Name: "Opus 5.6", Same: "claude-opus-5-6", Default: true, Levels: []string{"low", "medium", "high", "xhigh", "max"}},
			{ID: "claude-haiku-4-5-20251001", Name: "Haiku 4.5", Older: true},
			{ID: "claude-opus-4-6", Name: "Opus 4.6", Older: true, Levels: []string{"low", "medium", "high", "max"}},
		}},
		core.ProgramCodex: {12, []core.Model{ // "persistent" is no reasoning level
			{ID: "gpt-6.3-astra", Name: "GPT-6.3-Astra", Default: true, Levels: []string{"low", "medium", "high", "xhigh", "max", "ultra"}},
			{ID: "gpt-5.5", Name: "GPT-5.5", Levels: []string{"low", "medium", "high", "xhigh"}},
		}},
		core.ProgramAntigravity: {8, []core.Model{
			{ID: "gemini-4-neon", Name: "Gemini Neon", Default: true, Levels: []string{"low", "medium", "high", "xhigh"}},
			{ID: "gemini-4-carbon", Name: "Gemini Carbon", Levels: []string{"low", "medium", "high"}},
			{ID: "gemini-pro-orchestrator", Name: "Orchestrator (Carbon)"},
		}},
	} {
		prog, _ := agent.Known(name)
		recorded, err := filepath.Abs(filepath.Join("testdata", "models", name+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		models, err := askedModels(t, prog, []string{"FAKEAGENT_MODELS=" + recorded})
		if err != nil || len(models) != want.count {
			t.Fatalf("%s named %d models, %v: %+v", name, len(models), err, models)
		}
		for _, m := range want.some {
			if !slices.ContainsFunc(models, func(got core.Model) bool {
				return got.ID == m.ID && got.Name == m.Name && got.Same == m.Same && got.Default == m.Default && got.Older == m.Older && slices.Equal(got.Levels, m.Levels)
			}) {
				t.Errorf("%s: no %+v among %+v", name, m, models)
			}
		}
		if n := len(slices.DeleteFunc(slices.Clone(models), func(m core.Model) bool { return !m.Default })); n != 1 {
			t.Errorf("%s has %d defaults", name, n)
		}
	}
}

// A program that does not answer, or refuses, gives an error and no list,
// and is not waited for past its end.
func TestAProgramThatNamesNoModelsIsAnError(t *testing.T) {
	t.Parallel()
	refusal := filepath.Join(t.TempDir(), "refusal.jsonl")
	if err := os.WriteFile(refusal, []byte(`{"id":1,"error":{"message":"not signed in"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range core.Programs {
		prog, _ := agent.Known(name)
		if models, err := askedModels(t, prog, []string{"FAKEAGENT_MODELS=" + refusal}); err == nil || models != nil {
			t.Errorf("%s: %+v, %v", name, models, err)
		}
	}
}

// The holder asks once it admits runs, and again when a person has the
// programs checked.
func TestTheHolderAsksTheProgramsForTheirModels(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	w.times.modelsFirst = 0
	w.serve()
	w.waitFor(t, "the models", func() bool { return len(w.eng.Of("Models")) == 1 })
	if c := w.eng.Of("Models")[0]; c.Name != core.ProgramClaude || !slices.ContainsFunc(c.Models, func(m core.Model) bool { return m.ID == "opus" && m.Default }) {
		t.Fatalf("told %+v", c)
	}
	if a := w.ask(t, seam.RequestProbe, struct{}{}); a.State != seam.AnswerDone || len(w.eng.Of("Models")) != 2 {
		t.Fatalf("asked again: %+v, %d", a, len(w.eng.Of("Models")))
	}
}
