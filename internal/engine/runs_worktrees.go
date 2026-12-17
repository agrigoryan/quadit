// Where a run works in a computer's worktree folder, and what the server
// keeps of each task's worktree there (core.Worktree): the claim says the
// task's branch and the tasks beside it; the run's accept says where the
// worktree is, its end and the computer's look at its worktrees (the
// sweep) what it holds, which the task's branch link follows. Only these
// reports write a worktree, and each change of one reaches the task's
// readers as worktree.updated, the row whole.

package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// claimPlace is how run, claimed by the computer of o, works in its
// folder for task t (ClaimPlace).
func (c *cx) claimPlace(run core.Run, o offer, t core.Task) (ClaimPlace, error) {
	place := ClaimPlace{Mode: o.modes[run.ProjectID], Siblings: []Sibling{}}
	if place.Mode != core.FolderWorktree {
		return place, nil
	}
	place.Base = o.bases[run.ProjectID]
	// The task's worktree of this folder, a live one before one removed:
	// a branch kept after its worktree went is found by it too.
	var own []core.Worktree
	if err := c.tx.List(c.ctx, &own, store.Q{Where: []store.Cond{store.Eq("runner_id", o.runner.ID), store.Eq("task_id", t.ID),
		store.Eq("project_id", run.ProjectID)}, Order: "-created_at,id"}); err != nil {
		return place, err
	}
	slices.SortStableFunc(own, func(a, b core.Worktree) int {
		return cmp.Compare(boolRank(a.RemovedAt != 0), boolRank(b.RemovedAt != 0))
	})
	if len(own) > 0 {
		place.Branch, place.Base = own[0].Branch, cmp.Or(own[0].Base, place.Base)
	}
	var err error
	place.Siblings, err = c.siblings(run, o.runner.ID)
	return place, err
}

// siblings are the other open tasks of run's project that others work on
// now (Sibling): those with a live worktree on the computer runnerID's
// folder for the project, and those with an open run, the latest active
// first, at most siblingsMost.
func (c *cx) siblings(run core.Run, runnerID string) ([]Sibling, error) {
	var here []core.Worktree
	if err := c.tx.List(c.ctx, &here, store.Where(store.Eq("runner_id", runnerID), store.Eq("project_id", run.ProjectID), store.Null("removed_at"),
		store.Ne("task_id", run.TaskID))); err != nil {
		return nil, err
	}
	var open []core.RunHead
	if err := c.tx.List(c.ctx, &open, store.Q{Where: []store.Cond{store.Eq("project_id", run.ProjectID), store.In("state", core.OpenRunStates),
		store.Ne("task_id", run.TaskID)}, Order: "-requested_at,id"}); err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	for _, w := range here {
		ids[w.TaskID] = true
	}
	agentOf := map[string]string{} // task → the agent its latest open run is of
	for _, r := range open {
		ids[r.TaskID] = true
		if agentOf[r.TaskID] == "" {
			agentOf[r.TaskID] = r.AgentID
		}
	}
	if len(ids) == 0 {
		return []Sibling{}, nil
	}
	tasks, err := store.ListIn[core.Task](c.ctx, c.tx, "id", sortedKeys(ids), store.Eq("project_id", run.ProjectID), store.Live)
	if err != nil {
		return nil, err
	}
	statuses, err := store.ListIn[core.Status](c.ctx, c.tx, "project_id", []string{run.ProjectID})
	if err != nil {
		return nil, err
	}
	closed := map[string]bool{}
	for _, s := range statuses {
		closed[s.ID] = !core.OpenCategory(s.Category)
	}
	tasks = slices.DeleteFunc(tasks, func(t core.Task) bool { return closed[t.StatusID] })
	slices.SortFunc(tasks, func(a, b core.Task) int {
		return cmp.Or(cmp.Compare(b.ActivitySeq, a.ActivitySeq), cmp.Compare(a.ID, b.ID))
	})
	tasks = tasks[:min(len(tasks), siblingsMost)]

	// Each one's branch: its worktree's here, else its newest elsewhere.
	taskIDs := make([]string, len(tasks))
	var people []string
	for i, t := range tasks {
		taskIDs[i] = t.ID
		if agentOf[t.ID] == "" && t.AssigneeID != "" {
			agentOf[t.ID] = t.AssigneeID
		}
		people = append(people, agentOf[t.ID])
	}
	trees, err := store.ListIn[core.Worktree](c.ctx, c.tx, "task_id", taskIDs, store.Null("removed_at"))
	if err != nil {
		return nil, err
	}
	slices.SortFunc(trees, func(a, b core.Worktree) int {
		return cmp.Or(cmp.Compare(boolRank(a.RunnerID != runnerID), boolRank(b.RunnerID != runnerID)), cmp.Compare(b.CreatedAt, a.CreatedAt))
	})
	branchOf := map[string]string{}
	for _, w := range trees {
		if branchOf[w.TaskID] == "" {
			branchOf[w.TaskID] = w.Branch
		}
	}
	members, err := store.ListIn[core.Member](c.ctx, c.tx, "user_id", people)
	if err != nil {
		return nil, err
	}
	handleOf := map[string]string{}
	for _, m := range members {
		if m.Kind == core.KindAgent {
			handleOf[m.UserID] = "@" + m.Handle
		}
	}
	out := make([]Sibling, len(tasks))
	for i, t := range tasks {
		out[i] = Sibling{Key: t.Key, Title: t.Title, Agent: handleOf[agentOf[t.ID]], Branch: branchOf[t.ID]}
	}
	return out, nil
}

