// Package ops is the acting code of the holder's operations (the runner
// note's §6.3 and §6.6): a removal's steps per mode, a merge's, and the
// recovery pass's Classify. Each runs one attempt over seam.Engine's Step
// records: a step ending in :before is written before its act, its
// after-step once the act is verified. The dispatcher (not here) owns the
// operation, holds its locks, calls Start before and Finish after.
package ops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
)

// ActWithin bounds each worktree move and remove, and the branch's
// update-ref (§6.5).
const ActWithin = 2 * time.Minute

// The reasons of a failed or unresolved removal the runner gives.
const (
	ReasonTreeUnclear   = "tree_unclear"   // the facts fit no mode
	ReasonChanged       = "changed"        // an identity or the registration changed under the removal
	ReasonBranchChanged = "branch_changed" // the branch moved, became symbolic or is checked out
	ReasonActFailed     = "act_failed"     // git or the file system failed an act
	ReasonNotProven     = "not_proven"     // after an act, what it should have taken away is not proven gone
)

// Removal is one attempt at removing a tree, whatever is found of it.
type Removal struct {
	Engine seam.Engine
	Fence  seam.Fence
	Op     string
	In     place.InspectInput
	// Made says the tree was once made: a branch alone of an allocation
	// never made is always at risk (H21).
	Made bool
	// Confirms is the inventory a confirming removal names: its digest
	// and identities must be found again, or it ends digest_changed.
	Confirms *seam.InventoryRecord
	// NewID makes the inventory's id; nil: a new UUID.
	NewID func() string
}

// removing is the removal's progress.
type removing struct {
	*Removal
	stepper
	ctx context.Context
	ins place.Inspection
	rec *seam.InventoryRecord
}

// Run runs the removal and gives its outcome. The error is seam.ErrFence
// alone: the runner is no longer the holder, and nothing is finished.
func (r *Removal) Run(ctx context.Context) (seam.Outcome, error) {
	m := &removing{Removal: r, stepper: stepper{engine: r.Engine, fence: r.Fence, op: r.Op, stop: ctx}, ctx: ctx}
	return stopped(m.run())
}

var removed = seam.Outcome{State: seam.OpDone, Outcome: seam.Removed}

func (m *removing) run() (seam.Outcome, error) {
	ins, err := place.Inspect(m.ctx, m.In)
	m.ins = ins
	if err != nil {
		if r, ok := place.AsRefusal(err); ok {
			return failed(string(r.Reason), r.Detail), nil
		}
		return failed(string(place.RefusedUnreadable), err.Error()), nil
	}
	if ins.Mode == place.ModeUnclear {
		return failed(ReasonTreeUnclear, ins.Facts.Why), nil
	}
	if m.rec, err = m.record(); err != nil {
		return failed(string(place.RefusedUnreadable), err.Error()), nil
	}
	if err := m.step(seam.StepInspected, seam.StepFacts{Inventory: m.rec}); err != nil {
		return seam.Outcome{}, err
	}
	if ins.Mode == place.ModeNothing {
		return removed, nil
	}
	switch c := m.Confirms; {
	case c != nil && (c.Digest != m.rec.Digest || c.FolderID != m.rec.FolderID || c.AdminID != m.rec.AdminID || c.Mode != m.rec.Mode):
		return seam.Outcome{State: seam.OpFailed, Reason: seam.ReasonDigestChanged, Inventory: m.rec.ID}, nil
	case c == nil && m.rec.AtRisk:
		return seam.Outcome{State: seam.OpFailed, Reason: seam.ReasonNeedsConfirmation, Inventory: m.rec.ID}, nil
	}
	work, gone := m.workPath(), m.removedPath()
	switch ins.Mode {
	case place.ModeRegisteredWork:
		if err := m.moveTree(work, gone); err != nil {
			return seam.Outcome{}, err
		}
		fallthrough
	case place.ModeRegisteredRemoved:
		if err := m.removeTree(gone); err != nil {
			return seam.Outcome{}, err
		}
	case place.ModePlainWork:
		if err := m.moveFolder(work, gone); err != nil {
			return seam.Outcome{}, err
		}
		fallthrough
	case place.ModePlainRemoved:
		if err := m.removeFolder(gone); err != nil {
			return seam.Outcome{}, err
		}
	case place.ModeAdminAlone:
		if err := m.removeAdmin(); err != nil {
			return seam.Outcome{}, err
		}
	}
	if b := m.branch(); b != nil {
		if err := m.deleteBranch(*b); err != nil {
			return seam.Outcome{}, err
		}
	}
	return removed, nil
}

