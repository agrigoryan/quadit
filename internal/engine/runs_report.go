// What a computer reports of a run it holds: that the claim still holds,
// that the program took the prompt, the steps it took, and how it ended.
// Each report names the claim it is made under: one whose claim is no
// longer the run's is refused (claimLost), and the computer drops the
// run. Each that changes the run carries an id of the computer's making,
// so that a report sent again is answered and not applied twice. They are
// written as the engine's own changes in the agent's name, which reach the
// feed; none can be sent as a change.

package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// Report names the run a computer reports on: the run, the claim it holds
// it under, the computer, the report's own id (a lower-case UUID; not
// needed to renew), and the route's check that the computer and its
// credential still stand, made first inside the write.
type Report struct {
	ID       string
	RunID    string
	ClaimID  string
	RunnerID string
	Stands   func(store.Tx) error
	// StandsRead is Stands without its locks, for a write beside the
	// workspace's feed, which takes none of the workspace's (WriteTranscript).
	StandsRead func(store.DB) error
}

// RunEnd is how a computer says a run ended: done; stopped (only once a
// person asked); or failed, with a reason (one of the failed reasons). The
// program's last message (Final, cut to finalMost), whatever the end, is
// the run's summary, and for a run done its reply on the task.
// SessionState "lost" says the program could not find its session;
// ResetsAt goes with usage_limit. The model the program used, its usage at
// the end and the files that changed in the folder while it ran (the first
// runFilesMost, FilesMore counting the rest) are kept on the run.
type RunEnd struct {
	State        string         `json:"state"`
	Reason       string         `json:"reason"`
	Final        string         `json:"final"`
	SessionState string         `json:"session_state"`
	ResetsAt     int64          `json:"resets_at"`
	Model        string         `json:"model"`
	Usage        *core.RunUsage `json:"usage"`
	Files        RunFiles       `json:"files"`
	FilesMore    int            `json:"files_more"`
}

// runFilesMost is how many of the files that changed in its folder a run
// keeps; runFilePathMost, how many characters of each one's path.
const (
	runFilesMost    = 200
	runFilePathMost = 1000
)

// RunFiles is an end's files, decoded one at a time and refused at the
// first past runFilesMost: the computer counts the rest in files_more.
type RunFiles []core.RunFile

// UnmarshalJSON decodes the list, stopping at the first one too many.
func (files *RunFiles) UnmarshalJSON(raw []byte) error {
	list, err := decodeAtMost[core.RunFile](raw, runFilesMost, "files", "at most %d files: count the rest in files_more")
	*files = list
	return err
}

// filesMoreMost is the most files_more may count, as its column holds.
const filesMoreMost = math.MaxInt32

// checkFiles refuses files that are wrong in themselves: more than
// runFilesMost of them, the rest to be counted in FilesMore; each path is
// blanked of tokens and cut.
func (end *RunEnd) checkFiles() error {
	if end.FilesMore < 0 || end.FilesMore > filesMoreMost {
		return invalid("files_more", "files_more counts the files left out: 0 to %d", filesMoreMost)
	}
	if len(end.Files) > runFilesMost {
		return invalid("files", "at most %d files: count the rest in files_more", runFilesMost)
	}
	for i, f := range end.Files {
		if f.Path == "" || !counts(int64(f.Added), int64(f.Removed)) {
			return withIndex(i, invalid("files", "a file is {path, added, removed}: a path, and lines added and removed, 0 to 2^53"))
		}
		end.Files[i].Path = cutRunes(auth.BlankTokens(f.Path), runFilePathMost)
	}
	return nil
}

// failedReasons are the reasons a computer may give for a run that failed.
var failedReasons = []string{core.RunStartFailed, core.RunProgramError, core.RunIdle, core.RunTimeLimit, core.RunInterrupted,
	core.RunUsageLimit, core.RunNotSignedIn}

