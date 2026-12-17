package server_test

import (
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/id"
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
		var got map[string]any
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

		// A task made where the first status is closed, or in a project
		// archived, starts nothing.
		s.change(t, s.owner, "", "project.create", M{"key": "OLD", "name": "Old"})
		shipped := s.change(t, s.owner, "", "status.create", M{"project": "OLD", "name": "Shipped", "category": "done"})["ref"].(string)
		s.change(t, s.owner, "", "status.update", M{"id": shipped, "is_default": true})
		s.call(t, s.owner, "", "GET", w+"/projects/OLD/run-outlook?agent=@artist", nil, 200, &got)
		if got["outlook"] != "task_closed" {
			t.Fatalf("a project whose first status is closed: %v", got)
		}
		s.change(t, s.owner, "", "project.update", M{"id": "OLD", "archived": true})
		s.call(t, s.owner, "", "GET", w+"/projects/OLD/run-outlook?agent=@artist", nil, 200, &got)
		if got["outlook"] != "task_closed" {
			t.Fatalf("a project archived: %v", got)
		}
	})
}

// TestAProjectsOutlookIsAPersonsAndTellsNothingOfWhatTheyMayNotSee: an
// agent, with its own token or a run's, is not told what a task not made
// yet would start on its person's computers; a project the caller may not
// see is answered as one that is not there, by key or by id.
func TestAProjectsOutlookIsAPersonsAndTellsNothingOfWhatTheyMayNotSee(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		s.call(t, nil, s.agentToken(t, "artist"), "GET", w+"/projects/SVA/run-outlook?agent=@artist", nil, 403, nil)
		laptop := s.readyComputer(t, s.owner, "0123456789abcdef", "SVA")
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@artist"})
		run := s.claimRun(t, laptop, 0)
		if run == nil {
			t.Fatal("no run claimed")
		}
		if status, _ := s.send(t, nil, run.Claim.Token, "GET", w+"/projects/SVA/run-outlook?agent=@artist"); status != 403 {
			t.Fatalf("a run's token asks a project's outlook: %d", status)
		}

		token, _ := s.madeToken(t, M{"name": "sva only", "projects": []string{"SVA"}})
		ops, absentID := s.projectID(t, st, "OPS"), id.New()
		_, absent := s.send(t, nil, token, "GET", w+"/projects/"+absentID+"/run-outlook?agent=@artist")
		status, hidden := s.send(t, nil, token, "GET", w+"/projects/"+ops+"/run-outlook?agent=@artist")
		if status != 404 || strings.ReplaceAll(hidden, ops, "X") != strings.ReplaceAll(absent, absentID, "X") {
			t.Fatalf("a hidden project: %d %s; an absent one: %s", status, hidden, absent)
		}
	})
}
