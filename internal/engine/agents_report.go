// The claim's reports through the seam (design note v3.2, 3.3 and 3.6):
// the accept, the transcript's batches, the end, and the claim's writes of
// its tree. A report with an id is looked up by it first: the same id with
// the same arguments is answered as it was, with no write.

package engine

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	rplace "github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
	"github.com/agrigoryan/quadit/internal/store"
)

// seamFailedReasons are the reasons a failed run's end may give through
// the seam: those of a computer, and the host's own.
var seamFailedReasons = append(slices.Clip(failedReasons), wire.ReasonSourceNotReady, wire.ReasonSourceBusy,
	wire.ReasonTreeBusy, wire.ReasonTreeUnknown, wire.ReasonInternal)

// onReport runs fn in one fenced write as onClaim does, once for the
// report id reportID: the same id sent again with the same arguments is
// answered as it was the first time (done, or the answer fn kept in
// c.answer) with no write; with others, refused. current says
// whether ref's claim must be current; otherwise fn judges the run.
func (r *Runner) onReport(ref seam.ClaimRef, reportID, typ string, args any, current bool, fn func(c *cx, run *core.Run) error) error {
	if err := r.fenced(ref.Fence); err != nil {
		return err
	}
	if !id.Valid(reportID) {
		return refused("bad_args", "a report needs an id of the runner's making (a lower-case UUID)")
	}
	if !id.Valid(ref.Run) || !id.Valid(ref.ClaimID) {
		return claimLostRefused()
	}
	raw, err := json.Marshal(map[string]any{"run": ref.Run, "claim": ref.ClaimID, "args": args})
	if err != nil {
		return err
	}
	hash := r.e.keyedHash(argsHash(Change{Type: typ, Args: raw}))
	run, there, err := r.runBy(store.Eq("id", ref.Run))
	if err != nil || !there {
		return seamErr(cmpErr(err, claimLost()))
	}
	return seamErr(r.write(run.WorkspaceID, typ, func(c *cx) error {
		c.change.ID = reportID
		var prev core.AppliedChange
		if done, err := store.Find(c.ctx, c.tx, &prev, store.Eq("id", reportID)); err != nil || done {
			if err == nil && (prev.Type != typ || prev.ArgsHash != hash) {
				return conflictErr("report id %s was already used for a different report; use a new id", reportID)
			}
			if err == nil && prev.Key == reportSuperseded {
				return errSuperseded // its replay: nothing to write
			}
			return err
		}
		var run core.Run
		var err error
		if current {
			run, err = r.current(c, ref)
		} else {
			_, err = store.Find(c.ctx, c.tx, &run, store.Eq("id", ref.Run))
		}
		if err != nil {
			return err
		}
		if err := c.as(run.AgentID); err != nil {
			return err
		}
		first := c.tx.Seq() + 1
		if err := fn(c, &run); err != nil {
			return err
		}
		return c.tx.Insert(c.ctx, core.AppliedChange{WorkspaceID: c.ws, ID: reportID, ActorID: run.AgentID, Type: typ, ArgsHash: hash,
			FirstSeq: min(first, c.tx.Seq()), LastSeq: c.tx.Seq(), CreatedAt: c.at, Ref: run.ID, Key: c.answer})
	}))
}

// errSuperseded commits a superseded accept's end, then answers
// seam.ErrSuperseded; reportSuperseded keeps that answer for the report's
// replay.
var errSuperseded = errors.New("superseded")

const reportSuperseded = "superseded"

// sessionMost is the most characters of a program's session id.
const sessionMost = 200

