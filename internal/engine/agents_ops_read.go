// Operations as people read them (design note v3.2, 3.9): one projection
// for every reader, with what each may see.

package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

// OpFacts is an operation with what deciding its readers needs: its merge's
// row, its tree's project, and the steps.
type OpFacts struct {
	Op        core.Operation
	Merge     *core.OperationMerge
	ProjectID string
	Steps     []core.OperationStep
	// Inventory is a removal's inventory, if one was taken: the one it
	// confirms, else its own.
	Inventory *core.Inventory
	// Own is the inventory a removal's own inspection wrote, if it did.
	Own *core.Inventory
	// Foreign says the operation is of another binding than the hold's.
	Foreign bool
}

// OperationFacts reads an operation of a workspace.
func (e *Engine) OperationFacts(ctx context.Context, workspaceID, opID string) (OpFacts, bool, error) {
	return opFactsIn(ctx, e.st.In(workspaceID), opID)
}

// opFactsIn reads an operation's facts in db.
func opFactsIn(ctx context.Context, db store.DB, opID string) (OpFacts, bool, error) {
	var f OpFacts
	if there, err := store.Find(ctx, db, &f.Op, store.Eq("id", opID)); err != nil || !there {
		return f, false, err
	}
	hold, err := heldBy(ctx, db.Install())
	if err != nil {
		return f, false, err
	}
	f.Foreign = f.Op.Binding != hold.Binding
	var tree core.Worktree
	if err := db.Get(ctx, &tree, store.Eq("id", f.Op.WorktreeID)); err != nil {
		return f, false, err
	}
	f.ProjectID = tree.ProjectID
	if f.Op.Kind == core.OpMerge {
		var m core.OperationMerge
		if err := db.Get(ctx, &m, store.Eq("operation_id", opID)); err != nil {
			return f, false, err
		}
		f.Merge = &m
	}
	if err := db.List(ctx, &f.Steps, store.Q{Where: []store.Cond{store.Eq("operation_id", opID)}, Order: "n"}); err != nil {
		return f, false, err
	}
	if f.Op.Kind == core.OpRemove {
		var own core.Inventory
		if there, err := store.Find(ctx, db, &own, store.Eq("operation_id", opID)); err != nil {
			return f, false, err
		} else if there {
			f.Own, f.Inventory = &own, &own
		}
		if f.Op.InventoryID != "" {
			var named core.Inventory
			if there, err := store.Find(ctx, db, &named, store.Eq("id", f.Op.InventoryID)); err != nil {
				return f, false, err
			} else if there {
				f.Inventory = &named
			}
		}
	}
	return f, true, nil
}

// OperationSight is what a reader of an operation may see beyond the
// task's readers' fields: its origin (ThreadReach on the chat that asked a
// merge), and its diagnostics and steps (a merge's origin readers, a
// removal's project admins). Host is the project's admins and the asker:
// they read what the host found (a removal's inventory, the steps' facts);
// every other reader of the steps reads their names and times alone.
type OperationSight struct {
	Origin, Diagnostics, Host bool
	// Admin is a project admin's sight: a push's remote address in its
	// steps (A7).
	Admin bool
}

// InventoryView is a removal's own inventory, for its Host readers: facts
// in the runner's names for its mode (no physical identities).
type InventoryView struct {
	ID     string          `json:"id"`
	Mode   string          `json:"mode"`
	Digest string          `json:"digest"`
	At     int64           `json:"at"`
	Facts  json.RawMessage `json:"facts"`
}

// viewInventory is inv as InventoryView: the mode's facts writeInventory
// stored beside the record's identities.
func viewInventory(inv *core.Inventory) *InventoryView {
	var stored struct {
		Facts json.RawMessage `json:"facts"`
	}
	_ = json.Unmarshal(inv.Facts, &stored) // a row writeInventory wrote: null facts at worst
	if len(stored.Facts) == 0 {
		stored.Facts = json.RawMessage("null")
	}
	return &InventoryView{ID: inv.ID, Mode: inv.Mode, Digest: inv.Digest, At: inv.At, Facts: stored.Facts}
}

