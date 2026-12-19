package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// source is the project's live source.
func (sw *seamWorld) source(key string) (core.ProjectSource, bool) {
	sw.t.Helper()
	var s core.ProjectSource
	there, err := store.Find(sw.ctx(), sw.db(), &s, store.Eq("project_id", sw.projectID(key)), store.Null("retired_at"))
	sw.ok("source", err)
	return s, there
}

// serve takes and answers the project's open source request as the
// holder does, done with no facts.
func (sw *seamWorld) serve(requestID string, a seam.Answer) {
	sw.t.Helper()
	sw.ok("take", sw.r.Take(sw.fence(), requestID))
	sw.ok("answer", sw.r.Answer(sw.fence(), requestID, a))
}

func (sw *seamWorld) asAdmin(typ string, args M) *engine.Result {
	sw.t.Helper()
	res, err := sw.e.Apply(sw.ctx(), sw.ws.ID, engine.Actor{UserID: sw.owner.ID, InstallAdmin: true}, engine.Change{
		ID: id.New(), Type: typ, Args: jsonArgs(args),
	})
	sw.ok(typ, err)
	return res
}

func (sw *seamWorld) asAdminRefused(code, typ string, args M) *engine.Error {
	sw.t.Helper()
	_, err := sw.e.Apply(sw.ctx(), sw.ws.ID, engine.Actor{UserID: sw.owner.ID, InstallAdmin: true}, engine.Change{
		ID: id.New(), Type: typ, Args: jsonArgs(args),
	})
	var e *engine.Error
	if !errors.As(err, &e) || e.Code != code {
		sw.t.Fatalf("%s: want %s, got %v", typ, code, err)
	}
	return e
}

