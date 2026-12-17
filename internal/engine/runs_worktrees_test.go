package engine_test

// Runs in a computer's worktree folder: what the claim says of the place,
// the worktree its reports record and the branch link that follows it,
// the resume rule, and the computer's look at its worktrees (the sweep).

import (
	"encoding/json"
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
			{Mode: core.FolderWorktree, Branch: "quadit/a b", Path: "~/x"},
			{Mode: core.FolderWorktree, Branch: "feature/x", Path: "~/x"},
			{Mode: core.FolderWorktree, Branch: "quadit/x", Path: "relative"},
			{Mode: core.FolderWorktree, Branch: "quadit/x", BaseCommit: "XYZ", Path: "~/x"},
			{Mode: core.FolderWorktree, Branch: "quadit/x", Base: "main@{1}", Path: "~/x"},
		} {
			if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(laptop, bad), id.New(), false, &place); err == nil {
				t.Errorf("the place %+v was taken", place)
			}
		}
		// An end is never refused for its tree: one wrong in itself is
		// passed over.
		w.inWorktree(laptop, bad, branch, engine.RunTree{Ahead: -1})
		if run := w.run(bad.Run.ID); run.State != core.RunDone {
			t.Fatalf("a run whose end gave a tree wrong in itself: %s", run.State)
		}
		if trees := w.worktreesOf("SVA-1"); len(trees) != 1 || trees[0].Known() || !trees[0].Merged {
			t.Fatalf("the task's worktree after an end whose tree was wrong in itself: %+v", trees)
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

// TestAnAcceptGivesItsClaimsPlace (B3): an accept's place is of the mode
// its claim said, and a run claimed in a worktree folder gives one; one
// claimed in place may give none.
func TestAnAcceptGivesItsClaimsPlace(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		w.do(mia, "task.create", M{"project": "SVA", "title": "Boss fight", "assignee": w.agent("artist")})
		laptop := w.computer(mia, "SVA")
		inWorktree := &engine.AcceptPlace{Mode: core.FolderWorktree, Branch: "quadit/SVA-1", Path: "~/w/SVA-1"}
		accept := func(c *engine.Claim, place *engine.AcceptPlace) error {
			return w.e.AcceptRun(w.ctx(), w.ws.ID, report(laptop, c), id.New(), false, place)
		}

		inPlace := w.claim(laptop)
		if err := accept(inPlace, inWorktree); err == nil {
			t.Fatal("a run claimed in place was accepted in a worktree")
		}
		if err := accept(inPlace, nil); err != nil {
			t.Fatalf("a run claimed in place, accepted with no place: %v", err)
		}
		w.finish2(laptop, inPlace, "Done.")

		w.worktrees(laptop, "SVA")
		w.do(mia, "comment.create", M{"task": "SVA-1", "body": "@artist again"})
		c := w.claim(laptop)
		for _, place := range []*engine.AcceptPlace{nil, {Mode: core.FolderInPlace}} {
			if err := accept(c, place); err == nil {
				t.Fatalf("a run claimed in a worktree folder was accepted with the place %+v", place)
			}
		}
		if trees := w.worktreesOf("SVA-1"); len(trees) != 0 {
			t.Fatalf("an accept refused recorded a worktree: %+v", trees)
		}
		if err := accept(c, inWorktree); err != nil {
			t.Fatalf("a run claimed in a worktree folder, accepted there: %v", err)
		}
	})
}

