// The holder's side of the requests (design note v3.2, 2.1, 3.5, 3.11):
// Take, Answer, and a source's check (SourceBegin, SourceChecked).

package engine

import (
	"cmp"
	"encoding/json"
	"path/filepath"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

// Take takes an open request of this binding under the hold's fence.
func (r *Runner) Take(fence seam.Fence, request string) error {
	if err := r.fenced(fence); err != nil {
		return err
	}
	return seamErr(r.h.Install(r.ctx, func(db store.DB) error {
		took, err := db.Install().TakeRequest(r.ctx, request, r.h.Binding(), r.h.Fence(), r.now())
		if err == nil && !took {
			return refused("not_open", "the request is answered, or not this binding's")
		}
		return err
	}))
}

// Answer answers a request taken under this fence. A source_* request
// done is completed in its workspace's write (3.5); refused in_use, it
// says the counts of the rows, or elsewhere when no row explains it.
func (r *Runner) Answer(fence seam.Fence, request string, a seam.Answer) error {
	return r.woke(r.answer(fence, request, a)) // a source set, a quarantine cleared: a grant may follow
}

func (r *Runner) answer(fence seam.Fence, request string, a seam.Answer) error {
	if err := r.fenced(fence); err != nil {
		return err
	}
	if a.State != seam.AnswerDone && a.State != seam.AnswerRefused {
		return refused("bad_args", "an answer is done or refused")
	}
	q, there, err := r.e.st.Install().Request(r.ctx, request)
	if err != nil || !there {
		return seamErr(cmpErr(err, notFound("request", request)))
	}
	switch q.Kind {
	case core.RequestSourceSet, core.RequestSourceClear, core.RequestSourceRepin:
		return seamErr(r.write(q.WorkspaceID, "request.answer", func(c *cx) error { return r.answerSource(c, q, a) }))
	case core.RequestOpClose:
		return seamErr(r.write(q.WorkspaceID, "request.answer", func(c *cx) error { return r.answerOpClose(c, q, a) }))
	}
	return seamErr(r.h.Install(r.ctx, func(db store.DB) error {
		state, reason, body, err := r.answerBody(db, q, a)
		if err != nil {
			return err
		}
		if err := r.answered(db, q, state, reason, body); err != nil {
			return err
		}
		if q.Kind != core.RequestQuarantineClear || state != seam.AnswerDone {
			return nil
		}
		// Both proofs held (H7): the quarantine closes cleared, by its
		// asker, in the answer's own write (H20).
		var args seam.QuarantineArgs
		if err := json.Unmarshal(q.Args, &args); err != nil {
			return err
		}
		return db.Install().Unquarantine(r.ctx, q.Binding, args.Record, core.QuarantineCleared, q.AskedBy, r.now())
	}))
}

// LeftoverFolder is a leftovers answer's folder: under the agents' data,
// named by no row.
type LeftoverFolder struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
}

// answerBody is an install request's answer as it is kept: a done body
// read as its kind's (one that cannot be read is refused bad_args); a
// leftovers list kept to the folders no row names; a refusal's body as
// the holder gave it, a still_held one read as such.
func (r *Runner) answerBody(db store.DB, q core.HostRequest, a seam.Answer) (state, reason string, body []byte, err error) {
	bad := func() (string, string, []byte, error) { return seam.AnswerRefused, seam.AnswerBadArgs, nil, nil }
	if a.State == seam.AnswerRefused {
		// A still_held answer keeps what remains, read as such; any other
		// refusal keeps no body.
		var held seam.StillHeld
		if a.Reason != seam.AnswerStillHeld || !readsAs(a.Body, &held) {
			return a.State, a.Reason, nil, nil
		}
		body, err := json.Marshal(held)
		return a.State, a.Reason, body, err
	}
	switch q.Kind {
	case core.RequestTreeInspect:
		var seen seam.TreeSeen
		if !readsAs(a.Body, &seen) {
			return bad()
		}
		body, err := json.Marshal(seen)
		return a.State, "", body, err
	case core.RequestSignIn:
		var in seam.SignInDone
		if !readsAs(a.Body, &in) {
			return bad()
		}
		body, err := json.Marshal(in)
		return a.State, "", body, err
	case core.RequestLeftovers:
		var left seam.Leftovers
		if !readsAs(a.Body, &left) {
			return bad()
		}
		folders, err := r.unnamed(db, left.Entries)
		if err != nil {
			return "", "", nil, err
		}
		body, err := json.Marshal(map[string]any{"folders": folders})
		return a.State, "", body, err
	}
	return a.State, "", []byte("{}"), nil
}