// RenewRun moves the claim's hold on a run it still holds, claimed or
// running, and the computer's seen_at; it tells the feed nothing. It
// answers until when the claim holds now.
func (e *Engine) RenewRun(ctx context.Context, workspaceID string, rep Report) (until int64, err error) {
	err = e.runWrite(ctx, workspaceID, "run.renew", func(c *cx) error {
		run, err := c.held(rep)
		if err != nil {
			return err
		}
		if err := c.mustGoOn(run); err != nil {
			return err
		}
		until = c.at + ClaimLease.Milliseconds()
		if _, err := c.tx.Update(c.ctx, "runs", map[string]any{"claimed_until": until}, store.Eq("id", rep.RunID)); err != nil {
			return err
		}
		_, err = c.tx.Update(c.ctx, "runners", map[string]any{"seen_at": c.at}, store.Eq("id", rep.RunnerID))
		return err
	})
	return until, err
}

// AcceptRun records that the program took the prompt: the run is running
// and its conversation's session is the one given (programSession, the
// program's own id), made on this computer, in this folder, with this
// program. fresh says the program started afresh after its session was
// lost or could not be resumed here: the conversation's generation grows.
func (e *Engine) AcceptRun(ctx context.Context, workspaceID string, rep Report, programSession string, fresh bool) error {
	if !id.Valid(programSession) {
		return invalid("program_session", "program_session is the program's own session id: a lower-case UUID")
	}
	return e.report(ctx, workspaceID, rep, "run.accept", map[string]any{"program_session": programSession, "fresh": fresh}, func(c *cx, run core.Run) error {
		var conv core.Conversation
		if err := c.tx.Get(c.ctx, &conv, store.Eq("id", run.ConversationID)); err != nil {
			return err
		}
		generation := conv.Generation
		if fresh {
			generation++
		}
		p := newPatch()
		p.put("state", run.State, core.RunRunning)
		p.put("accepted_at", int64(0), c.at)
		p.set["program_session"] = programSession // the computer's business, not the feed's
		p.put("generation", run.Generation, generation)
		if moved, err := c.move(&run, []string{core.RunClaimed}, p); err != nil || !moved {
			return cmpErr(err, claimLost())
		}
		_, err := c.tx.Update(c.ctx, "conversations", map[string]any{"native_session": programSession, "session_state": core.SessionOK,
			"runner_id": run.RunnerID, "folder_label": run.FolderLabel, "program": run.Program, "generation": generation, "updated_seq": c.tx.Seq()},
			store.Eq("id", conv.ID))
		return err
	})
}

// RunSteps adds steps to a run's record, as the program takes them: at most
// runStepsPerReport at once, each {tool, text, at}, the newest
// runStepsKept kept.
func (e *Engine) RunSteps(ctx context.Context, workspaceID string, rep Report, steps []json.RawMessage) error {
	if len(steps) == 0 {
		return invalid("steps", "send at least one step")
	}
	if len(steps) > runStepsPerReport {
		return invalid("steps", "at most %d steps at once", runStepsPerReport)
	}
	added := make([]json.RawMessage, len(steps))
	now := e.now().UnixMilli()
	for i, raw := range steps {
		step, err := runStep(raw, now)
		if err != nil {
			return withIndex(i, err)
		}
		added[i] = step
	}
	// The report is what the computer sent, before any time in it is
	// brought within bounds by the clock: the same report sent again later
	// is the same.
	return e.report(ctx, workspaceID, rep, "run.steps", steps, func(c *cx, run core.Run) error {
		if run.StopRequestedAt != 0 {
			return stopRequested()
		}
		all, dropped, err := appendJSON(run.Steps, added, runStepsKept)
		if err != nil {
			return err
		}
		p := newPatch()
		p.appendTo("steps", all, added)
		if dropped > 0 {
			p.put("steps_dropped", run.StepsDropped, run.StepsDropped+dropped)
		}
		if moved, err := c.move(&run, []string{core.RunClaimed, core.RunRunning}, p); err != nil || !moved {
			return cmpErr(err, claimLost())
		}
		return nil
	})
}