// TestOneWorktreeATaskOnAComputer (B4, B5, E2, E4, E5): a computer has one
// worktree of a task: an accept on another branch moves it there, what it
// held forgotten; one removed is back, not known, with the next accept.
// The branch link is the worktree's own: another on the same branch is
// left as it is, and one a person removed is not made again.
func TestOneWorktreeATaskOnAComputer(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		w.do(mia, "task.create", M{"project": "SVA", "title": "Boss fight", "assignee": w.agent("artist")})
		laptop := w.computer(mia, "SVA")
		w.worktrees(laptop, "SVA")
		const first, second = "quadit/SVA-1-boss-fight", "quadit/SVA-1-big-boss"
		// A person's own link of the branch, with data of their own.
		w.do(mia, "link.set", M{"task": "SVA-1", "kind": "branch", "ref": first, "repo": "game", "data": M{"commits": 7}})
		w.inWorktree(laptop, w.claim(laptop), first, engine.RunTree{Head: "abcd", Ahead: 2})

		// The task renamed: the next run works on a new branch.
		w.do(mia, "comment.create", M{"task": "SVA-1", "body": "@artist again, on a new branch"})
		c := w.claim(laptop)
		if c.Place.Branch != first {
			t.Fatalf("the claim names the branch %q", c.Place.Branch)
		}
		if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(laptop, c), id.New(), false,
			&engine.AcceptPlace{Mode: core.FolderWorktree, Branch: second, Base: "main", Path: "~/w/SVA-1"}); err != nil {
			t.Fatal(err)
		}
		trees := w.worktreesOf("SVA-1")
		if len(trees) != 1 || trees[0].Branch != second || trees[0].Known() || trees[0].Ahead != 0 || trees[0].Head != "" || trees[0].RemovedAt != 0 {
			t.Fatalf("the task's worktrees once a run took another branch: %+v", trees)
		}
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(laptop, c), engine.RunEnd{State: core.RunDone, Final: "Done.", Tree: &engine.RunTree{Ahead: 1}}); err != nil {
			t.Fatal(err)
		}
		links := map[string]map[string]any{}
		for _, l := range w.branchLinks("SVA-1") {
			var data map[string]any
			if err := json.Unmarshal(l.Data, &data); err != nil {
				t.Fatal(err)
			}
			links[l.Ref+" "+l.Repo] = data
		}
		mark := trees[0].ID
		if len(links) != 3 || links[first+" game"]["commits"] != float64(7) || links[first+" game"]["worktree"] != nil ||
			links[first+" "]["ahead"] != float64(2) || links[first+" "]["worktree"] != mark ||
			links[second+" "]["ahead"] != float64(1) || links[second+" "]["worktree"] != mark {
			t.Fatalf("the task's branch links: %v", links)
		}

		// Told again as it is: nothing changes, nobody is told.
		events := w.rows("events")
		sweep := engine.Sweep{Held: []engine.HeldWorktree{{Task: w.task("SVA-1").ID, Key: "SVA-1", Branch: second, Base: "main", RunTree: engine.RunTree{Ahead: 1}}}}
		for range 2 {
			if ans, err := w.e.SweepWorktrees(w.ctx(), w.ws.ID, laptop.ID, nil, sweep); err != nil || len(ans.Refused) != 0 {
				t.Fatalf("a sweep as it is: %+v, %v", ans, err)
			}
		}
		if got := w.rows("events"); got != events {
			t.Fatalf("a sweep that changed nothing told of %d events", got-events)
		}

		// A person removes the link: no report makes it again.
		var own core.TaskLink
		for _, l := range w.branchLinks("SVA-1") {
			if l.Ref == second {
				own = l
			}
		}
		w.do(mia, "link.remove", M{"id": own.ID})
		sweep.Held[0].Ahead = 3
		if _, err := w.e.SweepWorktrees(w.ctx(), w.ws.ID, laptop.ID, nil, sweep); err != nil {
			t.Fatal(err)
		}
		if links := w.branchLinks("SVA-1"); len(links) != 2 {
			t.Fatalf("a link a person removed was made again: %+v", links)
		}

		// Removed, and back with the next run, not known.
		if _, err := w.e.SweepWorktrees(w.ctx(), w.ws.ID, laptop.ID, nil, engine.Sweep{Removed: []string{w.task("SVA-1").ID}}); err != nil {
			t.Fatal(err)
		}
		if trees := w.worktreesOf("SVA-1"); len(trees) != 1 || trees[0].RemovedAt == 0 {
			t.Fatalf("the task's worktree once removed: %+v", trees)
		}
		w.do(mia, "comment.create", M{"task": "SVA-1", "body": "@artist and again"})
		c = w.claim(laptop)
		if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(laptop, c), id.New(), false,
			&engine.AcceptPlace{Mode: core.FolderWorktree, Branch: second, Path: "~/w/SVA-1"}); err != nil {
			t.Fatal(err)
		}
		if trees := w.worktreesOf("SVA-1"); len(trees) != 1 || trees[0].RemovedAt != 0 || trees[0].Known() || trees[0].Ahead != 0 {
			t.Fatalf("the task's worktree back with a run: %+v", trees)
		}
	})
}