// readsAs says body reads as v: a JSON object of its fields.
func readsAs(body json.RawMessage, v any) bool {
	return len(body) > 0 && body[0] == '{' && json.Unmarshal(body, v) == nil
}

// unnamed are the leftovers no row names: a folder of work/ or removed/
// named by no worktree's id, one of chats/ by no chat's thread.
func (r *Runner) unnamed(db store.DB, entries []seam.Leftover) ([]LeftoverFolder, error) {
	out := []LeftoverFolder{}
	for _, e := range entries {
		name, under := filepath.Base(e.Path), filepath.Base(filepath.Dir(e.Path))
		named := false
		if id.Valid(name) {
			var n int
			var err error
			switch under {
			case "work", "removed":
				n, err = db.Count(r.ctx, "worktrees", store.Eq("id", name))
			case "chats":
				n, err = db.Count(r.ctx, "chats", store.Eq("thread_id", core.ThreadID(name)))
			case "clones":
				n, err = db.Count(r.ctx, "project_sources", store.Null("retired_at"), store.Eq("id", name))
				if err == nil && n == 0 {
					n, err = db.Count(r.ctx, "project_sources", store.Null("retired_at"), store.Eq("path", e.Path))
				}
				if err == nil && n == 0 {
					n, err = db.Count(r.ctx, "worktrees", store.Eq("source_id", name), store.Ne("disk", core.DiskGone))
				}
			}
			if err != nil {
				return nil, err
			}
			named = n > 0
		}
		if !named {
			out = append(out, LeftoverFolder{Path: e.Path, Size: e.Size, Modified: e.MTime})
		}
	}
	return out, nil
}

// answered writes the answer, refused when the request is not open and
// taken under this fence.
func (r *Runner) answered(db store.DB, q core.HostRequest, state, reason string, body []byte) error {
	if state == seam.AnswerDone && len(body) == 0 {
		body = []byte("{}")
	}
	ok, err := db.Install().AnswerRequest(r.ctx, q.ID, r.h.Fence(), state, reason, body, r.now())
	if err == nil && !ok {
		return refused("not_open", "the request is not open, or not taken under this fence")
	}
	return err
}

