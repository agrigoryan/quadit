// Removing a worktree, its folder and its branch (design note v3.2, 3.7),
// as a person asks or as the clean-up of one merged: when a removal may go
// on, what shows each of its steps and its end, and what follows from it.

package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

// removalKind is what every removal is.
var removalKind = actionKind{
	origins: []string{core.OpByPerson, core.OpBySystem},
	failures: failures{
		own: []string{"needs_confirmation", "digest_changed", "too_large", "unsafe", "branch_checked_out"},
		closest: map[string]string{
			"tree_unclear": "tree_unknown", "changed": "digest_changed", "branch_changed": "changed_since", "act_failed": "unsafe", "not_proven": "unsafe",
			"checked_out_elsewhere": "branch_checked_out", "over_caps": "too_large", "unreadable": "changed_since", "changing": "changed_since",
			"not_linked_worktree": "unsafe", "ref_storage": "unsafe", "object_format": "unsafe", "symbolic_branch": "unsafe",
			"operation_in_progress": "unsafe", "submodule": "unsafe", "nested_repository": "unsafe", "locked_worktree": "unsafe", "fsmonitor": "unsafe",
		},
	},
	open: openRemoval,
	show: showRemovals,
}

// removing is a removal: its operation, the inventory it took of what it
// removes, and the one a person confirmed, if one did.
type removing struct {
	opRecord
	own, confirms *seam.InventoryRecord
}

func openRemoval(ctx context.Context, db store.DB, r opRecord) (action, error) {
	a := removing{opRecord: r}
	var own core.Inventory
	if there, err := store.Find(ctx, db, &own, store.Eq("operation_id", r.op.ID)); err != nil {
		return nil, err
	} else if there {
		a.own = inventoryRecord(own)
	}
	if r.op.InventoryID != "" {
		var named core.Inventory
		if err := db.Get(ctx, &named, store.Eq("id", r.op.InventoryID)); err != nil {
			return nil, err
		}
		a.confirms = inventoryRecord(named)
	}
	return a, nil
}

// kind: a removal of the system's is a clean-up.
func (a removing) kind() seam.OpKind {
	if a.op.Origin == core.OpBySystem {
		return seam.OpCleanup
	}
	return seam.OpRemoval
}

// showRemovals gives removals the inventory each took, and the one it is
// about: the one it confirms, else its own.
func showRemovals(ctx context.Context, db store.DB, facts []*OpFacts) error {
	var ops, confirmed []string
	for _, f := range facts {
		ops = append(ops, f.Op.ID)
		if f.Op.InventoryID != "" {
			confirmed = append(confirmed, f.Op.InventoryID)
		}
	}
	own, err := store.ListIn[core.Inventory](ctx, db, "operation_id", ops)
	if err != nil {
		return err
	}
	named, err := store.ListIn[core.Inventory](ctx, db, "id", confirmed)
	if err != nil {
		return err
	}
	byOp, byID := map[string]*core.Inventory{}, map[string]*core.Inventory{}
	for i := range own {
		byOp[own[i].OperationID] = &own[i]
	}
	for i := range named {
		byID[named[i].ID] = &named[i]
	}
	for _, f := range facts {
		f.Own = byOp[f.Op.ID]
		f.Inventory = cmp.Or(byID[f.Op.InventoryID], f.Own)
	}
	return nil
}

// guard is a removal's admission (H21): a tree not lost, made or unknown,
// or making with no live claim, whatever its end, and no claim not reaped
// on it.
func (removing) guard(c *cx, tree core.Worktree, _ seam.StepName) (*opRefusal, error) {
	busy, err := c.treeBusy(tree.ID)
	switch {
	case err != nil:
		return nil, err
	case tree.EndState == core.TreeLost:
		return refuseOp("tree_lost", "the worktree was lost: nothing of it is removed"), nil
	case busy:
		return refuseOp("tree_busy", "a run of the task is still under way in the worktree"), nil
	case tree.Disk == core.DiskMade, tree.Disk == core.DiskUnknown, tree.Disk == core.DiskMaking:
		return nil, nil
	}
	return refuseOp("changed_since", "nothing of the worktree is on disk"), nil
}