// EndRun ends the run as the computer says (RunEnd), in one write: the
// run's token is revoked; a run done with a last message posts it as its
// reply, a comment on the task by the agent for the person the run was
// for, when the run may still go on (goOn); a lost session marks the conversation lost; a usage limit holds
// the account until it resets (else for firstHold, doubling with each
// limit in a row, to longestHold); a missing sign-in marks the program
// not signed in on the computer. What comes next on the conversation is
// then started (end).
func (e *Engine) EndRun(ctx context.Context, workspaceID string, rep Report, end RunEnd) error {
	switch end.State {
	case core.RunDone, core.RunStopped:
		if end.Reason != "" {
			return invalid("reason", "a run that is %s gives no reason", end.State)
		}
	case core.RunFailed:
		if !slices.Contains(failedReasons, end.Reason) {
			return oneOf("reason", "reason a run failed", end.Reason, failedReasons)
		}
	default:
		return oneOf("state", "state a run ends in", end.State, []string{core.RunDone, core.RunStopped, core.RunFailed})
	}
	if end.SessionState != "" && end.SessionState != core.SessionOK && end.SessionState != core.SessionLost {
		return oneOf("session_state", "session state", end.SessionState, []string{core.SessionOK, core.SessionLost})
	}
	if end.ResetsAt != 0 && end.Reason != core.RunUsageLimit {
		return invalid("resets_at", "resets_at goes with the reason usage_limit")
	}
	if err := end.checkFiles(); err != nil {
		return err
	}
	end.Model = cutRunes(auth.BlankTokens(end.Model), itemTitleMost)
	if err := checkUsage(end.Usage); err != nil {
		return err
	}
	// A token the program printed is not kept, nor posted: blanked before
	// the cut, so that none across it keeps most of its characters.
	end.Final = auth.BlankTokens(end.Final)
	if len(end.Final) > finalMost {
		end.Final = cutBytes(end.Final, finalMost)
	}
	return e.report(ctx, workspaceID, rep, "run.end", end, func(c *cx, run core.Run) error {
		// A done after a stop is not taken, for the stop: the computer ends
		// the run stopped.
		if end.State == core.RunDone && run.StopRequestedAt != 0 {
			return stopRequested()
		}
		// A run that may no longer go on still ends, its last message
		// kept as its summary, but posts no reply.
		goOn, err := c.reads().goOn(run)
		if err != nil {
			return err
		}
		from := []string{core.RunClaimed, core.RunRunning}
		switch {
		case end.State == core.RunDone:
			from = []string{core.RunRunning}
		case end.State == core.RunStopped && run.StopRequestedAt == 0:
			return invalid("state", "a run is stopped only when a person asked it to stop; one that ended otherwise failed, with its reason")
		}
		ended, err := c.end(&run, from, ending{state: end.State, reason: end.Reason, summary: summaryOf(end.Final), resetsAt: end.ResetsAt,
			model: end.Model, usage: end.Usage, files: []core.RunFile(end.Files), filesMore: end.FilesMore, confirmed: true})
		if err != nil || !ended {
			if err == nil && run.State == core.RunClaimed && end.State == core.RunDone {
				return invalid("state", "a run is done only once its program took the prompt (accept)")
			}
			return cmpErr(err, claimLost())
		}
		if end.State == core.RunDone && goOn && strings.TrimSpace(end.Final) != "" {
			if err := c.reply(run, end.Final); err != nil {
				return err
			}
		}
		if end.SessionState == core.SessionLost {
			if _, err := c.tx.Update(c.ctx, "conversations", map[string]any{"session_state": core.SessionLost, "updated_seq": c.tx.Seq()},
				store.Eq("id", run.ConversationID)); err != nil {
				return err
			}
		}
		switch end.Reason {
		case core.RunUsageLimit:
			return c.holdAccount(run, end.ResetsAt)
		case core.RunNotSignedIn:
			return c.signedOut(run)
		}
		return nil
	})
}

// held reads the run a report names, refusing it as claimLost when the
// run is no longer held under the report's claim by its computer: it ended,
// went to another claim, or its claim no longer holds (ClaimHolds: its time
// past, never taken up, a stop asked too long ago), whether or not the
// clock has gone round since. A running run whose
// claim lapsed is waited for staleRunning by the clock, but no report of
// it is taken in that wait (see ExpireRuns).
func (c *cx) held(rep Report) (core.Run, error) {
	if rep.Stands != nil {
		if err := rep.Stands(c.tx); err != nil {
			return core.Run{}, err
		}
	}
	return heldIn(c.ctx, c.tx, rep, c.at)
}