// answerSource completes a source_* request in its workspace's write
// (3.5): the request still taken by this fence, the source still the one
// expected, nothing using it; then the listed trees abandoned, the old
// incarnation retired, the new one inserted unchecked, the sessions of
// the old place given up, the request done.
func (r *Runner) answerSource(c *cx, q core.HostRequest, a seam.Answer) error {
	var args SourceRequestArgs
	if err := json.Unmarshal(q.Args, &args); err != nil {
		return r.answered(c.tx, q, seam.AnswerRefused, seam.AnswerBadArgs, nil)
	}
	s, there, err := c.sourceOf(args.Project)
	if err != nil {
		return err
	}
	var trees []string
	if there {
		if trees, err = c.liveTrees(s.ID); err != nil {
			return err
		}
	}
	if a.State == seam.AnswerRefused {
		if a.Reason != seam.AnswerInUse || !there {
			return r.answered(c.tx, q, a.State, a.Reason, a.Body)
		}
		use, err := c.tx.Install().InUse(c.ctx, r.h.Binding(), s.ID, trees)
		if err != nil {
			return err
		}
		if !use.Busy() {
			use.Elsewhere = 1
		}
		body, _ := json.Marshal(use)
		return r.answered(c.tx, q, a.State, a.Reason, body)
	}
	if c.expected(args.Expect, s, there) != nil || there && !sameSet(trees, args.Abandon) {
		return r.answered(c.tx, q, seam.AnswerRefused, CodeSourceChanged, nil)
	}
	if there {
		use, err := c.tx.Install().InUse(c.ctx, r.h.Binding(), s.ID, trees)
		if err != nil {
			return err
		}
		if use.Busy() {
			body, _ := json.Marshal(use)
			return r.answered(c.tx, q, seam.AnswerRefused, seam.AnswerInUse, body)
		}
	}
	isGitNew := cmp.Or(args.Kind, core.SourceKindLocal) == core.SourceKindGit
	var facts seam.SourceFacts
	if len(a.Body) > 0 {
		_ = json.Unmarshal(a.Body, &facts)
	}
	newPath := args.Path
	if q.Kind == core.RequestSourceSet && isGitNew {
		if !id.Valid(args.NewSourceID) || facts.Toplevel == "" {
			return r.answered(c.tx, q, seam.AnswerRefused, seam.AnswerBadArgs, nil)
		}
		newPath = facts.Toplevel
	}
	if there && s.Kind == core.SourceKindGit {
		if n, err := c.unpushedMerges(s.ID); err != nil {
			return err
		} else if n > 0 {
			return r.answered(c.tx, q, seam.AnswerRefused, CodeUnpushedWork, nil)
		}
	}
	if q.Kind == core.RequestSourceSet && isGitNew && args.SecretID != "" {
		var sec core.Secret
		ok, err := store.Find(c.ctx, c.tx, &sec, store.Eq("id", args.SecretID), store.Live)
		if err != nil {
			return err
		}
		if !ok {
			return r.answered(c.tx, q, seam.AnswerRefused, "not_found", nil)
		}
		if !secretHostAllowed(sec, args.URL) {
			return r.answered(c.tx, q, seam.AnswerRefused, "not_allowed", nil)
		}
	}
	if q.Kind == core.RequestSourceSet && (!there || s.Path != newPath) {
		if taken, err := c.tx.Install().PathTaken(c.ctx, newPath); err != nil || taken {
			if err != nil {
				return err
			}
			return r.answered(c.tx, q, seam.AnswerRefused, "path_taken", nil)
		}
	}
	// Canonical folder check (C19am): for a caller who is not an install
	// admin, both the asked path and the holder's canonical path must lie
	// inside the workspace's roots (catches symlinks out and roots removed
	// while the request waited). Server-managed git clones live inside
	// <data>/agents/clones and do not require workspace roots.
	installAdmin := args.ByInstallAdmin && q.AskedBy != ""
	if installAdmin {
		ok, err := IsInstallAdmin(c.ctx, c.tx, q.AskedBy)
		if err != nil {
			return err
		}
		installAdmin = ok
	}
	if !installAdmin {
		var wa core.WorkspaceAgents
		if _, err := store.Find(c.ctx, c.tx, &wa); err != nil {
			return err
		}
		outside := false
		if !isGitNew && q.Kind != core.RequestSourceClear {
			outside = !core.PathInRoots(newPath, wa.Roots)
		}
		if !outside && there && s.Kind != core.SourceKindGit {
			if !core.PathInRoots(s.Path, wa.Roots) || (s.Canonical != "" && !core.CanonicalInRoots(s.Canonical, wa.Roots)) {
				outside = true
			}
		}
		if !outside && !isGitNew && (q.Kind == core.RequestSourceSet || q.Kind == core.RequestSourceRepin) {
			if len(facts.Path) > 0 {
				if canon := filepath.Join(facts.Path...); !core.CanonicalInRoots(canon, wa.Roots) {
					outside = true
				}
			}
		}
		if outside {
			return r.answered(c.tx, q, seam.AnswerRefused, CodeOutsideRoots, nil)
		}
	}
	if q.AskedBy != "" {
		if err := c.as(q.AskedBy); err != nil {
			return err
		}
	}
	for _, t := range trees {
		var w core.Worktree
		if err := c.tx.Get(c.ctx, &w, store.Eq("id", t)); err != nil {
			return err
		}
		set := map[string]any{"end_state": core.TreeAbandoned, "ended_at": c.at, "ended_by": nullable(q.AskedBy),
			"end_words": "abandoned with the change of its project's source"}
		if w.Disk == core.DiskMaking {
			set["disk"] = core.DiskUnknown
		}
		if _, err := c.setTree(t, set, store.Eq("end_state", "")); err != nil {
			return err
		}
	}
	if there {
		why := map[string]string{core.RequestSourceSet: core.SourceMoved, core.RequestSourceClear: core.SourceCleared,
			core.RequestSourceRepin: core.SourceRepinned}[q.Kind]
		if err := c.sourceUpdated(s, map[string]any{"retired_at": c.at, "retired_by": nullable(q.AskedBy), "retired_why": why}); err != nil {
			return err
		}
		folders := []string{"source:" + s.ID}
		for _, t := range trees {
			folders = append(folders, "tree:"+t)
		}
		if err := c.giveUpSession(store.In("folder", folders)); err != nil {
			return err
		}
		if _, err := c.tx.Delete(c.ctx, "parked_sessions", store.In("folder", folders)); err != nil {
			return err
		}
	}
	if q.Kind != core.RequestSourceClear {
		askID := ""
		if q.Kind == core.RequestSourceSet && isGitNew {
			askID = args.NewSourceID
		}
		sid, err := c.claimID("id", "project_source", askID)
		if err != nil {
			return err
		}
		seq := c.tx.NextSeq()
		newKind := core.SourceKindLocal
		if isGitNew {
			newKind = core.SourceKindGit
		}
		n := core.ProjectSource{ID: sid, WorkspaceID: c.ws, ProjectID: args.Project, Kind: newKind, Path: newPath, Mode: args.Mode, Rev: 1,
			State: core.SourceUnchecked, AskedSeq: 1, SetBy: q.AskedBy, SetByInstallAdmin: installAdmin, SetAt: c.at, UpdatedSeq: seq}
		if args.Mode == core.FolderWorktree {
			// No base asked: the default branch the holder's check found
			// (origin's, else the checkout's branch, else main).
			args.Base = cmp.Or(args.Base, facts.DefaultBranch, facts.HeadBranch, "main")
			push := cmp.Or(args.Push, core.PushAfterMerge)
			if isGitNew {
				push = core.PushAfterMerge
			}
			n.Base, n.MergePolicy, n.PushPolicy = args.Base, cmp.Or(args.Merge, core.MergeAuto), push
		}
		if err := c.tx.Insert(c.ctx, n); err != nil {
			return alreadyInUse(err, "source path", newPath)
		}
		if isGitNew {
			urlStr, secretID, subfolder := args.URL, args.SecretID, args.Subfolder
			if q.Kind == core.RequestSourceRepin && there {
				var oldGit core.SourceGit
				if ok, err := store.Find(c.ctx, c.tx, &oldGit, store.Eq("source_id", s.ID)); err != nil {
					return err
				} else if ok {
					urlStr, secretID, subfolder = oldGit.URL, oldGit.SecretID, oldGit.Subfolder
				}
			}
			sg := core.SourceGit{SourceID: sid, WorkspaceID: c.ws, URL: urlStr, SecretID: secretID, Subfolder: subfolder}
			if err := c.tx.Insert(c.ctx, sg); err != nil {
				return err
			}
		}
		if err := c.sourceEvent(seq, "project_source.created", n); err != nil {
			return err
		}
	}
	return r.answered(c.tx, q, seam.AnswerDone, "", a.Body)
}