func (m *removing) workPath() string    { return filepath.Join(m.In.WorkDir, m.In.ID) }
func (m *removing) removedPath() string { return filepath.Join(m.In.RemovedDir, m.In.ID) }

// record is the inventory of the mode, as the engine writes it once.
func (m *removing) record() (*seam.InventoryRecord, error) {
	ins := m.ins
	rec := &seam.InventoryRecord{ID: m.newID(), Mode: ins.Mode.InventoryMode()}
	var facts any
	switch {
	case ins.Tree != nil:
		t := ins.Tree
		rec.Digest, rec.FolderID, rec.AdminID, rec.AtRisk = t.Digest, t.FolderID, t.AdminID, t.AtRiskAnything()
		rec.Branch, rec.OID = shortBranch(t.Branch.Name), t.Branch.OID
		facts = t
	case ins.Folder != nil:
		atRisk := ins.Folder.AtRiskAnything()
		if atRisk && m.In.Isolation == "container" && ins.Mode == place.ModePlainWork && m.containerCloneSafeToAutoRemove() {
			atRisk = false
		}
		rec.Digest, rec.FolderID, rec.AtRisk = ins.Folder.Digest, ins.Folder.FolderID, atRisk
		facts = map[string]any{"folder": ins.Folder, "branch": ins.Branch}
	case ins.Admin != nil:
		rec.Digest, rec.AdminID, rec.AtRisk = ins.Admin.Digest, ins.Admin.AdminID, ins.Admin.AtRiskAnything()
		facts = map[string]any{"admin": ins.Admin, "branch": ins.Branch}
	case ins.Branch != nil:
		rec.Digest = ins.Branch.Digest
		facts = ins.Branch
	default:
		return nil, nil
	}
	if b := ins.Branch; b != nil {
		rec.Branch, rec.OID = shortBranch(b.Branch.Name), b.Branch.OID
		rec.AtRisk = rec.AtRisk || b.AtRiskAnything() || ins.Mode == place.ModeBranchAlone && !m.Made
		if ins.Mode != place.ModeBranchAlone {
			rec.Digest = combine(rec.Digest, b.Digest)
		}
	}
	data, err := json.Marshal(facts)
	if err != nil {
		return nil, err
	}
	rec.Facts = data
	return rec, nil
}

// shortBranch is a branch's name on the seam: its short name, as
// BranchAt carries it (refs/heads/ dropped); full refs stay in the facts.
func shortBranch(ref string) string { return strings.TrimPrefix(ref, "refs/heads/") }

// combine is one digest of a folder's or admin dir's and its branch's.
func combine(a, b string) string {
	sum := sha256.Sum256([]byte(a + "\x00" + b))
	return hex.EncodeToString(sum[:])
}

func (m *removing) newID() string {
	if m.NewID != nil {
		return m.NewID()
	}
	return id.New() // a UUID, the inventory's id wherever a person sees it
}

// branch is the branch the removal deletes, when the inventory bound one.
func (m *removing) branch() *seam.BranchAt {
	if m.rec == nil || m.rec.OID == "" {
		return nil
	}
	return &seam.BranchAt{Branch: m.In.Branch, OID: m.rec.OID}
}

// observe reads the facts again, for the checks before each act.
func (m *removing) observe() place.WorktreeFacts {
	in := m.In
	if in.Isolation == "container" {
		in.Isolation = ""
	}
	return place.ObserveWorktree(m.ctx, in)
}

// checkTree is G4 for a registered tree at folder (work or removed):
// the folder's and the admin dir's identities those of the inventory,
// the registration both ways, and the other place empty.
func (m *removing) checkTree(atWork bool) error {
	f := m.observe()
	here, hereID, there := f.Folder, f.FolderID, f.Removed
	if !atWork {
		here, hereID, there = f.Removed, f.RemovedID, f.Folder
	}
	switch {
	case here != place.Present || there != place.Absent:
		return m.inconsistent(ReasonChanged, "the tree is not where it was inspected, alone")
	case hereID != m.rec.FolderID || f.AdminID != m.rec.AdminID:
		return m.inconsistent(ReasonChanged, "the tree's folder or admin dir is not the one inventoried")
	case f.Registration != place.Present:
		return m.inconsistent(ReasonChanged, "the tree's registration does not hold both ways")
	}
	return nil
}