// TestABlockerWaitsUntilItsWorkIsKnown (C1): a task closed while a run of
// it works keeps the tasks it blocks waiting until what its worktree holds
// is told: while its run is open, and after its end until a report says
// what the worktree holds, which nothing told is not taken for.
func TestABlockerWaitsUntilItsWorkIsKnown(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		w.do(mia, "task.create", M{"project": "SVA", "title": "Engine", "assignee": w.agent("coder")})
		w.do(mia, "task.create", M{"project": "SVA", "title": "Boss fight"})
		w.do(mia, "relation.add", M{"task": "SVA-1", "type": "blocks", "other": "SVA-2"})
		laptop := w.computer(mia, "SVA")
		w.worktrees(laptop, "SVA")
		c := w.claim(laptop)
		artist := w.agent("artist")
		w.do(mia, "task.update", M{"id": "SVA-2", "assignee": "@artist"})
		waiting := w.openRun(artist)
		waits := func(want string) {
			t.Helper()
			got, err := engine.RunsWaitFor(w.ctx(), w.db(), []core.Run{w.run(waiting.ID)}, w.e.Now())
			if err != nil {
				t.Fatal(err)
			}
			if g := got[waiting.ID]; g.Reason != core.WaitsBlocked && want != "" || g.Reason == core.WaitsBlocked && g.Cause != want {
				t.Fatalf("the blocked run waits for %+v, want %q", g, want)
			}
		}
		waits(core.BlockedOpen)
		// The agent closes its task as it works, before it is accepted.
		w.do(mia, "task.update", M{"id": "SVA-1", "status": "done"})
		waits(core.BlockedWorking)
		if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(laptop, c), id.New(), false,
			&engine.AcceptPlace{Mode: core.FolderWorktree, Branch: "quadit/SVA-1-engine", Path: "~/w/SVA-1"}); err != nil {
			t.Fatal(err)
		}
		waits(core.BlockedWorking)
		// Its end tells nothing of the worktree: not known is not 0 ahead.
		w.finish2(laptop, c, "Done.")
		waits(core.BlockedNotKnown)
		if trees := w.worktreesOf("SVA-1"); len(trees) != 1 || trees[0].Known() || trees[0].Ahead != 0 {
			t.Fatalf("the blocker's worktree: %+v", trees)
		}
		if _, err := w.e.SweepWorktrees(w.ctx(), w.ws.ID, laptop.ID, nil, engine.Sweep{Held: []engine.HeldWorktree{
			{Task: w.task("SVA-1").ID, Key: "SVA-1", Branch: "quadit/SVA-1-engine", RunTree: engine.RunTree{Ahead: 0}}}}); err != nil {
			t.Fatal(err)
		}
		waits("")
	})
}

// TestARunTakesAKeptWorktreeAsItIs (E4): why a closed task's worktree was
// kept no longer holds once a run takes it: its accept and its end clear
// it, for the next sweep to say again.
func TestARunTakesAKeptWorktreeAsItIs(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		w.do(mia, "task.create", M{"project": "SVA", "title": "Engine"})
		laptop := w.computer(mia, "SVA")
		w.worktrees(laptop, "SVA")
		w.tree(laptop, "SVA-1", 1, false, false)
		kept := func(reason string) {
			t.Helper()
			if _, err := w.db().Update(w.ctx(), "worktrees", map[string]any{"kept": reason}, store.Eq("task_id", w.task("SVA-1").ID)); err != nil {
				t.Fatal(err)
			}
		}
		keeps := func(want string) {
			t.Helper()
			if trees := w.worktreesOf("SVA-1"); len(trees) != 1 || trees[0].Kept != want {
				t.Fatalf("the worktree: %+v, want kept %q", trees, want)
			}
		}
		kept(core.KeptNotPushed)
		w.do(mia, "task.update", M{"id": "SVA-1", "assignee": w.agent("coder")})
		c := w.claim(laptop)
		place := &engine.AcceptPlace{Mode: core.FolderWorktree, Branch: "quadit/SVA-1", Base: "main", BaseCommit: "1a2b3c4d", Path: "~/w/SVA-1"}
		if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(laptop, c), id.New(), false, place); err != nil {
			t.Fatal(err)
		}
		keeps("")
		kept(core.KeptInUse)
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(laptop, c), engine.RunEnd{State: core.RunDone, Final: "Done.", Tree: &engine.RunTree{Ahead: 1}}); err != nil {
			t.Fatal(err)
		}
		keeps("")
	})
}

