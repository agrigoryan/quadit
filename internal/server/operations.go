package server

// Operations and worktrees, as runs and people ask them (runners design
// v3.2, 3.7, 4.1): a chat's run's held merge, a project admin's removal,
// abandon and acceptance of a loss, and an operation read, canceled or
// closed. The engine writes rows; the holder acts on them; a route that
// waits reads the operation's row until it ends, the runner's Await only
// waking it sooner.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/plainjson"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

// opPoll is how often a waiting route reads its operation's row; opBeat
// how often a held merge call is sent a keepalive.
const (
	opPoll = time.Second
	opBeat = 15 * time.Second
)

// removeWait is the most a removal's route waits for its end (3.7); a
// read's ?wait= is held to it too.
const removeWait = 30 * time.Second

func (s *Server) operationRoutes() []route {
	const w = "/api/v1/w/{ws}"
	return []route{
		{"POST " + w + "/tasks/{key}/merge", s.workspaceMember(s.handleMerge), "Merge a task's branch into its base, as a chat's run (intent ask puts it to a person) or a person who may change the task: {request_id, intent: merge | ask}. Held until the merge ends, with whitespace sent while it runs: {operation}; a task merged already: {operation: null, outcome: already_in}. The same request_id joins the same merge.", "", "write"},
		{"POST " + w + "/worktrees/{id}/remove", s.workspaceMember(s.handleRemoveTree), "Remove a worktree's folder and branch, as a project admin: {request_id, confirms?: inventory id}. {operation}, waiting at most 30 s.", "", "admin"},
		{"POST " + w + "/worktrees/{id}/abandon", s.workspaceMember(s.handleAbandonTree), "End a worktree abandoned, its folder kept as it is: {expect: {version}, words}. {worktree}.", "", "admin"},
		{"POST " + w + "/worktrees/{id}/accept-loss", s.workspaceMember(s.handleAcceptLoss), "Accept that a lost worktree is gone. {worktree}.", "", "admin"},
		{"POST " + w + "/worktrees/{id}/inspect", s.workspaceMember(s.handleInspectTree), "Ask the machine that runs the agents to look at a worktree again, as a project admin: 202 {request}; its answer carries the tree's disk state and facts.", "", "admin"},
		{"GET " + w + "/operations/{id}", s.workspaceMember(s.handleShowOperation), "One operation on a worktree, with its diagnostics and steps for who may see them. ?wait=SECONDS waits for its end, at most 30 s.", "wait: seconds to wait for its end, at most 30", "follow"},
		{"POST " + w + "/operations/{id}/cancel", s.workspaceMember(s.handleCancelOperation), "Cancel a queued operation. {operation}.", "", "admin"},
		{"POST " + w + "/operations/{id}/close", s.workspaceMember(s.handleCloseOperation), "Close an unresolved operation, or another machine's: {words, request_id?}. A removal: {operation}; a merge: 202 {request}.", "", "admin"},
	}
}

// apply applies a change as the caller.
func (s *Server) apply(x *c, typ string, args any) (*engine.Result, error) {
	return s.eng.Apply(x.ctx(), x.ws.ID, x.actor, engine.Change{ID: id.New(), Type: typ, Args: plainjson.Marshal(args)})
}

// opView is an operation projected for the caller (3.9): the task's
// readers; its origin for who reaches the chat that asked it; its
// diagnostics for those and, for a removal, project admins; the host's
// facts (a removal's inventory, the steps' data) for the project's admins
// and its asker alone.
func (s *Server) opView(x *c, f engine.OpFacts) (engine.OperationView, bool, error) {
	if !x.canProject(f.ProjectID) {
		return engine.OperationView{}, false, nil
	}
	if f.Op.TaskID != "" {
		var t core.Task
		if there, err := store.Find(x.ctx(), x.db, &t, store.Eq("id", f.Op.TaskID)); err != nil || !there || !x.canProject(t.ProjectID) {
			return engine.OperationView{}, false, err
		}
	}
	sight, err := operationSights[f.Op.Kind](s, x, f)
	if err != nil {
		return engine.OperationView{}, false, err
	}
	sight.Admin = x.asPerson() && x.projectAdmin(f.ProjectID)
	return engine.ViewOperation(f, sight), true, nil
}