// TestASourceIsSetThroughTheHolder: a project with no source is set by a
// request the holder answers; the new source is unchecked until its
// check, then ready; a policy change is written at once; a write against
// an older rev is refused source_changed; a move with a live tree must
// abandon it, and is refused in_use while a claim holds the source.
func TestASourceIsSetThroughTheHolder(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st)
		sw.k.pass(engine.HoldQuiet + time.Second)
		res := sw.asAdmin("project.source.set", M{"project": "SVA", "expect": nil, "path": testdb.OSPath("/src/sva"), "mode": "worktree"})
		if res.Key != "request" {
			t.Fatalf("a change of place: %+v", res)
		}
		if _, there := sw.source("SVA"); there {
			t.Fatal("the source was set before the holder answered")
		}
		sw.asAdminRefused(engine.CodeSourceChanging, "project.source.set", M{"project": "SVA", "expect": nil, "path": testdb.OSPath("/src/other"), "mode": "in_place"})
		work := sw.pending()
		if len(work.Requests) != 1 || work.Requests[0].ID != res.Ref || work.Requests[0].Kind != core.RequestSourceSet {
			t.Fatalf("pending requests: %+v", work.Requests)
		}
		// No base named: the check's default branch (origin's), not the
		// branch the checkout is on.
		sw.serve(res.Ref, seam.Answer{State: seam.AnswerDone, Body: json.RawMessage(`{"state":"ready","head_branch":"feature","default_branch":"trunk"}`)})
		s, there := sw.source("SVA")
		if !there || s.Path != testdb.OSPath("/src/sva") || s.State != core.SourceUnchecked || s.AskedSeq != 1 || s.Base != "trunk" ||
			s.MergePolicy != core.MergeAuto || s.PushPolicy != core.PushAfterMerge { // the defaults
			t.Fatalf("the new source: %+v", s)
		}
		if v := engine.ViewSource(s, sw.h.Binding(), false); !v.Checking {
			t.Fatalf("checking: %+v", v)
		}
		q, _, err := sw.e.HostRequest(sw.ctx(), res.Ref)
		if err != nil || q.State != core.RequestDone {
			t.Fatalf("the request: %+v %v", q, err)
		}

		// The check.
		ref, err := sw.r.SourceBegin(sw.fence(), s.ID)
		sw.ok("source begin", err)
		sw.ok("checked", sw.r.SourceChecked(ref, seam.SourceFacts{Path: testdb.OSPathParts("/src/sva"), FolderID: "1:2", Common: "/src/sva/.git",
			CommonID: "1:3", BaseRef: "refs/heads/main", State: core.SourceReady}))
		s, _ = sw.source("SVA")
		if s.State != core.SourceReady || s.Identity != "1:2" || s.Canonical != testdb.OSPath("/src/sva") || s.CheckedBinding != sw.h.Binding() ||
			engine.ViewSource(s, sw.h.Binding(), false).Checking {
			t.Fatalf("checked: %+v", s)
		}
		sw.ok("stale", sw.r.SourceChecked(ref, seam.SourceFacts{State: core.SourceMissing}))
		if s2, _ := sw.source("SVA"); s2.State != core.SourceReady {
			t.Fatalf("stale facts were written: %s", s2.State)
		}
		// Another folder at the same pins: changed, the pin kept.
		ref, err = sw.r.SourceBegin(sw.fence(), s.ID)
		sw.ok("source begin", err)
		sw.ok("checked", sw.r.SourceChecked(ref, seam.SourceFacts{Path: testdb.OSPathParts("/src/sva"), FolderID: "9:9", CommonID: "1:3",
			State: core.SourceReady}))
		if s2, _ := sw.source("SVA"); s2.State != core.SourceChanged || s2.Identity != "1:2" {
			t.Fatalf("a changed folder: %+v", s2)
		}
		// A check asked while one runs is still to come once it answers.
		ref, err = sw.r.SourceBegin(sw.fence(), s.ID)
		sw.ok("source begin", err)
		sw.do(sw.owner.ID, "project.source.check", M{"project": "SVA", "expect": M{"id": s.ID, "rev": s.Rev}})
		sw.ok("checked", sw.r.SourceChecked(ref, seam.SourceFacts{Path: testdb.OSPathParts("/src/sva"), FolderID: "1:2", Common: "/src/sva/.git",
			CommonID: "1:3", BaseRef: "refs/heads/main", State: core.SourceReady}))
		if s2, _ := sw.source("SVA"); !engine.ViewSource(s2, sw.h.Binding(), false).Checking || s2.AnsweredSeq != ref.AskedSeq {
			t.Fatalf("a check asked meanwhile: %+v", s2)
		}
		sw.install("project_sources", map[string]any{"state": core.SourceReady}, store.Eq("id", s.ID))
		s, _ = sw.source("SVA")

		// Policy only: at once.
		res = sw.do(sw.owner.ID, "project.source.set", M{"project": "SVA", "expect": M{"id": s.ID, "rev": s.Rev}, "path": testdb.OSPath("/src/sva"),
			"mode": "worktree", "merge": "ask"})
		if res.Key != "source" {
			t.Fatalf("a change of policy: %+v", res)
		}
		e := sw.refused(engine.CodeSourceChanged, sw.owner.ID, "project.source.set", M{"project": "SVA", "expect": M{"id": s.ID, "rev": s.Rev},
			"path": testdb.OSPath("/src/sva"), "mode": "worktree", "merge": "auto"})
		if e.Current == nil {
			t.Fatal("source_changed says no current source")
		}
		s, _ = sw.source("SVA")
		if s.Rev != 2 || s.MergePolicy != core.MergeAsk || s.PushPolicy != core.PushAfterMerge || s.State != core.SourceReady { // push kept
			t.Fatalf("after the policy: %+v", s)
		}

		// A granted claim holds the source and its tree.
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		g := sw.grant()
		move := M{"project": "SVA", "expect": M{"id": s.ID, "rev": s.Rev}, "path": testdb.OSPath("/src/sva2"), "mode": "worktree"}
		if e := sw.asAdminRefused(engine.CodeInUse, "project.source.set", move); e.Counts == nil {
			t.Fatal("in_use counts nothing")
		}
		sw.ok("abandon", sw.r.Abandon(sw.fence(), g.Ref.ClaimID))
		if e := sw.asAdminRefused(engine.CodeWorktreesLive, "project.source.set", move); len(e.Trees) != 1 {
			t.Fatalf("worktrees_live: %+v", e)
		}
		move["abandon"] = []string{g.Tree.ID}
		res = sw.asAdmin("project.source.set", move)
		sw.serve(res.Ref, seam.Answer{State: seam.AnswerDone})
		n, _ := sw.source("SVA")
		var old core.ProjectSource
		sw.ok("old", sw.db().Get(sw.ctx(), &old, store.Eq("id", s.ID)))
		var tree core.Worktree
		sw.ok("tree", sw.db().Get(sw.ctx(), &tree, store.Eq("id", g.Tree.ID)))
		if n.Path != testdb.OSPath("/src/sva2") || old.RetiredWhy != core.SourceMoved || tree.EndState != core.TreeAbandoned || tree.EndedBy != sw.owner.ID {
			t.Fatalf("moved: new %+v, old %s, tree %s by %s", n, old.RetiredWhy, tree.EndState, tree.EndedBy)
		}

		// A clear refused in_use by the holder with no row: elsewhere.
		res = sw.asAdmin("project.source.clear", M{"project": "SVA", "expect": M{"id": n.ID, "rev": n.Rev}})
		sw.serve(res.Ref, seam.Answer{State: seam.AnswerRefused, Reason: seam.AnswerInUse})
		q, _, _ = sw.e.HostRequest(sw.ctx(), res.Ref)
		if q.State != core.RequestRefused || q.Reason != seam.AnswerInUse || string(q.Answer) == "" {
			t.Fatalf("refused in use: %+v", q)
		}
		var use store.InUse
		_ = json.Unmarshal(q.Answer, &use)
		if use.Elsewhere != 1 {
			t.Fatalf("the counts: %s", q.Answer)
		}
		if err := sw.r.Take(sw.fence(), id.New()); err == nil {
			t.Fatal("a take of no request")
		}
	})
}