// moveTree moves a registered tree out of work/: the target proven
// absent first (git moves into an existing folder, §16 #20), then a
// second inventory there with the same digest and identities.
func (m *removing) moveTree(work, gone string) error {
	if err := m.checkTree(true); err != nil {
		return err
	}
	if err := m.step(seam.StepMovingBefore, seam.StepFacts{}); err != nil {
		return err
	}
	if _, err := m.git(m.In.Common, "worktree", "move", work, gone); err != nil {
		return &errStop{out: unresolved(ReasonActFailed, place.GitWords(err))}
	}
	if err := m.step(seam.StepMoved, seam.StepFacts{}); err != nil {
		return err
	}
	again, err := place.TakeInventory(m.ctx, place.InventoryInput{Git: m.In.Git, Tree: gone, Branch: m.In.Branch, Env: m.In.Env, Caps: m.In.Caps})
	if err != nil {
		return &errStop{out: unresolved(ReasonChanged, err.Error())}
	}
	if again.Digest != m.ins.Tree.Digest || again.FolderID != m.rec.FolderID || again.AdminID != m.rec.AdminID {
		return &errStop{out: unresolved(ReasonChanged, "the tree moved is not the one inventoried")}
	}
	return m.step(seam.StepVerified, seam.StepFacts{Verified: &seam.Identities{Digest: again.Digest, FolderID: again.FolderID, AdminID: again.AdminID}})
}

// removeTree removes a registered tree at removed/<id>, then proves its
// folder and its admin dir gone.
func (m *removing) removeTree(gone string) error {
	if err := m.checkTree(false); err != nil {
		return err
	}
	if err := m.step(seam.StepRemovingBefore, seam.StepFacts{}); err != nil {
		return err
	}
	if _, err := m.git(m.In.Common, "worktree", "remove", "--force", gone); err != nil {
		return &errStop{out: unresolved(ReasonActFailed, place.GitWords(err))}
	}
	if f := m.observe(); f.Removed != place.Absent || f.AdminDir != place.Absent {
		return &errStop{out: unresolved(ReasonNotProven, "the tree's folder or admin dir is not proven gone")}
	}
	return m.step(seam.StepFolderRemoved, seam.StepFacts{})
}

// checkFolder is G4 for a plain folder: its identity the inventory's, no
// registration, the other place empty.
func (m *removing) checkFolder(atWork bool) error {
	f := m.observe()
	here, hereID, there := f.Folder, f.FolderID, f.Removed
	if !atWork {
		here, hereID, there = f.Removed, f.RemovedID, f.Folder
	}
	switch {
	case here != place.Present || there != place.Absent || hereID != m.rec.FolderID:
		return m.inconsistent(ReasonChanged, "the folder is not the one inventoried, alone")
	case f.AdminDir != place.Absent:
		return m.inconsistent(ReasonChanged, "the folder is registered now")
	}
	return nil
}

// moveFolder renames a plain folder out of work/, the target proven
// absent first, then inventories it again there.
func (m *removing) moveFolder(work, gone string) error {
	if err := m.checkFolder(true); err != nil {
		return err
	}
	if err := m.step(seam.StepMovingBefore, seam.StepFacts{}); err != nil {
		return err
	}
	if err := os.Rename(work, gone); err != nil {
		return &errStop{out: unresolved(ReasonActFailed, err.Error())}
	}
	if err := m.step(seam.StepMoved, seam.StepFacts{}); err != nil {
		return err
	}
	again, err := place.FolderInventoryOf(m.ctx, gone, m.In.Caps)
	if err != nil || again.Digest != m.ins.Folder.Digest || again.FolderID != m.rec.FolderID {
		return &errStop{out: unresolved(ReasonChanged, "the folder moved is not the one inventoried")}
	}
	// The record's digest is the folder's and its branch's together when
	// a branch was inventoried with it: the verified digest is that one,
	// the folder's read again (its branch is checked again by its oid
	// before its own deletion).
	digest := again.Digest
	if b := m.ins.Branch; b != nil {
		digest = combine(digest, b.Digest)
	}
	return m.step(seam.StepVerified, seam.StepFacts{Verified: &seam.Identities{Digest: digest, FolderID: again.FolderID}})
}