// TestAReportOutOfItsOwnersReachWritesNothing (B1): once a computer's
// owner may no longer read a task's project, the end of a run there is
// taken but writes no worktree nor link, and its worktree is retired; a
// sweep of it is refused and never answered closed.
func TestAReportOutOfItsOwnersReachWritesNothing(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		mia := w.person("mia")
		w.do(mia, "task.create", M{"project": "SVA", "title": "Boss fight", "assignee": w.agent("artist")})
		laptop := w.computer(mia, "SVA")
		w.worktrees(laptop, "SVA")
		c := w.claim(laptop)
		const branch = "quadit/SVA-1-boss-fight"
		if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(laptop, c), id.New(), false,
			&engine.AcceptPlace{Mode: core.FolderWorktree, Branch: branch, Path: "~/w/SVA-1"}); err != nil {
			t.Fatal(err)
		}
		w.do(w.owner.ID, "member.update", M{"id": "@mia", "scope": M{"projects": []string{"OPS"}}})
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(laptop, c), engine.RunEnd{State: core.RunDone, Final: "Done.", Tree: &engine.RunTree{Ahead: 3}}); err != nil {
			t.Fatalf("the end of a run out of its computer's reach: %v", err)
		}
		if run := w.run(c.Run.ID); run.State != core.RunDone {
			t.Fatalf("the run: %s", run.State)
		}
		if trees := w.worktreesOf("SVA-1"); len(trees) != 1 || trees[0].RemovedAt == 0 || trees[0].Ahead != 0 {
			t.Fatalf("the worktree of a task out of its computer's reach: %+v", trees)
		}
		if links := w.branchLinks("SVA-1"); len(links) != 0 {
			t.Fatalf("a link of a task out of its computer's reach: %+v", links)
		}
		w.do(w.owner.ID, "task.update", M{"id": "SVA-1", "status": "done"})
		ans, err := w.e.SweepWorktrees(w.ctx(), w.ws.ID, laptop.ID, nil, engine.Sweep{Held: []engine.HeldWorktree{
			{Task: w.task("SVA-1").ID, Key: "SVA-1", Branch: branch, RunTree: engine.RunTree{Ahead: 3}}}})
		if err != nil || len(ans.Closed) != 0 || len(ans.Refused) != 1 || ans.Refused[0].Task != w.task("SVA-1").ID {
			t.Fatalf("a sweep of a task out of its computer's reach: %+v, %v", ans, err)
		}
		if trees := w.worktreesOf("SVA-1"); trees[0].RemovedAt == 0 || trees[0].Ahead != 0 {
			t.Fatalf("the worktree of a task out of its computer's reach, swept: %+v", trees)
		}
	})
}