// sources sends each change of a project's source, under a hold of a
// machine: a check and a change of policy on OPS's source, its re-pin, a
// change of place on SVA (no source yet) and a clear of SRC's. The
// sources are written as a holder's answers would have left them.
func sources(t *testing.T, e *engine.Engine, st store.Store, ws string, do func(string, M) *engine.Result) {
	t.Helper()
	ctx := context.Background()
	h := holdOn(t, e, st)
	do("project.create", M{"key": "SRC", "name": "Sources"})
	put := func(key, state string) core.ProjectSource {
		t.Helper()
		var p core.Project
		if err := st.In(ws).Get(ctx, &p, store.Eq("key", key)); err != nil {
			t.Fatal(err)
		}
		s := core.ProjectSource{ID: id.New(), WorkspaceID: ws, ProjectID: p.ID, Kind: core.SourceKindLocal, Path: testdb.OSPath("/src/scenario/" + key), Mode: core.FolderWorktree, Base: "main",
			MergePolicy: core.MergeAsk, PushPolicy: core.PushNever, Rev: 1, State: state, Canonical: testdb.OSPath("/src/scenario/" + key), Identity: "1:" + key, CommonDir: "/src/" + key + "/.git", CommonID: "2:" + key, BaseRef: "refs/heads/main",
			CheckedBinding: h.Binding(), AskedSeq: 1, ObsSeq: 1, SeenSeq: 1, AnsweredSeq: 1, CheckedAt: 1, SetBy: p.CreatedBy, SetAt: 1}
		if err := st.Write(ctx, ws, func(tx store.Tx) error { return tx.Insert(ctx, s) }); err != nil {
			t.Fatal(err)
		}
		return s
	}
	ops, src := put("OPS", core.SourceChanged), put("SRC", core.SourceReady)
	do("project.source.check", M{"project": "OPS", "expect": M{"id": ops.ID, "rev": 1}})
	do("project.source.set", M{"project": "OPS", "expect": M{"id": ops.ID, "rev": 1}, "path": ops.Path, "mode": core.FolderWorktree, "merge": core.MergeAuto})
	do("project.source.repin", M{"project": "OPS", "expect": M{"id": ops.ID, "rev": 2}, "abandon": []string{}})
	do("project.source.set", M{"project": "SVA", "expect": nil, "path": testdb.OSPath("/src/scenario/SVA"), "mode": core.FolderInPlace})
	do("project.source.clear", M{"project": "SRC", "expect": M{"id": src.ID, "rev": 1}, "abandon": []string{}})
}

// TestASourceInAnotherProjectsRepositoryConflicts (S24): a worktree
// source whose first check finds a repository another project's ready
// source has conflicts with it, pinned to nothing: the repository is
// pinned with the folder, on a ready check alone.
func TestASourceInAnotherProjectsRepositoryConflicts(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st)
		sw.do(sw.owner.ID, "project.create", M{"key": "GAL", "name": "Galaxy"})
		set := func(key, path string, facts seam.SourceFacts) core.ProjectSource {
			t.Helper()
			res := sw.asAdmin("project.source.set", M{"project": key, "expect": nil, "path": path, "mode": "worktree"})
			sw.serve(res.Ref, seam.Answer{State: seam.AnswerDone, Body: json.RawMessage(`{"state":"ready","default_branch":"main"}`)})
			s, _ := sw.source(key)
			ref, err := sw.r.SourceBegin(sw.fence(), s.ID)
			sw.ok("source begin", err)
			sw.ok("checked", sw.r.SourceChecked(ref, facts))
			s, _ = sw.source(key)
			return s
		}
		if s := set("SVA", testdb.OSPath("/src/sva"), seam.SourceFacts{Path: testdb.OSPathParts("/src/sva"), FolderID: "1:2", Common: "/src/sva/.git", CommonID: "1:3",
			BaseRef: "refs/heads/main", State: core.SourceReady}); s.State != core.SourceReady {
			t.Fatalf("the first: %+v", s)
		}
		s := set("GAL", testdb.OSPath("/src/gal"), seam.SourceFacts{Path: testdb.OSPathParts("/src/gal"), FolderID: "5:5", Common: "/src/sva/.git", CommonID: "1:3",
			BaseRef: "refs/heads/main", State: core.SourceReady})
		if s.State != core.SourceConflict || s.Identity != "" || s.CommonID != "" || s.ConflictWith == "" {
			t.Fatalf("the second, in the first's repository: %+v", s)
		}
	})
}
