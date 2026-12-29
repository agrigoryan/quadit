package engine_test

// Why a requested run waits, and that the agents' claim agrees with it:
// the agents take a run exactly when the reason says nothing keeps it.

import (
	"cmp"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// waitScene is a run's world as a case of the table sets it: Mia, and her
// run under test.
type waitScene struct {
	mia string
	run core.Run
}

// set changes the agents' settings.
func (w *world) set(_ host, fields map[string]any) {
	w.t.Helper()
	w.install("agent_settings", fields, store.Eq("id", 1))
}

// install changes the install's rows of table where selects.
func (w *world) install(table string, fields map[string]any, where ...store.Cond) {
	w.t.Helper()
	if _, err := w.db().Update(w.ctx(), table, fields, where...); err != nil {
		w.t.Fatal(err)
	}
}

// retake takes the hold again as a restart of its process does (fence + 1)
// or, rebind, moves it to another host now; opened, its pass is over.
func (w *world) retake(rebind, opened bool) {
	w.t.Helper()
	ctx := w.ctx()
	var hold core.AgentHold
	if err := w.st.Atomic(ctx, func(db store.DB) (err error) {
		in := db.Install()
		hold, err = in.HoldRead(ctx, true)
		if err != nil {
			return err
		}
		if rebind {
			hold, _, err = in.HoldRebind(ctx, hold.HostID, hold.Fence, id.New(), func() int64 { return time.Now().UnixMilli() })
		} else {
			hold, _, err = in.HoldTake(ctx, hold.HostID, func() int64 { return time.Now().UnixMilli() })
		}
		if err != nil || !opened {
			return err
		}
		return in.HoldOpened(ctx, hold.Fence)
	}); err != nil {
		w.t.Fatal(err)
	}
	if rebind { // the sources checked under the new binding
		w.install("project_sources", map[string]any{"checked_binding": hold.Binding})
	}
}

// worktrees makes the source of the project with key a source of
// worktrees, found ready.
func (w *world) worktrees(_ host, key string) {
	w.t.Helper()
	w.install("project_sources", map[string]any{"mode": core.FolderWorktree, "base": "main", "merge_policy": core.MergeAsk,
		"push_policy": core.PushNever, "common_dir": "/src/" + key + "/.git", "common_id": "2:" + key, "base_ref": "refs/heads/main"},
		store.Eq("project_id", w.projectID(key)), store.Null("retired_at"))
}

// projectID is the id of the project with key.
func (w *world) projectID(key string) string {
	w.t.Helper()
	var p core.Project
	if err := w.db().Get(w.ctx(), &p, store.Eq("key", key)); err != nil {
		w.t.Fatal(err)
	}
	return p.ID
}

// tree stores a worktree of the task with key in its project's source, as
// the agents would leave it: live and made, holding ahead commits not in
// its base, or not known (made unknown) when ahead is negative; ended
// merged, or removed.
func (w *world) tree(_ host, key string, ahead int, merged bool, removed bool) {
	w.t.Helper()
	t := w.task(key)
	var src core.ProjectSource
	if err := w.db().Get(w.ctx(), &src, store.Eq("project_id", t.ProjectID), store.Null("retired_at")); err != nil {
		w.t.Fatal(err)
	}
	now := w.e.Now()
	live, err := w.db().Count(w.ctx(), "worktrees", store.Eq("source_id", src.ID), store.Eq("end_state", ""))
	if err != nil {
		w.t.Fatal(err)
	}
	tree := core.Worktree{Slot: live + 1, ID: id.New(), WorkspaceID: w.ws.ID, ProjectID: t.ProjectID, SourceID: src.ID, SourceRev: src.Rev, Binding: 1, TaskID: t.ID,
		Generation: 1, AgentID: w.owner.ID, Branch: "quadit/" + key, Base: "main", Setup: "none", Isolation: core.IsolationHost, Disk: core.DiskMade, Ahead: max(ahead, 0),
		SeenAt: now, CreatedAt: now, OpenedAt: now, UpdatedSeq: 1}
	switch {
	case ahead < 0:
		tree.Disk, tree.SeenAt = core.DiskUnknown, 0
	case merged:
		tree.EndState, tree.EndedAt = core.TreeMerged, now
	case removed:
		tree.EndState, tree.EndedAt, tree.Disk = core.TreeRemoved, now, core.DiskGone
	}
	if err := w.db().Insert(w.ctx(), tree); err != nil {
		w.t.Fatal(err)
	}
}

// quarantine opens a quarantine that keeps the source of the project with
// key, or everything.
func (w *world) quarantine(_ host, key string, everything bool) {
	w.t.Helper()
	q := core.Quarantine{ID: id.New(), Binding: 1, Record: id.New(), Words: "not gone", Everything: everything, Since: w.e.Now()}
	var places []core.QuarantinePlace
	if key != "" {
		var src core.ProjectSource
		if err := w.db().Get(w.ctx(), &src, store.Eq("project_id", w.projectID(key)), store.Null("retired_at")); err != nil {
			w.t.Fatal(err)
		}
		places = append(places, core.QuarantinePlace{QuarantineID: q.ID, N: 1, Path: src.Path, SourceID: src.ID})
	}
	if _, err := w.db().Install().Quarantine(w.ctx(), q, places); err != nil {
		w.t.Fatal(err)
	}
}

// hold holds the account of the agents' claude for d from now.
func (w *world) hold(_ host, d time.Duration) {
	w.t.Helper()
	w.install("accounts", map[string]any{"held_until": w.e.Now() + d.Milliseconds(), "held_reason": core.RunUsageLimit, "limit_streak": 1},
		store.Eq("program", core.ProgramClaude))
}

// endUnreaped has the agents claim a run of @coder on the task with key,
// and end it: its program may still be there, for it is not reaped.
func (w *world) endUnreaped(r host, by, key string) {
	w.t.Helper()
	w.do(by, "task.update", M{"id": key, "assignee": "@coder"})
	c := w.claim(r)
	if err := w.acceptRun(c, id.New(), true); err != nil {
		w.t.Fatal(err)
	}
	if err := w.agents().End(c.Ref, seam.Ended{ID: id.New(), SessionGen: c.Session.Generation, State: wire.StateFailed, Reason: wire.ReasonProgramError}); err != nil {
		w.t.Fatal(err)
	}
}

// keyed gives the agent with handle an API-key account; lost, the
// install's key has changed since, so the account's no longer opens.
func (w *world) keyed(_ host, handle string, lost bool) {
	w.t.Helper()
	keys := []string{"the-install-key-of-this-test-32b"}
	if lost {
		keys = append(keys, "another-install-key-since-then-3")
	}
	for i, key := range keys {
		sealer, err := auth.NewSealer([]byte(key))
		if err != nil {
			w.t.Fatal(err)
		}
		w.e = engine.New(w.st, sealer)
		if i > 0 {
			continue
		}
		acc, err := w.e.CreateAccount(w.ctx(), w.ws.ID, w.owner.ID, engine.AccountCreateArgs{Program: core.ProgramClaude, Name: "Key", APIKey: "sk-ant-a-key-of-this-test-1234567"})
		if err != nil {
			w.t.Fatal(err)
		}
		w.do(w.owner.ID, "agent.update", M{"id": "@" + handle, "account_id": acc.ID})
	}
}

// TestWhyARunWaits: a requested run says what keeps it, one reason for
// each thing that can, and when several do, the first in the order of
// core.WaitsReasons; and the agents' claim agrees with it: it does not take
// the run while something keeps it, and does once nothing does.
func TestWhyARunWaits(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		// before sets the scene before Mia assigns SVA-1 to @artist; after,
		// once the run is requested.
		before, after func(w *world, s *waitScene)
		// asks is what asks for @artist's run instead of that.
		asks func(w *world, s *waitScene)
		want          string
		// until, that the hold's end is said.
		until bool
		// cause is why a task blocks it (blocked: open when not said).
		cause string
		// read: only the read is checked (the hold was taken again
		// behind the test's; the grant's side is TestOnlyARebindWaitsAQuiet).
		read bool
	}{
		{name: "the agents take it", before: func(w *world, s *waitScene) { w.ready("SVA") }},
		{name: "no source", want: core.WaitsNoSource},
		{name: "no source for the project", before: func(w *world, s *waitScene) { w.ready("OPS") }, want: core.WaitsNoSource},
		{name: "the source is not ready", before: func(w *world, s *waitScene) {
			w.ready("SVA")
			w.install("project_sources", map[string]any{"state": core.SourceMissing}, store.Eq("project_id", w.task("SVA-1").ProjectID))
		}, want: core.WaitsSourceNotReady},
		{name: "the agents are off", before: func(w *world, s *waitScene) {
			w.set(w.ready("SVA"), map[string]any{"enabled": false})
		}, want: core.WaitsAgentsOff},
		{name: "the program is not installed", before: func(w *world, s *waitScene) {
			w.ready("SVA")
			w.install("programs", map[string]any{"found": false, "version": "", "path": ""}, store.Eq("program", core.ProgramClaude))
		}, want: core.WaitsNotInstalled},
		{name: "the program is not signed in", before: func(w *world, s *waitScene) {
			w.ready("SVA")
			w.install("host_logins", map[string]any{"signed_in": false}, store.Eq("program", core.ProgramClaude))
		}, want: core.WaitsNotSignedIn},
		{name: "paused", before: func(w *world, s *waitScene) { w.set(w.ready("SVA"), map[string]any{"paused": true}) }, want: core.WaitsPaused},
		{name: "the account is held", before: func(w *world, s *waitScene) { w.hold(w.ready("SVA"), time.Hour) },
			want: core.WaitsAccountHeld, until: true},
		{name: "the agents run all they take at once", before: func(w *world, s *waitScene) {
			r := w.ready("OPS", "SVA")
			w.set(r, map[string]any{"parallel": 1})
			w.do(s.mia, "task.update", M{"id": "OPS-1", "assignee": "@coder"})
			w.claim(r)
		}, want: core.WaitsBusy},
		// One run a place (W13): in place, one run a source; in a worktree
		// source, tasks side by side, one run a task.
		{name: "in place, a run on another task keeps it", before: func(w *world, s *waitScene) {
			r := w.ready("SVA")
			w.do(s.mia, "task.update", M{"id": "SVA-2", "assignee": "@coder"})
			w.claim(r)
		}, want: core.WaitsSourceBusy},
		{name: "in a worktree source, a run on another task does not keep it", before: func(w *world, s *waitScene) {
			r := w.ready("SVA")
			w.worktrees(r, "SVA")
			w.do(s.mia, "task.update", M{"id": "SVA-2", "assignee": "@coder"})
			w.claim(r)
		}},
		{name: "in a worktree source, another run on its task keeps it", before: func(w *world, s *waitScene) {
			r := w.ready("SVA")
			w.worktrees(r, "SVA")
			w.do(s.mia, "message.create", M{"task": "SVA-1", "body": "@coder have a look"})
			w.claim(r)
		}, want: core.WaitsTreeBusy},
		{name: "in a worktree source, a run there in place from before keeps it", before: func(w *world, s *waitScene) {
			r := w.ready("SVA")
			w.do(s.mia, "task.update", M{"id": "SVA-2", "assignee": "@coder"})
			w.claim(r)
			w.worktrees(r, "SVA")
		}, want: core.WaitsSourceBusy},
		// One reply at a time in a chat, whoever gives it.
		{name: "in a chat, another agent's reply in progress keeps it", before: func(w *world, s *waitScene) {
			r := w.ready("SVA")
			w.worktrees(r, "SVA")
			w.ask(s.mia, w.mainChat("SVA"), "@coder", "Plan the boss")
			w.claim(r)
		}, asks: func(w *world, s *waitScene) { w.ask(s.mia, w.mainChat("SVA"), "@artist", "And draw it") }, want: core.WaitsChatBusy},

		// Blocked by (W15).
		{name: "a task that blocks it is open", before: func(w *world, s *waitScene) {
			w.ready("SVA")
			w.do(s.mia, "relation.add", M{"task": "SVA-2", "type": "blocks", "other": "SVA-1"})
		}, want: core.WaitsBlocked},
		{name: "a task blocked by it does not keep it", before: func(w *world, s *waitScene) {
			w.ready("SVA")
			w.do(s.mia, "relation.add", M{"task": "SVA-1", "type": "blocks", "other": "SVA-2"})
		}},
		{name: "a task that blocks it is done, with no worktree", before: func(w *world, s *waitScene) {
			w.ready("SVA")
			w.do(s.mia, "relation.add", M{"task": "SVA-2", "type": "blocks", "other": "SVA-1"})
			w.do(s.mia, "task.update", M{"id": "SVA-2", "status": "done"})
		}},
		{name: "a task that blocks it is done, its worktree holding commits not in its base", before: func(w *world, s *waitScene) {
			w.do(s.mia, "relation.add", M{"task": "SVA-2", "type": "blocks", "other": "SVA-1"})
			w.do(s.mia, "task.update", M{"id": "SVA-2", "status": "done"})
			w.tree(w.ready("SVA"), "SVA-2", 2, false, false)
		}, want: core.WaitsBlocked, cause: core.BlockedNotMerged},
		{name: "a task that blocks it is done, what its worktree holds not known", before: func(w *world, s *waitScene) {
			w.do(s.mia, "relation.add", M{"task": "SVA-2", "type": "blocks", "other": "SVA-1"})
			w.do(s.mia, "task.update", M{"id": "SVA-2", "status": "done"})
			w.tree(w.ready("SVA"), "SVA-2", -1, false, false)
		}, want: core.WaitsBlocked, cause: core.BlockedNotKnown},
		{name: "a task that blocks it is done, a run of it at work", before: func(w *world, s *waitScene) {
			r := w.ready("SVA")
			w.worktrees(r, "SVA")
			w.do(s.mia, "relation.add", M{"task": "SVA-2", "type": "blocks", "other": "SVA-1"})
			w.do(s.mia, "task.update", M{"id": "SVA-2", "assignee": "@coder"})
			w.claim(r)
			w.do(s.mia, "task.update", M{"id": "SVA-2", "status": "done"})
		}, want: core.WaitsBlocked, cause: core.BlockedWorking},
		{name: "blocks in a circle keep none of its tasks", before: func(w *world, s *waitScene) {
			w.ready("SVA")
			w.do(s.mia, "relation.add", M{"task": "SVA-2", "type": "blocks", "other": "SVA-1"})
			w.do(s.mia, "relation.add", M{"task": "OPS-1", "type": "blocks", "other": "SVA-2"})
			// As data from before relation.add refused to close a circle.
			if err := w.db().Insert(w.ctx(), core.Relation{ID: id.New(), WorkspaceID: w.ws.ID, TaskID: w.task("SVA-1").ID, RelatedTaskID: w.task("OPS-1").ID,
				Type: core.RelBlocks, CreatedBy: s.mia, CreatedAt: w.e.Now()}); err != nil {
				w.t.Fatal(err)
			}
		}},
		{name: "a task that blocks it is done, its worktree merged", before: func(w *world, s *waitScene) {
			w.do(s.mia, "relation.add", M{"task": "SVA-2", "type": "blocks", "other": "SVA-1"})
			w.do(s.mia, "task.update", M{"id": "SVA-2", "status": "done"})
			w.tree(w.ready("SVA"), "SVA-2", 0, true, false)
		}},
		{name: "a task that blocks it is done, its worktree with commits removed", before: func(w *world, s *waitScene) {
			w.do(s.mia, "relation.add", M{"task": "SVA-2", "type": "blocks", "other": "SVA-1"})
			w.do(s.mia, "task.update", M{"id": "SVA-2", "status": "done"})
			w.tree(w.ready("SVA"), "SVA-2", 2, false, true)
		}},
		{name: "a task that blocks it is canceled, its worktree holding commits", before: func(w *world, s *waitScene) {
			w.do(s.mia, "relation.add", M{"task": "SVA-2", "type": "blocks", "other": "SVA-1"})
			w.do(s.mia, "task.update", M{"id": "SVA-2", "status": "Canceled"})
			w.tree(w.ready("SVA"), "SVA-2", 2, false, false)
		}},
		{name: "a task that blocks it is in the trash, its worktree holding commits", before: func(w *world, s *waitScene) {
			w.do(s.mia, "relation.add", M{"task": "SVA-2", "type": "blocks", "other": "SVA-1"})
			// As data from before a live tree held its task out of the trash.
			w.do(s.mia, "task.delete", M{"id": "SVA-2"})
			w.tree(w.ready("SVA"), "SVA-2", 2, false, false)
		}, want: core.WaitsBlocked, cause: core.BlockedNotMerged},
		{name: "a quarantine keeps its source", before: func(w *world, s *waitScene) {
			w.quarantine(w.ready("SVA"), "SVA", false)
		}, want: core.WaitsSourceBusy},
		{name: "in a worktree source, a quarantine of everything keeps it", before: func(w *world, s *waitScene) {
			r := w.ready("SVA")
			w.worktrees(r, "SVA")
			w.quarantine(r, "", true)
		}, want: core.WaitsTreeBusy},
		{name: "blocked comes before every reason of the install", before: func(w *world, s *waitScene) {
			w.do(s.mia, "relation.add", M{"task": "OPS-1", "type": "blocks", "other": "SVA-1"})
		}, want: core.WaitsBlocked},
		{name: "the agent is suspended", before: func(w *world, s *waitScene) { w.ready("SVA") }, after: func(w *world, s *waitScene) {
			w.do(w.owner.ID, "member.update", M{"id": "@artist", "suspended": true})
		}, want: core.WaitsAgentOff},
		{name: "the agent has no program", before: func(w *world, s *waitScene) { w.ready("SVA") }, after: func(w *world, s *waitScene) {
			if _, err := w.db().Update(w.ctx(), "members", map[string]any{"program": ""}, store.Eq("user_id", s.run.AgentID)); err != nil {
				w.t.Fatal(err)
			}
		}, want: core.WaitsNoProgram},
		{name: "its person is suspended", before: func(w *world, s *waitScene) { w.ready("SVA") }, after: func(w *world, s *waitScene) {
			w.do(w.owner.ID, "member.update", M{"id": "@mia", "suspended": true})
		}, want: core.WaitsNoLongerAsked},
		{name: "the request is withdrawn", before: func(w *world, s *waitScene) { w.ready("SVA") }, after: func(w *world, s *waitScene) {
			w.do(s.mia, "task.update", M{"id": "SVA-1", "assignee": nil})
		}, want: core.WaitsNoLongerAsked},

		// Two at once: the first in the order of core.WaitsReasons is said.
		{name: "a suspended agent comes before no source", after: func(w *world, s *waitScene) {
			w.do(w.owner.ID, "member.update", M{"id": "@artist", "suspended": true})
		}, want: core.WaitsAgentOff},
		{name: "a source not ready comes before the agents off", before: func(w *world, s *waitScene) {
			w.set(w.ready("SVA"), map[string]any{"enabled": false})
			w.install("project_sources", map[string]any{"state": core.SourceMissing}, store.Eq("project_id", w.task("SVA-1").ProjectID))
		}, want: core.WaitsSourceNotReady},
		{name: "not signed in comes before paused", before: func(w *world, s *waitScene) {
			w.set(w.ready("SVA"), map[string]any{"paused": true})
			w.install("host_logins", map[string]any{"signed_in": false}, store.Eq("program", core.ProgramClaude))
		}, want: core.WaitsNotSignedIn},
		{name: "a held account comes after paused", before: func(w *world, s *waitScene) {
			r := w.ready("SVA")
			w.set(r, map[string]any{"paused": true})
			w.hold(r, time.Hour)
		}, want: core.WaitsPaused},
		// What the grant alone once knew, and the reads did not say.
		{name: "a run that ended keeps its place until it is reaped", before: func(w *world, s *waitScene) {
			w.endUnreaped(w.ready("SVA"), s.mia, "SVA-2")
		}, want: core.WaitsSourceBusy},
		{name: "a run that ended counts until it is reaped", before: func(w *world, s *waitScene) {
			r := w.ready("OPS", "SVA")
			w.set(r, map[string]any{"parallel": 1})
			w.endUnreaped(r, s.mia, "OPS-1")
		}, want: core.WaitsBusy},
		{name: "a lock it met is not tried again yet", before: func(w *world, s *waitScene) { w.ready("SVA") }, after: func(w *world, s *waitScene) {
			w.install("runs", map[string]any{"not_before": w.e.Now() + time.Minute.Milliseconds(), "busy_reason": core.WaitsTreeBusy, "busy_count": 1},
				store.Eq("id", s.run.ID))
		}, want: core.WaitsTreeBusy},
		{name: "a lock it met is tried again", before: func(w *world, s *waitScene) { w.ready("SVA") }, after: func(w *world, s *waitScene) {
			w.install("runs", map[string]any{"not_before": w.e.Now() - 1, "busy_reason": core.WaitsTreeBusy, "busy_count": 1}, store.Eq("id", s.run.ID))
		}},
		{name: "the app pauses to quit", before: func(w *world, s *waitScene) {
			w.ready("SVA")
			w.e.QuitPaused = func() bool { return true }
		}, want: core.WaitsPaused},
		{name: "its account's key opens", before: func(w *world, s *waitScene) { w.keyed(w.ready("SVA"), "artist", false) }},
		{name: "its account's key does not open", before: func(w *world, s *waitScene) { w.keyed(w.ready("SVA"), "artist", true) },
			want: core.WaitsNoAccountKey},

		{name: "a hold past is no hold", before: func(w *world, s *waitScene) { w.hold(w.ready("SVA"), -time.Minute) }},

		// The hold just taken: a restart's pass, a rebind's quiet.
		{name: "a restart whose recovery pass is not over", before: func(w *world, s *waitScene) {
			w.ready("SVA")
			w.retake(false, false)
		}, want: core.WaitsQuiet, read: true},
		{name: "a restart whose pass is over", before: func(w *world, s *waitScene) {
			w.ready("SVA")
			w.retake(false, true)
		}, read: true},
		{name: "a rebind's quiet, its pass over", before: func(w *world, s *waitScene) {
			w.ready("SVA")
			w.retake(true, true)
		}, want: core.WaitsQuiet, read: true},
	}
	// Each case on a database of its own: the agents' grant is the
	// install's, across workspaces.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			testdb.Each(t, func(t *testing.T, st store.Store) {
				w := newWorld(t, st)
				w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
				w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
				s := &waitScene{mia: w.person("mia")}
				for _, key := range []string{"SVA", "SVA", "OPS"} {
					w.do(s.mia, "task.create", M{"project": key, "title": "Work"})
				}
				artist := w.agent("artist")
				w.agent("coder")
				w.heldLongSince()
				if tc.before != nil {
					tc.before(w, s)
				}
				if tc.asks != nil {
					tc.asks(w, s)
				} else {
					w.do(s.mia, "task.update", M{"id": "SVA-1", "assignee": "@artist"})
				}
				s.run = w.openRun(artist)
				if tc.after != nil {
					tc.after(w, s)
				}

				waits, err := w.e.RunsWaitFor(w.ctx(), w.db(), []core.Run{w.run(s.run.ID)}, w.e.Now())
				if err != nil {
					t.Fatal(err)
				}
				got := waits[s.run.ID]
				if got.Reason != tc.want || (got.Until != 0) != tc.until {
					t.Fatalf("why it waits: %+v; want %q, until said %v", got, tc.want, tc.until)
				}
				if blocked := got.Reason == core.WaitsBlocked; blocked != (got.Task != "") || blocked && w.task(got.Task).ProjectID != got.TaskProject() {
					t.Fatalf("a run waiting for %q names the task %q of the project %q", got.Reason, got.Task, got.TaskProject())
				}
				if want := cmp.Or(tc.cause, core.BlockedOpen); got.Reason == core.WaitsBlocked && got.Cause != want {
					t.Fatalf("blocked: %+v; want cause %s", got, want)
				}

				if tc.read {
					return
				}
				// The agents claim: they do not take the run while, read as
				// they claim, something keeps it, and once nothing does, they
				// have taken it.
				why := got.Reason
				c, _ := w.grant()
				taken := c != nil && c.Run.ID == s.run.ID
				if taken && why != "" {
					t.Fatalf("the agents took a run that waited for %s", why)
				}
				// A run the claim found nothing asks for is ended, not taken.
				if !taken && why == "" && w.run(s.run.ID).State == core.RunRequested {
					t.Fatal("the agents did not take a run nothing keeps")
				}
			})
		})
	}
}