// OperationView is an operation as 3.9 projects it.
type OperationView struct {
	ID         string  `json:"id"`
	Kind       string  `json:"kind"`
	TaskID     *string `json:"task_id"`
	WorktreeID string  `json:"worktree_id"`
	SourceID   string  `json:"source_id"`
	State      string  `json:"state"`
	Step       string  `json:"step,omitempty"`
	Outcome    string  `json:"outcome"`
	// Origin is said with the asker: a person's to every reader, an
	// agent's or an approval's to its origin's readers.
	Origin      string          `json:"origin,omitempty"`
	EndedBy     *string         `json:"ended_by"`
	Foreign     bool            `json:"foreign"`
	Result      json.RawMessage `json:"result"`
	InventoryID *string         `json:"inventory_id"`
	// AskedBy is a person's removal's asker to every reader; a merge's to
	// its origin's readers alone.
	AskedBy      *string `json:"asked_by"`
	Ask          *bool   `json:"ask"`
	ChatThreadID *string `json:"chat_thread_id"`
	RunID        *string `json:"run_id"`
	DecisionID   *string `json:"decision_id"`
	// ByAgent says a merge was asked by an agent, to a reader who does not
	// see its origin.
	ByAgent     bool         `json:"by_agent,omitempty"`
	Diagnostics *string      `json:"diagnostics,omitempty"`
	Steps       []OpStepView `json:"steps,omitempty"`
	// Inventory is a removal's own inventory, to its Host readers.
	Inventory  *InventoryView `json:"inventory,omitempty"`
	CreatedAt  int64          `json:"created_at"`
	StartedAt  *int64         `json:"started_at"`
	EndedAt    *int64         `json:"ended_at"`
	UpdatedSeq int64          `json:"updated_seq"`
}

// OpStepView is a step as its readers see it: its facts (host paths and
// identities among them) to the Host readers alone.
type OpStepView struct {
	N    int             `json:"n"`
	Step string          `json:"step"`
	At   int64           `json:"at"`
	Data json.RawMessage `json:"data,omitempty"`
}

// publicResult is the result every reader of the task sees: no host
// paths, no recovered evidence. Paths are a conflict's or a dirty
// checkout's, inside the repository; at_risk counts what a removal's
// inventory found it would lose.
type publicResult struct {
	Why    string `json:"why,omitempty"`
	Merged string `json:"merged,omitempty"`
	Pushed bool   `json:"pushed,omitempty"`
	// Commits is how many commits the merge brought into the base;
	// PushedCommits, how many its push carried (0: origin held them).
	Commits       int      `json:"commits,omitempty"`
	PushedCommits *int     `json:"pushed_commits,omitempty"`
	// BaseAhead is, for why base_ahead, how many commits no merge made a
	// push would have published.
	BaseAhead int `json:"base_ahead,omitempty"`
	Paths         []string `json:"paths,omitempty"`
	Inventory     string   `json:"inventory,omitempty"`
	AtRisk        *atRisk  `json:"at_risk,omitempty"`
	NoDecision    string   `json:"no_decision,omitempty"`
	Decision      string   `json:"decision,omitempty"`
	Head          string   `json:"head,omitempty"`
	Base          string   `json:"base,omitempty"`
	MayPush       bool     `json:"may_push,omitempty"`
}

// atRisk counts what removing a tree loses, by its inventory: commits no
// other ref holds, changed and untracked paths, refs that name no commit
// or disappear with it besides the branch.
type atRisk struct {
	Commits   int `json:"commits"`
	Changed   int `json:"changed"`
	Untracked int `json:"untracked"`
	Refs      int `json:"refs"`
}

