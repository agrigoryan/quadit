package runner

import (
	"context"
	"errors"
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

// askedPlan is what prog says of its plan when it answers with the file
// recorded.
func askedPlan(t *testing.T, prog agent.Program, version, recorded string) ([]core.PlanLimit, error) {
	t.Helper()
	groups, err := system.OpenGroups(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return agent.ReadPlan(t.Context(), prog, self, version, agent.Prober{Dir: t.TempDir(), Within: 20 * time.Second, Groups: groups, Owner: "probe",
		Env: func(p agent.Program) []string {
			return append(os.Environ(), "FAKEAGENT="+p.Name(), "FAKEAGENT_PLAN="+recorded)
		}})
}

// Each program's own recorded answer, read: what each limit counts, its
// window, how much of it is used and when it resets.
func TestEachProgramsPlanIsReadFromItsOwnAnswer(t *testing.T) {
	t.Parallel()
	const week, fiveHours = 7 * 24 * 60, 5 * 60
	later, soon := time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC).UnixMilli(), time.Date(2027, 1, 1, 15, 0, 0, 0, time.UTC).UnixMilli()
	for name, want := range map[string][]core.PlanLimit{
		core.ProgramClaude: {{Minutes: fiveHours, Used: 62, ResetsAt: soon}, {Minutes: week, Used: 41, ResetsAt: later},
			{Of: "Fable", Minutes: week, Used: 7, ResetsAt: later}},
		core.ProgramCodex: {{Minutes: week, Used: 33, ResetsAt: later}},
		core.ProgramAntigravity: {{Of: "Gemini Models", Minutes: week, Used: 25, ResetsAt: later}, {Of: "Gemini Models", Minutes: fiveHours, Used: 50, ResetsAt: soon},
			{Of: "Claude and GPT models", Minutes: week}, {Of: "Claude and GPT models", Minutes: fiveHours}}, // one of no number is left out
	} {
		prog, _ := agent.Known(name)
		recorded, err := filepath.Abs(filepath.Join("testdata", "plans", name+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		if limits, err := askedPlan(t, prog, "9.0.0", recorded); err != nil || !slices.Equal(limits, want) {
			t.Errorf("%s: %v\n got %+v\nwant %+v", name, err, limits, want)
		}
	}
}

// An answer without numbers is an error, not a plan nothing is used of.
func TestAPlanNotToldIsAnError(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]string{
		core.ProgramClaude:      `{"type":"assistant","usage_report":{"rate_limits":{"limits":null}}}` + "\n",
		core.ProgramCodex:       `{"id":2,"error":{"message":"authentication required"}}` + "\n",
		core.ProgramAntigravity: `{"status":"ERROR","error":"not signed in"}` + "\n",
	} {
		recorded := filepath.Join(t.TempDir(), name)
		write(t, recorded, answer)
		prog, _ := agent.Known(name)
		if limits, err := askedPlan(t, prog, "9.0.0", recorded); err == nil || limits != nil {
			t.Errorf("%s: %+v, %v", name, limits, err)
		}
	}
}

// A version that would take the question for work of the person's, billed to
// the plan, is never asked it.
func TestAVersionThatWouldSpendThePlanIsNotAsked(t *testing.T) {
	t.Parallel()
	for name, versions := range map[string][]string{
		core.ProgramClaude:      {"2.1.272", "1.9.999", ""},
		core.ProgramAntigravity: {"1.5.21", "1.1.11", ""},
	} {
		prog, _ := agent.Known(name)
		for _, version := range versions {
			if _, err := agent.ReadPlan(context.Background(), prog, "/nowhere", version, agent.Prober{}); !errors.Is(err, agent.ErrPlanUnasked) {
				t.Errorf("%s %q: %v", name, version, err)
			}
		}
	}
}

// The holder asks a program whose numbers somebody waits for, and says also
// when it got none.
func TestTheHolderAsksForThePlansWaitedFor(t *testing.T) {
	t.Parallel()
	for name, answers := range map[string]bool{"told": true, "not told": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "claude")
			if !answers {
				w.env = append(w.env, "FAKEAGENT_PLAN="+filepath.Join(w.root, "no-such-answer"))
			}
			w.eng.Work = func() seam.Work { return seam.Work{Plans: []string{core.ProgramClaude}} }
			w.serve()
			w.waitFor(t, "the plan", func() bool { return len(w.eng.Of("PlanRead")) > 0 })
			if c := w.eng.Of("PlanRead")[0]; c.Name != core.ProgramClaude || (len(c.Limits) == 1) != answers || (c.Limits == nil) == answers {
				t.Fatalf("told %+v", c)
			}
		})
	}
}