// removeFolder deletes a plain folder at removed/<id> by a walk that
// never follows links (os.RemoveAll: unlinkat under an openat chain, on
// Unix), then proves it gone.
func (m *removing) removeFolder(gone string) error {
	if err := m.checkFolder(false); err != nil {
		return err
	}
	if err := m.step(seam.StepRemovingBefore, seam.StepFacts{}); err != nil {
		return err
	}
	if err := removeBeneath(m.In.RemovedDir, gone); err != nil {
		return &errStop{out: unresolved(ReasonActFailed, err.Error())}
	}
	if f := m.observe(); f.Removed != place.Absent {
		return &errStop{out: unresolved(ReasonNotProven, "the folder is not proven gone")}
	}
	return m.step(seam.StepFolderRemoved, seam.StepFacts{})
}

// removeAdmin deletes an admin dir with no folder (the repository lock
// held by the dispatcher), then proves it gone.
func (m *removing) removeAdmin() error {
	f := m.observe()
	if f.AdminDir != place.Present || f.AdminID != m.rec.AdminID || f.Folder != place.Absent || f.Removed != place.Absent {
		return m.inconsistent(ReasonChanged, "the admin dir is not the one inventoried, alone")
	}
	if err := m.step(seam.StepRemovingBefore, seam.StepFacts{}); err != nil {
		return err
	}
	if err := removeBeneath(m.In.Common, f.AdminPath); err != nil {
		return &errStop{out: unresolved(ReasonActFailed, err.Error())}
	}
	if f := m.observe(); f.AdminDir != place.Absent {
		return &errStop{out: unresolved(ReasonNotProven, "the admin dir is not proven gone")}
	}
	return m.step(seam.StepFolderRemoved, seam.StepFacts{})
}

// deleteBranch deletes the branch by its expected oid, never through a
// symbolic ref, once checked again: a branch, at that oid, checked out
// nowhere (Q23: else unresolved, or failed in branch-only mode before
// any intent).
func (m *removing) deleteBranch(b seam.BranchAt) error {
	f := m.observe()
	if f.Branch != place.Present || f.Symbolic || f.BranchOID != b.OID || f.OutElsewhere != place.Absent {
		return m.inconsistent(ReasonBranchChanged, "the branch moved, became symbolic or is checked out")
	}
	if err := m.step(seam.StepDeletingBefore, seam.StepFacts{Branch: &b}); err != nil {
		return err
	}
	if _, err := m.git(m.In.Common, "update-ref", "--no-deref", "-d", "refs/heads/"+b.Branch, b.OID); err != nil {
		return &errStop{out: unresolved(ReasonActFailed, place.GitWords(err))}
	}
	if f := m.observe(); f.Branch != place.Absent {
		return &errStop{out: unresolved(ReasonNotProven, "the branch is not proven gone")}
	}
	return m.step(seam.StepBranchDeleted, seam.StepFacts{})
}

func (m *removing) git(dir string, args ...string) ([]byte, error) {
	g := m.In.Git.In(dir, m.In.Env)
	g.Within = ActWithin
	return g.Run(m.ctx, args...)
}

// containerCloneSafeToAutoRemove reports whether a container --shared clone at
// work/<id> is clean (no modified or untracked files) and every branch tip in
// the clone is already contained in a branch of the host repository, so
// automatic cleanup can remove it without requiring manual confirmation.
func (m *removing) containerCloneSafeToAutoRemove() bool {
	if m.In.Common == "" {
		return false
	}
	workPath := filepath.Join(m.In.WorkDir, m.In.ID)
	status, err := m.git(workPath, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil || len(status) > 0 {
		return false
	}
	headsBytes, err := m.git(workPath, "for-each-ref", "--format=%(objectname)", "refs/heads/")
	if err != nil {
		return false
	}
	heads := strings.Fields(string(headsBytes))
	if len(heads) == 0 {
		headBytes, err := m.git(workPath, "rev-parse", "--verify", "-q", "HEAD^{commit}")
		head := strings.TrimSpace(string(headBytes))
		if err != nil || head == "" {
			return false
		}
		heads = []string{head}
	}
	for _, oid := range heads {
		refBytes, err := m.git(m.In.Common, "for-each-ref", "--count=1", "--contains", oid, "--format=%(refname)", "refs/heads/")
		if err != nil || strings.TrimSpace(string(refBytes)) == "" {
			return false
		}
	}
	return true
}

// removeBeneath removes path, which lies under root, anchored at root: no
// link on the way from root to it (a link put at worktrees/ redirects
// nothing), and nothing it holds followed (place.Beneath).
func removeBeneath(root, path string) error {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return fmt.Errorf("%s does not lie under %s", path, root)
	}
	b, err := place.OpenBeneath(root)
	if err != nil {
		return err
	}
	defer func() { _ = b.Close() }()
	return b.RemoveAll(rel)
}
