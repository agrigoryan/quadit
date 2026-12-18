package engine_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// request is a request by its id, as stored.
func (sw *seamWorld) request(requestID string) core.HostRequest {
	sw.t.Helper()
	q, there, err := sw.e.HostRequest(sw.ctx(), requestID)
	if err != nil || !there {
		sw.t.Fatalf("request %s: %v", requestID, err)
	}
	return q
}

// TestTheHostsAnswersAreKeptByKind: a quarantine refused still_held
// keeps the processes and stays open; cleared, it closes by its asker. A
// leftovers answer keeps the folders no row names. A tree's inspection
// keeps its disk and facts, the facts for admins alone; an answer that
// cannot be read is refused bad_args.
func TestTheHostsAnswersAreKeptByKind(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sw.worktrees(host{}, "SVA")
		sw.install("project_sources", map[string]any{"checked_binding": sw.h.Binding()}, store.Eq("project_id", sw.projectID("SVA")))
		sw.k.pass(engine.HoldQuiet + time.Second)

		sw.ok("quarantine", sw.r.Quarantine(sw.fence(), seam.QuarantineRow{Why: "not_gone", Record: system.GroupRecord{ID: "g1"}}))
		open, err := sw.st.Install().Quarantines(sw.ctx())
		if err != nil || len(open) != 1 {
			t.Fatalf("quarantines: %+v %v", open, err)
		}
		if _, _, err := sw.e.AskClearQuarantine(sw.ctx(), sw.owner.ID, id.New(), true); err == nil {
			t.Fatal("a clear of no quarantine")
		}
		q, _, err := sw.e.AskClearQuarantine(sw.ctx(), sw.owner.ID, open[0].ID, true)
		sw.ok("clear", err)
		sw.serve(q.ID, seam.Answer{State: seam.AnswerRefused, Reason: seam.AnswerStillHeld,
			Body: json.RawMessage(`{"processes":[{"pid":41,"command":"sleep"}],"unreadable":["g7.json"]}`)})
		var held seam.StillHeld
		if q = sw.request(q.ID); q.Reason != seam.AnswerStillHeld || json.Unmarshal(q.Answer, &held) != nil || len(held.Processes) != 1 ||
			held.Processes[0].PID != 41 || len(held.Unreadable) != 1 {
			t.Fatalf("still held: %s %s", q.Reason, q.Answer)
		}
		// The records unread, by file name, to the install's admin alone.
		if v := engine.ViewRequestFor(q, true); !strings.Contains(string(v.Answer), "g7.json") {
			t.Fatalf("the admin's read: %s", v.Answer)
		}
		if v := engine.ViewRequestFor(q, false); strings.Contains(string(v.Answer), "g7.json") {
			t.Fatalf("another's read: %s", v.Answer)
		}
		if open, _ = sw.st.Install().Quarantines(sw.ctx()); len(open) != 1 {
			t.Fatal("a quarantine still held was closed")
		}
		q, _, err = sw.e.AskClearQuarantine(sw.ctx(), sw.owner.ID, open[0].ID, false)
		sw.ok("clear", err)
		sw.serve(q.ID, seam.Answer{State: seam.AnswerDone, Body: json.RawMessage(`{}`)})
		if open, _ = sw.st.Install().Quarantines(sw.ctx()); len(open) != 0 {
			t.Fatalf("cleared, still open: %+v", open)
		}
		var closed core.Quarantine
		sw.ok("closed", sw.st.Get(sw.ctx(), &closed, store.Eq("record", "g1")))
		if closed.ClearedWhy != core.QuarantineCleared || closed.ClearedBy != sw.owner.ID {
			t.Fatalf("closed: %+v", closed)
		}

		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		g := sw.grant()
		if g.Tree == nil {
			t.Fatal("no tree")
		}
		q, err = sw.e.AskHost(sw.ctx(), sw.owner.ID, core.RequestLeftovers, struct{}{})
		sw.ok("leftovers", err)
		sw.serve(q.ID, seam.Answer{State: seam.AnswerDone, Body: json.RawMessage(`{"entries":[
			{"path":"/data/agents/work/` + g.Tree.ID + `","size":10,"mtime":5},
			{"path":"/data/agents/work/stray","size":3,"mtime":6},
			{"path":"/data/agents/chats/` + id.New() + `","size":1,"mtime":7}]}`)})
		var left struct {
			Folders []engine.LeftoverFolder `json:"folders"`
		}
		_ = json.Unmarshal(sw.request(q.ID).Answer, &left)
		if len(left.Folders) != 2 || left.Folders[0].Path != "/data/agents/work/stray" || left.Folders[0].Modified != 6 {
			t.Fatalf("leftovers: %+v", left)
		}

		res := sw.do(sw.owner.ID, "worktree.inspect", M{"worktree": g.Tree.ID})
		if res.Key != "request" {
			t.Fatalf("inspect: %+v", res)
		}
		sw.serve(res.Ref, seam.Answer{State: seam.AnswerDone, Body: json.RawMessage(`[1]`)})
		if q = sw.request(res.Ref); q.State != core.RequestRefused || q.Reason != seam.AnswerBadArgs {
			t.Fatalf("an answer that cannot be read: %+v", q)
		}
		res = sw.do(sw.owner.ID, "worktree.inspect", M{"worktree": g.Tree.ID})
		sw.serve(res.Ref, seam.Answer{State: seam.AnswerDone, Body: json.RawMessage(`{"disk":"made","facts":{"folder":"yes"}}`)})
		q = sw.request(res.Ref)
		if v := engine.ViewRequest(q); !strings.Contains(string(v.Answer), `"facts"`) || !strings.Contains(string(v.Answer), `"made"`) {
			t.Fatalf("inspected, as an admin: %s", v.Answer)
		}
		if v := engine.ViewRequestFor(q, false); strings.Contains(string(v.Answer), `"facts"`) || !strings.Contains(string(v.Answer), `"disk"`) {
			t.Fatalf("inspected, as another: %s", v.Answer)
		}
		sw.refused(engine.CodeForbidden, sw.person("pat"), "worktree.inspect", M{"worktree": g.Tree.ID})
	})
}