// TestAComputerTellsOfItsWorktrees: the sweep takes each entry on its own
// (F3): those right are taken, each wrong one is refused with why; it
// answers which of the tasks held are closed; it takes a worktree it did
// not know only of a task a run of which this computer claimed in a
// worktree folder (B2); a task named twice is refused; one removed marks
// this computer's worktree of it, not another's; and a computer removed,
// or a task purged, leaves no worktree standing.
func TestAComputerTellsOfItsWorktrees(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		mia := w.person("mia")
		for _, key := range []string{"SVA", "SVA", "SVA", "SVA", "OPS"} {
			w.do(w.owner.ID, "task.create", M{"project": key, "title": "Work"})
		}
		laptop, desk := w.computer(mia, "SVA"), w.computer(w.owner.ID, "SVA")
		w.tree(laptop, "SVA-1", 1, false, false)
		w.tree(desk, "SVA-2", 1, false, false)
		w.tree(laptop, "SVA-3", 1, false, false)
		w.tree(laptop, "OPS-1", 1, false, false)
		// A run of SVA-4 claimed on the laptop in a worktree folder, whose
		// worktree's setup failed before its accept.
		w.worktrees(laptop, "SVA")
		w.do(mia, "task.update", M{"id": "SVA-4", "assignee": w.agent("artist")})
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(laptop, w.claim(laptop)), engine.RunEnd{State: core.RunFailed, Reason: core.RunStartFailed}); err != nil {
			t.Fatal(err)
		}
		// Mia may read SVA alone.
		w.do(w.owner.ID, "member.update", M{"id": "@mia", "scope": M{"projects": []string{"SVA"}}})
		w.do(w.owner.ID, "task.update", M{"id": "SVA-1", "status": "done"})
		w.do(w.owner.ID, "task.update", M{"id": "SVA-2", "status": "done"})
		w.do(w.owner.ID, "task.update", M{"id": "OPS-1", "status": "done"})
		w.do(w.owner.ID, "task.delete", M{"id": "SVA-3"})
		held := func(key string, tree engine.RunTree) engine.HeldWorktree {
			return engine.HeldWorktree{Task: w.task(key).ID, Key: key, Branch: "quadit/" + key, Base: "main", RunTree: tree, Bytes: 100}
		}
		gone := id.New()
		ans, err := w.e.SweepWorktrees(w.ctx(), w.ws.ID, laptop.ID, nil, engine.Sweep{Held: []engine.HeldWorktree{
			held("SVA-1", engine.RunTree{Head: "abcd", Merged: true}),
			held("SVA-2", engine.RunTree{Ahead: 5}), // the desk's task: none of its runs claimed on the laptop
			held("SVA-3", engine.RunTree{}),         // in the trash: closed
			held("SVA-4", engine.RunTree{Ahead: 2}), // claimed here in a worktree folder: taken
			held("OPS-1", engine.RunTree{}),         // a task Mia may not read
			{Task: gone, Key: "SVA-99", Branch: "quadit/SVA-99"},
			{Task: "nope", Branch: "quadit/x"},
			{Task: id.New(), Branch: "x"},
			{Task: id.New(), Branch: "quadit/x", Kept: "bored"},
			{Task: id.New(), Branch: "quadit/x", RunTree: engine.RunTree{Dirty: -1}},
		}, Removed: []string{"nope"}})
		if err != nil {
			t.Fatal(err)
		}
		want := []string{w.task("SVA-1").ID, w.task("SVA-3").ID, gone}
		slices.Sort(want)
		slices.Sort(ans.Closed)
		if !slices.Equal(ans.Closed, want) {
			t.Fatalf("closed: %v, want %v", ans.Closed, want)
		}
		refused := map[string]bool{}
		for _, r := range ans.Refused {
			if r.Why == "" {
				t.Errorf("refused without why: %+v", r)
			}
			refused[r.Task] = true
		}
		if len(ans.Refused) != 7 || !refused[w.task("SVA-2").ID] || !refused[w.task("OPS-1").ID] || !refused["nope"] {
			t.Fatalf("refused: %+v", ans.Refused)
		}
		if trees := w.worktreesOf("SVA-1"); len(trees) != 1 || !trees[0].Merged || trees[0].Head != "abcd" || trees[0].Bytes != 100 || !trees[0].Known() {
			t.Fatalf("the laptop's worktree of SVA-1: %+v", trees)
		}
		if trees := w.worktreesOf("SVA-2"); len(trees) != 1 || trees[0].RunnerID != desk.ID {
			t.Fatalf("the worktrees of SVA-2: %+v", trees)
		}
		if trees := w.worktreesOf("SVA-4"); len(trees) != 1 || trees[0].RunnerID != laptop.ID || trees[0].Ahead != 2 {
			t.Fatalf("the worktrees of SVA-4: %+v", trees)
		}
		if trees := w.worktreesOf("OPS-1"); len(trees) != 1 || trees[0].RemovedAt == 0 || trees[0].Ahead != 1 {
			t.Fatalf("the worktree of a task its owner may no longer read: %+v", trees)
		}

		// Named twice, refused both times; on another branch, refused.
		ans, err = w.e.SweepWorktrees(w.ctx(), w.ws.ID, laptop.ID, nil, engine.Sweep{
			Held: []engine.HeldWorktree{held("SVA-1", engine.RunTree{Ahead: 9}), {Task: w.task("SVA-4").ID, Branch: "quadit/SVA-4-other"}}, Removed: []string{w.task("SVA-1").ID}})
		if err != nil || len(ans.Refused) != 3 || len(ans.Closed) != 0 {
			t.Fatalf("a task named twice, and another branch: %+v, %v", ans, err)
		}
		if trees := w.worktreesOf("SVA-1"); trees[0].Ahead != 0 || trees[0].RemovedAt != 0 {
			t.Fatalf("a task named twice changed: %+v", trees)
		}

		// Removed: the laptop's of SVA-4, not the desk's of SVA-2.
		w.tree(desk, "SVA-4", 1, false, false)
		if _, err := w.e.SweepWorktrees(w.ctx(), w.ws.ID, laptop.ID, nil, engine.Sweep{Removed: []string{w.task("SVA-4").ID, w.task("SVA-2").ID}}); err != nil {
			t.Fatal(err)
		}
		for _, tree := range append(w.worktreesOf("SVA-4"), w.worktreesOf("SVA-2")...) {
			if (tree.RemovedAt != 0) != (tree.RunnerID == laptop.ID) {
				t.Fatalf("a worktree after the laptop removed its own: %+v", tree)
			}
		}

		// Too many at once is refused whole.
		if _, err := w.e.SweepWorktrees(w.ctx(), w.ws.ID, laptop.ID, nil, engine.Sweep{Removed: make([]string, engine.SweepMost+1)}); err == nil {
			t.Error("a sweep of too many was taken")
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

		// A task purged: its worktrees go with it.
		trashed := w.task("SVA-3").ID
		if _, _, err := w.e.PurgeTrash(w.ctx(), -time.Hour); err != nil {
			t.Fatal(err)
		}
		if n := w.rows("worktrees", store.Eq("task_id", trashed)); n != 0 {
			t.Fatalf("a purged task's worktrees: %d", n)
		}
	})
}

