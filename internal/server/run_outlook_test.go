package server_test

import (
	"testing"

	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAProjectSaysWhatATaskForAnAgentWouldDo: a project's run outlook is
// what a task made there for the agent would do now, by the rule a task's
// own outlook goes by: the same answer as for a task of the project the
// agent was never asked on.
func TestAProjectSaysWhatATaskForAnAgentWouldDo(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		other := s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Not asked"})["key"].(string)
		outlooks := func() (made, unmade map[string]any) {
			t.Helper()
			s.call(t, s.owner, "", "GET", w+"/tasks/"+other+"/run-outlook?agent=@artist", nil, 200, &made)
			s.call(t, s.owner, "", "GET", w+"/projects/SVA/run-outlook?agent=@artist", nil, 200, &unmade)
			return made, unmade
		}
		if made, unmade := outlooks(); unmade["outlook"] != "no_computer" || made["outlook"] != unmade["outlook"] {
			t.Fatalf("with no computer: %v, a task's %v", unmade, made)
		}
		laptop := s.readyComputer(t, s.owner, "0123456789abcdef", "SVA")
		if made, unmade := outlooks(); unmade["outlook"] != "starts" || unmade["computer"] == nil || made["computer"] != unmade["computer"] {
			t.Fatalf("with a computer: %v, a task's %v", unmade, made)
		}
		// The computer's one folder is taken by the agent's run on another task.
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@artist"})
		if c := s.claimRun(t, laptop, 0); c == nil {
			t.Fatal("no run claimed")
		}
		if made, unmade := outlooks(); unmade["outlook"] == "starts" || made["outlook"] != unmade["outlook"] {
			t.Fatalf("with the folder taken: %v, a task's %v", unmade, made)
		}
		s.call(t, s.owner, "", "GET", w+"/projects/SVA/run-outlook?agent=@nobody", nil, 404, nil)
		s.call(t, s.owner, "", "GET", w+"/projects/SVA/run-outlook?agent=@aram", nil, 400, nil)
		s.call(t, s.owner, "", "GET", w+"/projects/NOPE/run-outlook?agent=@artist", nil, 404, nil)
	})
}
