package engine_test

import (
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// saidQuiet is how many items say to the owner that run may be stuck.
func (sw *seamWorld) saidQuiet(run string) int {
	sw.t.Helper()
	return sw.rows("notifications", store.Eq("type", core.NoteQuiet), store.Eq("user_id", sw.owner.ID), store.Eq("entity_id", run), store.Null("archived_at"))
}

// TestAQuietAgentIsToldToItsPerson: once, until the agent is heard from
// again or its run ends; and again when it goes quiet again.
func TestAQuietAgentIsToldToItsPerson(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		g, _ := sw.atWork()
		is := func(when string, since int64, items int) {
			t.Helper()
			if r := sw.run(g.Ref.Run); r.State != core.RunRunning || r.QuietSince != since || sw.saidQuiet(r.ID) != items {
				t.Fatalf("%s: %s, quiet since %d, %d items", when, r.State, r.QuietSince, sw.saidQuiet(r.ID))
			}
		}
		for range 2 { // a replay changes nothing
			sw.ok("quiet", sw.r.Quiet(g.Ref, 1000))
			is("quiet", 1000, 1)
		}
		for range 2 {
			sw.ok("heard", sw.r.Quiet(g.Ref, 0))
			is("heard from", 0, 0)
		}
		sw.ok("quiet", sw.r.Quiet(g.Ref, 2000))
		is("quiet again", 2000, 1)
		sw.finished(g, seam.Ended{State: core.RunDone, Final: "Drawn."})
		if n := sw.saidQuiet(g.Ref.Run); n != 0 {
			t.Fatalf("%d items say that an ended run is stuck", n)
		}
	})
}

// TestAQuietAgentBeingStoppedTellsNobody: its person knows.
func TestAQuietAgentBeingStoppedTellsNobody(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		g, _ := sw.atWork()
		sw.do(sw.owner.ID, "run.stop", M{"id": g.Ref.Run})
		sw.ok("quiet", sw.r.Quiet(g.Ref, 1000))
		if r := sw.run(g.Ref.Run); r.QuietSince != 0 || sw.saidQuiet(r.ID) != 0 {
			t.Fatalf("told: %+v", r)
		}
	})
}