// Accept says the program took the prompt (3.3): the run running, its
// session the one given, and a fresh session's generation one more. A
// claim no longer current, or a run no longer claimed, is superseded with
// no write; one current but superseded (its session's generation moved,
// one of its sources retired, or its claim lapsed) ends failed interrupted
// first, its claim kept until its Reaped.
func (r *Runner) Accept(ref seam.ClaimRef, a seam.Accepted) (seam.Accepted, error) {
	if a.ProgramSession == "" || len(a.ProgramSession) > sessionMost || strings.ContainsFunc(a.ProgramSession, unicode.IsSpace) {
		return a, refused("bad_args", "program_session is the program's own session id")
	}
	superseded := false
	err := r.onReport(ref, a.ID, "run.accept", map[string]any{"program_session": a.ProgramSession, "fresh": a.Fresh, "session_gen": a.SessionGen}, false,
		func(c *cx, run *core.Run) error {
			if run.ClaimID != ref.ClaimID || run.Fence != int64(ref.Fence) || run.Binding != r.h.Binding() || run.ReapedAt != 0 ||
				run.State != core.RunClaimed {
				return errSuperseded
			}
			if run.LaunchedAt == 0 {
				return refused("not_launched", "the run's program was not launched")
			}
			if a.SessionGen != run.SessionGen {
				return refused("bad_args", "the accept names session generation %d; the grant gave %d", a.SessionGen, run.SessionGen)
			}
			var conv core.AgentSession
			if err := c.tx.Get(c.ctx, &conv, store.Eq("id", run.SessionID)); err != nil {
				return err
			}
			retired, err := c.sourceRetired(*run)
			if err != nil {
				return err
			}
			if conv.Generation != run.SessionGen || retired || lapsed(*run, c.at) {
				superseded, c.answer = true, reportSuperseded
				_, err := c.end(run, []string{core.RunClaimed}, ending{state: core.RunFailed, reason: core.RunInterrupted})
				return err
			}
			return c.accept(run, conv, a)
		})
	switch {
	case errors.Is(err, errSuperseded), err == nil && superseded:
		return a, seam.ErrSuperseded
	}
	return a, err
}

// sourceRetired says whether one of run's sources was retired since its
// grant.
func (c *cx) sourceRetired(run core.Run) (bool, error) {
	var rows []core.RunSource
	if err := c.tx.List(c.ctx, &rows, store.Where(store.Eq("run_id", run.ID))); err != nil {
		return false, err
	}
	var ids []string
	for _, s := range rows {
		ids = append(ids, s.SourceID)
	}
	n, err := c.tx.Count(c.ctx, "project_sources", store.In("id", ids), store.NotNull("retired_at"))
	return n > 0, err
}

// sessionFolder is the folder a run's session is made in, as resumable
// compares it: its worktree, its source, or its workspace chat's folder.
func (c *cx) sessionFolder(run core.Run) (string, error) {
	var own core.RunSource
	there, err := store.Find(c.ctx, c.tx, &own, store.Eq("run_id", run.ID), store.Eq("role", core.SourceOwn))
	switch {
	case err != nil:
		return "", err
	case !there:
		if run.ProjectID == "" {
			return "chat:" + string(run.ThreadID), nil
		}
		return "", nil
	case own.WorktreeID != "":
		return "tree:" + own.WorktreeID, nil
	}
	return "source:" + own.SourceID, nil
}

// accept writes the accept of a claimed run whose claim is current. Its
// session was then given all that was said as of the grant (seen_seq): a
// run whose program never took its prompt leaves that to the next.
func (c *cx) accept(run *core.Run, conv core.AgentSession, a seam.Accepted) error {
	folder, err := c.sessionFolder(*run)
	if err != nil {
		return err
	}
	generation := conv.Generation
	p := newPatch()
	p.put("state", run.State, core.RunRunning)
	p.put("accepted_at", int64(0), c.at)
	p.set["program_session"] = a.ProgramSession
	if a.Fresh {
		generation++
	}
	p.put("generation", run.Generation, generation)
	if moved, err := c.move(run, []string{core.RunClaimed}, p); err != nil || !moved {
		return cmpErr(err, claimLost())
	}
	if err := c.outcomeRunStarts(*run); err != nil {
		return err
	}
	if _, err := c.tx.Update(c.ctx, "agent_sessions", map[string]any{"native_session": a.ProgramSession, "session_state": core.SessionOK,
		"folder": folder, "binding": run.Binding, "program": run.Program, "generation": generation, "seen_seq": run.GivenSeq, "updated_seq": c.tx.Seq()},
		store.Eq("id", conv.ID), store.Eq("generation", conv.Generation)); err != nil {
		return err
	}
	return c.signedIn(*run, core.SignedByAccept)
}