func (a removing) queued(_ *pendingRead, q *seam.QueuedOp) error {
	q.Confirms = a.confirms
	return nil
}

// next: what follows an inspection is by its inventory's mode (none:
// nothing), a tree or folder moved out of work/ first unless already in
// removed/, the branch deleted last when the inventory bound one.
func (a removing) next(from seam.StepName) []seam.StepName {
	inv := a.own
	switch from {
	case seam.StepNone:
		return []seam.StepName{seam.StepInspected}
	case seam.StepInspected:
		if inv == nil {
			return nil
		}
		switch inv.Mode {
		case "tree", "folder":
			return []seam.StepName{seam.StepMovingBefore, seam.StepRemovingBefore}
		case "admin_dir":
			return []seam.StepName{seam.StepRemovingBefore}
		case "branch":
			return []seam.StepName{seam.StepDeletingBefore}
		}
	case seam.StepMovingBefore:
		return []seam.StepName{seam.StepMoved}
	case seam.StepMoved:
		return []seam.StepName{seam.StepVerified}
	case seam.StepVerified:
		return []seam.StepName{seam.StepRemovingBefore}
	case seam.StepRemovingBefore:
		return []seam.StepName{seam.StepFolderRemoved}
	case seam.StepFolderRemoved:
		if inv != nil && inv.OID != "" {
			return []seam.StepName{seam.StepDeletingBefore}
		}
	case seam.StepDeletingBefore:
		return []seam.StepName{seam.StepBranchDeleted}
	}
	return nil
}

// inventoryModes are what a removal can find of a tree.
var inventoryModes = []string{"tree", "folder", "admin_dir", "branch"}

func (a removing) unproven(from, to seam.StepName, f seam.StepFacts) *seam.Refused {
	switch to {
	case seam.StepInspected:
		if inv := f.Inventory; inv != nil && (!id.Valid(inv.ID) || inv.Digest == "" || !slices.Contains(inventoryModes, inv.Mode)) {
			return lacks(to, "an inventory with its id (a UUID), digest and mode")
		}
	case seam.StepVerified:
		v, inv := f.Verified, a.own
		if v == nil || inv == nil || v.Digest != runnerDigest(inv.Digest) || v.FolderID != inv.FolderID || v.AdminID != inv.AdminID {
			return lacks(to, "the inventory's digest and identities, read again where it was moved")
		}
	case seam.StepDeletingBefore:
		if b := f.Branch; b == nil || a.own == nil || b.OID != a.own.OID || b.OID == "" || b.Branch != a.own.Branch {
			return lacks(to, "the branch and the oid the inventory bound")
		}
	}
	if from == seam.StepInspected && a.own != nil {
		return a.unconfirmed()
	}
	return nil
}

// unconfirmed is why a removal may not act on what it inspected: work
// at risk no one confirmed (needs_confirmation), or a confirmation of
// another inventory than the one found now (digest_changed).
func (a removing) unconfirmed() *seam.Refused {
	own, c := a.own, a.confirms
	switch {
	case c == nil && own.AtRisk:
		return refused(seam.ReasonNeedsConfirmation, "the removal finds work at risk: a person confirms its inventory first")
	case c != nil && (runnerDigest(c.Digest) != runnerDigest(own.Digest) || c.Mode != own.Mode || c.FolderID != own.FolderID || c.AdminID != own.AdminID):
		return refused(seam.ReasonDigestChanged, "what the removal finds is not the inventory confirmed")
	}
	return nil
}

func (a removing) wrote(c *cx, to seam.StepName, facts seam.StepFacts) error {
	if to != seam.StepInspected || facts.Inventory == nil {
		return nil
	}
	return c.writeInventory(*a.op, *facts.Inventory)
}

func (a removing) endRefusal(o seam.Outcome) *seam.Refused {
	last := a.last()
	switch {
	case o.State == seam.OpFailed:
		return a.noEvidence("failed " + o.Reason + " after an act begun")
	case o.Outcome != seam.Removed:
		return refused("bad_args", "a removal ends done removed, not %q", o.Outcome)
	case last == seam.StepInspected && a.own == nil && slices.ContainsFunc(a.steps, func(s seam.StepRecord) bool { return s.Name == seam.StepInspected }),
		last == seam.StepBranchDeleted,
		last == seam.StepFolderRemoved && a.own != nil && a.own.OID == "":
		return nil
	}
	return a.noEvidence("removed")
}

