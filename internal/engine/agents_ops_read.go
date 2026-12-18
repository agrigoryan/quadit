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
	// Inventory is a removal's inventory, if one was taken.
	Inventory *core.Inventory
}

// OperationFacts reads an operation of a workspace.
func (e *Engine) OperationFacts(ctx context.Context, workspaceID, opID string) (OpFacts, bool, error) {
	db := e.st.In(workspaceID)
	var f OpFacts
	if there, err := store.Find(ctx, db, &f.Op, store.Eq("id", opID)); err != nil || !there {
		return f, false, err
	}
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
		var inv core.Inventory
		cond := store.Eq("operation_id", opID)
		if f.Op.InventoryID != "" {
			cond = store.Eq("id", f.Op.InventoryID)
		}
		if there, err := store.Find(ctx, db, &inv, cond); err != nil {
			return f, false, err
		} else if there {
			f.Inventory = &inv
		}
	}
	return f, true, nil
}

// OperationSight is what a reader of an operation may see beyond the
// task's readers' fields: its origin (ThreadReach on the chat that asked a
// merge), and its diagnostics and steps (a merge's origin readers, a
// removal's project admins).
type OperationSight struct {
	Origin, Diagnostics bool
}

// OperationView is an operation as 3.9 projects it.
type OperationView struct {
	ID          string          `json:"id"`
	Kind        string          `json:"kind"`
	TaskID      *string         `json:"task_id"`
	WorktreeID  string          `json:"worktree_id"`
	State       string          `json:"state"`
	Outcome     string          `json:"outcome"`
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
	CreatedAt   int64        `json:"created_at"`
	StartedAt   *int64       `json:"started_at"`
	EndedAt     *int64       `json:"ended_at"`
	UpdatedSeq  int64        `json:"updated_seq"`
}

// OpStepView is a step as its readers see it.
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
	Why        string   `json:"why,omitempty"`
	Merged     string   `json:"merged,omitempty"`
	Pushed     bool     `json:"pushed,omitempty"`
	Paths      []string `json:"paths,omitempty"`
	Inventory  string   `json:"inventory,omitempty"`
	AtRisk     *atRisk  `json:"at_risk,omitempty"`
	NoDecision string   `json:"no_decision,omitempty"`
	Decision   string   `json:"decision,omitempty"`
	Head       string   `json:"head,omitempty"`
	Base       string   `json:"base,omitempty"`
	MayPush    bool     `json:"may_push,omitempty"`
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
			Entries   []json.RawMessage `json:"entries"`
		} `json:"facts"`
	}
	if json.Unmarshal(inv.Facts, &stored) != nil {
		return nil
	}
	f := stored.Facts
	changed := map[string]bool{}
	for _, p := range append(slices.Clone(f.Staged), f.Conflicts...) {
		changed[p] = true
	}
	for _, w := range f.Working {
		changed[w.Fact.Path] = true
	}
	r := &atRisk{Commits: len(f.AtRisk), Changed: len(changed), Untracked: len(f.Untracked) + len(f.Entries), Refs: len(f.Refs)}
	if inv.Mode == "tree" && r.Refs > 0 {
		r.Refs-- // the branch, named first, is what the removal deletes
	}
	return r
}

// ViewOperation projects an operation for a reader with sight.
func ViewOperation(f OpFacts, sight OperationSight) OperationView {
	op := f.Op
	v := OperationView{ID: op.ID, Kind: op.Kind, TaskID: strPtr(op.TaskID), WorktreeID: op.WorktreeID, State: op.State, Outcome: op.Outcome,
		InventoryID: strPtr(op.InventoryID), CreatedAt: op.CreatedAt, StartedAt: intPtr(op.StartedAt), EndedAt: intPtr(op.EndedAt), UpdatedSeq: op.UpdatedSeq}
	var res opResult
	_ = json.Unmarshal(op.Result, &res)
	pub := publicResult{Why: res.Reason, Paths: res.Paths, Inventory: res.Inventory, AtRisk: atRiskOf(f.Inventory), NoDecision: res.NoDecision,
		Decision: res.Decision}
	var steps []seam.StepRecord
	for _, st := range f.Steps {
		rec := seam.StepRecord{Name: seam.StepName(st.Step)}
		if json.Unmarshal(st.Data, &rec.Facts) == nil {
			steps = append(steps, rec)
		}
	}
	if m := mergedOf(op, steps); m != nil {
		pub.Merged = m.OID
	}
	pub.Pushed = op.Outcome == seam.MergedPushed
	if res.Asked != nil {
		pub.Head, pub.Base, pub.MayPush = res.Asked.Head, res.Asked.Base, res.Asked.MayPush
	}
	v.Result, _ = json.Marshal(pub)
	switch {
	case op.Origin == core.OpByPerson:
		v.AskedBy = strPtr(op.AskedBy)
	case f.Merge != nil && sight.Origin:
		m := f.Merge
		v.AskedBy, v.Ask, v.ChatThreadID, v.RunID, v.DecisionID = strPtr(op.AskedBy), &m.Ask, strPtr(string(m.ChatThreadID)), strPtr(m.RunID), strPtr(m.DecisionID)
	case f.Merge != nil:
		v.ByAgent = op.Origin == core.OpByRun
	}
	if sight.Diagnostics {
		d := op.Diagnostics
		v.Diagnostics = &d
		for _, s := range f.Steps {
			v.Steps = append(v.Steps, OpStepView{N: s.N, Step: s.Step, At: s.At, Data: s.Data})
		}
	}
	return v
}

// OperationEnded says an operation's held call has its answer: it is
// neither queued nor running.
func OperationEnded(op core.Operation) bool {
	return op.State != core.OpQueued && op.State != core.OpRunning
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
