package engine_test

// Runs in a computer's worktree folder: what the claim says of the place,
// the worktree its reports record and the branch link that follows it,
// the resume rule, and the computer's look at its worktrees (the sweep).

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// worktreesOf is a task's worktrees, oldest first.
func (w *world) worktreesOf(key string) []core.Worktree {
	w.t.Helper()
	var out []core.Worktree
	if err := w.db().List(w.ctx(), &out, store.Q{Where: []store.Cond{store.Eq("task_id", w.task(key).ID)}, Order: "created_at,id"}); err != nil {
		w.t.Fatal(err)
	}
	return out
}

// branchLinks is a task's live branch links.
func (w *world) branchLinks(key string) []core.TaskLink {
	w.t.Helper()
	var out []core.TaskLink
	if err := w.db().List(w.ctx(), &out, store.Where(store.Eq("task_id", w.task(key).ID), store.Eq("kind", core.LinkBranch), store.Live)); err != nil {
		w.t.Fatal(err)
	}
	return out
}

// inWorktree accepts claim c of computer r in the task's worktree on
// branch, and ends it done with tree.
func (w *world) inWorktree(r core.Runner, c *engine.Claim, branch string, tree engine.RunTree) {
	w.t.Helper()
	place := &engine.AcceptPlace{Mode: core.FolderWorktree, Branch: branch, Base: "main", BaseCommit: "1a2b3c4d", Path: "~/.quadit/worktrees/" + c.Task.Key}
	if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(r, c), id.New(), false, place); err != nil {
		w.t.Fatal(err)
	}
	if err := w.e.EndRun(w.ctx(), w.ws.ID, report(r, c), engine.RunEnd{State: core.RunDone, Final: "Done.", Tree: &tree}); err != nil {
		w.t.Fatal(err)
	}
}

// TestARunWorksInItsTasksWorktree: in a worktree folder, the claim says
// so, with the folder's base and the tasks others work on beside it; the
// accept records the task's worktree on the computer and the end what it
// holds, which the task's branch link follows. The next claim of the task
// on that computer names its branch, and its end changes the one link.
func TestARunWorksInItsTasksWorktree(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		for _, title := range []string{"Boss fight", "Sword sound", "Menu", "Done already"} {
			w.do(mia, "task.create", M{"project": "SVA", "title": title})
		}
		w.do(mia, "task.update", M{"id": "SVA-4", "status": "done"})
		w.agent("artist")
		w.agent("coder")
		laptop := w.computer(mia, "SVA")
		w.worktrees(laptop, "SVA")
		if _, err := w.db().Update(w.ctx(), "runner_folders", map[string]any{"base": "main"}, store.Eq("runner_id", laptop.ID)); err != nil {
			t.Fatal(err)
		}
		// Others at work: SVA-3 has a worktree here, SVA-4 too but is
		// closed, and SVA-2's run is the one claimed first.
		w.tree(laptop, "SVA-3", 1, false, false)
		w.tree(laptop, "SVA-4", 1, false, false)
		w.do(mia, "task.update", M{"id": "SVA-2", "assignee": "@coder"})
		first := w.claim(laptop)
		if first.Place.Mode != core.FolderWorktree || first.Place.Branch != "" || first.Place.Base != "main" {
			t.Fatalf("the first claim's place: %+v", first.Place)
		}
		if got := w.run(first.Run.ID).Place; got == nil || got.Mode != core.FolderWorktree {
			t.Fatalf("a claimed run's place: %+v", got)
		}
		w.do(mia, "task.update", M{"id": "SVA-1", "assignee": "@artist"})
		second := w.claim(laptop)
		if second.Task.Key != "SVA-1" {
			t.Fatalf("the second claim, beside the first: %s", seen(second))
		}
		var siblings []string
		for _, s := range second.Place.Siblings {
			siblings = append(siblings, s.Key+" "+s.Agent+" "+s.Branch)
		}
		slices.Sort(siblings)
		if want := []string{"SVA-2 @coder ", "SVA-3  quadit/SVA-3"}; !slices.Equal(siblings, want) {
			t.Fatalf("the siblings: %q, want %q", siblings, want)
		}

		const branch = "quadit/SVA-1-boss-fight"
		w.inWorktree(laptop, second, branch, engine.RunTree{Head: "5e6f7a8b", Ahead: 2, Dirty: 1})
		trees := w.worktreesOf("SVA-1")
		if len(trees) != 1 || trees[0].Branch != branch || trees[0].Base != "main" || trees[0].BaseCommit != "1a2b3c4d" || trees[0].Path != "~/.quadit/worktrees/SVA-1" ||
			trees[0].Head != "5e6f7a8b" || trees[0].Ahead != 2 || trees[0].Dirty != 1 || trees[0].ToldAt == 0 || trees[0].RunnerID != laptop.ID {
			t.Fatalf("the task's worktree: %+v", trees)
		}
		if run := w.run(second.Run.ID); run.Place == nil || *run.Place != (core.RunPlace{Mode: core.FolderWorktree, Branch: branch, Base: "main"}) {
			t.Fatalf("the run's place: %+v", run.Place)
		}
		links := w.branchLinks("SVA-1")
		var data struct {
			Ahead int
			Base  string
		}
		if len(links) != 1 || links[0].Ref != branch || links[0].State != "open" || json.Unmarshal(links[0].Data, &data) != nil || data.Ahead != 2 || data.Base != "main" {
			t.Fatalf("the task's branch links: %+v", links)
		}

		// Again on SVA-1: the claim names the branch; the end, merged, moves
		// the one link.
		w.do(mia, "comment.create", M{"task": "SVA-1", "body": "@artist once more"})
		again := w.claim(laptop)
		if again.Task.Key != "SVA-1" || again.Place.Branch != branch || again.Place.Base != "main" {
			t.Fatalf("the claim of the task again: %s, %+v", seen(again), again.Place)
		}
		w.inWorktree(laptop, again, branch, engine.RunTree{Head: "9a9a9a9a", Merged: true, Pushed: true})
		if links := w.branchLinks("SVA-1"); len(links) != 1 || links[0].State != "merged" || json.Unmarshal(links[0].Data, &data) != nil || data.Ahead != 2 {
			t.Fatalf("the task's branch links after a run merged: %+v", links)
		}
		if trees := w.worktreesOf("SVA-1"); len(trees) != 1 || !trees[0].Merged || trees[0].Head != "9a9a9a9a" {
			t.Fatalf("the task's worktree after a run merged: %+v", trees)
		}

		// A place that is wrong in itself is refused before anything.
		w.do(mia, "comment.create", M{"task": "SVA-1", "body": "@artist and again"})
		bad := w.claim(laptop)
		for _, place := range []engine.AcceptPlace{
			{Mode: "sideways"},
			{Mode: core.FolderInPlace, Branch: "x"},
			{Mode: core.FolderWorktree, Path: "~/x"},
			{Mode: core.FolderWorktree, Branch: "a b", Path: "~/x"},
			{Mode: core.FolderWorktree, Branch: "x", Path: "relative"},
			{Mode: core.FolderWorktree, Branch: "x", BaseCommit: "XYZ", Path: "~/x"},
		} {
			if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(laptop, bad), id.New(), false, &place); err == nil {
				t.Errorf("the place %+v was taken", place)
			}
		}
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(laptop, bad), engine.RunEnd{State: core.RunFailed, Reason: core.RunStartFailed,
			Tree: &engine.RunTree{Ahead: -1}}); err == nil {
			t.Error("a tree that counts below nothing was taken")
		}
	})
}