// heldIn is held, read through db at now, without the computer's check.
func heldIn(ctx context.Context, db store.DB, rep Report, now int64) (core.Run, error) {
	var run core.Run
	if !id.Valid(rep.RunID) {
		return run, notFound("run", rep.RunID)
	}
	there, err := store.Find(ctx, db, &run, store.Eq("id", rep.RunID))
	switch {
	case err != nil:
		return run, err
	case !there:
		return run, notFound("run", rep.RunID)
	case run.ClaimID != rep.ClaimID || run.RunnerID != rep.RunnerID || !ClaimHolds(run, now):
		return run, claimLost()
	}
	return run, nil
}

// report applies one report that changes the run, of type typ with args
// (what a resent report must repeat): a report whose id was applied already
// is answered as done; then the claim must still hold (held), and fn
// writes, as the engine in the agent's name.
func (e *Engine) report(ctx context.Context, workspaceID string, rep Report, typ string, args any, fn func(c *cx, run core.Run) error) error {
	if !id.Valid(rep.ID) {
		return invalid("id", "a report needs an id of the computer's making (a lower-case UUID); sending it again with the same id is then safe")
	}
	// A report's id is its computer's, run's and claim's: the same id sent
	// for another of them is another report, refused.
	raw, err := json.Marshal(map[string]any{"computer": rep.RunnerID, "run": rep.RunID, "claim": rep.ClaimID, "args": args})
	if err != nil {
		return err
	}
	hash := e.keyedHash(argsHash(Change{Type: typ, Args: raw}))
	return e.runWrite(ctx, workspaceID, typ, func(c *cx) error {
		c.change.ID = rep.ID
		// The computer must stand before anything is answered, a report
		// sent again too.
		if rep.Stands != nil {
			if err := rep.Stands(c.tx); err != nil {
				return err
			}
			rep.Stands = nil
		}
		var prev core.AppliedChange
		if done, err := store.Find(c.ctx, c.tx, &prev, store.Eq("id", rep.ID)); err != nil || done {
			if err == nil && (prev.Type != typ || prev.ArgsHash != hash) {
				return conflictErr("report id %s was already used for a different report; use a new id", rep.ID)
			}
			return err
		}
		run, err := c.held(rep)
		if err != nil {
			return err
		}
		// A run that may no longer go on takes no report but its end.
		if typ != "run.end" {
			if err := c.mustGoOn(run); err != nil {
				return err
			}
		}
		if err := c.as(run.AgentID); err != nil {
			return err
		}
		first := c.tx.Seq() + 1
		if err := fn(c, run); err != nil {
			return err
		}
		return c.tx.Insert(c.ctx, core.AppliedChange{WorkspaceID: c.ws, ID: rep.ID, ActorID: run.AgentID, Type: typ, ArgsHash: hash,
			FirstSeq: min(first, c.tx.Seq()), LastSeq: c.tx.Seq(), CreatedAt: c.at, Ref: run.ID})
	})
}

// mustGoOn refuses, as a lost claim, a report of a run that may no longer
// go on (goOn): the computer drops it, and the clock ends it. A run asked
// to stop is the exception: its stop comes first, and its computer may
// renew while it stops the program, to end it stopped.
func (c *cx) mustGoOn(run core.Run) error {
	if run.StopRequestedAt != 0 {
		return nil
	}
	goOn, err := c.reads().goOn(run)
	if err == nil && !goOn {
		return claimLost()
	}
	return err
}

// reply posts a run's last message as its reply: a comment on its task by
// the agent, marked as the run's, for the person the run was for, made by
// the ordinary comment path as the run acts (RunMember, within its reach):
// comment.create's role, read-only, approvals and the task's project all
// hold. One that path refuses is not posted, and the run's last message
// stays on it as its summary. A task in the trash, or gone, gets none.
func (c *cx) reply(run core.Run, final string) error {
	var t core.Task
	there, err := store.Find(c.ctx, c.tx, &t, store.Eq("id", run.TaskID), store.Live)
	if err != nil || !there {
		return err
	}
	var asker core.Member
	if err := c.tx.Get(c.ctx, &asker, store.Eq("user_id", run.AskedBy)); err != nil {
		return err
	}
	as := RunMember(c.actor, asker)
	b := &batch{ctx: c.ctx, e: c.e, tx: c.tx, member: as, scope: Effective(as, Actor{}), now: c.at, run: &run}
	ch := Change{ID: id.New(), Type: "comment.create"}
	rc, err := b.authorize(ch, handlers[ch.Type])
	if err == nil {
		err = rc.mayWriteIn(t.ProjectID)
	}
	if refused := (*Error)(nil); errors.As(err, &refused) {
		return nil
	}
	if err != nil {
		return err
	}
	cm := core.Comment{ID: id.New(), WorkspaceID: c.ws, Kind: core.CommentPlain, AuthorID: run.AgentID, Body: final, CreatedAt: c.at, RunID: run.ID}
	return rc.taskComment(cm, commentCreateArgs{Task: t.ID, Body: final})
}