// SourceBegin begins a check of a live source (3.5): its observation
// number, and the place recorded.
func (r *Runner) SourceBegin(fence seam.Fence, source string) (seam.SourceRef, error) {
	if err := r.fenced(fence); err != nil {
		return seam.SourceRef{}, err
	}
	var s core.ProjectSource
	if !id.Valid(source) {
		return seam.SourceRef{}, refused("bad_args", "not a source")
	}
	if there, err := store.Find(r.ctx, r.e.st.In(""), &s, store.Eq("id", source)); err != nil || !there {
		return seam.SourceRef{}, seamErr(cmpErr(err, notFound("source", source)))
	}
	ref := seam.SourceRef{Fence: fence, Source: source}
	err := r.write(s.WorkspaceID, "source.check", func(c *cx) error {
		if err := c.tx.Get(c.ctx, &s, store.Eq("id", source)); err != nil {
			return err
		}
		if s.RetiredAt != 0 {
			return refused("retired", "the source was retired")
		}
		obs := s.ObsSeq + 1
		if _, err := c.tx.Update(c.ctx, "project_sources", map[string]any{"obs_seq": obs}, store.Eq("id", source)); err != nil {
			return err
		}
		ref.Observation, ref.Kind, ref.Path, ref.Mode, ref.Base, ref.AskedSeq = obs, cmp.Or(s.Kind, core.SourceKindLocal), s.Path, s.Mode, s.Base, s.AskedSeq
		return nil
	})
	return ref, seamErr(err)
}

// SourceChecked writes a check's facts (3.5): dropped as stale unless the
// row is live and no later observation was written; a pin that differs
// is changed, never written over; an overlap with another live source is
// a conflict for the one that yields.
func (r *Runner) SourceChecked(ref seam.SourceRef, f seam.SourceFacts) error {
	return r.woke(r.sourceChecked(ref, f)) // a source ready: a grant may follow
}