// sortedKeys is the keys of a set, sorted.
func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// AcceptPlace is where a computer says a run it accepted works (the
// accept's place): the folder's mode, and in a worktree the task's branch,
// the base it was made from and that base's commit, and the worktree's
// path as a label (~ for the home folder).
type AcceptPlace struct {
	Mode       string `json:"mode"`
	Branch     string `json:"branch"`
	Base       string `json:"base"`
	BaseCommit string `json:"base_commit"`
	Path       string `json:"path"`
}

// check refuses a place that is wrong in itself.
func (p AcceptPlace) check() error {
	if !slices.Contains(core.FolderModes, p.Mode) {
		return oneOf("place.mode", "folder mode", p.Mode, core.FolderModes)
	}
	if p.Mode == core.FolderInPlace {
		if p.Branch != "" || p.Base != "" || p.BaseCommit != "" || p.Path != "" {
			return invalid("place", "a run in place works in the folder itself: give its mode alone")
		}
		return nil
	}
	if err := CheckBranch("place.branch", p.Branch); err != nil {
		return err
	}
	if p.Base != "" {
		if err := CheckBranch("place.base", p.Base); err != nil {
			return err
		}
	}
	if p.BaseCommit != "" && !commitHash.MatchString(p.BaseCommit) {
		return invalid("place.base_commit", "place.base_commit is the base's commit: 4 to 64 lower-case hexadecimal digits")
	}
	return CheckFolderLabel("place.path", p.Path)
}

// commitHash is a commit's id, whole or abbreviated.
var commitHash = regexp.MustCompile(`^[0-9a-f]{4,64}$`)

// CheckBranch refuses, as the argument field, what is not a git branch's
// name as a computer gives one: 1 to 255 characters of one line, no space,
// not starting with "-", without "..".
func CheckBranch(field, name string) *Error {
	if !PlainText(name, 255) || strings.ContainsAny(name, " \t") || strings.HasPrefix(name, "-") || strings.Contains(name, "..") {
		return invalid(field, "%s is a branch's name: 1 to 255 characters, no space or control character, not starting with -, without ..", field)
	}
	return nil
}