// operationSights are what a reader of the task sees besides of an
// operation, by its kind.
var operationSights = map[string]func(s *Server, x *c, f engine.OpFacts) (engine.OperationSight, error){
	core.OpMerge:   (*Server).mergeSight,
	core.OpRemove:  (*Server).removalSight,
	core.OpMeasure: (*Server).measureSight,
}

// asPerson says the caller is a person, not an agent nor a run's token.
func (x *c) asPerson() bool { return x.user.Kind == core.KindPerson && x.runThread == "" }

// mergeSight: who reaches the chat that asked a merge sees its origin and
// its diagnostics. A merge of no chat's, a person's or one by itself, shows
// its diagnostics to whom it was for and to the project's admins, and they
// alone see what the host found.
func (s *Server) mergeSight(x *c, f engine.OpFacts) (engine.OperationSight, error) {
	var sight engine.OperationSight
	if f.Merge.ChatThreadID != "" {
		var th core.Thread
		if there, err := store.Find(x.ctx(), x.db, &th, store.Eq("id", f.Merge.ChatThreadID)); err != nil {
			return sight, err
		} else if there && x.seesThread(x.ctx(), th) {
			sight.Origin, sight.Diagnostics = true, true
		}
	}
	if !x.asPerson() {
		return sight, nil
	}
	switch f.Op.Origin {
	case core.OpByPerson:
		sight.Host = f.Op.AskedBy == x.user.ID || x.admin() == nil
		sight.Diagnostics = sight.Diagnostics || sight.Host
	case core.OpBySystem:
		// A merge by itself (C19ai) is for the person its run was for.
		asker, err := engine.MergeFor(x.ctx(), x.db, f.Op)
		if err != nil {
			return sight, err
		}
		sight.Host = asker == x.user.ID || x.admin() == nil
		sight.Diagnostics = sight.Host
	default:
		sight.Host = sight.Diagnostics && (f.Op.AskedBy == x.user.ID || x.admin() == nil)
	}
	return sight, nil
}

// removalSight: the project's admins alone see a removal's diagnostics and
// what the host found, its asker as any other reader once no longer one
// (A5).
func (s *Server) removalSight(x *c, f engine.OpFacts) (engine.OperationSight, error) {
	admin := x.asPerson() && x.projectAdmin(f.ProjectID)
	return engine.OperationSight{Diagnostics: admin, Host: admin}, nil
}

// measureSight: what an improvement measured is on its tries, for every
// reader; what the host found as it did is the project's admins'.
func (s *Server) measureSight(x *c, f engine.OpFacts) (engine.OperationSight, error) {
	return s.removalSight(x, f)
}

// operation reads an operation the caller may read, or not found.
func (s *Server) operation(x *c, opID string) (engine.OperationView, error) {
	f, there, err := s.eng.OperationFacts(x.ctx(), x.ws.ID, opID)
	if err != nil || !there {
		return engine.OperationView{}, cmpErr(err, errNotFound("operation"))
	}
	v, ok, err := s.opView(x, f)
	if err == nil && !ok {
		err = errNotFound("operation")
	}
	return v, err
}

// waitOp waits up to limit for an operation to end, for an answer that
// says how it ended if it did; the time running out is no error.
func (s *Server) waitOp(x *c, opID string, limit time.Duration) error {
	if _, err := s.awaitOp(x.ctx(), x.ws.ID, opID, limit, nil); err != nil && !errors.Is(err, context.DeadlineExceeded) &&
		x.ctx().Err() == nil {
		return err
	}
	return nil
}