// TestASessionResumesOnlyInAFolderOfItsMode (W14): a session made in
// place is not resumed once the folder works in worktrees (its path
// changed), and one made in a worktree is.
func TestASessionResumesOnlyInAFolderOfItsMode(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		w.do(mia, "task.create", M{"project": "SVA", "title": "Boss fight"})
		w.agent("artist")
		laptop := w.computer(mia, "SVA")
		w.do(mia, "task.update", M{"id": "SVA-1", "assignee": "@artist"})
		w.finish(laptop, w.claim(laptop), "In place.")
		ask := func(body string) *engine.Claim {
			w.do(mia, "comment.create", M{"task": "SVA-1", "body": "@artist " + body})
			return w.claim(laptop)
		}
		if c := ask("again in place"); !c.Conversation.Resume || c.Place.Mode != core.FolderInPlace || len(c.Place.Siblings) != 0 {
			t.Fatalf("in the same folder in place: resume %v, place %+v", c.Conversation.Resume, c.Place)
		} else {
			w.finish(laptop, c, "Still in place.")
		}
		w.worktrees(laptop, "SVA")
		c := ask("now in a worktree")
		if c.Conversation.Resume || c.Conversation.NativeSession != "" {
			t.Fatalf("a session made in place is resumed in a worktree: %+v", c.Conversation)
		}
		w.inWorktree(laptop, c, "quadit/SVA-1-boss-fight", engine.RunTree{})
		if c := ask("in the worktree again"); !c.Conversation.Resume {
			t.Fatalf("a session made in the worktree is not resumed there: %+v", c.Conversation)
		}
	})
}