// TestATrashWaitsForTheAgents: a workspace's trash is refused in_use, with
// counts, while a claim of the hold's binding is unreaped; with nothing
// held, its requested runs end not_started workspace_deleted, what waited
// behind them from another asker settled with them, and no run is asked
// in their place (S25).
func TestATrashWaitsForTheAgents(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sw.k.pass(engine.HoldQuiet + time.Second)
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		g := sw.grant()
		e := sw.refused(engine.CodeInUse, sw.owner.ID, "workspace.delete", M{"confirm": sw.ws.Slug})
		if use, ok := e.Counts.(store.InUse); !ok || use.Runs != 1 {
			t.Fatalf("in_use counts: %+v", e.Counts)
		}
		sw.install("runs", map[string]any{"reaped_at": sw.e.Now(), "state": core.RunFailed, "reason": core.RunInterrupted,
			"ended_at": sw.e.Now()}, store.Eq("id", g.Ref.Run))
		gate := sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the gate", "assignee": "@alpha"}).Key
		mia := sw.person("mia")
		sw.do(mia, "message.create", M{"task": gate, "body": "@alpha make it red"})
		var asked []core.Run
		sw.ok("runs", sw.db().List(sw.ctx(), &asked, store.Q{Where: []store.Cond{store.Eq("state", core.RunRequested)}}))
		if len(asked) != 1 {
			t.Fatalf("requested: %d", len(asked))
		}
		sw.do(sw.owner.ID, "workspace.delete", M{"confirm": sw.ws.Slug})
		if r := sw.run(asked[0].ID); r.State != core.RunNotStarted || r.Reason != core.RunWorkspaceDeleted {
			t.Fatalf("the requested run: %s %s", r.State, r.Reason)
		}
		if n, err := sw.st.In(sw.ws.ID).Count(sw.ctx(), "runs", store.In("state", core.OpenRunStates)); err != nil || n != 0 {
			t.Fatalf("runs asked as the workspace went: %d %v", n, err)
		}
		if n, err := sw.st.In(sw.ws.ID).Count(sw.ctx(), "notifications", store.Null("run_id"), store.NotNull("asked_by")); err != nil || n != 0 {
			t.Fatalf("items left pending: %d %v", n, err)
		}
	})
}

// TestATrashWaitsForAnEarlierBindingsClaims (S11): after a rebind, a claim
// of the earlier binding not reaped yet keeps the workspace's trash
// refused in_use; once Settle reaped it, the trash goes on.
func TestATrashWaitsForAnEarlierBindingsClaims(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		g := sw.grant()
		sw.rebindHere()
		if e := sw.refused(engine.CodeInUse, sw.owner.ID, "workspace.delete", M{"confirm": sw.ws.Slug}); e.Counts == nil {
			t.Fatal("no counts")
		}
		sw.ok("settle", sw.r.Settle(sw.fence()))
		if r := sw.run(g.Ref.Run); r.ClaimID == g.Ref.ClaimID && r.ReapedAt == 0 {
			t.Fatalf("the claim is still held after the settle: %+v", r)
		}
		sw.do(sw.owner.ID, "workspace.delete", M{"confirm": sw.ws.Slug})
	})
}