// TestABranchIsNamedAsGitTakesIt (B7): a branch's name follows git's rules
// for one, in at most 200 bytes, and a task's branch in a worktree is of
// the form its computer makes.
func TestABranchIsNamedAsGitTakesIt(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"main", "release/2.1", "feature/boss-fight", "a.b", "quadit/SVA-12-boss-fight", "naïve", strings.Repeat("a", 200)} {
		if err := engine.CheckBranch("base", name); err != nil {
			t.Errorf("%q refused: %v", name, err)
		}
	}
	for _, name := range []string{"", "-x", "a b", "a..b", "a@{1}", "@", "HEAD", "a:b", "a\\b", "a~1", "a^", "a?", "a*", "a[", "x.lock", "a/x.lock/b",
		".x", "a/.x", "a/", "/a", "a//b", "a.", "a\tb", "a\x7fb", "a\u202eb", "a\u00a0b", strings.Repeat("é", 101)} {
		if err := engine.CheckBranch("base", name); err == nil {
			t.Errorf("%q taken", name)
		}
	}
	for name, ok := range map[string]bool{"quadit/SVA-1": true, "quadit/SVA-1-boss": true, "quadit/": false, "main": false, "feature/quadit/x": false} {
		if err := engine.CheckWorktreeBranch("branch", name); (err == nil) != ok {
			t.Errorf("%q as a task's branch: %v", name, err)
		}
	}
}

// TestARemovedWorktreeIsKeptAMonth (B5): a worktree removed is dropped
// once removed longer than core.WorktreeRemovedKept; a live one stays.
func TestARemovedWorktreeIsKeptAMonth(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Work"})
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "More work"})
		laptop := w.computer(w.owner.ID, "SVA")
		w.tree(laptop, "SVA-1", 0, false, true)
		w.tree(laptop, "SVA-2", 0, false, false)
		for _, step := range []struct {
			after time.Duration
			left  int
		}{{core.WorktreeRemovedKept - time.Hour, 2}, {2 * time.Hour, 1}} {
			k.pass(step.after)
			if err := w.e.PruneRunRecords(w.ctx()); err != nil {
				t.Fatal(err)
			}
			if n := w.rows("worktrees"); n != step.left {
				t.Fatalf("worktrees left %s on: %d, want %d", step.after, n, step.left)
			}
		}
	})
}