// acceptPlace records where run, which its computer accepted, works: its
// place on the run, the conversation's folder mode (written with the
// session by the caller), and in a worktree the task's worktree on that
// computer, made or found again (by its branch: a removed one is live
// again). An accept that gives no place (a computer older than worktree
// folders) works where the claim said.
func (c *cx) acceptPlace(run core.Run, place *AcceptPlace, p *patch) (string, error) {
	if place == nil {
		return core.ModeOf(run.Place), nil
	}
	p.put("place", run.Place, &core.RunPlace{Mode: place.Mode, Branch: place.Branch, Base: place.Base})
	if place.Mode != core.FolderWorktree {
		return place.Mode, nil
	}
	var t core.Task
	if err := c.tx.Get(c.ctx, &t, store.Eq("id", run.TaskID)); err != nil {
		return "", err
	}
	w, there, err := c.worktree(run.RunnerID, run.TaskID, place.Branch)
	if err != nil {
		return "", err
	}
	if !there {
		w = core.Worktree{ID: id.New(), WorkspaceID: c.ws, RunnerID: run.RunnerID, TaskID: run.TaskID, Branch: place.Branch, CreatedAt: c.at}
	}
	was := w
	w.ProjectID, w.Path, w.Base, w.BaseCommit, w.RemovedAt = run.ProjectID, place.Path, place.Base, place.BaseCommit, 0
	return place.Mode, c.saveWorktree(was, w, there, t)
}

// worktree reads the worktree of a task on a computer on a branch.
func (c *cx) worktree(runnerID, taskID, branch string) (core.Worktree, bool, error) {
	var w core.Worktree
	there, err := store.Find(c.ctx, c.tx, &w, store.Eq("runner_id", runnerID), store.Eq("task_id", taskID), store.Eq("branch", branch))
	return w, there, err
}

// saveWorktree writes worktree w, which was was (there: stored already),
// and tells task t's readers when it changed.
func (c *cx) saveWorktree(was, w core.Worktree, there bool, t core.Task) error {
	if there && was == w {
		return nil
	}
	seq := c.tx.NextSeq()
	w.UpdatedSeq = seq
	if there {
		if _, err := c.tx.Update(c.ctx, "worktrees", map[string]any{"project_id": w.ProjectID, "path": w.Path, "base": w.Base, "base_commit": w.BaseCommit,
			"head": w.Head, "ahead": w.Ahead, "behind": w.Behind, "dirty": w.Dirty, "pushed": w.Pushed, "merged": w.Merged, "bytes": w.Bytes, "kept": w.Kept,
			"told_at": nullStamp(w.ToldAt), "removed_at": nullStamp(w.RemovedAt), "updated_seq": seq}, store.Eq("id", w.ID)); err != nil {
			return err
		}
	} else if err := c.tx.Insert(c.ctx, w); err != nil {
		return err
	}
	return c.emit(event{seq: seq, typ: "worktree.updated", entity: "worktree", entityID: w.ID, place: inTask(t), data: core.EventData{Row: w, Key: &t.Key}})
}

// nullStamp is a time that may be unset, as a column that holds null for
// none.
func nullStamp(at int64) any {
	if at == 0 {
		return nil
	}
	return at
}

// RunTree is what a run's computer says, at its end, of the task's
// worktree the run worked in: its HEAD, its commits ahead of and behind
// its base, how many files are not committed, whether HEAD is on a remote
// branch and whether it is in the base.
type RunTree struct {
	Head   string `json:"head"`
	Ahead  int    `json:"ahead"`
	Behind int    `json:"behind"`
	Dirty  int    `json:"dirty"`
	Pushed bool   `json:"pushed"`
	Merged bool   `json:"merged"`
}

// check refuses a tree that is wrong in itself.
func (tr RunTree) check(field string) *Error {
	if tr.Head != "" && !commitHash.MatchString(tr.Head) {
		return invalid(field+".head", "%s.head is HEAD's commit: 4 to 64 lower-case hexadecimal digits", field)
	}
	if !counts(int64(tr.Ahead), int64(tr.Behind), int64(tr.Dirty)) || max(tr.Ahead, tr.Behind, tr.Dirty) > treeCountMost {
		return invalid(field, "%s's ahead, behind and dirty count commits and files: 0 to %d", field, treeCountMost)
	}
	return nil
}

// treeCountMost is the most a worktree's count may be, as its columns
// hold.
const treeCountMost = 1<<31 - 1

