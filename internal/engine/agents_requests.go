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
	return seamErr(r.h.Install(r.ctx, func(db store.DB) error { return r.answered(db, q, a.State, a.Reason, a.Body) }))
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
	if q.Kind == core.RequestSourceSet && (!there || s.Path != args.Path) {
		if taken, err := c.tx.Install().PathTaken(c.ctx, args.Path); err != nil || taken {
			if err != nil {
				return err
			}
			return r.answered(c.tx, q, seam.AnswerRefused, "path_taken", nil)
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
			"end_words": "abandoned with the change of its project's source", "updated_seq": c.tx.NextSeq()}
		if w.Disk == core.DiskMaking {
			set["disk"] = core.DiskUnknown
		}
		if _, err := c.tx.Update(c.ctx, "worktrees", set, store.Eq("id", t), store.Eq("end_state", "")); err != nil {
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
	}
	if q.Kind != core.RequestSourceClear {
		seq := c.tx.NextSeq()
		n := core.ProjectSource{ID: id.New(), WorkspaceID: c.ws, ProjectID: args.Project, Path: args.Path, Mode: args.Mode, Rev: 1,
			State: core.SourceUnchecked, AskedSeq: 1, SetBy: q.AskedBy, SetAt: c.at, UpdatedSeq: seq}
		if args.Mode == core.FolderWorktree {
			// No base asked: the branch the folder is on, as the holder
			// found it (the default branch), else main.
			var facts seam.SourceFacts
			_ = json.Unmarshal(a.Body, &facts)
			args.Base = cmp.Or(args.Base, facts.HeadBranch, "main")
			n.Base, n.MergePolicy, n.PushPolicy = args.Base, cmp.Or(args.Merge, core.MergeAsk), cmp.Or(args.Push, core.PushNever)
		}
		if err := c.tx.Insert(c.ctx, n); err != nil {
			return alreadyInUse(err, "source path", args.Path)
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
		ref.Observation, ref.Path, ref.Mode, ref.Base, ref.AskedSeq = obs, s.Path, s.Mode, s.Base, s.AskedSeq
		return nil
	})
	return ref, seamErr(err)
}

// SourceChecked writes a check's facts (3.5): dropped as stale unless the
// row is live and no later observation was written; a pin that differs
// is changed, never written over; an overlap with another live source is
// a conflict for the one that yields.
func (r *Runner) SourceChecked(ref seam.SourceRef, f seam.SourceFacts) error {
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
			others, err := c.tx.Install().SourceOverlap(c.ctx, canonical, f.CommonID, s.ID)
			if err != nil {
				return err
			}
			if other, yields := yieldsTo(s, others); yields {
				state, set["conflict_with"], set["state_words"] = core.SourceConflict, other, "another project's source is in this folder, or holds it, or is inside it"
			}
		}
		set["state"] = state
		if state == core.SourceReady || !pinned {
			set["canonical"], set["common_dir"], set["common_id"], set["base_ref"] = canonical, f.Common, f.CommonID, f.BaseRef
		}
		if state == core.SourceReady && !pinned {
			set["identity"] = f.FolderID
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