// atRiskOf counts an inventory's facts (writeInventory's {record, facts},
// the facts in the runner's names for the mode).
func atRiskOf(inv *core.Inventory) *atRisk {
	if inv == nil {
		return nil
	}
	// The runner's facts, by its mode (runner/place): a tree's whole
	// inventory; a plain folder's {folder, branch}; an admin dir's
	// {admin, branch}; a branch's alone.
	type branchFacts struct {
		AtRisk []string `json:"at_risk"`
	}
	var stored struct {
		Facts struct {
			AtRisk    []string          `json:"at_risk"`
			Refs      []json.RawMessage `json:"refs"`
			Staged    []string          `json:"staged"`
			Conflicts []string          `json:"conflicts"`
			Working   []struct {
				Fact struct {
					Path string `json:"path"`
				} `json:"fact"`
			} `json:"working"`
			Untracked []json.RawMessage `json:"untracked"`
			Folder    *struct {
				Entries []json.RawMessage `json:"entries"`
			} `json:"folder"`
			Admin  json.RawMessage `json:"admin"` // a tree's: the admin dir's entries; an admin dir's: its inventory
			Branch json.RawMessage `json:"branch"`
		} `json:"facts"`
	}
	if json.Unmarshal(inv.Facts, &stored) != nil {
		return nil
	}
	f := stored.Facts
	commits := map[string]bool{}
	add := func(oids []string) {
		for _, o := range oids {
			commits[o] = true
		}
	}
	r := &atRisk{}
	switch inv.Mode {
	case "tree":
		changed := map[string]bool{}
		for _, p := range append(slices.Clone(f.Staged), f.Conflicts...) {
			changed[p] = true
		}
		for _, w := range f.Working {
			changed[w.Fact.Path] = true
		}
		add(f.AtRisk)
		r.Changed, r.Untracked, r.Refs = len(changed), len(f.Untracked), max(len(f.Refs)-1, 0) // the branch, named first, is what the removal deletes
	case "folder", "admin_dir":
		var b branchFacts
		_ = json.Unmarshal(f.Branch, &b) // none when the branch is gone
		add(b.AtRisk)
		if f.Folder != nil {
			r.Untracked = len(f.Folder.Entries) // a plain folder's files are git's no longer
		}
		var admin struct {
			AtRisk []string          `json:"at_risk"`
			Refs   []json.RawMessage `json:"refs"`
		}
		if inv.Mode == "admin_dir" && json.Unmarshal(f.Admin, &admin) == nil {
			add(admin.AtRisk)
			r.Refs = len(admin.Refs)
		}
	case "branch":
		add(f.AtRisk)
	default:
		return nil
	}
	r.Commits = len(commits)
	return r
}

// ViewOperation projects an operation for a reader with sight.
func ViewOperation(f OpFacts, sight OperationSight) OperationView {
	op := f.Op
	v := OperationView{ID: op.ID, Kind: op.Kind, TaskID: strPtr(op.TaskID), WorktreeID: op.WorktreeID, SourceID: op.SourceID, State: op.State,
		Step: op.Step, Outcome: op.Outcome, EndedBy: strPtr(op.EndedBy), Foreign: f.Foreign, InventoryID: strPtr(op.InventoryID),
		CreatedAt: op.CreatedAt, StartedAt: intPtr(op.StartedAt), EndedAt: intPtr(op.EndedAt), UpdatedSeq: op.UpdatedSeq}
	var res opResult
	_ = json.Unmarshal(op.Result, &res)
	if f.Stranded() {
		v.State, res.Reason = strandedState(op), cmp.Or(res.Reason, ReasonAgentsMoved)
	}
	pub := publicResult{Why: res.Reason, BaseAhead: res.BaseAhead, Paths: res.Paths, Inventory: res.Inventory, AtRisk: atRiskOf(f.Inventory)}
	if sight.Origin {
		// The decision put to the chat's person, or why none was: the
		// chat's, for whoever reaches it (A2).
		pub.NoDecision, pub.Decision = res.NoDecision, res.Decision
	}
	var steps []seam.StepRecord
	for _, st := range f.Steps {
		rec := seam.StepRecord{Name: seam.StepName(st.Step)}
		if json.Unmarshal(st.Data, &rec.Facts) == nil {
			steps = append(steps, rec)
		}
	}
	if m := mergedOf(op, steps); m != nil {
		pub.Merged, pub.Commits = m.OID, m.Commits
	}
	pub.PushedCommits = res.PushedCommits
	pub.Pushed = op.Outcome == seam.MergedPushed
	if res.Asked != nil {
		pub.Head, pub.Base, pub.MayPush = res.Asked.Head, res.Asked.Base, res.Asked.MayPush
	}
	v.Result, _ = json.Marshal(pub)
	switch {
	case op.Origin == core.OpByPerson || op.Origin == core.OpBySystem:
		v.AskedBy, v.Origin = strPtr(op.AskedBy), op.Origin
	case f.Merge != nil && sight.Origin:
		m := f.Merge
		v.AskedBy, v.Ask, v.ChatThreadID, v.RunID, v.DecisionID = strPtr(op.AskedBy), &m.Ask, strPtr(string(m.ChatThreadID)), strPtr(m.RunID), strPtr(m.DecisionID)
		v.Origin = op.Origin
	case f.Merge != nil:
		v.ByAgent = op.Origin == core.OpByRun
	}
	if sight.Diagnostics {
		d := op.Diagnostics
		v.Diagnostics = &d
		for _, s := range f.Steps {
			step := OpStepView{N: s.N, Step: s.Step, At: s.At}
			if sight.Host {
				step.Data = withInventoryUUID(s.Data)
				if !sight.Admin {
					step.Data = withoutPushURL(step.Data)
				}
			}
			v.Steps = append(v.Steps, step)
		}
	}
	if sight.Host && f.Own != nil {
		v.Inventory = viewInventory(f.Own)
	}
	return v
}