func (r *Runner) sourceChecked(ref seam.SourceRef, f seam.SourceFacts) error {
	if err := r.fenced(ref.Fence); err != nil {
		return err
	}
	var s core.ProjectSource
	if !id.Valid(ref.Source) {
		return refused("bad_args", "not a source")
	}
	if there, err := store.Find(r.ctx, r.e.st.In(""), &s, store.Eq("id", ref.Source)); err != nil || !there {
		return seamErr(cmpErr(err, notFound("source", ref.Source)))
	}
	return seamErr(r.write(s.WorkspaceID, "source.checked", func(c *cx) error {
		if err := c.tx.Get(c.ctx, &s, store.Eq("id", ref.Source)); err != nil {
			return err
		}
		if s.RetiredAt != 0 || s.SeenSeq >= ref.Observation || s.Path != ref.Path || s.Mode != ref.Mode || ref.AskedSeq > s.AskedSeq {
			return nil // stale: dropped
		}
		// The check is written in the name of the person who set the
		// source.
		if err := c.as(s.SetBy); err != nil {
			return err
		}
		set := map[string]any{"seen_seq": ref.Observation, "answered_seq": max(s.AnsweredSeq, ref.AskedSeq), "checked_at": c.at, "checked_binding": r.h.Binding(),
			"state_words": f.Words, "conflict_with": nil}
		canonical := ""
		if len(f.Path) > 0 {
			canonical = filepath.Join(f.Path...)
		}
		state := cmp.Or(f.State, core.SourceUnknown)
		pinned := s.Identity != "" || s.CommonID != ""
		switch {
		case state != core.SourceReady:
		case s.Identity != "" && f.FolderID != s.Identity, s.CommonID != "" && f.CommonID != s.CommonID:
			state, set["state_words"] = core.SourceChanged, "the folder or its repository is not the one first found here: re-pin it, or set another"
		default:
			// An unpinned local source set by a non-install-admin whose canonical
			// path leaves the workspace's roots (e.g. a symlink created after
			// an initially-missing set) must not become ready.
			if !pinned && canonical != "" && s.Kind != core.SourceKindGit {
				byAdmin := s.SetByInstallAdmin
				if byAdmin {
					var err error
					if byAdmin, err = IsInstallAdmin(c.ctx, c.tx, s.SetBy); err != nil {
						return err
					}
				}
				if !byAdmin {
					var wa core.WorkspaceAgents
					if _, err := store.Find(c.ctx, c.tx, &wa); err != nil {
						return err
					}
					if !core.CanonicalInRoots(canonical, wa.Roots) {
						state, set["state_words"] = core.SourceUnreadable, "the folder's real path leaves the folders this workspace may use"
					}
				}
			}
			if state == core.SourceReady {
				others, err := c.tx.Install().SourceOverlap(c.ctx, canonical, f.CommonID, s.ID)
				if err != nil {
					return err
				}
				if other, yields := yieldsTo(s, others); yields {
					state, set["conflict_with"], set["state_words"] = core.SourceConflict, other, "another project's source is in this folder, or holds it, or is inside it"
				}
			}
		}
		mi := ""
		if state == core.SourceReady && s.Mode == core.FolderWorktree && (f.MergeIdentity == "repository" || f.MergeIdentity == "quadit") {
			mi = f.MergeIdentity
		}
		set["merge_identity"] = mi
		set["state"] = state
		if state == core.SourceReady || !pinned {
			set["canonical"], set["common_dir"], set["base_ref"] = canonical, f.Common, f.BaseRef
		}
		// The folder and its repository are pinned together, by the first
		// ready check alone (the CHECK: no repository without a folder).
		if state == core.SourceReady && !pinned {
			set["identity"], set["common_id"] = f.FolderID, f.CommonID
		}
		if state == core.SourceChanged {
			delete(set, "canonical")
		}
		return c.sourceUpdated(s, set)
	}))
}

// yieldsTo says whether s yields to one of the overlapping sources
// (3.5): a source already ready keeps it; then the earlier set_at, then
// the id.
func yieldsTo(s core.ProjectSource, others []core.ProjectSource) (string, bool) {
	if s.State == core.SourceReady {
		return "", false
	}
	for _, o := range others {
		if o.ID == s.ID || o.RetiredAt != 0 {
			continue
		}
		if o.State == core.SourceReady || o.SetAt < s.SetAt || o.SetAt == s.SetAt && o.ID < s.ID {
			return o.ID, true
		}
	}
	return "", false
}