// endTree records what run's worktree holds at its end (tree): on the
// task's worktree on its computer, found by the branch its accept gave,
// and on the task's branch link. A run that gave no worktree at its
// accept, or no tree at its end, changes neither.
func (c *cx) endTree(run core.Run, tree *RunTree) error {
	if tree == nil || core.ModeOf(run.Place) != core.FolderWorktree || run.Place.Branch == "" {
		return nil
	}
	w, there, err := c.worktree(run.RunnerID, run.TaskID, run.Place.Branch)
	if err != nil || !there {
		return err
	}
	var t core.Task
	if err := c.tx.Get(c.ctx, &t, store.Eq("id", run.TaskID)); err != nil {
		return err
	}
	was := w
	w.Head, w.Ahead, w.Behind, w.Dirty, w.Pushed, w.Merged, w.ToldAt = tree.Head, tree.Ahead, tree.Behind, tree.Dirty, tree.Pushed, tree.Merged, c.at
	if err := c.saveWorktree(was, w, true, t); err != nil {
		return err
	}
	return c.branchLink(w, t, true)
}

// branchLink makes task t's branch link follow its worktree w, as
// `quadit link` makes one (W9): the branch by its name, open or merged,
// with its commits ahead and its base while it is open (once merged, what
// it said while open stays). It is one link a branch, found by its name
// whatever repository it was linked with: the runner's reports name none.
// create says to make it when there is none; else only one there follows.
// It is written in the name of the write's actor, as their own change.
func (c *cx) branchLink(w core.Worktree, t core.Task, create bool) error {
	if t.DeletedAt != 0 {
		return nil
	}
	state := "open"
	if w.Merged {
		state = "merged"
	}
	var data json.RawMessage
	if !w.Merged {
		raw, err := json.Marshal(map[string]any{"ahead": w.Ahead, "base": w.Base})
		if err != nil {
			return err
		}
		data = raw
	}
	var l core.TaskLink
	there, err := store.Find(c.ctx, c.tx, &l, store.Eq("task_id", t.ID), store.Eq("kind", core.LinkBranch), store.Eq("ref", w.Branch), store.Live)
	if err != nil {
		return err
	}
	place, key := inTask(t), &t.Key
	if !there {
		if !create {
			return nil
		}
		seq := c.tx.NextSeq()
		l = core.TaskLink{ID: id.New(), WorkspaceID: c.ws, TaskID: t.ID, Kind: core.LinkBranch, Title: w.Branch, Ref: w.Branch, State: state, Data: data,
			CreatedBy: c.actor.UserID, CreatedAt: c.at, UpdatedAt: c.at, UpdatedSeq: seq}
		if err := c.tx.Insert(c.ctx, l); err != nil {
			return err
		}
		if err := c.touchTask(t.ID, seq); err != nil {
			return err
		}
		return c.emit(event{seq: seq, typ: "link.created", entity: "link", entityID: l.ID, place: place, data: core.EventData{Row: l, Key: key}})
	}
	p := newPatch()
	p.put("state", l.State, state)
	if data != nil && string(data) != string(l.Data) {
		p.set["data"] = data
		p.changes["data"] = core.FieldChange{To: data}
	}
	if p.empty() {
		return nil
	}
	p.set["updated_at"] = c.at
	if err := c.save(p, target{table: "task_links", entity: "link", id: l.ID, place: place, extra: core.EventData{Key: key, LinkKind: l.Kind, LinkRef: &l.Ref}}); err != nil {
		return err
	}
	return c.touchTask(t.ID, c.tx.Seq())
}

// HeldWorktree is one worktree a computer holds, as it tells when it
// looks at its worktrees (the sweep): its task by id and key, its branch
// and base, what it holds (RunTree), its size, and why it keeps it when
// its task is closed (one of core.KeptReasons, or "").
type HeldWorktree struct {
	Task   string `json:"task"`
	Key    string `json:"key"`
	Branch string `json:"branch"`
	Base   string `json:"base"`
	RunTree
	Bytes int64  `json:"bytes"`
	Kept  string `json:"kept"`
}

// Sweep is what a computer tells of its worktrees: those it holds, at most
// SweepMost, and the tasks whose worktrees it removed since it last told.
type Sweep struct {
	Held    []HeldWorktree `json:"held"`
	Removed []string       `json:"removed"`
}