// withInventoryUUID is a step's facts with its inventory's id as every
// other place a reader sees it gives it: a UUID (the runner's is bare hex).
func withInventoryUUID(data json.RawMessage) json.RawMessage {
	var facts map[string]json.RawMessage
	if json.Unmarshal(data, &facts) != nil || facts["inventory"] == nil {
		return data
	}
	var inv map[string]json.RawMessage
	var was string
	if json.Unmarshal(facts["inventory"], &inv) != nil || json.Unmarshal(inv["id"], &was) != nil || inventoryID(was) == was {
		return data
	}
	inv["id"], _ = json.Marshal(inventoryID(was))
	facts["inventory"], _ = json.Marshal(inv)
	out, err := json.Marshal(facts)
	if err != nil {
		return data
	}
	return out
}

// withoutPushURL is a step's facts without a push's remote address, which
// is its project admins' alone (it may carry a credential).
func withoutPushURL(data json.RawMessage) json.RawMessage {
	var facts map[string]json.RawMessage
	if json.Unmarshal(data, &facts) != nil || facts["push"] == nil {
		return data
	}
	var push map[string]json.RawMessage
	if json.Unmarshal(facts["push"], &push) != nil {
		return data
	}
	if _, there := push["url"]; !there {
		return data
	}
	delete(push, "url")
	facts["push"], _ = json.Marshal(push)
	out, err := json.Marshal(facts)
	if err != nil {
		return data
	}
	return out
}

// OperationEnded says an operation's held call has its answer: it is
// neither queued nor running.
func OperationEnded(op core.Operation) bool {
	return op.State != core.OpQueued && op.State != core.OpRunning
}

// Stranded says f's operation is queued or running under an earlier
// binding of the agents (a rebind, a restore): no holder starts or ends
// it now, and no wait outlasts it (S26). One queued ended with its
// binding: it never started, and reads canceled, agents_moved. One
// running reads unresolved, agents_moved: it may have left its place
// half done, and a project admin closes it.
func (f OpFacts) Stranded() bool { return f.Foreign && !OperationEnded(f.Op) }

// strandedState is what a stranded operation reads as (Stranded).
func strandedState(op core.Operation) string {
	if op.State == core.OpQueued {
		return core.OpCanceled
	}
	return core.OpUnresolved
}

// mainWait is what an open operation of a source keeps a run in the
// source's main checkout waiting for, under binding: a merge unresolved,
// or running under an earlier binding (it reads unresolved), keeps it
// merge_unresolved; one queued or running under this binding keeps it
// source_busy; one queued under an earlier binding keeps nothing, as
// nothing of an earlier binding does (S26); "" for none.
func mainWait(op core.Operation, binding int64) string {
	foreign := op.Binding != binding
	switch {
	case op.Kind != core.OpMerge, foreign && op.State == core.OpQueued:
		return ""
	case op.State == core.OpUnresolved, foreign:
		return core.WaitsMergeUnresolved
	}
	return core.WaitsSourceBusy
}