func (removing) ending(_ *cx, o seam.Outcome, res *opResult) error {
	if o.Inventory != "" && !id.Valid(o.Inventory) {
		return refused("bad_args", "the inventory %q is no UUID", o.Inventory)
	}
	res.Inventory = o.Inventory
	return nil
}

// ended: a tree removed is gone from disk and has ended; one whose removal
// is unresolved is not known.
func (a removing) ended(c *cx, o seam.Outcome, tree core.Worktree) error {
	switch o.State {
	case seam.OpUnresolved:
		_, err := c.setTree(tree.ID, map[string]any{"disk": core.DiskUnknown})
		return err
	case seam.OpDone:
	default:
		return nil
	}
	set := map[string]any{"disk": core.DiskGone}
	if tree.Live() {
		set["end_state"], set["ended_at"], set["ended_by"] = core.TreeRemoved, c.at, nilIfEmpty(a.op.AskedBy)
	}
	if _, err := c.setTree(tree.ID, set); err != nil || !tree.Live() {
		return err
	}
	return c.closeMergeDecisions(store.Eq("worktree_id", tree.ID), "tree_ended")
}

// close asks the removal again: this one closed, another queued.
func (a removing) close(c *cx, args operationCloseArgs) error {
	return worktreeRemove(c, worktreeRemoveArgs{Worktree: a.op.WorktreeID, RequestID: cmpStr(args.RequestID, id.New())})
}

// The runner's inventory digests are bare hex; the row keeps
// "sha256:<hex>", and it goes back to the runner as it made it. Its ids
// are UUIDs, kept as they are.

func rowDigest(d string) string {
	if strings.HasPrefix(d, "sha256:") {
		return d
	}
	return "sha256:" + d
}

func runnerDigest(d string) string { return strings.TrimPrefix(d, "sha256:") }

// inventoryRecord is an inventory as the runner made it.
func inventoryRecord(inv core.Inventory) *seam.InventoryRecord {
	rec := &seam.InventoryRecord{ID: inv.ID, Mode: inv.Mode, Digest: runnerDigest(inv.Digest)}
	var wrap struct {
		Record struct {
			FolderID string `json:"folder_id"`
			AdminID  string `json:"admin_id"`
			Branch   string `json:"branch"`
			OID      string `json:"oid"`
			AtRisk   bool   `json:"at_risk"`
		} `json:"record"`
		Facts json.RawMessage `json:"facts"`
	}
	if json.Unmarshal(inv.Facts, &wrap) == nil {
		f := wrap.Record
		rec.FolderID, rec.AdminID, rec.Branch, rec.OID, rec.AtRisk, rec.Facts = f.FolderID, f.AdminID, f.Branch, f.OID, f.AtRisk, wrap.Facts
	}
	return rec
}

// writeInventory writes a removal's inventory once, with the runner's
// record's identities kept beside its mode's facts.
func (c *cx) writeInventory(op core.Operation, rec seam.InventoryRecord) error {
	ident, err := json.Marshal(map[string]any{"folder_id": rec.FolderID, "admin_id": rec.AdminID, "branch": rec.Branch, "oid": rec.OID, "at_risk": rec.AtRisk})
	if err != nil {
		return err
	}
	modeFacts := json.RawMessage(rec.Facts)
	if len(modeFacts) == 0 {
		modeFacts = json.RawMessage("null")
	}
	facts, err := json.Marshal(map[string]json.RawMessage{"record": ident, "facts": modeFacts})
	if err != nil {
		return err
	}
	return c.tx.Insert(c.ctx, core.Inventory{ID: rec.ID, WorkspaceID: op.WorkspaceID, OperationID: op.ID, Kind: core.OpRemove,
		WorktreeID: op.WorktreeID, Binding: op.Binding, Mode: rec.Mode, Digest: rowDigest(rec.Digest), Facts: facts, At: c.at})
}