// SweepMost is the most worktrees one sweep tells of, held or removed.
const SweepMost = 500

// check refuses a sweep that is wrong in itself.
func (s Sweep) check() error {
	if len(s.Held) > SweepMost || len(s.Removed) > SweepMost {
		return invalid("held", "a sweep tells of at most %d worktrees held and %d removed: send the rest in another", SweepMost, SweepMost)
	}
	for i, h := range s.Held {
		if !id.Valid(h.Task) {
			return withIndex(i, invalid("held", "a held worktree's task is the task's id"))
		}
		if err := CheckBranch("held.branch", h.Branch); err != nil {
			return withIndex(i, err)
		}
		if h.Base != "" {
			if err := CheckBranch("held.base", h.Base); err != nil {
				return withIndex(i, err)
			}
		}
		if err := h.RunTree.check("held"); err != nil {
			return withIndex(i, err)
		}
		if !counts(h.Bytes) {
			return withIndex(i, invalid("held.bytes", "held.bytes is the worktree's size on disk: 0 to 2^53"))
		}
		if h.Kept != "" && !slices.Contains(core.KeptReasons, h.Kept) {
			return withIndex(i, oneOf("held.kept", "reason a worktree is kept", h.Kept, core.KeptReasons))
		}
	}
	for i, t := range s.Removed {
		if !id.Valid(t) {
			return withIndex(i, invalid("removed", "a removed worktree is named by its task's id"))
		}
	}
	return nil
}

