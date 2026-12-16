package server_test

import (
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// twoAgents is a site with the project SVA and two agents, @claude and
// @codex, by their tokens.
type twoAgents struct {
	*site
	claude, codex string
}

func newTwoAgents(t *testing.T, st store.Store) twoAgents {
	t.Helper()
	s := newSite(t, st)
	a := twoAgents{site: s, claude: s.agentToken(t, "claude"), codex: s.agentToken(t, "codex")}
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	return a
}

// task makes a task of SVA that the owner gives @claude, and returns its
// key.
func (a twoAgents) task(t *testing.T) string {
	t.Helper()
	return a.change(t, a.owner, "", "task.create", M{"project": "SVA", "title": "Boss fight", "assignee": "@claude"})["key"].(string)
}

// TestARunUnderWayCountsAsWork: a run a computer has claimed makes its
// agent working on the run's task, however long it takes; a run waiting in
// the queue does not, nor one that ended.
func TestARunUnderWayCountsAsWork(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		r := newTwoAgents(t, st)
		key := r.task(t)
		working := func() map[string]string {
			var out struct {
				Agents []struct{ Handle, State, Task string }
			}
			r.call(t, r.owner, "", "GET", w+"/agents", nil, 200, &out)
			states := map[string]string{}
			for _, a := range out.Agents {
				states[a.Handle] = a.State + " " + a.Task
			}
			return states
		}
		if got := working()["@claude"]; got == "working "+key {
			t.Fatalf("a queued run counts as work: %s", got)
		}
		laptop := r.readyComputer(t, r.owner, "3f9c0a7d5e21b864", "SVA")
		c := r.claimRun(t, laptop, 0)
		if got := working(); got["@claude"] != "working "+key || strings.HasPrefix(got["@codex"], "working") {
			t.Fatalf("with a run claimed: %v", got)
		}
		runs := w + "/runner/runs/" + c.Claim.Run.ID
		r.call(t, nil, laptop, "POST", runs+"/accept", M{"id": id.New(), "claim_id": c.Claim.Run.ClaimID, "program_session": id.New()}, 200, nil)
		r.call(t, nil, laptop, "POST", runs+"/end", M{"id": id.New(), "claim_id": c.Claim.Run.ClaimID, "state": "failed", "reason": "program_error"}, 200, nil)
		if got := working()["@claude"]; strings.HasPrefix(got, "working") {
			t.Fatalf("an ended run counts as work: %s", got)
		}
	})
}