// signedIn marks a run's program signed in on the host, at the run's
// sign-in observation and phase: a later observation's word, or this
// one's at a later phase, stands.
func (c *cx) signedIn(run core.Run, phase int) error {
	set := map[string]any{"signed_in": true, "signed_seq": run.LoginSeq, "signed_phase": phase, "checked_at": c.at}
	if _, err := c.tx.Update(c.ctx, "host_logins", set, store.Eq("account_id", run.AccountID), store.Lt("signed_seq", run.LoginSeq)); err != nil {
		return err
	}
	_, err := c.tx.Update(c.ctx, "host_logins", set, store.Eq("account_id", run.AccountID), store.Eq("signed_seq", run.LoginSeq),
		store.Lt("signed_phase", phase))
	return err
}

// Items writes a batch of the run's transcript (3.3): the hold FOR SHARE
// first, then the transcript's lock; the session's list on its row when
// the batch names the generation granted (runs.session_gen) and the row is
// still at the one the run's accept left (runs.generation).
func (r *Runner) Items(ref seam.ClaimRef, w seam.ItemsWrite) error {
	if err := r.fenced(ref.Fence); err != nil {
		return err
	}
	if !id.Valid(ref.Run) || !id.Valid(ref.ClaimID) {
		return claimLostRefused()
	}
	if !id.Valid(w.Batch) {
		return refused("bad_args", "a transcript's write names its batch")
	}
	batch, err := batchOf(w)
	if err != nil {
		return err
	}
	run, there, err := r.runBy(store.Eq("id", ref.Run))
	if err != nil || !there {
		return seamErr(cmpErr(err, claimLost()))
	}
	var tw TranscriptWrite
	if err := convert(w.Items, &tw.Items); err != nil {
		return refused("bad_args", "the items: %v", err)
	}
	if tw.Items == nil {
		tw.Items = RunItems{}
	}
	if w.Usage != nil {
		tw.Usage = &core.RunUsage{}
		if err := convert(w.Usage, tw.Usage); err != nil {
			return refused("bad_args", "the usage: %v", err)
		}
	}
	tw.Stage = w.Stage
	var plan json.RawMessage
	if w.Plan != nil {
		if plan, err = json.Marshal(w.Plan); err != nil {
			return err
		}
	}
	err = r.e.writeTranscript(r.ctx, run.WorkspaceID, Report{RunID: ref.Run, ClaimID: ref.ClaimID}, tw, transcriptHooks{
		fence: func(db store.DB) error { return r.h.Fenced(r.ctx, db) },
		held: func(db store.DB, run core.Run) error {
			if run.Fence != int64(ref.Fence) || run.Binding != r.h.Binding() {
				return claimLost()
			}
			if plan == nil || w.SessionGen != run.SessionGen {
				return nil
			}
			_, err := db.Update(r.ctx, "agent_sessions", map[string]any{"plan": plan}, store.Eq("id", run.SessionID),
				store.Eq("generation", run.Generation), store.Eq("session_state", core.SessionOK))
			return err
		},
		write: plan != nil && w.SessionGen == run.SessionGen,
		batch: batch,
	})
	return seamErr(err)
}

// batchOf is w's batch: its id, and a digest of all else it carries.
func batchOf(w seam.ItemsWrite) (core.TranscriptBatch, error) {
	b := core.TranscriptBatch{ID: w.Batch}
	w.Batch = ""
	raw, err := json.Marshal(w)
	if err != nil {
		return b, err
	}
	sum := sha256.Sum256(raw)
	b.Digest = hex.EncodeToString(sum[:])
	return b, nil
}

// convert is from as to, by their JSON.
func convert(from, to any) error {
	raw, err := json.Marshal(from)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, to)
}