// holdAccount holds the account a run used after a usage limit: until the
// limit resets when the program said, else for firstHold doubled with
// each usage limit in a row on the account (this one counted), at most
// longestHold.
func (c *cx) holdAccount(run core.Run, resetsAt int64) error {
	if run.AccountID == "" {
		return nil
	}
	until := resetsAt
	if until <= c.at {
		var last []core.Run
		if err := c.tx.List(c.ctx, &last, store.Q{Where: []store.Cond{store.Eq("account_id", run.AccountID), store.In("state", core.EndedRunStates)},
			Order: "-ended_at,id", Limit: 4}); err != nil {
			return err
		}
		hold := firstHold
		for i := 1; i < len(last) && last[i].Reason == core.RunUsageLimit && hold < longestHold; i++ {
			hold *= 2
		}
		until = c.at + min(hold, longestHold).Milliseconds()
	}
	_, err := c.tx.Update(c.ctx, "accounts", map[string]any{"held_until": until, "held_reason": core.RunUsageLimit}, store.Eq("id", run.AccountID))
	return err
}

// signedOut marks a run's program not signed in on the computer that ran
// it, until the computer says otherwise when it registers.
func (c *cx) signedOut(run core.Run) error {
	var r core.Runner
	there, err := store.Find(c.ctx, c.tx, &r, store.Eq("id", run.RunnerID), store.Null("removed_at"))
	if err != nil || !there {
		return err
	}
	for i := range r.Programs {
		if r.Programs[i].Program == run.Program {
			r.Programs[i].SignedIn = false
		}
	}
	_, err = c.tx.Update(c.ctx, "runners", map[string]any{"programs": r.Programs}, store.Eq("id", r.ID))
	return err
}

// cmpErr is err, or when there is none, refused.
func cmpErr(err error, refused *Error) error {
	if err != nil {
		return err
	}
	return refused
}

// cutBytes is s cut to at most n bytes, at a character's start.
func cutBytes(s string, n int) string {
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// runWrite runs fn in one write to a workspace, as the engine itself: a
// change of type typ that no member sent, whose events name the actor fn
// sets (as).
func (e *Engine) runWrite(ctx context.Context, workspaceID, typ string, fn func(c *cx) error) error {
	var seq int64
	moved := false
	err := e.st.Write(ctx, workspaceID, func(tx store.Tx) error {
		c := e.engineCx(ctx, tx, workspaceID, typ)
		if err := fn(c); err != nil {
			return err
		}
		seq, moved = tx.Seq(), len(c.events) > 0
		return nil
	})
	if err == nil && moved && e.OnCommit != nil {
		e.OnCommit(workspaceID, seq)
	}
	return err
}

// engineCx is a change of type typ in tx that no member sent: the
// engine's own, whose events name the actor it sets (as).
func (e *Engine) engineCx(ctx context.Context, tx store.Tx, workspaceID, typ string) *cx {
	c := engineCx(ctx, tx, workspaceID, typ, e.now())
	c.e = e
	return c
}

// engineCx is the engine's own change of type typ in tx at now, made
// outside any Engine (a server's write that removes a computer): it
// seals nothing.
func engineCx(ctx context.Context, tx store.Tx, workspaceID, typ string, now time.Time) *cx {
	return &cx{Resolver: &Resolver{ctx: ctx, db: tx, at: now.UnixMilli()}, tx: tx, ws: workspaceID, system: true,
		change: Change{ID: id.New(), Type: typ}, notified: map[string]bool{}}
}

// as makes the member userID the actor the write's events name.
func (c *cx) as(userID string) error {
	if err := c.tx.Get(c.ctx, &c.actor, store.Eq("user_id", userID)); err != nil {
		return fmt.Errorf("actor %s: %w", userID, err)
	}
	return nil
}