// awaitOp waits until an operation ends, ctx ends, or (limit > 0) limit
// goes by, reading its row; beat, if given, is called between reads. It
// answers the operation as last read.
func (s *Server) awaitOp(ctx context.Context, workspaceID, opID string, limit time.Duration, beat func() bool) (core.Operation, error) {
	if limit > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
	}
	host := s.agentsHost()
	host.Wake()
	woken := make(chan struct{}, 1)
	go func() {
		if _, err := host.Await(ctx, opID); err == nil {
			woken <- struct{}{}
		}
	}()
	poll, keep := time.NewTicker(opPoll), time.NewTicker(opBeat)
	defer poll.Stop()
	defer keep.Stop()
	for {
		f, there, err := s.eng.OperationFacts(context.WithoutCancel(ctx), workspaceID, opID)
		if err != nil || !there {
			return f.Op, cmpErr(err, errNotFound("operation"))
		}
		if engine.OperationEnded(f.Op) || f.Stranded() {
			return f.Op, nil
		}
		select {
		case <-ctx.Done():
			return f.Op, ctx.Err()
		case <-woken:
		case <-poll.C:
		case <-keep.C:
			if beat != nil && !beat() {
				return f.Op, context.Canceled
			}
		}
	}
}

// handleMerge is a chat's run's held merge (3.7): the change, then the
// wait, with whitespace sent while it runs; a caller gone while the merge
// is still queued cancels it (caller_left). Besides {operation} the
// handleMerge holds a merge's call until it ends (3.7): asked by a chat's
// run, or by a person (C19ah), as quadit task merge does. Its body is
// {request_id, intent: merge | ask, without_review}; its answer, sent once the operation
// ends after whitespace while it runs, {operation: O}. A task merged
// already answers at once with no operation: {operation: null, outcome:
// already_in, words}.
func (s *Server) handleMerge(x *c) error {
	var b struct {
		RequestID string `json:"request_id"`
		Intent    string `json:"intent"`
		// WithoutReview is a person's: merge though its review has not passed.
		WithoutReview bool `json:"without_review"`
	}
	if err := x.body(&b); err != nil {
		return err
	}
	if b.Intent != "merge" && b.Intent != "ask" {
		return errBad("intent is merge or ask")
	}
	res, err := s.apply(x, "task.merge", map[string]any{"task": x.r.PathValue("key"), "ask": b.Intent == "ask", "request_id": b.RequestID,
		"without_review": b.WithoutReview})
	if err != nil {
		return err
	}
	if res.Key == seam.AlreadyIn {
		return x.ok(map[string]any{"operation": nil, "outcome": seam.AlreadyIn, "words": "the task's branch is merged already"})
	}
	opID := res.Ref
	ctx, release := s.keptOpenContext(x.ctx())
	defer release()
	h := x.w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	x.w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(x.w)
	send := func(p []byte) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(s.streamWait()))
		_, err := x.w.Write(p)
		if err == nil {
			err = rc.Flush()
		}
		_ = rc.SetWriteDeadline(time.Time{})
		return err == nil
	}
	if !send([]byte(" ")) {
		return s.callerLeft(x, opID)
	}
	op, err := s.awaitOp(ctx, x.ws.ID, opID, 0, func() bool { return send([]byte(" ")) })
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return s.callerLeft(x, opID)
		}
		s.log.Error("a held merge's wait failed", "op", opID, "err", err)
		return nil
	}
	v, err := s.operation(x, op.ID)
	if err != nil {
		s.log.Error("a held merge's answer was not read", "op", opID, "err", err)
		return nil
	}
	raw, err := json.Marshal(map[string]any{"operation": v})
	if err == nil {
		send(append(raw, '\n'))
	}
	return nil
}

// callerLeft cancels a held merge whose caller went away, if it is still
// queued; once started it runs to its end.
func (s *Server) callerLeft(x *c, opID string) error {
	f, there, err := s.eng.OperationFacts(context.WithoutCancel(x.ctx()), x.ws.ID, opID)
	if err != nil || !there || f.Op.State != core.OpQueued {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(x.ctx()), 10*time.Second)
	defer cancel()
	if err := s.eng.CallerLeft(ctx, x.ws.ID, f.Op); err != nil {
		s.log.Error("a merge whose caller left was not canceled", "op", opID, "err", err)
	}
	return nil
}

// answerOp answers an operation the caller just changed or asked.
func (s *Server) answerOp(x *c, opID string) error {
	v, err := s.operation(x, opID)
	if err != nil {
		return err
	}
	return x.ok(map[string]any{"operation": v})
}