// End ends the run as the runner says (3.3), once by its report id: as
// endRun does, and the run's tree (its head, ahead, behind, dirty) and
// its session's list and mark, as Items writes the list. Like every claim
// write it is held to the claim (ClaimHolds): one lapsed, or past the stop
// window, is a lost claim, not applied.
func (r *Runner) End(ref seam.ClaimRef, e seam.Ended) error {
	end := RunEnd{State: e.State, Reason: e.Reason, Final: e.Final, SessionState: e.SessionState, ResetsAt: e.ResetsAt, Model: e.Model,
		FilesMore: e.FilesMore}
	if e.Usage != nil {
		end.Usage = &core.RunUsage{}
		if err := convert(e.Usage, end.Usage); err != nil {
			return refused("bad_args", "the usage: %v", err)
		}
	}
	for _, f := range e.Files {
		end.Files = append(end.Files, core.RunFile{Project: f.Project, Path: f.Path, Added: f.Added, Removed: f.Removed})
	}
	if err := end.check(seamFailedReasons); err != nil {
		return seamErr(err)
	}
	args := map[string]any{"end": end, "tree": e.Tree, "plan": e.Plan, "mark": e.Mark}
	return r.onReport(ref, e.ID, "run.end", args, true, func(c *cx, run *core.Run) error {
		if !ClaimHolds(*run, c.at) {
			return claimLost()
		}
		var cutAt int64
		if end.Reason == core.RunInterrupted && r.stopping() {
			cutAt = c.at
		}
		if run.ReviewID != "" {
			// What it leaves of the tree is read before its verdict is taken:
			// the branch must be as it found it.
			if err := c.seenByReview(*run, e.Tree); err != nil {
				return err
			}
		}
		moved, err := c.leftMoved(*run, e.Tree, len(end.Files))
		if err != nil {
			return err
		}
		if err := c.endRun(*run, end, cutAt); err != nil {
			return err
		}
		if err := c.tx.Get(c.ctx, run, store.Eq("id", run.ID)); err != nil {
			return err
		}
		if e.Tree != nil && e.Tree.Head != "" && run.ReviewID == "" {
			var own core.RunSource
			if there, err := store.Find(c.ctx, c.tx, &own, store.Eq("run_id", run.ID), store.Eq("role", core.SourceOwn)); err != nil {
				return err
			} else if there && own.WorktreeID != "" {
				now := treeSeen(*e.Tree, c.at)
				now["run_head"], now["run_head_at"] = e.Tree.Head, c.at
				if _, err := c.setTree(own.WorktreeID, now); err != nil {
					return err
				}
			}
		}
		// Its task done: reviewed, or merged by itself (C19ai).
		if err := c.afterRun(*run, e.WorkedMS); err != nil {
			return err
		}
		if moved {
			if err := c.lineGoesOn(rootOf(*run), func(core.Run, Work) bool { return true }); err != nil {
				return err
			}
		}
		set := map[string]any{}
		if e.Plan != nil {
			plan, err := json.Marshal(e.Plan)
			if err != nil {
				return err
			}
			set["plan"] = json.RawMessage(plan)
		}
		if e.Mark != nil {
			mark, err := json.Marshal(e.Mark)
			if err != nil {
				return err
			}
			set["file_mark"] = string(mark)
		}
		if len(set) == 0 || e.SessionGen != run.SessionGen {
			return nil
		}
		_, err = c.tx.Update(c.ctx, "agent_sessions", set, store.Eq("id", run.SessionID),
			store.Eq("generation", run.Generation), store.Eq("session_state", core.SessionOK))
		return err
	})
}

// treeSeen are a worktree's columns for it seen as t at at.
func treeSeen(t wire.Tree, at int64) map[string]any {
	return map[string]any{"seen_head": t.Head, "ahead": max(t.Ahead, 0), "behind": max(t.Behind, 0), "dirty": max(t.Dirty, 0), "lines": t.Lines, "seen_at": at}
}

// seenByReview keeps what a reviewer's run saw of the tree as it ended.
// The head the change is merged at (run_head) stays the builder's.
func (c *cx) seenByReview(run core.Run, seen *wire.Tree) error {
	if seen == nil || seen.Head == "" {
		return nil
	}
	var rv core.Review
	if err := c.tx.Get(c.ctx, &rv, store.Eq("id", run.ReviewID)); err != nil {
		return err
	}
	_, err := c.setTree(rv.WorktreeID, map[string]any{"seen_head": seen.Head, "behind": max(seen.Behind, 0), "dirty": max(seen.Dirty, 0), "seen_at": c.at})
	return err
}

