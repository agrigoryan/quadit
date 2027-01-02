package engine_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAMergeIsAskedOnlyWithinReach (A1): a person's credential narrowed
// to another project merges nothing of this one, and learns nothing of its
// trees: a task with none, or merged already, is refused all the same.
func TestAMergeIsAskedOnlyWithinReach(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ms := mergeWorld(t, st)
		ms.do(ms.owner.ID, "project.create", M{"key": "GAL", "name": "Galaxy"})
		raw, _ := json.Marshal(M{"task": ms.key, "request_id": id.New()})
		narrowed := engine.Actor{UserID: ms.owner.ID, Projects: []string{ms.projectID("GAL")}}
		_, err := ms.e.Apply(ms.ctx(), ms.ws.ID, narrowed, engine.Change{ID: id.New(), Type: "task.merge", Args: raw})
		if !isCode(err, engine.CodeForbidden) {
			t.Fatalf("a merge outside the credential's projects: %v", err)
		}
		ms.do(ms.owner.ID, "task.create", M{"project": "SVA", "title": "Treeless"})
		raw, _ = json.Marshal(M{"task": "SVA-2", "request_id": id.New()})
		if _, err := ms.e.Apply(ms.ctx(), ms.ws.ID, narrowed, engine.Change{ID: id.New(), Type: "task.merge", Args: raw}); !isCode(err, engine.CodeForbidden) {
			t.Fatalf("a merge of a treeless task outside the credential's projects: %v", err)
		}
		if n, err := ms.db().Count(ms.ctx(), "operations"); err != nil || n != 0 {
			t.Fatalf("operations: %d %v", n, err)
		}
	})
}

// TestASourcesTreesNameOnlyTasksInReach (A8): a source's trees name their
// task and branch to a reader of the task's project as it is now; a task
// moved to a project the reader does not read is named by neither.
func TestASourcesTreesNameOnlyTasksInReach(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sw.worktrees(host{}, "SVA")
		sva := sw.projectID("SVA")
		key := sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss"}).Key
		sw.tree(host{}, key, 1, true, false)
		sw.do(sw.owner.ID, "project.create", M{"key": "GAL", "name": "Galaxy"})
		sw.do(sw.owner.ID, "task.move", M{"id": key, "project": "GAL"})
		for _, all := range []bool{true, false} {
			read, err := sw.e.ReadProjectSource(sw.ctx(), sw.ws.ID, sva, true, false, func(p string) bool { return all || p == sva })
			sw.ok("the source", err)
			if len(read.Worktrees) != 1 {
				t.Fatalf("the trees: %+v", read.Worktrees)
			}
			if tree := read.Worktrees[0]; (tree.TaskKey != "") != all || (tree.Branch != "") != all {
				t.Fatalf("the moved task's tree, read by a reader of every project %v: %+v", all, tree)
			}
		}
	})
}

// TestAMergeAskedOnAChatOfAnotherProjectSaysNothingOfIt (A9): a merge put
// to a person on a chat of another project than the task's asks in
// neutral words, with no tuple, as written and as read.
func TestAMergeAskedOnAChatOfAnotherProjectSaysNothingOfIt(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ms := mergeWorld(t, st)
		ms.do(ms.owner.ID, "project.create", M{"key": "GAL", "name": "Galaxy"})
		// A task the chat's run made in another project than the chat's.
		ms.ready("GAL")
		ms.worktrees(host{}, "GAL")
		ms.install("project_sources", map[string]any{"checked_binding": ms.h.Binding()}, store.Eq("project_id", ms.projectID("GAL")))
		made, err := ms.asRun(ms.alpha, ms.run.Ref.Run, "task.create", M{"project": "GAL", "title": "Draw the stars"})
		ms.ok("the task in GAL", err)
		ms.do(ms.owner.ID, "task.update", M{"id": made.Key, "status": "Done"})
		ms.seamWorld.tree(host{}, made.Key, 2, false, false)
		ms.install("worktrees", map[string]any{"binding": ms.h.Binding(), "run_head": headH1, "run_head_at": 1, "base_oid": baseB0},
			store.Eq("task_id", ms.task(made.Key).ID))
		var tree core.Worktree
		ms.ok("the tree in GAL", ms.db().Get(ms.ctx(), &tree, store.Eq("task_id", ms.task(made.Key).ID)))
		ms.key, ms.tree = made.Key, tree.ID
		res, err := ms.merge(true, id.New())
		ms.ok("merge", err)
		q := ms.queued(res.Ref)
		ms.ok("start", ms.r.Start(ms.fence(), seam.OpStart{ID: res.Ref, Kind: seam.OpMerge, Tree: ms.tree, Version: q.Version}))
		ms.ok("checked", ms.r.Step(ms.fence(), res.Ref, seam.StepNone, seam.StepChecked,
			seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: baseB0, Head: headH1, PreviewTree: previewT1}}))
		ms.ok("asked", ms.r.Finish(ms.fence(), res.Ref, seam.Outcome{State: seam.OpDone, Outcome: seam.Asked}))
		var asked []core.Decision
		ms.ok("the decision", ms.db().List(ms.ctx(), &asked, store.Where(store.Eq("kind", core.DecisionMerge))))
		if len(asked) != 1 || strings.Contains(asked[0].Question, ms.key) || strings.Contains(asked[0].Question, "quadit/") {
			t.Fatalf("the decision's words: %+v", asked)
		}
		ms.ok("its tuple", engine.FillMerges(ms.ctx(), ms.db(), asked))
		if m := asked[0].Merge; m == nil || m.TaskKey != "" || m.Branch != "" || m.Head != "" || m.Base != "" {
			t.Fatalf("the decision's tuple: %+v", m)
		}

		// In a person's own chat only they read it: it says what it asks,
		// while they reach the project.
		own := func() string {
			ms.ok("its tuple", engine.FillMerges(ms.ctx(), ms.db(), asked))
			return asked[0].Merge.TaskKey
		}
		bea := ms.person("bea")
		var has core.Chat // a person has one: this one takes its place
		ms.ok("bea's own", ms.db().Get(ms.ctx(), &has, store.Eq("person_id", bea)))
		_, err = ms.db().Delete(ms.ctx(), "chats", store.Eq("id", has.ID))
		ms.ok("without it", err)
		_, err = ms.db().Delete(ms.ctx(), "threads", store.Eq("id", has.ThreadID))
		ms.ok("without its thread", err)
		ms.install("chats", map[string]any{"person_id": bea, "project_id": nil}, store.Eq("thread_id", asked[0].ThreadID))
		ms.install("threads", map[string]any{"project_id": nil}, store.Eq("id", asked[0].ThreadID))
		if got := own(); got != ms.key {
			t.Fatalf("their own chat's merge is of %q", got)
		}
		ms.install("members", map[string]any{"scope": &core.Scope{Projects: []string{ms.projectID("SVA")}}}, store.Eq("user_id", bea))
		if got := own(); got != "" {
			t.Fatalf("told of a task of a project they do not reach: %q", got)
		}
	})
}