// SweepWorktrees records what the computer runnerID tells of its
// worktrees (W11), in the name of its owner, and answers which of the
// tasks it holds worktrees of are closed (W10: a done or cancelled
// status, or the task in the trash or gone), for it to remove what it may.
//
// A held worktree is found by its task and branch among this computer's
// own and takes what it holds; one the server did not know (its run never
// accepted: its setup failed) is made, of its task's project, when the
// computer's owner may read the task, and is not answered otherwise. A
// task removed marks this computer's worktrees of the task that it does
// not hold on another branch removed. The branch link of a task follows
// its worktree, when it has one. A computer knows only its own worktrees.
// stands, when given, is the route's check that the computer and its
// credential still stand, made first inside the write.
func (e *Engine) SweepWorktrees(ctx context.Context, workspaceID, runnerID string, stands func(store.Tx) error, sweep Sweep) (closed []string, err error) {
	if err := sweep.check(); err != nil {
		return nil, err
	}
	closed = []string{}
	err = e.runWrite(ctx, workspaceID, "worktree.sweep", func(c *cx) error {
		if stands != nil {
			if err := stands(c.tx); err != nil {
				return err
			}
		}
		var r core.Runner
		if err := c.tx.Get(c.ctx, &r, store.Eq("id", runnerID), store.Null("removed_at")); err != nil {
			return err
		}
		if err := c.as(r.OwnerID); err != nil {
			return err
		}
		var owner core.Member
		if err := c.tx.Get(c.ctx, &owner, store.Eq("user_id", r.OwnerID)); err != nil {
			return err
		}
		var mine []core.Worktree
		if err := c.tx.List(c.ctx, &mine, store.Where(store.Eq("runner_id", r.ID))); err != nil {
			return err
		}
		taskIDs := map[string]bool{}
		for _, h := range sweep.Held {
			taskIDs[h.Task] = true
		}
		for _, t := range sweep.Removed {
			taskIDs[t] = true
		}
		// Their tasks, those in the trash too; a task gone is not there.
		tasks, err := store.ListIn[core.Task](c.ctx, c.tx, "id", sortedKeys(taskIDs))
		if err != nil {
			return err
		}
		taskOf := map[string]core.Task{}
		var statusIDs []string
		for _, t := range tasks {
			taskOf[t.ID] = t
			statusIDs = append(statusIDs, t.StatusID)
		}
		statuses, err := store.ListIn[core.Status](c.ctx, c.tx, "id", statusIDs)
		if err != nil {
			return err
		}
		openStatus := map[string]bool{}
		for _, s := range statuses {
			openStatus[s.ID] = core.OpenCategory(s.Category)
		}
		find := func(task, branch string) (core.Worktree, bool) {
			i := slices.IndexFunc(mine, func(w core.Worktree) bool { return w.TaskID == task && w.Branch == branch })
			if i < 0 {
				return core.Worktree{}, false
			}
			return mine[i], true
		}

		answered := map[string]bool{}
		for _, h := range sweep.Held {
			t, live := taskOf[h.Task]
			w, there := find(h.Task, h.Branch)
			switch {
			case there && !live:
				// Its task is gone: nothing to tell its readers, and it is
				// closed.
			case there:
				was := w
				w.Base = cmp.Or(h.Base, w.Base)
				w.Head, w.Ahead, w.Behind, w.Dirty, w.Pushed, w.Merged = h.Head, h.Ahead, h.Behind, h.Dirty, h.Pushed, h.Merged
				w.Bytes, w.Kept, w.ToldAt, w.RemovedAt = h.Bytes, h.Kept, c.at, 0
				if err := c.saveWorktree(was, w, true, t); err != nil {
					return err
				}
				if err := c.branchLink(w, t, false); err != nil {
					return err
				}
			case live && owner.Scope.MayRead(t.ProjectID):
				w = core.Worktree{ID: id.New(), WorkspaceID: c.ws, RunnerID: r.ID, ProjectID: t.ProjectID, TaskID: t.ID, Branch: h.Branch, Base: h.Base,
					Head: h.Head, Ahead: h.Ahead, Behind: h.Behind, Dirty: h.Dirty, Pushed: h.Pushed, Merged: h.Merged, Bytes: h.Bytes, Kept: h.Kept,
					ToldAt: c.at, CreatedAt: c.at}
				if err := c.saveWorktree(w, w, false, t); err != nil {
					return err
				}
				mine = append(mine, w)
			default:
				continue // not this computer's to know
			}
			if !answered[h.Task] && (!live || t.DeletedAt != 0 || !openStatus[t.StatusID]) {
				answered[h.Task] = true
				closed = append(closed, h.Task)
			}
		}

		for _, task := range sweep.Removed {
			for _, w := range mine {
				if w.TaskID != task || w.RemovedAt != 0 || slices.ContainsFunc(sweep.Held, func(h HeldWorktree) bool { return h.Task == task && h.Branch == w.Branch }) {
					continue
				}
				t, live := taskOf[task]
				if !live {
					// Its task is gone, and with it every reader of the row.
					if _, err := c.tx.Update(c.ctx, "worktrees", map[string]any{"removed_at": c.at}, store.Eq("id", w.ID)); err != nil {
						return err
					}
					continue
				}
				was := w
				w.RemovedAt = c.at
				if err := c.saveWorktree(was, w, true, t); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return closed, err
}

// forgetWorktrees marks the live worktrees of the computer runnerID,
// being removed, removed: no computer tells of them any more, and none
// keeps a task waiting (W15).
func (c *cx) forgetWorktrees(runnerID string) error {
	var live []core.Worktree
	if err := c.tx.List(c.ctx, &live, store.Where(store.Eq("runner_id", runnerID), store.Null("removed_at"))); err != nil {
		return err
	}
	if len(live) == 0 {
		return nil
	}
	ids := make([]string, len(live))
	for i, w := range live {
		ids[i] = w.TaskID
	}
	tasks, err := store.ListIn[core.Task](c.ctx, c.tx, "id", ids)
	if err != nil {
		return err
	}
	taskOf := map[string]core.Task{}
	for _, t := range tasks {
		taskOf[t.ID] = t
	}
	for _, w := range live {
		t, there := taskOf[w.TaskID]
		if !there {
			if _, err := c.tx.Update(c.ctx, "worktrees", map[string]any{"removed_at": c.at}, store.Eq("id", w.ID)); err != nil {
				return err
			}
			continue
		}
		was := w
		w.RemovedAt = c.at
		if err := c.saveWorktree(was, w, true, t); err != nil {
			return err
		}
	}
	return nil
}