// CallerLeft cancels a merge still queued whose held call went away
// (3.7): canceled caller_left, by its asker's write.
func (e *Engine) CallerLeft(ctx context.Context, workspaceID string, op core.Operation) error {
	if op.AskedBy == "" {
		return nil
	}
	return e.System(ctx, workspaceID, op.AskedBy, func(s *Sys) error {
		c := s.c
		var now core.Operation
		if err := c.tx.Get(c.ctx, &now, store.Eq("id", op.ID)); err != nil || now.State != core.OpQueued {
			return err
		}
		err := c.setOp(&now, map[string]any{"state": core.OpCanceled, "outcome": "caller_left", "ended_at": c.at}, store.Eq("state", core.OpQueued))
		if e, ok := errors.AsType[*Error](err); ok && e.Reason == "changed_since" {
			return nil // started meanwhile: it runs to its end
		}
		return err
	})
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func intPtr(n int64) *int64 {
	if n == 0 {
		return nil
	}
	return &n
}

// FillMerges fills in each merge decision's tuple and answer from its
// link, as every reader of the decision is shown it.
func FillMerges(ctx context.Context, db store.DB, decisions []core.Decision) error {
	for i := range decisions {
		if decisions[i].Kind != core.DecisionMerge {
			continue
		}
		if err := fillMerge(ctx, db, &decisions[i]); err != nil {
			return err
		}
	}
	return nil
}

// fillMerge fills in a merge decision's tuple (FillMerges).
func fillMerge(ctx context.Context, db store.DB, d *core.Decision) error {
	var l core.MergeApproval
	if there, err := store.Find(ctx, db, &l, store.Eq("decision_id", d.ID)); err != nil || !there {
		return err
	}
	m := &core.MergeAsked{Branch: l.Branch, Head: l.Head, Base: l.Base, MayPush: l.MayPush, Answer: l.Answer}
	var tree core.Worktree
	if there, err := store.Find(ctx, db, &tree, store.Eq("id", l.WorktreeID)); err != nil {
		return err
	} else if there && tree.TaskID != "" {
		var t core.Task
		if there, err := store.Find(ctx, db, &t, store.Eq("id", tree.TaskID)); err != nil {
			return err
		} else if there {
			m.TaskKey = t.Key
			if abroad, err := mergeAbroad(ctx, db, core.ThreadID(l.ThreadID), t.ProjectID); err != nil {
				return err
			} else if abroad {
				// Another project's task: no tuple for the chat's readers (A9).
				m = &core.MergeAsked{Answer: l.Answer}
			}
		}
	}
	var om core.OperationMerge
	if there, err := store.Find(ctx, db, &om, store.Eq("decision_id", d.ID)); err != nil {
		return err
	} else if there {
		m.OperationID = om.OperationID
		var op core.Operation
		if err := db.Get(ctx, &op, store.Eq("id", om.OperationID)); err != nil {
			return err
		}
		if op.State == core.OpFailed || op.State == core.OpCanceled || op.State == core.OpUnresolved {
			var res opResult
			_ = json.Unmarshal(op.Result, &res)
			m.Reason = cmp.Or(res.Reason, op.Outcome, op.State)
		}
	}
	d.Merge = m
	return nil
}

// TreeView is a worktree as 3.9 projects it: every column but the
// binding, which reads as foreign; the folder's path for its project's
// admins alone, filled by who reads it.
type TreeView struct {
	core.Worktree
	Foreign bool   `json:"foreign"`
	Path    string `json:"path,omitempty"`
}

// ViewTree is t as its task's readers see it, binding the hold's.
func ViewTree(t core.Worktree, binding int64) TreeView {
	return TreeView{Worktree: t, Foreign: t.Binding != binding}
}

// treeChanged puts a worktree's row, as it is now, in the feed: created
// or updated, at its own row version, in its task.
func (c *cx) treeChanged(treeID string, created bool) error {
	var t core.Worktree
	if err := c.tx.Get(c.ctx, &t, store.Eq("id", treeID)); err != nil {
		return err
	}
	hold, err := heldBy(c.ctx, c.tx.Install())
	if err != nil {
		return err
	}
	where, err := c.taskPlace(t.TaskID, t.ProjectID)
	if err != nil {
		return err
	}
	if err := c.actorOr(t.AgentID); err != nil {
		return err
	}
	return c.emit(event{seq: t.UpdatedSeq, typ: "worktree." + createdOr(created), entity: "worktree", entityID: t.ID, place: where,
		data: core.EventData{Row: ViewTree(t, hold.Binding)}})
}

// opChanged puts an operation's row, as every reader of its task sees it,
// in the feed: created or updated, at its own row version, in its task.
func (c *cx) opChanged(opID string, created bool) error {
	f, _, err := opFactsIn(c.ctx, c.tx, opID)
	if err != nil {
		return err
	}
	where, err := c.taskPlace(f.Op.TaskID, f.ProjectID)
	if err != nil {
		return err
	}
	var tree core.Worktree
	if err := c.tx.Get(c.ctx, &tree, store.Eq("id", f.Op.WorktreeID)); err != nil {
		return err
	}
	if err := c.actorOr(cmp.Or(f.Op.AskedBy, tree.AgentID)); err != nil {
		return err
	}
	// Told as the person's own when a person asked it; any other, a run's,
	// an approval's or Quadit's, as the tree's agent's: who asked it is
	// its origin's readers' alone (A6).
	by := tree.AgentID
	if f.Op.Origin == core.OpByPerson {
		by = f.Op.AskedBy
	}
	return c.emit(event{seq: f.Op.UpdatedSeq, typ: "operation." + createdOr(created), entity: "operation", entityID: opID, place: where,
		data: core.EventData{Row: ViewOperation(f, OperationSight{})}, by: by})
}

// taskPlace is the place of a task's event, by its id; of the project's
// when the task is gone.
func (c *cx) taskPlace(taskID, projectID string) (place, error) {
	if taskID == "" {
		return inProject(projectID), nil
	}
	var t core.Task
	there, err := store.Find(c.ctx, c.tx, &t, store.Eq("id", taskID))
	if err != nil || !there {
		return inProject(projectID), err
	}
	return inTask(t), nil
}

// actorOr makes userID the actor of an engine write that has none yet:
// the holder's own observations and recovery, which no member sent.
func (c *cx) actorOr(userID string) error {
	if c.actor.UserID != "" || userID == "" {
		return nil
	}
	return c.as(userID)
}

func createdOr(created bool) string {
	if created {
		return "created"
	}
	return "updated"
}

// setTree writes a worktree's columns while it is as conds say, at a new
// row version, and puts it in the feed when it changed; n is how many
// rows did (0 or 1).
func (c *cx) setTree(treeID string, set map[string]any, conds ...store.Cond) (int64, error) {
	set["updated_seq"] = c.tx.NextSeq()
	n, err := c.tx.Update(c.ctx, "worktrees", set, append([]store.Cond{store.Eq("id", treeID)}, conds...)...)
	if err != nil || n == 0 {
		return n, err
	}
	return n, c.treeChanged(treeID, false)
}

// OpFactsOf reads the facts of many operations of db's workspace at once,
// in their order: for a list of their rows.
func OpFactsOf(ctx context.Context, db store.DB, ops []core.Operation) ([]OpFacts, error) {
	out := make([]OpFacts, len(ops))
	if len(ops) == 0 {
		return out, nil
	}
	binding, err := HeldBinding(ctx, db)
	if err != nil {
		return nil, err
	}
	ids, trees, invs := make([]string, len(ops)), make([]string, len(ops)), []string{}
	for i, op := range ops {
		ids[i], trees[i] = op.ID, op.WorktreeID
		if op.InventoryID != "" {
			invs = append(invs, op.InventoryID)
		}
	}
	var (
		ts      []core.Worktree
		merges  []core.OperationMerge
		steps   []core.OperationStep
		removes []core.Inventory
	)
	if err := db.List(ctx, &ts, store.Q{Where: []store.Cond{store.In("id", trees)}}); err != nil {
		return nil, err
	}
	if err := db.List(ctx, &merges, store.Q{Where: []store.Cond{store.In("operation_id", ids)}}); err != nil {
		return nil, err
	}
	if err := db.List(ctx, &steps, store.Q{Where: []store.Cond{store.In("operation_id", ids)}, Order: "n"}); err != nil {
		return nil, err
	}
	if err := db.List(ctx, &removes, store.Q{Where: []store.Cond{store.In("operation_id", ids)}}); err != nil {
		return nil, err
	}
	if len(invs) > 0 {
		var named []core.Inventory
		if err := db.List(ctx, &named, store.Q{Where: []store.Cond{store.In("id", invs)}}); err != nil {
			return nil, err
		}
		removes = append(named, removes...)
	}
	project := map[string]string{}
	for _, t := range ts {
		project[t.ID] = t.ProjectID
	}
	for i, op := range ops {
		f := OpFacts{Op: op, ProjectID: project[op.WorktreeID], Foreign: op.Binding != binding}
		for j := range merges {
			if merges[j].OperationID == op.ID {
				f.Merge = &merges[j]
			}
		}
		for _, s := range steps {
			if s.OperationID == op.ID {
				f.Steps = append(f.Steps, s)
			}
		}
		if op.Kind == core.OpRemove {
			for j := range removes {
				if inv := removes[j]; op.InventoryID != "" && inv.ID == op.InventoryID || op.InventoryID == "" && inv.OperationID == op.ID {
					f.Inventory = &removes[j]
					break
				}
			}
			for j := range removes {
				if removes[j].OperationID == op.ID {
					f.Own = &removes[j]
					break
				}
			}
		}
		out[i] = f
	}
	return out, nil
}
