package engine_test

import (
	"slices"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAPlanIsAskedForOnlyWhenSomebodyLooks: a look at no numbers, or old
// ones, has the holder ask once, however many look; an answer that does not
// come leaves the last numbers with their time; a limit that reset since is
// not told as used; and another setup in force forgets them, its sign-in may
// be another person's.
func TestAPlanIsAskedForOnlyWhenSomebodyLooks(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sw.k.pass(engine.HoldQuiet + time.Second)
		probe := func(signIn string) {
			t.Helper()
			ref, err := sw.r.ProbeBegin(sw.fence())
			sw.ok("probe", err)
			sw.ok("programs", sw.r.Programs(ref, []seam.Found{{Program: core.ProgramClaude, Version: "2.0", SignedIn: true, SignIn: signIn, Path: "/bin/claude"},
				{Program: core.ProgramCodex, Version: "2.0", Path: "/bin/codex"}}))
		}
		look := func() (claude engine.PlanView, asked bool) {
			t.Helper()
			plans, asked, err := sw.e.ReadPlans(sw.ctx())
			sw.ok("plans", err)
			if len(plans) != 2 || plans[0].Program != core.ProgramClaude || plans[1].SignedIn { // agy is not there
				t.Fatalf("plans: %+v", plans)
			}
			return plans[0], asked
		}
		waited := func() []string {
			t.Helper()
			w, err := sw.r.Pending(sw.fence())
			sw.ok("pending", err)
			return w.Plans
		}
		tell := func(setup string, limits []core.PlanLimit) {
			t.Helper()
			sw.ok("plan read", sw.r.PlanRead(sw.fence(), core.ProgramClaude, setup, limits))
		}

		probe(core.SignInSubscription)
		if w := waited(); len(w) != 0 {
			t.Fatalf("asked with nobody looking: %v", w)
		}
		if p, asked := look(); !asked || !p.Reading || p.Limits != nil {
			t.Fatalf("a first look: %+v, %v", p, asked)
		}
		if _, asked := look(); asked || !slices.Equal(waited(), []string{core.ProgramClaude}) {
			t.Fatalf("a second look asks too: %v, %v", asked, waited())
		}
		now := sw.k.now().UnixMilli()
		week := core.PlanLimit{Minutes: 7 * 24 * 60, Used: 29, ResetsAt: now + (24 * time.Hour).Milliseconds()}
		tell(core.SetupClean, []core.PlanLimit{{Minutes: 300, Used: 80, ResetsAt: now + time.Minute.Milliseconds()}, week})
		if p, asked := look(); asked || p.Reading || len(p.Limits) != 2 || p.ReadAt == nil || *p.ReadAt != now || len(waited()) != 0 {
			t.Fatalf("read: %+v, %v", p, asked)
		}

		sw.k.pass(6 * time.Minute)
		if p, asked := look(); !asked || !p.Reading || !slices.Equal(p.Limits, []core.PlanLimit{week}) {
			t.Fatalf("no longer fresh, and the five hours over: %+v, %v", p, asked)
		}
		tell(core.SetupClean, nil)
		if p, asked := look(); asked || p.Reading || *p.ReadAt != now || len(p.Limits) != 1 {
			t.Fatalf("not told: %+v, %v", p, asked)
		}

		personal := core.SetupPersonal
		sw.ok("another setup", sw.e.SetAgents(sw.ctx(), sw.owner.ID, engine.AgentsChange{Setup: &personal}))
		probe(core.SignInSubscription)
		tell(core.SetupClean, []core.PlanLimit{week})
		if p, asked := look(); !asked || p.Limits != nil {
			t.Fatalf("under another setup: %+v, %v", p, asked)
		}

		probe(core.SignInAPIKey)
		if plans, _, err := sw.e.ReadPlans(sw.ctx()); err != nil || len(plans) != 1 || len(waited()) != 0 {
			t.Fatalf("an API key's plan: %+v, %v", plans, err)
		}
	})
}