// TestAReasonIsOnlyForARunStillQueued: a run read as requested, but claimed
// before its reason is worked out, gets none: it is never said to wait on
// the folder its own claim now works in.
func TestAReasonIsOnlyForARunStillQueued(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		w.do(mia, "task.create", M{"project": "SVA", "title": "Work"})
		artist := w.agent("artist")
		laptop := w.ready("SVA")
		w.do(mia, "task.update", M{"id": "SVA-1", "assignee": "@artist"})
		read := w.openRun(artist)
		w.claim(laptop)
		waits, err := w.e.RunsWaitFor(w.ctx(), w.db(), []core.Run{read}, w.e.Now())
		if err != nil {
			t.Fatal(err)
		}
		if got, said := waits[read.ID]; said {
			t.Fatalf("a run claimed since it was read waits for %+v", got)
		}
	})
}

// TestABlockThatClosesACircleIsRefused (C3): relation.add refuses a task
// blocking one that already blocks it, itself or through others, whatever
// side adds it; and the outlook says why a blocked run would wait.
func TestABlockThatClosesACircleIsRefused(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		for _, key := range []string{"SVA", "SVA", "OPS"} {
			w.do(w.owner.ID, "task.create", M{"project": key, "title": "Work"})
		}
		w.do(w.owner.ID, "relation.add", M{"task": "SVA-1", "type": "blocks", "other": "OPS-1"})
		w.do(w.owner.ID, "relation.add", M{"task": "OPS-1", "type": "blocks", "other": "SVA-2"})
		for _, args := range []M{
			{"task": "SVA-2", "type": "blocks", "other": "SVA-1"},
			{"task": "SVA-1", "type": "blocked_by", "other": "SVA-2"},
			{"task": "OPS-1", "type": "blocks", "other": "SVA-1"},
		} {
			if e := w.refused(engine.CodeConflict, w.owner.ID, "relation.add", args); !strings.Contains(e.Message, "already blocks") {
				t.Errorf("%v: %s", args, e.Message)
			}
		}
		// Neither way round is a circle of blocks.
		w.do(w.owner.ID, "relation.add", M{"task": "SVA-2", "type": "relates", "other": "SVA-1"})
		w.do(w.owner.ID, "relation.add", M{"task": "SVA-1", "type": "blocks", "other": "SVA-2"})

		artist := w.agent("artist")
		o, err := w.e.RunOutlook(w.ctx(), w.db(), w.member(artist), w.owner.ID, false, engine.TaskWork(w.task("SVA-2")), w.e.Now())
		if err != nil || o.Outlook != core.WaitsBlocked || o.Task == "" || o.Cause != core.BlockedOpen {
			t.Fatalf("the outlook of a blocked task: %+v, %v", o, err)
		}
	})
}