// TestAComputerTellsOfItsWorktrees: the sweep updates the computer's
// worktrees and answers which of their tasks are closed; one it did not
// know is recorded when its owner may read the task; one removed is
// marked; and a computer knows only its own.
func TestAComputerTellsOfItsWorktrees(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		mia := w.person("mia")
		for _, key := range []string{"SVA", "SVA", "SVA", "OPS"} {
			w.do(w.owner.ID, "task.create", M{"project": key, "title": "Work"})
		}
		// Mia may read SVA alone.
		w.do(w.owner.ID, "member.update", M{"id": "@mia", "scope": M{"projects": []string{"SVA"}}})
		laptop, desk := w.computer(mia, "SVA"), w.computer(w.owner.ID, "SVA")
		w.tree(laptop, "SVA-1", 1, false, false)
		w.tree(desk, "SVA-2", 1, false, false)
		w.do(w.owner.ID, "task.update", M{"id": "SVA-1", "status": "done"})
		w.do(w.owner.ID, "task.update", M{"id": "SVA-2", "status": "done"})
		w.do(w.owner.ID, "task.delete", M{"id": "SVA-3"})
		held := func(key string, tree engine.RunTree) engine.HeldWorktree {
			return engine.HeldWorktree{Task: w.task(key).ID, Key: key, Branch: "quadit/" + key, Base: "main", RunTree: tree, Bytes: 100}
		}
		closed, err := w.e.SweepWorktrees(w.ctx(), w.ws.ID, laptop.ID, nil, engine.Sweep{Held: []engine.HeldWorktree{
			held("SVA-1", engine.RunTree{Head: "abcd", Merged: true}),
			held("SVA-2", engine.RunTree{Ahead: 5}), // the desk's task: the laptop's own worktree of it, new
			held("SVA-3", engine.RunTree{}),         // in the trash: closed
			held("OPS-1", engine.RunTree{}),         // a task Mia may not read
			{Task: id.New(), Key: "SVA-99", Branch: "quadit/SVA-99"},
		}})
		if err != nil {
			t.Fatal(err)
		}
		want := []string{w.task("SVA-1").ID, w.task("SVA-2").ID, w.task("SVA-3").ID}
		slices.Sort(want)
		slices.Sort(closed)
		if !slices.Equal(closed, want) {
			t.Fatalf("closed: %v, want %v", closed, want)
		}
		if trees := w.worktreesOf("SVA-1"); len(trees) != 1 || !trees[0].Merged || trees[0].Head != "abcd" || trees[0].Bytes != 100 || trees[0].ToldAt == 0 {
			t.Fatalf("the laptop's worktree of SVA-1: %+v", trees)
		}
		if trees := w.worktreesOf("SVA-2"); len(trees) != 2 || trees[0].RunnerID != desk.ID || trees[0].Ahead != 1 || trees[1].RunnerID != laptop.ID || trees[1].Ahead != 5 {
			t.Fatalf("the worktrees of SVA-2: %+v", trees)
		}
		if trees := w.worktreesOf("OPS-1"); len(trees) != 0 {
			t.Fatalf("a worktree of a task its owner may not read was recorded: %+v", trees)
		}

		// Removed: the laptop's of SVA-2, not the desk's.
		if _, err := w.e.SweepWorktrees(w.ctx(), w.ws.ID, laptop.ID, nil, engine.Sweep{Removed: []string{w.task("SVA-2").ID}}); err != nil {
			t.Fatal(err)
		}
		if trees := w.worktreesOf("SVA-2"); trees[0].RemovedAt != 0 || trees[1].RemovedAt == 0 {
			t.Fatalf("the worktrees of SVA-2 after the laptop removed its own: %+v", trees)
		}

		// A sweep wrong in itself changes nothing.
		for _, bad := range []engine.Sweep{
			{Held: []engine.HeldWorktree{{Task: "nope", Branch: "x"}}},
			{Held: []engine.HeldWorktree{{Task: id.New(), Branch: "-x"}}},
			{Held: []engine.HeldWorktree{{Task: id.New(), Branch: "x", Kept: "bored"}}},
			{Held: []engine.HeldWorktree{{Task: id.New(), Branch: "x", RunTree: engine.RunTree{Dirty: -1}}}},
			{Removed: []string{"nope"}},
			{Removed: make([]string, engine.SweepMost+1)},
		} {
			if _, err := w.e.SweepWorktrees(w.ctx(), w.ws.ID, laptop.ID, nil, bad); err == nil {
				t.Errorf("the sweep %+v was taken", bad)
			}
		}

		// A computer removed: its worktrees no longer stand.
		if err := w.st.Write(w.ctx(), w.ws.ID, func(tx store.Tx) error {
			return engine.EndComputerRuns(w.ctx(), tx, w.ws.ID, desk.ID, time.UnixMilli(w.e.Now()))
		}); err != nil {
			t.Fatal(err)
		}
		if trees := w.worktreesOf("SVA-2"); trees[0].RemovedAt == 0 {
			t.Fatalf("a removed computer's worktree stands: %+v", trees[0])
		}
	})
}