// ownTree reads tree for the claim run holds it by (its own run_sources
// row names it), refused otherwise; and the claim must not be given up.
func (c *cx) ownTree(run core.Run, treeID string) (core.Worktree, error) {
	var tree core.Worktree
	if run.ClaimEnd != "" {
		return tree, refused("given_up", "the claim was given up")
	}
	n, err := c.tx.Count(c.ctx, "run_sources", store.Eq("run_id", run.ID), store.Eq("claim_id", run.ClaimID), store.Eq("worktree_id", treeID))
	if err != nil {
		return tree, err
	}
	if n == 0 {
		return tree, refused("not_owner", "the tree is not this claim's")
	}
	there, err := store.Find(c.ctx, c.tx, &tree, store.Eq("id", treeID))
	if err != nil || !there {
		return tree, cmpErr(err, notFound("worktree", treeID))
	}
	return tree, nil
}

// WorktreeStep is the owning claim's write of its tree (3.3): none →
// making before git makes it, making → made after, made → made the setup
// alone.
func (r *Runner) WorktreeStep(ref seam.ClaimRef, tree string, from, to seam.Disk, facts seam.TreeFacts) error {
	return r.onClaim(ref, "worktree.step", func(c *cx, run *core.Run) error {
		w, err := c.ownTree(*run, tree)
		if err != nil {
			return err
		}
		set := map[string]any{}
		switch {
		case from == seam.DiskNone && to == seam.DiskMaking, from == seam.DiskMaking && to == seam.DiskMade:
			if facts.Branch != "" && facts.Branch != w.Branch {
				return refused("bad_args", "the tree's branch is %s, not %s", w.Branch, facts.Branch)
			}
			set["disk"] = string(to)
			if facts.BaseOID != "" {
				set["base_oid"] = facts.BaseOID
			}
			if to == seam.DiskMade && w.OpenedAt == 0 {
				set["opened_at"] = c.at
			}
		case from == seam.DiskMade && to == seam.DiskMade:
			switch facts.Setup {
			case core.SetupRunning, core.SetupDone, core.SetupFailed:
				set["setup"] = facts.Setup
			default:
				return refused("bad_args", "a setup is running, done or failed")
			}
		default:
			return refused("bad_args", "a claim's tree goes none to making to made")
		}
		n, err := c.setTree(tree, set, store.Eq("disk", string(from)), store.Eq("end_state", ""), store.Eq("binding", r.h.Binding()))
		if err == nil && n == 0 {
			return refused("stale", "the tree is not %s", from)
		}
		return err
	})
}

// BranchTaken gives a tree a new branch name when git has its name
// already (3.3, 5.2): from none or making, back to none, the same id.
func (r *Runner) BranchTaken(ref seam.ClaimRef, tree, name string) (string, error) {
	var branch string
	err := r.onClaim(ref, "worktree.branch", func(c *cx, run *core.Run) error {
		w, err := c.ownTree(*run, tree)
		if err != nil {
			return err
		}
		switch {
		case w.EndState != "" || w.Binding != r.h.Binding() || w.Disk != core.DiskNone && w.Disk != core.DiskMaking:
			return refused("stale", "the tree is not being made")
		case w.Branch != name:
			branch = w.Branch // given already
			return nil
		}
		t, err := c.work(run.ThreadID)
		if err != nil {
			return err
		}
		for {
			var b [6]byte
			if _, err := rand.Read(b[:]); err != nil {
				return err
			}
			branch = "quadit/" + t.Key + "-" + hex.EncodeToString(b[:])
			n, err := c.tx.Count(c.ctx, "worktrees", store.Eq("source_id", w.SourceID), store.Eq("branch", branch))
			if err != nil {
				return err
			}
			if n == 0 {
				break
			}
		}
		if _, err := c.setTree(tree, map[string]any{"branch": branch, "disk": core.DiskNone}, store.Eq("branch", name)); err != nil {
			return err
		}
		if run.Place != nil {
			p := newPatch()
			pl := *run.Place
			pl.Branch = branch
			p.put("place", run.Place, &pl)
			_, err := c.move(run, []string{run.State}, p)
			return err
		}
		return nil
	})
	return branch, err
}

