package server_test

import (
	"net/http"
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

// TestTheAgentsReadSaysWhyEachQueuedRunWaits: /agents says why each queued
// run waits, to whoever may read its task (a computer is named only when
// it could take the run); a member who may not read the task is told
// nothing of it.
func TestTheAgentsReadSaysWhyEachQueuedRunWaits(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		bea, beaID := s.invitedPerson(t)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		s.change(t, s.owner, "", "member.update", M{"id": beaID, "scope": M{"projects": []string{"OPS"}}})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@artist"})
		s.readyComputer(t, s.owner, "1111111111111111", "OPS")

		waits := func(hc *http.Client) map[string]struct{ Reason, Computer string } {
			var out struct {
				WaitsFor map[string]struct{ Reason, Computer string } `json:"waits_for"`
			}
			s.call(t, hc, "", "GET", w+"/agents", nil, 200, &out)
			return out.WaitsFor
		}
		got := waits(s.owner)
		if len(got) != 1 {
			t.Fatalf("the owner's read: %+v, want the one queued run", got)
		}
		for _, why := range got {
			// No computer of the owner's could take it: none is named.
			if why.Reason != "no_folder" || why.Computer != "" {
				t.Fatalf("why the run waits: %+v", why)
			}
		}
		if got := waits(bea); len(got) != 0 {
			t.Fatalf("a member who may not read the task is told of its run: %+v", got)
		}
	})
}
