// The branch a task's work is merged into: its project's, or one of the
// task's own (Task.MergeInto). A worktree is made from that branch and
// merged into it, so it is chosen before the work starts. And what follows
// for tasks that wait for one another: work merged into one branch is not
// yet there for a task that goes into another (unreached), until the runner
// sees that it got there (Arrived).

package engine

import (
	"cmp"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	rplace "github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

// projectBranch is the branch that work in s is merged into, unless its
// task says another.
func projectBranch(s core.ProjectSource) string { return cmp.Or(s.Base, s.BaseRef, "main") }

// chooseBranch applies what is said of the branch t's work is merged into:
// a branch's name, or "" or asSet for the project's. The branch need not be
// there: the first work that goes into it makes it, from the project's.
func (c *cx) chooseBranch(t *core.Task, said string) error {
	branch := strings.TrimPrefix(strings.TrimSpace(said), "origin/")
	if branch == asSet {
		branch = ""
	}
	if branch == t.MergeInto {
		return nil
	}
	src, there, err := c.sourceOf(t.ProjectID)
	if err != nil {
		return err
	}
	if there && branch == projectBranch(src) {
		branch = ""
	}
	if branch == t.MergeInto {
		return nil
	}
	switch {
	case branch == "":
	case !rplace.ValidBase(branch):
		return invalid("merge_into", "%q is not a branch name Quadit takes", branch)
	case strings.HasPrefix(branch, "quadit/"):
		return invalid("merge_into", "%s is a branch an agent works on: name one that work is merged into", branch)
	case there && src.Mode != core.FolderWorktree:
		return invalid("merge_into", "agents work right in this project's folder, so nothing is merged there")
	}
	if t.MergeInto != "" {
		// It may have been a person's word, passed on.
		if _, persons, err := c.personsWord(); err != nil {
			return err
		} else if !persons {
			return forbidden("%s goes into %s: a person changes that, or an agent a person asks in a chat", cmp.Or(t.Key, "this task"), t.MergeInto)
		}
	}
	t.MergeInto = branch
	return nil
}

// branchChosen has a task whose branch was changed start from it: a
// worktree not made yet takes it, and one that work began in refuses the
// change.
func (c *cx) branchChosen(t core.Task) error {
	var tree core.Worktree
	if there, err := store.Find(c.ctx, c.tx, &tree, store.Eq("task_id", t.ID), store.Eq("end_state", "")); err != nil || !there {
		return err
	}
	working, err := c.tx.Count(c.ctx, "runs", store.Eq("thread_id", t.ThreadID), store.In("state", []string{core.RunClaimed, core.RunRunning}))
	if err != nil {
		return err
	}
	if tree.Disk != core.DiskNone || working > 0 {
		return &Error{Code: CodeConflict, Field: "merge_into",
			Message: "the work on " + t.Key + " has started from " + tree.Base + " and is merged there: choose another branch once it is merged or removed"}
	}
	var src core.ProjectSource
	if err := c.tx.Get(c.ctx, &src, store.Eq("id", tree.SourceID)); err != nil {
		return err
	}
	_, err = c.setTree(tree.ID, map[string]any{"base": cmp.Or(t.MergeInto, projectBranch(src)), "base_oid": ""}, store.Eq("disk", core.DiskNone))
	return err
}

// unreachedWork is work of a task, merged into another branch than that of
// a task it blocks, and not seen there yet.
type unreachedWork struct {
	waiting string // the id of the task it blocks
	tree    core.Worktree
	src     core.ProjectSource
	branch  string // where the waiting task's work goes
}

// unreached is the work of blockers that the tasks waiting for them, by
// rels, do not have in their own branch yet. Only work of the same
// repository is waited for. Where the work went is its worktree's to say:
// the task may go elsewhere since.
func (r runReads) unreached(waiting, blockers []core.Task, rels []core.Relation) ([]unreachedWork, error) {
	tasks := map[string]core.Task{}
	for _, t := range slices.Concat(waiting, blockers) {
		tasks[t.ID] = t
	}
	var pairs []core.Relation
	var projects, from []string
	for _, rel := range rels {
		b, there := tasks[rel.TaskID]
		w, waits := tasks[rel.RelatedTaskID]
		if there && waits {
			pairs, projects, from = append(pairs, rel), append(projects, w.ProjectID), append(from, b.ID)
		}
	}
	if len(pairs) == 0 {
		return nil, nil
	}
	sources, err := store.ListIn[core.ProjectSource](r.ctx, r.db, "project_id", projects, store.Null("retired_at"))
	if err != nil {
		return nil, err
	}
	merged, err := store.ListIn[core.Worktree](r.ctx, r.db, "task_id", from, store.Eq("end_state", core.TreeMerged))
	if err != nil {
		return nil, err
	}
	var out []unreachedWork
	for _, rel := range pairs {
		w := tasks[rel.RelatedTaskID]
		for _, tree := range merged {
			at := slices.IndexFunc(sources, func(s core.ProjectSource) bool { return s.ProjectID == w.ProjectID && s.ID == tree.SourceID })
			if tree.TaskID != rel.TaskID || at < 0 || mergedHead(tree) == "" {
				continue
			}
			branch := cmp.Or(w.MergeInto, projectBranch(sources[at]))
			if tree.Base != branch && !slices.Contains(tree.Reached, branch) {
				out = append(out, unreachedWork{waiting: w.ID, tree: tree, src: sources[at], branch: branch})
			}
		}
	}
	return out, nil
}

// mergedHead is the last commit of a merged worktree's work.
func mergedHead(w core.Worktree) string { return cmp.Or(w.SeenHead, w.RunHead) }

// arrivals are what the runner is to look for: the work that the tasks of
// runs, requested, wait to see in their own branch.
func (r *Runner) arrivals(runs []core.Run) ([]seam.Arrival, error) {
	byWorkspace := map[string][]core.ThreadID{}
	for _, run := range runs {
		byWorkspace[run.WorkspaceID] = append(byWorkspace[run.WorkspaceID], run.ThreadID)
	}
	var out []seam.Arrival
	asked := map[string]bool{} // a tree and a branch
	for _, ws := range sortedKeys(setOf(byWorkspace)) {
		db := r.e.st.In(ws)
		waiting, err := store.ListIn[core.Task](r.ctx, db, "thread_id", byWorkspace[ws])
		if err != nil {
			return nil, err
		}
		rels, blockers, err := blockersOf(r.ctx, db, waiting)
		if err != nil {
			return nil, err
		}
		away, err := runReads{ctx: r.ctx, db: db, at: r.now()}.unreached(waiting, blockers, rels)
		if err != nil {
			return nil, err
		}
		for _, u := range away {
			if u.src.State != core.SourceReady || u.src.CheckedBinding != r.h.Binding() {
				continue // not known to be the repository the work is in
			}
			key := u.tree.ID + " " + u.branch
			if asked[key] {
				continue
			}
			asked[key] = true
			src := opSource(u.src)
			src.Base = projectBranch(u.src)
			if src.AuthToken, err = r.sourceGitToken(u.src); err != nil {
				src.AuthMissing = true
			}
			out = append(out, seam.Arrival{Tree: u.tree.ID, Source: src, Head: mergedHead(u.tree), Branch: u.branch})
		}
	}
	return out, nil
}

// Arrived writes that a merged tree's work was seen in branch.
func (r *Runner) Arrived(fence seam.Fence, tree, branch string) error {
	if err := r.fenced(fence); err != nil {
		return err
	}
	if !id.Valid(tree) || !rplace.ValidBase(branch) {
		return refused("bad_args", "not a tree and a branch")
	}
	var w core.Worktree
	if there, err := store.Find(r.ctx, r.e.st.In(""), &w, store.Eq("id", tree)); err != nil || !there {
		return seamErr(cmpErr(err, notFound("worktree", tree)))
	}
	return seamErr(r.write(w.WorkspaceID, "worktree.arrived", func(c *cx) error {
		var w core.Worktree
		if err := c.tx.Get(c.ctx, &w, store.Eq("id", tree)); err != nil {
			return err
		}
		if w.EndState != core.TreeMerged || slices.Contains(w.Reached, branch) {
			return nil
		}
		_, err := c.setTree(tree, map[string]any{"reached": append(w.Reached, branch)})
		return err
	}))
}
