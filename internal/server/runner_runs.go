package server

// A computer's routes for runs (/runner/claim, /runner/runs/{id}/...),
// which it calls with its own token: it claims the next run of its
// owner's it may take, waiting for one; it renews its claim, watches for
// a stop, and reports the run's start, transcript and end. The
// engine decides everything (engine.ClaimRun, the reports and
// engine.WriteTranscript); these routes read the request and wait.

import (
	"context"
	"net/http"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// A claim or a watch waits at most maxRunnerWait seconds; while it waits it
// looks again at least every runnerRecheck, for what changes without an
// event (an account's hold running out, a computer resumed).
const (
	maxRunnerWait = 55
	runnerRecheck = 15 * time.Second
)

// transcriptWriteRoute is the route a computer writes a run's transcript
// on: it is counted against limits of its own (handleWriteTranscript), not
// the computer token's.
const transcriptWriteRoute = "POST /api/v1/w/{ws}/runner/runs/{id}/items"

func (s *Server) runnerRunRoutes() []route {
	const w = "/api/v1/w/{ws}/runner"
	return []route{
		{"POST " + w + "/claim", s.computer(s.handleClaimRun), "Claim the oldest run of the owner's this computer may take now, waiting up to wait= seconds (at most 55) for one. Answers {claim: null} when none came, else {claim: {run: {id, attempt, claim_id, claimed_until, lease_ms, accept_ms}, token, agent: {handle, name, program, model, effort, instructions}, task: {id, key, title, project, project_id}, folder, place: {mode, branch, base, siblings: [{key, title, agent, branch}]}, asked_by, conversation: {native_session, generation, resume}, interrupted, continues_run, items: [{id, seq, type, author, text, decision}], items_left, next_ordinal}}. place is how the run works in the folder: mode is the folder's (in_place or worktree); in a worktree folder, branch is the task's worktree branch on this computer when the server knows one (else empty), base the branch its worktree was made from, else the folder's (empty: the computer chooses), and siblings the other open tasks of the project others work on now (a worktree on this computer's folder, or an open run anywhere; at most 10, the latest active first): their key, title, agent (@handle, or empty) and branch (their worktree's here, else elsewhere, or empty); empty in place. conversation.resume is true only when the session can be resumed here: this computer, this folder's label and mode, this program. next_ordinal is where the run's transcript goes on: 1 for a run with none yet, else one past the highest an earlier claim of it wrote. Items are the cause first and then the latest, at most 100 and at most 1 MiB of them as written here; a comment's text is its body as it is at the claim, tokens blanked, cut past 16 KiB with a last line, after a blank one, that says where it is whole: (Cut here: the comment is longer. Read it whole on KEY.); another item's text is its inbox line. The cause of a retry has the type retry_failed, retry_stopped or retry_not_started, by how the run it asks again ended. items_left counts those left out, which stay pending for the next run and are in the agent's inbox. The token is the run's own, shown once; renew the claim within lease_ms (45 seconds), and say the program took the prompt (accept) within accept_ms (10 minutes) of the claim, or the claim is lost. A claim's lease_ms and accept_ms count from when its answer arrives, by the computer's own clock, never the server's: a claim may be made late in a long wait. Renew the claim before starting the program. A refusal with reason computer_gone (on this route or any /runner route) says the computer no longer stands: its token was revoked or replaced, it was removed, or its owner no longer acts in the workspace. The computer's token only.", "wait: seconds, up to 55", "computers"},
		{"POST " + w + "/runs/{id}/renew", s.computer(s.handleRenewRun), "Hold the claim on a run for 45 seconds more: {claim_id}. Answers {claimed_until, lease_ms}: a renewal's lease_ms counts from when the renewal was asked for. Refused 409 claim_lost when the run is no longer this claim's (it ended, was stopped, the claim's time is past, or it was not accepted within 10 minutes of the claim): drop the run. Still answered after a stop was asked, so the program can be stopped in good order. The computer's token only.", "", "computers"},
		{"GET " + w + "/runs/{id}/watch", s.computer(s.handleWatchRun), "Wait up to wait= seconds (at most 55) for a stop to be asked or the run to end: claim_id= names the claim. Answers {state, stop, force}: stop is true once a person asked the run to stop, force once they asked it killed at once (kill the program's whole group, then end the run stopped). Refused 409 claim_lost when the run is no longer this claim's, or not this computer's. A stop not confirmed (end stopped or failed) within 2 minutes, or about half a minute after a force, is lost: from then on every report of the run is refused claim_lost, and the server ends it stopped. Refused computer_gone as soon as the computer no longer stands, while it waits too. The computer's token only.", "claim_id: the claim; wait: seconds, up to 55", "computers"},
		{"POST " + w + "/runs/{id}/accept", s.computer(s.handleAcceptRun), "The program took the prompt: {id, claim_id, program_session, fresh, place}. id is the report's own (a UUID; sending it again is safe); program_session the program's session id; fresh true when it started afresh. place, where the run works: {mode} in place, or in a worktree {mode: worktree, branch, base, base_commit, path} (branch the task's, quadit/ and the rest; base the branch it was made from and base_commit its commit; path the worktree's folder as a label, ~ for home). Its mode must be the claim's place.mode, and a run claimed in a worktree folder must give it; left out for a run claimed in place, the run works in place. The server keeps one worktree a task on this computer: the accept records it on its branch (another branch than the one known moves it), what it holds not known until the run's end or the next sweep tells it (a task closed meanwhile keeps the tasks it blocks waiting until then). The run is running. The computer's token only.", "", "computers"},
		{transcriptWriteRoute, s.computer(s.handleWriteTranscript), "Write a run's transcript: {claim_id, items: [{ordinal, kind, parent, state, tool, title, body, meta, started_at, ended_at}], usage, stage}. At most 100 items; one whose ordinal is stored replaces it (its kind may not change), and a parent names a subagent item of the run, stored or sent with it. kind is text, tool, subagent, thinking, notice or plan; state running, ok or failed; tool only for a tool or subagent item, cut to 64 characters; title cut to 200; body at most 64 KiB and meta ({path, added, removed, exit, cut, ms, before, after}) at most 4 KiB, refused past that. usage ({model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, context_tokens, context_window, cost_usd, turns}) and stage (preparing, resuming, starting or working) replace the stored ones when sent. Answers {rev, stop, force}: rev is the run's transcript's, which each item written moves by one; stop and force say a person asked the run to stop, or to be killed at once. Taken after a stop was asked for as long as a renewal is. Refused 409 claim_lost when the run is no longer this claim's. Limited per run, not by the computer token's limit. The computer's token only.", "", "computers"},
		{"POST " + w + "/worktrees", s.computer(s.handleSweepWorktrees), "Tell the server of this computer's worktrees, as it looks at them: {held: [{task, key, branch, base, head, ahead, behind, dirty, pushed, merged, bytes, kept}], removed: [task id]}, at most 500 of each. task is the task's id; kept, for a worktree kept though its task is closed, is not_committed, not_pushed, in_use or stuck. branch is the task's (quadit/ and the rest), base any branch's name. Each entry is taken or refused on its own: answers {closed: [task id], refused: [{task, why}]}. closed are, of the tasks held, those that are closed (a done or canceled status, or the task in the trash or gone), whose worktrees may go when they hold nothing that is nowhere else; refused the entries not taken, each with why: wrong in itself, a task named twice in the sweep, a task in a project the computer's owner may not read (its worktree here is retired), a branch other than the one the server knows for the task's worktree here (a run's accept moves it), or a worktree the server does not know of a task no run of which was claimed here in a worktree folder. A refused entry changes nothing and is never closed. removed marks the computer's worktree of each of those tasks removed. The task's branch link follows a held worktree, made when there is none. A sweep of more than 500 held or removed is refused whole. The computer's token only.", "", "computers"},
		{"POST " + w + "/runs/{id}/end", s.computer(s.handleEndRun), "End a run: {id, claim_id, state, reason, final, session_state, resets_at, model, usage, files, files_more}. state is done (refused 409 stop_requested after a stop was asked: end it stopped), stopped (only after a stop was asked) or failed with a reason: start_failed, program_error, idle, time_limit, interrupted, usage_limit (resets_at when the program said) or not_signed_in. final is the program's last message, at most 64 KiB, whatever the end: its start is the run's summary, and for a run done it is posted as the agent's reply; nothing goes on after a run asked to stop. session_state lost says the program's session could not be found. model is the model the program used, usage its usage at the end (as the transcript's), files what changed in the folder while it ran ([{path, added, removed}], the first 200 kept, files_more counting the rest). tree, for a run in a worktree only: what the worktree holds at the end, {head, ahead, behind, dirty, pushed, merged} (HEAD's commit; commits ahead of and behind its base; files not committed, untracked ones git does not ignore among them; whether HEAD is on a remote branch; whether it is in the base): the task's worktree and its branch link follow it (the link made when there is none). A tree wrong in itself is passed over, never the end refused for it: the next sweep tells what the worktree holds. The computer's token only.", "", "computers"},
	}
}

// runnerStands is what every write of a computer's for a run checks first,
// inside the write: computerFor (the token still the computer's live one,
// the computer not removed, its owner still standing here).
func (x *c) runnerStands(tx store.Tx) error {
	_, _, err := computerFor(x.ctx(), tx, x.token, "", x.s.now())
	return err
}

// handleClaimRun claims a run, waiting for one when wait= asks. A claim
// is looked for again whenever the workspace's feed moves, and at least
// every runnerRecheck.
func (s *Server) handleClaimRun(x *c) error {
	if err := x.waitingBody(); err != nil {
		return err
	}
	ctx := x.ctx()
	deadline := time.Now().Add(time.Duration(min(max(x.intParam("wait", 0), 0), maxRunnerWait)) * time.Second)
	for {
		// A caller that left claims nothing: a run claimed for no one waits
		// out its lease.
		if err := ctx.Err(); err != nil {
			return err
		}
		seq, pokes := s.hub.Seq(x.ws.ID), s.hub.Pokes(x.ws.ID)
		claim, err := s.eng.ClaimRun(ctx, x.ws.ID, x.runner.ID, x.runnerStands)
		if err != nil {
			return err
		}
		if claim != nil || !s.waitAWhile(ctx, x.ws.ID, seq, pokes, deadline) {
			return x.ok(map[string]any{"claim": claim})
		}
	}
}

// waitingBody reads the body of a request that waits (a claim, a watch,
// the feed's wait), small, first: net/http notices a caller that left only
// once the body was read, and a wait not told so would go on, and a claim
// take a run, for no one.
func (x *c) waitingBody() error {
	if x.r.Body == nil || x.r.Body == http.NoBody {
		return nil
	}
	if err := x.s.smallBody(x.w, x.r, waitingBodyLimit); err != nil {
		return errBad("request body: %v", err)
	}
	return nil
}

// waitingBodyLimit is the most a waiting request's body may hold: none
// needs one.
const waitingBodyLimit = 64 << 10

// waitAWhile waits for the workspace's feed to move past seq or a poke
// past pokes, or runnerRecheck, or until deadline, and says whether to
// look again: not when the deadline passed, the server is stopping or the
// caller left.
func (s *Server) waitAWhile(ctx context.Context, ws string, seq int64, pokes int, deadline time.Time) bool {
	if !time.Now().Before(deadline) {
		return false
	}
	until := time.Now().Add(runnerRecheck)
	if deadline.Before(until) {
		until = deadline
	}
	wctx, cancel := context.WithDeadline(ctx, until)
	hctx, release := s.keptOpenContext(wctx)
	s.hub.WaitSince(hctx, ws, seq, pokes)
	release()
	cancel()
	select {
	case <-s.quit:
		return false
	default:
	}
	return ctx.Err() == nil
}

// runReport is what every report on a run carries.
type runReport struct {
	ID      string `json:"id"`
	ClaimID string `json:"claim_id"`
}

// report is the engine's Report for the run the path names.
func (x *c) report(b runReport) engine.Report {
	return engine.Report{ID: b.ID, RunID: x.r.PathValue("id"), ClaimID: b.ClaimID, RunnerID: x.runner.ID, Stands: x.runnerStands,
		StandsRead: func(db store.DB) error { return computerStands(x.ctx(), db, x.token, x.s.now()) }}
}

// handleRenewRun moves the claim's hold.
func (s *Server) handleRenewRun(x *c) error {
	var b runReport
	if err := x.body(&b); err != nil {
		return err
	}
	until, err := s.eng.RenewRun(x.ctx(), x.ws.ID, x.report(b))
	if err != nil {
		return err
	}
	return x.ok(map[string]any{"claimed_until": until, "lease_ms": engine.ClaimLease.Milliseconds()})
}

// handleWatchRun answers when a stop was asked or the run ended, or when
// wait= runs out.
func (s *Server) handleWatchRun(x *c) error {
	if err := x.waitingBody(); err != nil {
		return err
	}
	ctx := x.ctx()
	deadline := time.Now().Add(time.Duration(min(max(x.intParam("wait", 0), 0), maxRunnerWait)) * time.Second)
	claimID := x.r.URL.Query().Get("claim_id")
	for {
		seq, pokes := s.hub.Seq(x.ws.ID), s.hub.Pokes(x.ws.ID)
		// The computer must still stand at each look, as at its first.
		if err := s.st.Write(ctx, x.ws.ID, x.runnerStands); err != nil {
			return err
		}
		var run core.Run
		there, err := store.Find(ctx, x.db, &run, store.Eq("id", x.r.PathValue("id")), store.Eq("runner_id", x.runner.ID))
		if err != nil {
			return err
		}
		// A run that is not this computer's, or not there, is no claim's
		// of it: the computer drops it, as it drops a run it lost.
		if !there {
			return &engine.Error{Code: engine.CodeConflict, Reason: engine.ReasonClaimLost, Message: "this computer holds no such run; drop it"}
		}
		// An ended run is answered as ended to the claim that held it last;
		// a claim that no longer holds (its time past, never taken up, a
		// stop asked too long ago), or another's, is told it lost the run.
		if run.ClaimID != claimID || claimID == "" || run.Open() && !engine.ClaimHolds(run, s.now().UnixMilli()) {
			return &engine.Error{Code: engine.CodeConflict, Reason: engine.ReasonClaimLost, Message: "this run is no longer this claim's; drop it"}
		}
		stop := run.StopRequestedAt != 0
		if stop || !run.Open() || !s.waitAWhile(ctx, x.ws.ID, seq, pokes, deadline) {
			return x.ok(map[string]any{"state": run.State, "stop": stop, "force": run.Forced})
		}
	}
}

// handleAcceptRun records that the program took the prompt.
func (s *Server) handleAcceptRun(x *c) error {
	var b struct {
		runReport
		ProgramSession string              `json:"program_session"`
		Fresh          bool                `json:"fresh"`
		Place          *engine.AcceptPlace `json:"place"`
	}
	if err := x.body(&b); err != nil {
		return err
	}
	if err := s.eng.AcceptRun(x.ctx(), x.ws.ID, x.report(b.runReport), b.ProgramSession, b.Fresh, b.Place); err != nil {
		return err
	}
	return x.ok(map[string]any{"ok": true})
}

// A computer's writes of transcripts are limited per run, so that a
// computer with many runs does not spend its token's limit, and its
// renewals with it, on them: limitTranscriptPerRun a minute for one run,
// as many as a computer's runs at once may write in all (counted as the
// token is checked, a call refused before its handler too:
// identifyByToken). A run's count is the computer's own, so that another
// computer naming the run spends nothing of it, and is kept only for a
// run's id: anything else is a claim lost, counted for the computer alone.
const (
	limitTranscriptPerRun      = 600
	limitTranscriptPerComputer = core.RunnerParallelMost * limitTranscriptPerRun
)

// handleWriteTranscript writes the run's transcript.
func (s *Server) handleWriteTranscript(x *c) error {
	if run := x.r.PathValue("id"); id.Valid(run) {
		if err := s.limits.check("transcript:"+x.token.ID+":"+run, limitTranscriptPerRun); err != nil {
			return err
		}
	}
	var b struct {
		ClaimID string `json:"claim_id"`
		engine.TranscriptWrite
	}
	if err := x.body(&b); err != nil {
		return err
	}
	answer, err := s.eng.WriteTranscript(x.ctx(), x.ws.ID, x.report(runReport{ClaimID: b.ClaimID}), b.TranscriptWrite)
	if err != nil {
		return err
	}
	return x.ok(answer)
}

// handleSweepWorktrees records what the computer tells of its worktrees,
// and answers which of their tasks are closed and which entries were not
// taken.
func (s *Server) handleSweepWorktrees(x *c) error {
	var b engine.Sweep
	if err := x.body(&b); err != nil {
		return err
	}
	answer, err := s.eng.SweepWorktrees(x.ctx(), x.ws.ID, x.runner.ID, x.runnerStands, b)
	if err != nil {
		return err
	}
	return x.ok(answer)
}

// handleEndRun ends the run.
func (s *Server) handleEndRun(x *c) error {
	var b struct {
		runReport
		engine.RunEnd
	}
	if err := x.body(&b); err != nil {
		return err
	}
	if err := s.eng.EndRun(x.ctx(), x.ws.ID, x.report(b.runReport), b.RunEnd); err != nil {
		return err
	}
	return x.ok(map[string]any{"ok": true})
}