// Observed writes a tree's facts by the fixed function (3.6): made; none
// or gone when all is proven absent (a live tree once made then ends
// lost); else unknown. A row of another binding is refused, as is one
// owned by a claim or operation but owner, or one changed since version
// (stale). A lost tree is final.
func (r *Runner) Observed(fence seam.Fence, tree string, version int64, facts seam.WorktreeFacts, owner string) (seam.Disk, error) {
	if err := r.fenced(fence); err != nil {
		return "", err
	}
	if !id.Valid(tree) {
		return "", refused("bad_args", "not a tree")
	}
	var w core.Worktree
	if there, err := store.Find(r.ctx, r.e.st.In(""), &w, store.Eq("id", tree)); err != nil || !there {
		return "", seamErr(cmpErr(err, notFound("worktree", tree)))
	}
	var disk seam.Disk
	err := r.write(w.WorkspaceID, "worktree.observed", func(c *cx) error {
		var w core.Worktree
		if err := c.tx.Get(c.ctx, &w, store.Eq("id", tree)); err != nil {
			return err
		}
		switch {
		case w.Binding != r.h.Binding():
			return refused(core.WaitsTreeForeign, "the tree is of another binding")
		case w.EndState == core.TreeLost:
			return refused(core.WaitsTreeLost, "the tree was lost")
		case w.UpdatedSeq != version:
			return refused("stale", "the tree changed since its facts were read")
		}
		if owned, err := c.treeOwnedBy(w, owner); err != nil {
			return err
		} else if owned {
			return refused(core.WaitsTreeBusy, "a claim or an operation owns the tree")
		}
		disk = diskOf(facts, w)
		set := map[string]any{"disk": string(disk)}
		switch {
		case disk == seam.DiskMade && w.OpenedAt == 0:
			set["opened_at"] = c.at
		case disk == seam.DiskGone && w.Live() && w.OpenedAt != 0:
			set["end_state"], set["ended_at"], set["end_words"] = core.TreeLost, c.at, cmp.Or(facts.Why, "its folder, registration and branch are gone")
		}
		_, err := c.setTree(tree, set, store.Eq("updated_seq", version))
		return err
	})
	return disk, seamErr(err)
}

// treeOwnedBy says whether a claim or an operation other than owner owns
// the tree: an unreaped claim whose run_sources name it, or an open
// operation on it.
func (c *cx) treeOwnedBy(w core.Worktree, owner string) (bool, error) {
	var rows []core.RunSource
	if err := c.tx.List(c.ctx, &rows, store.Where(store.Eq("worktree_id", w.ID))); err != nil {
		return false, err
	}
	var runs []string
	for _, s := range rows {
		if s.ClaimID != owner {
			runs = append(runs, s.RunID)
		}
	}
	held, err := store.ListIn[core.RunHead](c.ctx, c.tx, "id", runs, store.NotNull("claimed_at"), store.Null("reaped_at"))
	if err != nil || len(held) > 0 {
		return len(held) > 0, err
	}
	conds := []store.Cond{store.Eq("worktree_id", w.ID), store.In("state", core.OpenOpStates)}
	if id.Valid(owner) {
		conds = append(conds, store.Ne("id", owner))
	}
	n, err := c.tx.Count(c.ctx, "operations", conds...)
	return n > 0, err
}

// diskOf is Observed's fixed function (runner note 5.1).
func diskOf(f seam.WorktreeFacts, w core.Worktree) seam.Disk {
	switch {
	case f.Places != rplace.Present:
		return seam.DiskUnknown
	case f.Folder == rplace.Present && f.Removed == rplace.Absent && f.AdminDir == rplace.Present && f.Registration == rplace.Present &&
		f.Branch == rplace.Present && f.HeadOnBranch == rplace.Present && !f.Symbolic:
		return seam.DiskMade
	case f.Folder == rplace.Absent && f.Removed == rplace.Absent && f.AdminDir == rplace.Absent && f.Registration == rplace.Absent &&
		f.Branch == rplace.Absent:
		if w.Disk == core.DiskMaking || w.OpenedAt == 0 {
			return seam.DiskNone
		}
		return seam.DiskGone
	}
	return seam.DiskUnknown
}
