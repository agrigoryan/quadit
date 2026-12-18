package engine_test

// Why a requested run waits, and that a computer's claim agrees with it:
// a computer takes a run exactly when the reason says nothing keeps it.

import (
	"cmp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// waitScene is a run's world as a case of the table sets it: Mia's
// computers, in the order they are made, and her run under test.
type waitScene struct {
	mia       string
	computers []core.Runner
	run       core.Run
}

// add makes a computer of Mia's (online, Claude Code signed in, a folder
// for each project given) and keeps it in the scene.
func (s *waitScene) add(w *world, projects ...string) core.Runner {
	r := w.computer(s.mia, projects...)
	s.computers = append(s.computers, r)
	return r
}

// set changes a computer's row.
func (w *world) set(r core.Runner, fields map[string]any) {
	w.t.Helper()
	if _, err := w.db().Update(w.ctx(), "runners", fields, store.Eq("id", r.ID)); err != nil {
		w.t.Fatal(err)
	}
}

// folder gives computer r a folder for the project with key.
func (w *world) folder(r core.Runner, key string) {
	w.t.Helper()
	p := w.task(key + "-1").ProjectID
	if err := w.db().Insert(w.ctx(), core.RunnerFolder{ID: id.New(), WorkspaceID: w.ws.ID, RunnerID: r.ID, ProjectID: p, Label: "~/" + key,
		Mode: core.FolderInPlace, CreatedAt: w.e.Now()}); err != nil {
		w.t.Fatal(err)
	}
}

// worktrees makes computer r's folder for the project with key a
// worktree folder.
func (w *world) worktrees(r core.Runner, key string) {
	w.t.Helper()
	if _, err := w.db().Update(w.ctx(), "runner_folders", map[string]any{"mode": core.FolderWorktree}, store.Eq("runner_id", r.ID),
		store.Eq("project_id", w.task(key+"-1").ProjectID)); err != nil {
		w.t.Fatal(err)
	}
}

// tree stores a worktree of the task with key on computer r, as its
// reports would leave it: what it holds told.
func (w *world) tree(r core.Runner, key string, ahead int, merged bool, removed bool) {
	w.t.Helper()
	t := w.task(key)
	tree := core.Worktree{ID: id.New(), WorkspaceID: w.ws.ID, RunnerID: r.ID, ProjectID: t.ProjectID, TaskID: t.ID, Branch: "quadit/" + key,
		Ahead: ahead, Merged: merged, ToldAt: w.e.Now(), CreatedAt: w.e.Now()}
	if removed {
		tree.RemovedAt = w.e.Now()
	}
	if err := w.db().Insert(w.ctx(), tree); err != nil {
		w.t.Fatal(err)
	}
}

// hold holds the accounts of computer r for d from now.
func (w *world) hold(r core.Runner, d time.Duration) {
	w.t.Helper()
	if _, err := w.db().Update(w.ctx(), "accounts", map[string]any{"held_until": w.e.Now() + d.Milliseconds()}, store.Eq("runner_id", r.ID)); err != nil {
		w.t.Fatal(err)
	}
}

// TestWhyARunWaits: a requested run says what keeps it, one reason for
// each thing that can, and when several do, the one closest to being put
// right; and the computers' claims agree with it: none takes the run
// while something keeps it, and one does once nothing does.
func TestWhyARunWaits(t *testing.T) {
	t.Parallel()
	offline := map[string]any{"seen_at": time.Now().Add(-time.Hour).UnixMilli()}
	cases := []struct {
		name string
		// before sets the scene before Mia assigns SVA-1 to @artist; after,
		// once the run is requested.
		before, after func(w *world, s *waitScene)
		want          string
		// offline are the computers named as offline, by their place in
		// the scene; until, that the hold's end is said; computer, the
		// computer named, by its place, when it matters.
		offline  []int
		until    bool
		computer *int
		// cause is why a task blocks it (blocked: open when not said), and
		// blockedOn the computer named (and its id) for a closed one, by its place.
		cause     string
		blockedOn *int
	}{
		{name: "a computer takes it", before: func(w *world, s *waitScene) { s.add(w, "SVA") }},
		{name: "no computer", want: core.WaitsNoComputer},
		{name: "no folder for the project", before: func(w *world, s *waitScene) { s.add(w, "OPS") }, want: core.WaitsNoFolder},
		{name: "the program is not installed", before: func(w *world, s *waitScene) {
			w.set(s.add(w, "SVA"), map[string]any{"programs": []core.RunnerProgram{{Program: core.ProgramCodex, SignedIn: true}}})
		}, want: core.WaitsNotInstalled},
		{name: "the program is not signed in", before: func(w *world, s *waitScene) {
			w.set(s.add(w, "SVA"), map[string]any{"programs": []core.RunnerProgram{{Program: core.ProgramClaude}}})
		}, want: core.WaitsNotSignedIn},
		{name: "offline", before: func(w *world, s *waitScene) { w.set(s.add(w, "SVA"), offline) }, want: core.WaitsOffline, offline: []int{0}},
		{name: "paused", before: func(w *world, s *waitScene) { w.set(s.add(w, "SVA"), map[string]any{"paused": true}) }, want: core.WaitsPaused},
		{name: "the account is held", before: func(w *world, s *waitScene) {
			r := s.add(w, "SVA")
			if _, err := w.db().Update(w.ctx(), "accounts", map[string]any{"held_until": w.e.Now() + time.Hour.Milliseconds()}, store.Eq("runner_id", r.ID)); err != nil {
				w.t.Fatal(err)
			}
		}, want: core.WaitsAccountHeld, until: true},
		{name: "the computer runs all it takes at once", before: func(w *world, s *waitScene) {
			r := s.add(w, "OPS")
			w.set(r, map[string]any{"parallel": 1})
			w.do(s.mia, "task.update", M{"id": "OPS-1", "assignee": "@coder"})
			w.claim(r)
			w.folder(r, "SVA")
		}, want: core.WaitsBusy},
		{name: "another run works in the folder", before: func(w *world, s *waitScene) {
			r := s.add(w)
			w.do(s.mia, "task.update", M{"id": "SVA-2", "assignee": "@coder"})
			w.folder(r, "SVA")
			w.claim(r)
		}, want: core.WaitsFolderBusy},
		// One run a place (W13): in a worktree folder, tasks side by side,
		// one run a task.
		{name: "in a worktree folder, a run on another task does not keep it", before: func(w *world, s *waitScene) {
			r := s.add(w, "SVA")
			w.worktrees(r, "SVA")
			w.do(s.mia, "task.update", M{"id": "SVA-2", "assignee": "@coder"})
			w.claim(r)
		}},
		{name: "in a worktree folder, another run on its task keeps it", before: func(w *world, s *waitScene) {
			r := s.add(w, "SVA")
			w.worktrees(r, "SVA")
			w.do(s.mia, "message.create", M{"task": "SVA-1", "body": "@coder have a look"})
			w.claim(r)
		}, want: core.WaitsFolderBusy},
		{name: "in place, a run on another task keeps it", before: func(w *world, s *waitScene) {
			r := s.add(w, "SVA")
			w.do(s.mia, "task.update", M{"id": "SVA-2", "assignee": "@coder"})
			w.claim(r)
		}, want: core.WaitsFolderBusy},
		{name: "in a worktree folder, a run there in place from before keeps it", before: func(w *world, s *waitScene) {
			r := s.add(w, "SVA")
			w.do(s.mia, "task.update", M{"id": "SVA-2", "assignee": "@coder"})
			w.claim(r)
			w.worktrees(r, "SVA")
		}, want: core.WaitsFolderBusy},

		// Blocked by (W15).
		{name: "a task that blocks it is open", before: func(w *world, s *waitScene) {
			s.add(w, "SVA")
			w.do(s.mia, "relation.add", M{"task": "SVA-2", "type": "blocks", "other": "SVA-1"})
		}, want: core.WaitsBlocked},
		{name: "a task blocked by it does not keep it", before: func(w *world, s *waitScene) {
			s.add(w, "SVA")
			w.do(s.mia, "relation.add", M{"task": "SVA-1", "type": "blocks", "other": "SVA-2"})
		}},
		{name: "a task that blocks it is done, with no worktree", before: func(w *world, s *waitScene) {
			s.add(w, "SVA")
			w.do(s.mia, "relation.add", M{"task": "SVA-2", "type": "blocks", "other": "SVA-1"})
			w.do(s.mia, "task.update", M{"id": "SVA-2", "status": "done"})
		}},
		{name: "a task that blocks it is done, its worktree holding commits not in its base", before: func(w *world, s *waitScene) {
			w.do(s.mia, "relation.add", M{"task": "SVA-2", "type": "blocks", "other": "SVA-1"})
			w.do(s.mia, "task.update", M{"id": "SVA-2", "status": "done"})
			w.tree(s.add(w, "SVA"), "SVA-2", 2, false, false)
		}, want: core.WaitsBlocked, cause: core.BlockedNotMerged, blockedOn: new(0)},
		{name: "a task that blocks it is done, what its worktree holds not told since a run took it", before: func(w *world, s *waitScene) {
			w.do(s.mia, "relation.add", M{"task": "SVA-2", "type": "blocks", "other": "SVA-1"})
			w.do(s.mia, "task.update", M{"id": "SVA-2", "status": "done"})
			w.tree(s.add(w, "SVA"), "SVA-2", 0, false, false)
			if _, err := w.db().Update(w.ctx(), "worktrees", map[string]any{"told_at": nil}, store.Eq("task_id", w.task("SVA-2").ID)); err != nil {
				w.t.Fatal(err)
			}
		}, want: core.WaitsBlocked, cause: core.BlockedNotKnown, blockedOn: new(0)},
		{name: "a task that blocks it is done, a run of it at work", before: func(w *world, s *waitScene) {
			r := s.add(w, "SVA")
			w.worktrees(r, "SVA")
			w.do(s.mia, "relation.add", M{"task": "SVA-2", "type": "blocks", "other": "SVA-1"})
			w.do(s.mia, "task.update", M{"id": "SVA-2", "assignee": "@coder"})
			w.claim(r)
			w.do(s.mia, "task.update", M{"id": "SVA-2", "status": "done"})
		}, want: core.WaitsBlocked, cause: core.BlockedWorking, blockedOn: new(0)},
		{name: "blocks in a circle keep none of its tasks", before: func(w *world, s *waitScene) {
			s.add(w, "SVA")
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
			w.tree(s.add(w, "SVA"), "SVA-2", 0, true, false)
		}},
		{name: "a task that blocks it is done, its worktree with commits removed", before: func(w *world, s *waitScene) {
			w.do(s.mia, "relation.add", M{"task": "SVA-2", "type": "blocks", "other": "SVA-1"})
			w.do(s.mia, "task.update", M{"id": "SVA-2", "status": "done"})
			w.tree(s.add(w, "SVA"), "SVA-2", 2, false, true)
		}},
		{name: "a task that blocks it is canceled, its worktree holding commits", before: func(w *world, s *waitScene) {
			w.do(s.mia, "relation.add", M{"task": "SVA-2", "type": "blocks", "other": "SVA-1"})
			w.do(s.mia, "task.update", M{"id": "SVA-2", "status": "Canceled"})
			w.tree(s.add(w, "SVA"), "SVA-2", 2, false, false)
		}},
		{name: "a task that blocks it is in the trash, its worktree holding commits", before: func(w *world, s *waitScene) {
			w.do(s.mia, "relation.add", M{"task": "SVA-2", "type": "blocks", "other": "SVA-1"})
			w.tree(s.add(w, "SVA"), "SVA-2", 2, false, false)
			w.do(s.mia, "task.delete", M{"id": "SVA-2"})
		}, want: core.WaitsBlocked, cause: core.BlockedNotMerged, blockedOn: new(0)},
		{name: "blocked comes before every computer's reason", before: func(w *world, s *waitScene) {
			w.do(s.mia, "relation.add", M{"task": "OPS-1", "type": "blocks", "other": "SVA-1"})
		}, want: core.WaitsBlocked},
		{name: "the agent is suspended", before: func(w *world, s *waitScene) { s.add(w, "SVA") }, after: func(w *world, s *waitScene) {
			w.do(w.owner.ID, "member.update", M{"id": "@artist", "suspended": true})
		}, want: core.WaitsAgentOff},
		{name: "the agent has no program", before: func(w *world, s *waitScene) { s.add(w, "SVA") }, after: func(w *world, s *waitScene) {
			if _, err := w.db().Update(w.ctx(), "members", map[string]any{"program": ""}, store.Eq("user_id", s.run.AgentID)); err != nil {
				w.t.Fatal(err)
			}
		}, want: core.WaitsNoProgram},
		{name: "its person is suspended", before: func(w *world, s *waitScene) { s.add(w, "SVA") }, after: func(w *world, s *waitScene) {
			w.do(w.owner.ID, "member.update", M{"id": "@mia", "suspended": true})
		}, want: core.WaitsNoLongerAsked},
		{name: "the request is withdrawn", before: func(w *world, s *waitScene) { s.add(w, "SVA") }, after: func(w *world, s *waitScene) {
			w.do(s.mia, "task.update", M{"id": "SVA-1", "assignee": nil})
		}, want: core.WaitsNoLongerAsked},

		// Two at once: the one closest to being put right is said.
		{name: "a suspended agent comes before no computer", after: func(w *world, s *waitScene) {
			w.do(w.owner.ID, "member.update", M{"id": "@artist", "suspended": true})
		}, want: core.WaitsAgentOff},
		{name: "a computer offline with the folder comes before one online without it", before: func(w *world, s *waitScene) {
			s.add(w, "OPS")
			w.set(s.add(w, "SVA"), offline)
		}, want: core.WaitsOffline, offline: []int{1}},
		{name: "every computer offline with the folder is named, not one without it", before: func(w *world, s *waitScene) {
			w.set(s.add(w, "SVA"), offline)
			w.set(s.add(w, "OPS"), offline)
			w.set(s.add(w, "SVA"), offline)
		}, want: core.WaitsOffline, offline: []int{0, 2}},
		{name: "a computer offline and paused is paused", before: func(w *world, s *waitScene) {
			w.set(s.add(w, "SVA"), map[string]any{"seen_at": offline["seen_at"], "paused": true})
		}, want: core.WaitsPaused},
		{name: "a computer offline comes after one paused", before: func(w *world, s *waitScene) {
			w.set(s.add(w, "SVA"), map[string]any{"paused": true})
			w.set(s.add(w, "SVA"), offline)
		}, want: core.WaitsOffline, offline: []int{1}},
		{name: "a computer offline whose account is held is held", before: func(w *world, s *waitScene) {
			r := s.add(w, "SVA")
			w.set(r, offline)
			w.hold(r, time.Hour)
		}, want: core.WaitsAccountHeld, until: true},
		{name: "a computer offline and held is not named among those that would take it", before: func(w *world, s *waitScene) {
			r := s.add(w, "SVA")
			w.set(r, offline)
			w.hold(r, time.Hour)
			w.set(s.add(w, "SVA"), offline)
		}, want: core.WaitsOffline, offline: []int{1}},
		{name: "of two held accounts, the one freed sooner is said", before: func(w *world, s *waitScene) {
			w.hold(s.add(w, "SVA"), 4*time.Hour)
			w.hold(s.add(w, "SVA"), 5*time.Minute)
		}, want: core.WaitsAccountHeld, until: true, computer: new(1)},
		{name: "a held account comes after a paused computer", before: func(w *world, s *waitScene) {
			w.set(s.add(w, "SVA"), map[string]any{"paused": true})
			r := s.add(w, "SVA")
			if _, err := w.db().Update(w.ctx(), "accounts", map[string]any{"held_until": w.e.Now() + time.Hour.Milliseconds()}, store.Eq("runner_id", r.ID)); err != nil {
				w.t.Fatal(err)
			}
		}, want: core.WaitsAccountHeld, until: true},
		{name: "a computer that takes it comes before one that does not", before: func(w *world, s *waitScene) {
			w.set(s.add(w, "SVA"), map[string]any{"programs": []core.RunnerProgram{{Program: core.ProgramClaude}}})
			s.add(w, "SVA")
		}},
	}
	testdb.Each(t, func(t *testing.T, st store.Store) {
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				w := newWorld(t, st)
				w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
				w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
				s := &waitScene{mia: w.person("mia")}
				for _, key := range []string{"SVA", "SVA", "OPS"} {
					w.do(s.mia, "task.create", M{"project": key, "title": "Work"})
				}
				artist := w.agent("artist")
				w.agent("coder")
				if tc.before != nil {
					tc.before(w, s)
				}
				w.do(s.mia, "task.update", M{"id": "SVA-1", "assignee": "@artist"})
				s.run = w.openRun(artist)
				if tc.after != nil {
					tc.after(w, s)
				}

				waits, err := engine.RunsWaitFor(w.ctx(), w.db(), []core.Run{w.run(s.run.ID)}, w.e.Now())
				if err != nil {
					t.Fatal(err)
				}
				got := waits[s.run.ID]
				var names []string
				for _, c := range got.Offline {
					names = append(names, c.Name)
				}
				var want []string
				for _, i := range tc.offline {
					want = append(want, s.computers[i].Name)
				}
				if got.Reason != tc.want || !slices.Equal(names, want) || (got.Until != 0) != tc.until {
					t.Fatalf("why it waits: %+v; want %q, offline %v, until said %v", got, tc.want, want, tc.until)
				}
				if blocked := got.Reason == core.WaitsBlocked; blocked != (got.Task != "") || blocked && w.task(got.Task).ProjectID != got.TaskProject() {
					t.Fatalf("a run waiting for %q names the task %q of the project %q", got.Reason, got.Task, got.TaskProject())
				}
				if got.Reason == core.WaitsBlocked {
					var on, onID string
					if tc.blockedOn != nil {
						on, onID = s.computers[*tc.blockedOn].Name, s.computers[*tc.blockedOn].ID
					}
					if want := cmp.Or(tc.cause, core.BlockedOpen); got.Cause != want || got.Computer != on || got.ComputerID != onID {
						t.Fatalf("blocked: %+v; want cause %s on %q", got, want, on)
					}
				}
				if tc.computer != nil {
					named := s.computers[*tc.computer]
					var held core.Account
					if err := w.db().Get(w.ctx(), &held, store.Eq("runner_id", named.ID), store.Eq("program", core.ProgramClaude)); err != nil {
						t.Fatal(err)
					}
					if got.Computer != named.Name || got.Until != held.HeldUntil {
						t.Fatalf("why it waits: %+v; want %s, held until %d", got, named.Name, held.HeldUntil)
					}
				}

				// Each of Mia's computers calls in turn, online as it calls: none
				// takes the run while, read as it calls, something keeps it, and
				// once nothing does, one has taken it.
				waitsNow := func() string {
					waits, err := engine.RunsWaitFor(w.ctx(), w.db(), []core.Run{w.run(s.run.ID)}, w.e.Now())
					if err != nil {
						t.Fatal(err)
					}
					return waits[s.run.ID].Reason
				}
				taken := false
				for _, r := range s.computers {
					w.online(r)
					why := waitsNow()
					c, err := w.e.ClaimRun(w.ctx(), w.ws.ID, r.ID, nil)
					if err != nil {
						t.Fatal(err)
					}
					if taken = c != nil && c.Run.ID == s.run.ID; taken {
						if why != "" {
							t.Fatalf("%s took a run that waited for %s", r.Name, why)
						}
						break
					}
				}
				// A run the claim found nothing asks for is ended, not taken.
				if !taken && w.run(s.run.ID).State == core.RunRequested && waitsNow() == "" {
					t.Fatal("no computer took a run nothing keeps")
				}
			})
		}
	})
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
		laptop := w.computer(mia, "SVA")
		w.do(mia, "task.update", M{"id": "SVA-1", "assignee": "@artist"})
		read := w.openRun(artist)
		w.claim(laptop)
		waits, err := engine.RunsWaitFor(w.ctx(), w.db(), []core.Run{read}, w.e.Now())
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
		o, err := engine.RunOutlook(w.ctx(), w.db(), w.member(artist), w.owner.ID, false, engine.TaskWork(w.task("SVA-2")), w.e.Now())
		if err != nil || o.Outlook != core.WaitsBlocked || o.Task == "" || o.Cause != core.BlockedOpen {
			t.Fatalf("the outlook of a blocked task: %+v, %v", o, err)
		}
	})
}
