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
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// claimPlace is how run, claimed by the computer of o, works in its
// folder for its task or chat t (ClaimPlace).
func (c *cx) claimPlace(run core.Run, o offer, t Work) (ClaimPlace, error) {
	place := ClaimPlace{Mode: placeMode(t.IsChat(), o.modes[run.ProjectID]), Siblings: []Sibling{}}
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
	place.Siblings, err = c.siblings(run, o.runner.ID, t.ID)
	return place, err
}

// siblings are the other open tasks of run's project that others work on
// now (Sibling): those with a live worktree of the project on any
// computer, and those with an open run, the latest active first, at most
// siblingsMost, each title cut to siblingTitleMost letters. taskID is the
// run's own task (its chat's id, which is no task).
func (c *cx) siblings(run core.Run, runnerID, taskID string) ([]Sibling, error) {
	var live []core.Worktree
	if err := c.tx.List(c.ctx, &live, store.Where(store.Eq("project_id", run.ProjectID), store.Null("removed_at"), store.Ne("task_id", taskID))); err != nil {
		return nil, err
	}
	var open []core.RunHead
	if err := c.tx.List(c.ctx, &open, store.Q{Where: []store.Cond{store.Eq("project_id", run.ProjectID), store.In("state", core.OpenRunStates),
		store.Ne("thread_id", run.ThreadID)}, Order: "-requested_at,id"}); err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	for _, w := range live {
		ids[w.TaskID] = true
	}
	agentOf := map[core.ThreadID]string{} // thread → the agent its latest open run is of
	var threads []core.ThreadID
	for _, r := range open {
		threads = append(threads, r.ThreadID)
		if agentOf[r.ThreadID] == "" {
			agentOf[r.ThreadID] = r.AgentID
		}
	}
	if len(ids) == 0 && len(threads) == 0 {
		return []Sibling{}, nil
	}
	// Those of the project now: a task moved away is not a sibling, nor
	// is a chat (no task is on a chat's thread).
	tasks, err := store.ListIn[core.Task](c.ctx, c.tx, "id", sortedKeys(ids), store.Eq("project_id", run.ProjectID), store.Live)
	if err != nil {
		return nil, err
	}
	byThread, err := store.ListIn[core.Task](c.ctx, c.tx, "thread_id", threads, store.Eq("project_id", run.ProjectID), store.Live)
	if err != nil {
		return nil, err
	}
	for _, t := range byThread {
		if !ids[t.ID] {
			ids[t.ID] = true
			tasks = append(tasks, t)
		}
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

	// Each one's branch, of a worktree of this project: this computer's,
	// else the newest elsewhere.
	slices.SortFunc(live, func(a, b core.Worktree) int {
		return cmp.Or(cmp.Compare(boolRank(a.RunnerID != runnerID), boolRank(b.RunnerID != runnerID)), cmp.Compare(b.CreatedAt, a.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	branchOf := map[string]string{}
	for _, w := range live {
		if branchOf[w.TaskID] == "" {
			branchOf[w.TaskID] = w.Branch
		}
	}
	var people []string
	for _, t := range tasks {
		if agentOf[t.ThreadID] == "" && t.AssigneeID != "" {
			agentOf[t.ThreadID] = t.AssigneeID
		}
		people = append(people, agentOf[t.ThreadID])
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
		out[i] = Sibling{Key: t.Key, Title: cutRunes(t.Title, siblingTitleMost), Agent: handleOf[agentOf[t.ThreadID]], Branch: branchOf[t.ID]}
	}
	return out, nil
}

// siblingTitleMost is how many letters of a sibling's title a claim says.
const siblingTitleMost = 200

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
	if modes := append(slices.Clip(core.FolderModes), core.PlaceMain); !slices.Contains(modes, p.Mode) {
		return oneOf("place.mode", "place", p.Mode, modes)
	}
	if p.Mode != core.FolderWorktree {
		if p.Branch != "" || p.Base != "" || p.BaseCommit != "" || p.Path != "" {
			return invalid("place", "a run in place, or a chat's in the main checkout, works in the folder itself: give its mode alone")
		}
		return nil
	}
	if err := CheckWorktreeBranch("place.branch", p.Branch); err != nil {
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

// branchMost is the most bytes of a branch's name.
const branchMost = 200

// worktreeBranch is how every task's branch in a worktree begins, as its
// computer makes it (quadit/<KEY>-<slug of its title>).
const worktreeBranch = "quadit/"

// CheckBranch refuses, as the argument field, what is not a branch's name
// as git takes one (git check-ref-format --branch), or is longer than
// branchMost bytes; nor one with a space or a character that is not seen
// (control, formatting).
func CheckBranch(field, name string) *Error {
	if !validBranch(name) {
		return invalid(field, "%s is a branch's name as git takes one: 1 to %d bytes; no space, control character or any of ~ ^ : ? * [ \\; "+
			"no part (between /) empty, starting with . or ending with .lock; not starting with -, not ending with .; without .. or @{; not @ or HEAD", field, branchMost)
	}
	return nil
}

// CheckWorktreeBranch refuses, as the argument field, what is not a
// task's branch in a worktree: a branch's name (CheckBranch) of the form
// its computer makes, quadit/ and the rest.
func CheckWorktreeBranch(field, name string) *Error {
	if err := CheckBranch(field, name); err != nil {
		return err
	}
	if rest, ok := strings.CutPrefix(name, worktreeBranch); !ok || rest == "" {
		return invalid(field, "%s is a task's branch as its computer makes it: %s and the task's key (%sSVA-12-boss-fight)", field, worktreeBranch, worktreeBranch)
	}
	return nil
}

// validBranch is CheckBranch's rule.
func validBranch(name string) bool {
	if name == "" || len(name) > branchMost || !utf8.ValidString(name) || name == "@" || name == "HEAD" || strings.HasPrefix(name, "-") ||
		strings.HasSuffix(name, ".") || strings.Contains(name, "..") || strings.Contains(name, "@{") {
		return false
	}
	if strings.ContainsFunc(name, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || strings.ContainsRune("~^:?*[\\", r)
	}) {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

// ownerReaches says whether the owner of computer runnerID may reach
// project projectID now: a present member who may read it. A computer's
// reports write nothing of a task otherwise, and its worktree of the task
// is retired (retire).
func (c *cx) ownerReaches(runnerID, projectID string) (bool, error) {
	var r core.Runner
	if there, err := store.Find(c.ctx, c.tx, &r, store.Eq("id", runnerID)); err != nil || !there {
		return false, err
	}
	var owner core.Member
	there, err := store.Find(c.ctx, c.tx, &owner, store.Eq("user_id", r.OwnerID), store.Null("removed_at"))
	return there && owner.Scope.MayRead(projectID), err
}

// worktreesOf reads computer runnerID's worktrees of the tasks taskIDs,
// removed ones too, by task: the live one first, then the newest.
func (c *cx) worktreesOf(runnerID string, taskIDs []string) (map[string][]core.Worktree, error) {
	rows, err := store.ListIn[core.Worktree](c.ctx, c.tx, "task_id", taskIDs, store.Eq("runner_id", runnerID))
	if err != nil {
		return nil, err
	}
	slices.SortFunc(rows, func(a, b core.Worktree) int {
		return cmp.Or(cmp.Compare(boolRank(a.RemovedAt != 0), boolRank(b.RemovedAt != 0)), cmp.Compare(b.CreatedAt, a.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	out := map[string][]core.Worktree{}
	for _, w := range rows {
		out[w.TaskID] = append(out[w.TaskID], w)
	}
	return out, nil
}

// forgetHeld clears what w holds as its computer told it: a worktree made
// again, or on another branch, holds what its next report tells.
func forgetHeld(w *core.Worktree) {
	w.Head, w.Ahead, w.Behind, w.Dirty, w.Pushed, w.Merged, w.Bytes, w.Kept, w.ToldAt = "", 0, 0, 0, false, false, 0, "", 0
}

// acceptPlace records where run, which its computer accepted, works: its
// place on the run, the conversation's folder mode (written with the
// session by the caller), and in a worktree the task's worktree on that
// computer, one a computer and task: the one on that branch, else the one
// there moved to it, else a new one, live and not known (what it holds is
// told by the run's end or the computer's next sweep). The place's mode
// is the claim's, and a run claimed in a worktree folder gives its place;
// one claimed in place may give none (a computer older than worktree
// folders). A computer whose owner may no longer read the task's project
// records no worktree of it, and its own is retired.
func (c *cx) acceptPlace(run core.Run, place *AcceptPlace, p *patch) (string, error) {
	claimed := core.ModeOf(run.Place)
	switch {
	case place == nil && claimed == core.FolderWorktree:
		return "", invalid("place", "the run was claimed in a worktree folder: its accept gives where it works, {mode: worktree, branch, base, base_commit, path}")
	case place == nil && claimed == core.PlaceMain:
		return "", invalid("place", "the run was claimed in a worktree folder's main checkout: its accept gives {mode: main}")
	case place == nil:
		return claimed, nil
	case place.Mode != claimed:
		return "", invalid("place.mode", "the run was claimed in a folder of mode %s: its accept gives that mode", claimed)
	}
	p.put("place", run.Place, &core.RunPlace{Mode: place.Mode, Branch: place.Branch, Base: place.Base})
	if place.Mode != core.FolderWorktree {
		return place.Mode, nil
	}
	var t core.Task
	if err := c.tx.Get(c.ctx, &t, store.Eq("thread_id", run.ThreadID)); err != nil {
		return "", err
	}
	reaches, err := c.ownerReaches(run.RunnerID, t.ProjectID)
	if err != nil {
		return "", err
	}
	rows, err := c.worktreesOf(run.RunnerID, []string{t.ID})
	if err != nil {
		return "", err
	}
	mine := rows[t.ID]
	if !reaches {
		return place.Mode, c.retireAll(mine, t, true)
	}
	i := slices.IndexFunc(mine, func(w core.Worktree) bool { return w.Branch == place.Branch })
	if i < 0 && len(mine) > 0 {
		i = 0
	}
	w, there := core.Worktree{ID: id.New(), WorkspaceID: c.ws, RunnerID: run.RunnerID, TaskID: t.ID, CreatedAt: c.at}, i >= 0
	if there {
		w = mine[i]
	}
	for j, other := range mine {
		if j != i {
			if err := c.retire(other, t, true); err != nil {
				return "", err
			}
		}
	}
	was := w
	if !there || w.Branch != place.Branch || w.RemovedAt != 0 {
		forgetHeld(&w)
	}
	// A run takes it: why it was kept, once its task was closed, no longer holds.
	w.Branch, w.ProjectID, w.Path, w.Base, w.BaseCommit, w.Kept, w.ToldAt, w.RemovedAt = place.Branch, run.ProjectID, place.Path, place.Base, place.BaseCommit, "", 0, 0
	return place.Mode, c.saveWorktree(was, w, there, t)
}

// saveWorktree writes worktree w, which was was (there: stored already),
// and tells task t's readers when it changed: a change of the time it was
// told alone, known before and after, is kept without telling anyone.
func (c *cx) saveWorktree(was, w core.Worktree, there bool, t core.Task) error {
	if there {
		quiet := was
		quiet.ToldAt = w.ToldAt
		if quiet == w && was.Known() == w.Known() {
			if was.ToldAt == w.ToldAt {
				return nil
			}
			_, err := c.tx.Update(c.ctx, "worktrees", map[string]any{"told_at": nullStamp(w.ToldAt)}, store.Eq("id", w.ID))
			return err
		}
	}
	seq := c.tx.NextSeq()
	w.UpdatedSeq = seq
	if there {
		if _, err := c.tx.Update(c.ctx, "worktrees", map[string]any{"project_id": w.ProjectID, "path": w.Path, "branch": w.Branch, "base": w.Base,
			"base_commit": w.BaseCommit, "head": w.Head, "ahead": w.Ahead, "behind": w.Behind, "dirty": w.Dirty, "pushed": w.Pushed, "merged": w.Merged,
			"bytes": w.Bytes, "kept": w.Kept, "told_at": nullStamp(w.ToldAt), "removed_at": nullStamp(w.RemovedAt), "updated_seq": seq}, store.Eq("id", w.ID)); err != nil {
			return err
		}
	} else if err := c.tx.Insert(c.ctx, w); err != nil {
		return err
	}
	return c.emit(event{seq: seq, typ: "worktree.updated", entity: "worktree", entityID: w.ID, place: inTask(t), data: core.EventData{Row: w, Key: &t.Key}})
}

// retire marks worktree w removed, as a removed computer's are: it keeps
// no task waiting (W15). Its task's readers are told, when it is there
// (live: not gone).
func (c *cx) retire(w core.Worktree, t core.Task, live bool) error {
	if w.RemovedAt != 0 {
		return nil
	}
	if !live {
		_, err := c.tx.Update(c.ctx, "worktrees", map[string]any{"removed_at": c.at}, store.Eq("id", w.ID))
		return err
	}
	was := w
	w.RemovedAt = c.at
	return c.saveWorktree(was, w, true, t)
}

// retireAll retires each of trees, of task t (live: not gone).
func (c *cx) retireAll(trees []core.Worktree, t core.Task, live bool) error {
	for _, w := range trees {
		if err := c.retire(w, t, live); err != nil {
			return err
		}
	}
	return nil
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

// fits says whether the tree is right in itself (check).
func (tr RunTree) fits() bool { return tr.check("tree") == nil }

// treeCountMost is the most a worktree's count may be, as its columns
// hold.
const treeCountMost = 1<<31 - 1

// endTree records what run's worktree holds at its end (tree): on the
// task's worktree on its computer on the branch its accept gave (one
// removed since is back), and on the task's branch link, made when there
// is none. A run that gave no worktree at its accept changes neither; one
// that gives no tree, or one wrong in itself, leaves what the worktree
// holds not known, for the computer's next sweep to tell: the end itself
// is never refused for its tree. A computer whose owner may no longer
// read the task's project records nothing of it, and its own is retired.
func (c *cx) endTree(run core.Run, tree *RunTree) error {
	if core.ModeOf(run.Place) != core.FolderWorktree || run.Place.Branch == "" {
		return nil
	}
	var t core.Task
	if err := c.tx.Get(c.ctx, &t, store.Eq("thread_id", run.ThreadID)); err != nil {
		return err
	}
	reaches, err := c.ownerReaches(run.RunnerID, t.ProjectID)
	if err != nil {
		return err
	}
	rows, err := c.worktreesOf(run.RunnerID, []string{t.ID})
	if err != nil {
		return err
	}
	mine := rows[t.ID]
	if !reaches {
		return c.retireAll(mine, t, true)
	}
	if tree == nil || !tree.fits() {
		return nil
	}
	i := slices.IndexFunc(mine, func(w core.Worktree) bool { return w.Branch == run.Place.Branch })
	if i < 0 {
		return nil // moved to another branch since, by a later run's accept
	}
	w := mine[i]
	was := w
	if w.RemovedAt != 0 {
		forgetHeld(&w)
		if err := c.retireAll(slices.Delete(slices.Clone(mine), i, i+1), t, true); err != nil {
			return err
		}
	}
	// Why it was kept is the sweep's, of a closed task: a run's end holds
	// what it holds now, and the next sweep says again why it is kept.
	w.Head, w.Ahead, w.Behind, w.Dirty, w.Pushed, w.Merged, w.Kept, w.ToldAt, w.RemovedAt = tree.Head, tree.Ahead, tree.Behind, tree.Dirty, tree.Pushed, tree.Merged, "", c.at, 0
	if err := c.saveWorktree(was, w, true, t); err != nil {
		return err
	}
	return c.branchLink(w, t)
}

// branchLink makes task t's branch link follow its worktree w, as
// `quadit link` makes one (W9): the branch by its name, open or merged,
// with its commits ahead and its base while it is open (once merged, what
// it said while open stays). The link is the worktree's own, marked so in
// its data (worktree: the row's id), and only that one is changed, what
// else its data holds kept; it is made when there is none, not again once
// a person took it away. It is written in the name of the write's actor,
// as their own change.
func (c *cx) branchLink(w core.Worktree, t core.Task) error {
	if t.DeletedAt != 0 {
		return nil
	}
	state := "open"
	if w.Merged {
		state = "merged"
	}
	var links []core.TaskLink
	if err := c.tx.List(c.ctx, &links, store.Where(store.Eq("task_id", t.ID), store.Eq("kind", core.LinkBranch), store.Eq("ref", w.Branch))); err != nil {
		return err
	}
	i := slices.IndexFunc(links, func(l core.TaskLink) bool { return linkWorktree(l.Data) == w.ID })
	place, key := inTask(t), &t.Key
	if i < 0 {
		data, err := json.Marshal(map[string]any{"ahead": w.Ahead, "base": w.Base, "worktree": w.ID})
		if err != nil {
			return err
		}
		seq := c.tx.NextSeq()
		l := core.TaskLink{ID: id.New(), WorkspaceID: c.ws, TaskID: t.ID, Kind: core.LinkBranch, Title: w.Branch, Ref: w.Branch, State: state, Data: data,
			CreatedBy: c.actor.UserID, CreatedAt: c.at, UpdatedAt: c.at, UpdatedSeq: seq}
		if err := c.tx.Insert(c.ctx, l); err != nil {
			return err
		}
		if err := c.touchTask(t.ID, seq); err != nil {
			return err
		}
		return c.emit(event{seq: seq, typ: "link.created", entity: "link", entityID: l.ID, place: place, data: core.EventData{Row: l, Key: key}})
	}
	l := links[i]
	if l.DeletedAt != 0 {
		return nil
	}
	// Compared as values: a database may give the data back spelled
	// otherwise than it was written.
	was := map[string]any{}
	_ = json.Unmarshal(l.Data, &was)
	if was == nil {
		was = map[string]any{}
	}
	next := maps.Clone(was)
	if !w.Merged {
		next["ahead"], next["base"] = float64(w.Ahead), w.Base
	}
	next["worktree"] = w.ID
	p := newPatch()
	p.put("state", l.State, state)
	if !reflect.DeepEqual(was, next) {
		data, err := json.Marshal(next)
		if err != nil {
			return err
		}
		p.set["data"] = json.RawMessage(data)
		p.changes["data"] = core.FieldChange{To: json.RawMessage(data)}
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

// linkWorktree is the worktree a branch link's data marks it the link of,
// "" for none.
func linkWorktree(data json.RawMessage) string {
	var mark struct {
		Worktree string `json:"worktree"`
	}
	_ = json.Unmarshal(data, &mark)
	return mark.Worktree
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

// check refuses a held worktree that is wrong in itself.
func (h HeldWorktree) check() *Error {
	if !id.Valid(h.Task) {
		return invalid("held.task", "a held worktree's task is the task's id")
	}
	if err := CheckWorktreeBranch("held.branch", h.Branch); err != nil {
		return err
	}
	if h.Base != "" {
		if err := CheckBranch("held.base", h.Base); err != nil {
			return err
		}
	}
	if err := h.RunTree.check("held"); err != nil {
		return err
	}
	if !counts(h.Bytes) {
		return invalid("held.bytes", "held.bytes is the worktree's size on disk: 0 to 2^53")
	}
	if h.Kept != "" && !slices.Contains(core.KeptReasons, h.Kept) {
		return oneOf("held.kept", "reason a worktree is kept", h.Kept, core.KeptReasons)
	}
	return nil
}

// Sweep is what a computer tells of its worktrees: those it holds, at most
// SweepMost, and the tasks whose worktrees it removed since it last told.
type Sweep struct {
	Held    []HeldWorktree `json:"held"`
	Removed []string       `json:"removed"`
}

// SweepMost is the most worktrees one sweep tells of, held or removed.
const SweepMost = 500

// SweepAnswer is what a sweep is answered: of the tasks held, those that
// are closed (W10: a done or canceled status, or the task in the trash or
// gone), for the computer to remove what it may; and the entries not
// taken, each with why.
type SweepAnswer struct {
	Closed  []string       `json:"closed"`
	Refused []SweepRefusal `json:"refused"`
}

// SweepRefusal is an entry of a sweep not taken: its task as given, and
// why.
type SweepRefusal struct {
	Task string `json:"task"`
	Why  string `json:"why"`
}

// SweepWorktrees records what the computer runnerID tells of its
// worktrees (W11), in the name of its owner, an entry at a time: each one
// taken, or refused with why (SweepAnswer); one refused changes nothing
// and is never answered closed. Only a sweep of more than SweepMost of
// either is refused whole.
//
// A task named twice in one sweep is refused. A held worktree takes what
// it holds on this computer's worktree of its task on that branch, and
// the task's branch link follows it (made when there is none). One the
// server does not know, or knows removed, is made, or back, only when a
// run of its task was claimed on this computer in a worktree folder; one
// on another branch than this computer's live worktree of the task is
// refused (a run's accept moves a worktree to another branch). A task
// removed marks this computer's worktree of it removed. A task whose
// project the computer's owner may no longer read is refused, and its
// worktree here retired; one gone is answered closed. A computer knows
// only its own worktrees, and the sweep reads only those of the tasks it
// names. stands, when given, is the route's check that the computer and
// its credential still stand, made first inside the write.
func (e *Engine) SweepWorktrees(ctx context.Context, workspaceID, runnerID string, stands func(store.Tx) error, sweep Sweep) (SweepAnswer, error) {
	if len(sweep.Held) > SweepMost || len(sweep.Removed) > SweepMost {
		return SweepAnswer{}, invalid("held", "a sweep tells of at most %d worktrees held and %d removed: send the rest in another", SweepMost, SweepMost)
	}
	var early []SweepRefusal
	refuse := func(out *[]SweepRefusal, task, why string) {
		*out = append(*out, SweepRefusal{Task: cutRunes(auth.BlankTokens(task), oneOfSaidMost), Why: why})
	}
	named := map[string]int{}
	for _, h := range sweep.Held {
		named[h.Task]++
	}
	for _, t := range sweep.Removed {
		named[t]++
	}
	const twice = "the task is named more than once in this sweep: tell of each worktree once"
	var held []HeldWorktree
	for _, h := range sweep.Held {
		switch err := h.check(); {
		case named[h.Task] > 1:
			refuse(&early, h.Task, twice)
		case err != nil:
			refuse(&early, h.Task, err.Message)
		default:
			held = append(held, h)
		}
	}
	var removed []string
	for _, t := range sweep.Removed {
		switch {
		case named[t] > 1:
			refuse(&early, t, twice)
		case !id.Valid(t):
			refuse(&early, t, "a removed worktree is named by its task's id")
		default:
			removed = append(removed, t)
		}
	}
	var ans SweepAnswer
	err := e.runWrite(ctx, workspaceID, "worktree.sweep", func(c *cx) error {
		ans = SweepAnswer{Closed: []string{}, Refused: slices.Clone(early)}
		if ans.Refused == nil {
			ans.Refused = []SweepRefusal{}
		}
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
		owner := c.actor
		taskIDs := slices.Clone(removed)
		for _, h := range held {
			taskIDs = append(taskIDs, h.Task)
		}
		// Their tasks, those in the trash too; a task gone is not there.
		tasks, err := store.ListIn[core.Task](c.ctx, c.tx, "id", taskIDs)
		if err != nil {
			return err
		}
		taskOf := map[string]core.Task{}
		taskOn := map[core.ThreadID]string{}
		var statusIDs []string
		var threads []core.ThreadID
		for _, t := range tasks {
			taskOf[t.ID], taskOn[t.ThreadID] = t, t.ID
			statusIDs, threads = append(statusIDs, t.StatusID), append(threads, t.ThreadID)
		}
		statuses, err := store.ListIn[core.Status](c.ctx, c.tx, "id", statusIDs)
		if err != nil {
			return err
		}
		openStatus := map[string]bool{}
		for _, s := range statuses {
			openStatus[s.ID] = core.OpenCategory(s.Category)
		}
		rows, err := c.worktreesOf(r.ID, taskIDs)
		if err != nil {
			return err
		}
		// Whether a run of each task was claimed here in a worktree folder:
		// what lets a worktree the server does not know be taken.
		var runs []core.RunHead
		if err := c.tx.List(c.ctx, &runs, store.Where(store.Eq("runner_id", r.ID), store.In("thread_id", threads))); err != nil {
			return err
		}
		claimedHere := map[string]bool{}
		for _, run := range runs {
			task := taskOn[run.ThreadID]
			claimedHere[task] = claimedHere[task] || core.ModeOf(run.Place) == core.FolderWorktree
		}

		for _, h := range held {
			t, live := taskOf[h.Task]
			mine := rows[h.Task]
			if !live {
				if err := c.retireAll(mine, t, false); err != nil {
					return err
				}
				ans.Closed = append(ans.Closed, h.Task)
				continue
			}
			if owner.RemovedAt != 0 || !owner.Scope.MayRead(t.ProjectID) {
				if err := c.retireAll(mine, t, true); err != nil {
					return err
				}
				refuse(&ans.Refused, h.Task, "its task is in a project this computer's owner may not read")
				continue
			}
			on := slices.IndexFunc(mine, func(w core.Worktree) bool { return w.Branch == h.Branch })
			liveOne := slices.IndexFunc(mine, func(w core.Worktree) bool { return w.RemovedAt == 0 })
			w, there := core.Worktree{ID: id.New(), WorkspaceID: c.ws, RunnerID: r.ID, ProjectID: t.ProjectID, TaskID: t.ID, CreatedAt: c.at}, false
			switch {
			case on >= 0 && mine[on].RemovedAt == 0:
				w, there = mine[on], true
			case liveOne >= 0:
				refuse(&ans.Refused, h.Task, "this computer's worktree of the task is on the branch "+mine[liveOne].Branch+": a run's accept moves it to another")
				continue
			case !claimedHere[h.Task]:
				refuse(&ans.Refused, h.Task, "the server knows no worktree of the task on this computer, and no run of it was claimed here in a worktree folder")
				continue
			case on >= 0:
				w, there = mine[on], true // back
			case len(mine) > 0:
				w, there = mine[0], true // back, on this branch
			}
			was := w
			if !there || w.RemovedAt != 0 {
				forgetHeld(&w)
			}
			w.Branch, w.Base = h.Branch, cmp.Or(h.Base, w.Base)
			w.Head, w.Ahead, w.Behind, w.Dirty, w.Pushed, w.Merged = h.Head, h.Ahead, h.Behind, h.Dirty, h.Pushed, h.Merged
			w.Bytes, w.Kept, w.ToldAt, w.RemovedAt = h.Bytes, h.Kept, c.at, 0
			if err := c.saveWorktree(was, w, there, t); err != nil {
				return err
			}
			if err := c.branchLink(w, t); err != nil {
				return err
			}
			if t.DeletedAt != 0 || !openStatus[t.StatusID] {
				ans.Closed = append(ans.Closed, h.Task)
			}
		}
		for _, task := range removed {
			t, live := taskOf[task]
			if err := c.retireAll(rows[task], t, live); err != nil {
				return err
			}
		}
		return nil
	})
	return ans, err
}

// forgetWorktrees retires the live worktrees of the computer runnerID,
// being removed: no computer tells of them any more, and none keeps a task
// waiting (W15).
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
		if err := c.retire(w, t, there); err != nil {
			return err
		}
	}
	return nil
}