func (s *Server) handleRemoveTree(x *c) error {
	var b struct {
		RequestID string `json:"request_id"`
		Confirms  string `json:"confirms"`
	}
	if err := x.body(&b); err != nil {
		return err
	}
	res, err := s.apply(x, "worktree.remove", map[string]any{"worktree": x.r.PathValue("id"), "request_id": b.RequestID, "confirms": b.Confirms})
	if err != nil {
		return err
	}
	if res.Key == seam.Removed {
		return s.answerTree(x, res.Ref)
	}
	if err := s.waitOp(x, res.Ref, removeWait); err != nil || x.ctx().Err() != nil {
		return err // the caller left, if none: nobody to answer
	}
	return s.answerOp(x, res.Ref)
}

// answerTree answers a worktree the caller just changed.
func (s *Server) answerTree(x *c, treeID string) error {
	var tree core.Worktree
	if err := x.db.Get(x.ctx(), &tree, store.Eq("id", treeID)); err != nil {
		return err
	}
	return x.ok(map[string]any{"worktree": tree})
}

func (s *Server) handleAbandonTree(x *c) error {
	var b struct {
		Expect json.RawMessage `json:"expect"`
		Words  string          `json:"words"`
	}
	if err := x.body(&b); err != nil {
		return err
	}
	if len(b.Expect) == 0 {
		return errBad("expect: {version} is the worktree's version as you saw it")
	}
	res, err := s.apply(x, "worktree.abandon", map[string]any{"worktree": x.r.PathValue("id"), "expect": b.Expect, "words": b.Words})
	if err != nil {
		return err
	}
	return s.answerTree(x, res.Ref)
}

func (s *Server) handleAcceptLoss(x *c) error {
	res, err := s.apply(x, "worktree.accept_loss", map[string]any{"worktree": x.r.PathValue("id")})
	if err != nil {
		return err
	}
	return s.answerTree(x, res.Ref)
}

func (s *Server) handleInspectTree(x *c) error {
	res, err := s.apply(x, "worktree.inspect", map[string]any{"worktree": x.r.PathValue("id")})
	if err != nil {
		return err
	}
	q, _, err := s.eng.HostRequest(x.ctx(), res.Ref)
	if err != nil {
		return err
	}
	s.agentsHost().Wake()
	return x.json(http.StatusAccepted, map[string]any{"request": engine.ViewRequest(q)})
}

func (s *Server) handleShowOperation(x *c) error {
	opID := x.r.PathValue("id")
	if _, err := s.operation(x, opID); err != nil {
		return err
	}
	if w := x.r.URL.Query().Get("wait"); w != "" {
		secs, err := strconv.Atoi(w)
		if err != nil || secs < 0 {
			return errBad("wait is a number of seconds")
		}
		if wait := min(time.Duration(secs)*time.Second, removeWait); wait > 0 {
			if err := s.waitOp(x, opID, wait); err != nil || x.ctx().Err() != nil {
				return err // the caller left, if none: nobody to answer
			}
		}
	}
	return s.answerOp(x, opID)
}

func (s *Server) handleCancelOperation(x *c) error {
	opID := x.r.PathValue("id")
	if _, err := s.operation(x, opID); err != nil {
		return err
	}
	if _, err := s.apply(x, "operation.cancel", map[string]any{"id": opID}); err != nil {
		return err
	}
	return s.answerOp(x, opID)
}

func (s *Server) handleCloseOperation(x *c) error {
	var b struct {
		Words     string `json:"words"`
		RequestID string `json:"request_id"`
	}
	if x.r.ContentLength != 0 {
		if err := x.body(&b); err != nil {
			return err
		}
	}
	opID := x.r.PathValue("id")
	if _, err := s.operation(x, opID); err != nil {
		return err
	}
	res, err := s.apply(x, "operation.close", map[string]any{"id": opID, "words": b.Words, "request_id": b.RequestID})
	if err != nil {
		return err
	}
	if res.Key == "request" {
		q, _, err := s.eng.HostRequest(x.ctx(), res.Ref)
		if err != nil {
			return err
		}
		return x.json(http.StatusAccepted, map[string]any{"request": engine.ViewRequest(q)})
	}
	return s.answerOp(x, res.Ref)
}

// cmpErr is err, or else instead.
func cmpErr(err, instead error) error {
	if err != nil {
		return err
	}
	return instead
}
