package server_test

import (
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAWorktreeRunGoesThroughTheRoutes: a computer's worktree folder takes
// a run of its task's own; the accept's place and the end's tree record
// the task's worktree, which whoever may read the task sees as a row (its
// path apart: that is shown with the computer, to its owner) and nobody
// else does; the task's branch is linked. The computer's look at its
// worktrees answers which tasks are closed, of its own alone, and a run
// blocked by a task says so, naming it only to its project's readers.
func TestAWorktreeRunGoesThroughTheRoutes(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Artist", "handle": "artist"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss"})
		s.change(t, s.owner, "", "task.create", M{"project": "OPS", "title": "Ship it"})
		s.change(t, s.owner, "", "task.create", M{"project": "OPS", "title": "Ship the boss"})
		token := func(projects ...string) string {
			var out struct{ Token string }
			s.call(t, s.owner, "", "POST", w+"/tokens", M{"name": "reader " + strings.Join(projects, ","), "projects": projects}, 201, &out)
			return out.Token
		}
		svaOnly, opsOnly := token("SVA"), token("OPS")
		laptop := s.readyComputer(t, s.owner, "0123456789abcdef", "SVA")
		s.call(t, nil, laptop, "PUT", w+"/runner/folders/SVA", M{"label": "~/sva", "mode": "worktree", "base": "main"}, 200, nil)

		// Blocked by OPS-1: the run waits, and says for which task only to
		// a reader of OPS.
		s.change(t, s.owner, "", "relation.add", M{"task": "OPS-1", "type": "blocks", "other": "SVA-1"})
		s.change(t, s.owner, "", "task.update", M{"id": "SVA-1", "assignee": "@artist"})
		if c := s.claimRun(t, laptop, 0); c != nil {
			t.Fatalf("a blocked run was claimed: %s", c.seen())
		}
		type wait struct {
			Reason, Task, Cause, Computer string
			ComputerID                    string `json:"computer_id"`
		}
		waits := func(token, key string) map[string]wait {
			var detail struct {
				WaitsFor map[string]wait `json:"waits_for"`
			}
			s.call(t, nil, token, "GET", w+"/tasks/"+key+"?raw=1", nil, 200, &detail)
			return detail.WaitsFor
		}
		waitsFor := func(token, key string, want wait) {
			t.Helper()
			got := waits(token, key)
			if len(got) != 1 {
				t.Fatalf("the waits: %+v", got)
			}
			for _, why := range got {
				if why != want {
					t.Fatalf("why the run of %s waits: %+v, want %+v", key, why, want)
				}
			}
		}
		waitsFor(s.personToken(t), "SVA-1", wait{Reason: "blocked", Task: "OPS-1", Cause: "open"})
		waitsFor(svaOnly, "SVA-1", wait{Reason: "blocked", Cause: "open"})
		// The outlook says it too, before the run open.
		for _, who := range []struct {
			token string
			task  any
		}{{s.personToken(t), "OPS-1"}, {svaOnly, nil}} {
			var outlook map[string]any
			s.call(t, nil, who.token, "GET", w+"/tasks/SVA-1/run-outlook?agent=@artist", nil, 200, &outlook)
			if outlook["outlook"] != "blocked" || outlook["task"] != who.task || outlook["cause"] != "open" {
				t.Fatalf("the outlook of a blocked task: %v", outlook)
			}
		}
		s.change(t, s.owner, "", "task.update", M{"id": "OPS-1", "status": "done"})

		c := s.claimRun(t, laptop, 0)
		if place := c.Claim.Place; c.Claim.Task.Key != "SVA-1" || c.Claim.Task.ID == "" || place.Mode != "worktree" || place.Base != "main" || place.Branch != "" || place.Siblings == nil {
			t.Fatalf("the claim: %s, place %+v", c.seen(), place)
		}
		runs := w + "/runner/runs/" + c.Claim.Run.ID
		const branch = "quadit/SVA-1-draw-the-boss"
		session := id.New()
		s.call(t, nil, laptop, "POST", runs+"/accept", M{"id": id.New(), "claim_id": c.Claim.Run.ClaimID, "program_session": session,
			"place": M{"mode": "worktree", "branch": branch, "base": "main", "base_commit": "1a2b3c4d", "path": "~/.quadit/worktrees/SVA/SVA-1"}}, 200, nil)
		s.call(t, nil, laptop, "POST", runs+"/end", M{"id": id.New(), "claim_id": c.Claim.Run.ClaimID, "state": "done", "final": "Drawn.",
			"tree": M{"head": "5e6f7a8b", "ahead": 3, "behind": 1, "dirty": 2, "pushed": false, "merged": false}}, 200, nil)

		// Its run ended, another would start in its own worktree.
		var starts map[string]any
		s.call(t, nil, s.personToken(t), "GET", w+"/tasks/SVA-1/run-outlook?agent=@artist", nil, 200, &starts)
		if starts["outlook"] != "starts" || starts["mode"] != "worktree" {
			t.Fatalf("the outlook of a run free to start: %v", starts)
		}

		// The row, to readers of SVA, without its path.
		list := func(token string) []map[string]any {
			var out struct{ Worktrees []map[string]any }
			s.call(t, nil, token, "GET", w+"/list/worktrees", nil, 200, &out)
			return out.Worktrees
		}
		rows := list(svaOnly)
		if len(rows) != 1 || rows[0]["branch"] != branch || rows[0]["ahead"] != float64(3) || rows[0]["dirty"] != float64(2) || rows[0]["path"] != nil {
			t.Fatalf("the worktrees a reader of SVA lists: %+v", rows)
		}
		if rows := list(opsOnly); len(rows) != 0 {
			t.Fatalf("a reader of OPS alone lists %+v", rows)
		}
		var run struct {
			Runs []struct {
				Place      *core.RunPlace
				Generation int
			}
		}
		s.call(t, nil, svaOnly, "GET", w+"/list/runs", nil, 200, &run)
		if len(run.Runs) != 1 || run.Runs[0].Place == nil || *run.Runs[0].Place != (core.RunPlace{Mode: "worktree", Branch: branch, Base: "main"}) {
			t.Fatalf("the run's place: %+v", run.Runs)
		}
		var links struct{ Links []core.TaskLink }
		s.call(t, nil, svaOnly, "GET", w+"/list/links?task=SVA-1", nil, 200, &links)
		if len(links.Links) != 1 || links.Links[0].Kind != "branch" || links.Links[0].Ref != branch || links.Links[0].State != "open" {
			t.Fatalf("the task's links: %+v", links.Links)
		}
		// The path, with the computer, to its owner.
		folders := s.computers(t, s.owner, "")["Computer 0123"].Folders
		if len(folders) != 1 || folders[0].Mode != "worktree" || folders[0].Base != "main" || len(folders[0].Worktrees) != 1 ||
			folders[0].Worktrees[0].Path != "~/.quadit/worktrees/SVA/SVA-1" || folders[0].Worktrees[0].TaskKey != "SVA-1" || folders[0].Worktrees[0].Ahead != 3 {
			t.Fatalf("the computer's folders: %+v", folders)
		}
		// With the agent's session made there, to resume it by hand.
		if got := folders[0].Worktrees[0].Sessions; len(got) != 1 || got[0].Session != session || got[0].Program != "claude" || got[0].AgentID == "" ||
			got[0].Generation != run.Runs[0].Generation {
			t.Fatalf("the sessions in the worktree: %+v, the run's generation %d", got, run.Runs[0].Generation)
		}
		// Not to the computer itself: its registration's answer has none.
		var registered struct{ Runner computerView }
		s.call(t, nil, laptop, "PUT", w+"/runner", registration("0123456789abcdef"), 200, &registered)
		for _, f := range registered.Runner.Folders {
			for _, tree := range f.Worktrees {
				if len(tree.Sessions) != 0 {
					t.Fatalf("a computer's registration is told the sessions: %+v", tree.Sessions)
				}
			}
		}
		if len(registered.Runner.Folders) == 0 || len(registered.Runner.Folders[0].Worktrees) != 1 {
			t.Fatalf("the registration's answer: %+v", registered.Runner.Folders)
		}
		if folders := s.computers(t, nil, opsOnly)["Computer 0123"].Folders; len(folders) != 0 {
			t.Fatalf("a token for OPS sees the computer's folders: %+v", folders)
		}

		// The sweep: the task done, the laptop is told it is closed; another
		// computer's sweep neither learns of it nor removes the laptop's.
		// Until its work is in its base, it blocks: OPS-2 waits for it, on
		// the laptop, named only to a reader of SVA.
		s.change(t, s.owner, "", "task.update", M{"id": "SVA-1", "status": "done"})
		s.change(t, s.owner, "", "relation.add", M{"task": "SVA-1", "type": "blocks", "other": "OPS-2"})
		s.change(t, s.owner, "", "task.update", M{"id": "OPS-2", "assignee": "@artist"})
		laptopID := s.computers(t, s.owner, "")["Computer 0123"].ID
		waitsFor(s.personToken(t), "OPS-2", wait{Reason: "blocked", Task: "SVA-1", Cause: "not_merged", Computer: "Computer 0123", ComputerID: laptopID})
		waitsFor(opsOnly, "OPS-2", wait{Reason: "blocked", Cause: "not_merged"})
		task := c.Claim.Task.ID
		if rows[0]["task_id"] != task {
			t.Fatalf("the worktree's task %v, the claim's %s", rows[0]["task_id"], task)
		}
		held := M{"task": task, "key": "SVA-1", "branch": branch, "base": "main", "head": "5e6f7a8b", "ahead": 3, "dirty": 2, "bytes": 1 << 20, "kept": "not_committed"}
		var swept struct{ Closed []string }
		s.call(t, nil, laptop, "POST", w+"/runner/worktrees", M{"held": []M{held}}, 200, &swept)
		if len(swept.Closed) != 1 || swept.Closed[0] != task {
			t.Fatalf("the laptop's sweep: %+v", swept)
		}
		desk := s.readyComputer(t, s.owner, "00000000000000dd", "SVA")
		s.call(t, nil, desk, "POST", w+"/runner/worktrees", M{"removed": []string{task}}, 200, &swept)
		if len(swept.Closed) != 0 {
			t.Fatalf("another computer's sweep: %+v", swept)
		}
		if rows := list(svaOnly); len(rows) != 1 || rows[0]["removed_at"] != nil || rows[0]["kept"] != "not_committed" {
			t.Fatalf("the laptop's worktree after another computer's sweep: %+v", rows)
		}
		var refused struct {
			Closed  []string
			Refused []struct{ Task, Why string }
		}
		s.call(t, nil, laptop, "POST", w+"/runner/worktrees", M{"held": []M{{"task": "nope", "branch": branch}, held}}, 200, &refused)
		if len(refused.Closed) != 1 || len(refused.Refused) != 1 || refused.Refused[0].Task != "nope" || refused.Refused[0].Why == "" {
			t.Fatalf("a sweep with an entry wrong in itself: %+v", refused)
		}
		s.call(t, nil, laptop, "POST", w+"/runner/worktrees", M{"removed": []string{task}}, 200, nil)
		if rows := list(svaOnly); len(rows) != 1 || rows[0]["removed_at"] == nil {
			t.Fatalf("the laptop's worktree after it removed it: %+v", rows)
		}
		// A person's credential is no computer's.
		s.call(t, nil, s.personToken(t), "POST", w+"/runner/worktrees", M{}, 403, nil)
	})
}
