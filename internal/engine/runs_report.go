// What the agents report of a run they hold: that the program took the
// prompt, and how it ended (what it said on the way is its transcript:
// runs_transcript.go).
// Each report names the claim it is made under: one whose claim is no
// longer the run's is refused (claimLost), and the agents drop the
// run. Each that changes the run carries an id of the agents' making,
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

// Report names the run the agents report on: the run, the claim they
// hold it under, and the report's own id (a lower-case UUID; not needed
// for a transcript's write).
type Report struct {
	ID      string
	RunID   string
	ClaimID string
}

// RunEnd is how the agents say a run ended: done; stopped (only once a
// person asked); or failed, with a reason (one of the failed reasons). The
// program's last message (Final, cut to finalMost), whatever the end, is
// the run's summary, and for a run done its reply on the task.
// SessionState "lost" (SessionLost) says the program could not find the
// session it was to resume; ResetsAt goes with usage_limit. The model the
// program used, its usage at the end and the files that changed in the
// folder while it ran (the first runFilesMost, FilesMore counting the
// rest) are kept on the run.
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

// SessionLost is RunEnd.SessionState when the program could not find the
// session it was to resume: the run's session_lost, and the session given
// up.
const SessionLost = "lost"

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

// AcceptRun records that the program took the prompt: the run is running
// and its conversation's session is the one given (programSession, the
// program's own id), made in folder, with this program, under the claim's
// binding. fresh says the program started afresh after its session was
// lost or could not be resumed here: the conversation's generation grows.
func (e *Engine) AcceptRun(ctx context.Context, workspaceID string, rep Report, programSession, folder string, fresh bool) error {
	if !id.Valid(programSession) {
		return invalid("program_session", "program_session is the program's own session id: a lower-case UUID")
	}
	if folder == "" {
		return invalid("folder", "folder is the path the program's session was made in")
	}
	args := map[string]any{"program_session": programSession, "folder": folder, "fresh": fresh}
	return e.report(ctx, workspaceID, rep, "run.accept", args, func(c *cx, run core.Run) error {
		var conv core.AgentSession
		if err := c.tx.Get(c.ctx, &conv, store.Eq("id", run.SessionID)); err != nil {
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
		if run.State != core.RunClaimed {
			return claimLost()
		}
		// Launched at the latest when its program took the prompt.
		if run.PreparingAt == 0 {
			p.set["preparing_at"] = c.at
		}
		if run.LaunchedAt == 0 {
			p.set["launched_at"] = c.at
		}
		if moved, err := c.move(&run, []string{core.RunClaimed}, p); err != nil || !moved {
			return cmpErr(err, claimLost())
		}
		if err := c.outcomeRunStarts(run); err != nil {
			return err
		}
		_, err := c.tx.Update(c.ctx, "agent_sessions", map[string]any{"native_session": programSession, "session_state": core.SessionOK,
			"folder": folder, "binding": run.Binding, "program": run.Program, "generation": generation, "updated_seq": c.tx.Seq()},
			store.Eq("id", conv.ID))
		return err
	})
}

// EndRun ends the run as the agents say (RunEnd), in one write: the run's
// token is revoked; a run done with a last message posts it as its reply,
// a comment on the task by the agent for the person the run was for, when
// the run may still go on (goOn); a lost session gives the conversation's
// session up; a usage limit holds the account (holdAccount); a missing
// sign-in marks the program not signed in on the host, unless a later
// observation said otherwise (signedOut). What comes next on the
// conversation is then started (end).
func (e *Engine) EndRun(ctx context.Context, workspaceID string, rep Report, end RunEnd) error {
	if err := end.check(failedReasons); err != nil {
		return err
	}
	return e.report(ctx, workspaceID, rep, "run.end", end, func(c *cx, run core.Run) error { return c.endRun(run, end) })
}

// check refuses an end that is wrong in itself, of a failed run whose
// reason is not one of reasons, and makes what it keeps: the model and
// the files cut, the last message blanked of tokens and cut.
func (end *RunEnd) check(reasons []string) error {
	switch end.State {
	case core.RunDone, core.RunStopped:
		if end.Reason != "" {
			return invalid("reason", "a run that is %s gives no reason", end.State)
		}
	case core.RunFailed:
		if !slices.Contains(reasons, end.Reason) {
			return oneOf("reason", "reason a run failed", end.Reason, reasons)
		}
	default:
		return oneOf("state", "state a run ends in", end.State, []string{core.RunDone, core.RunStopped, core.RunFailed})
	}
	if end.SessionState != "" && end.SessionState != core.SessionOK && end.SessionState != SessionLost {
		return oneOf("session_state", "session state", end.SessionState, []string{core.SessionOK, SessionLost})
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
	return nil
}

// endRun ends run as end says (EndRun), in the write c.
func (c *cx) endRun(run core.Run, end RunEnd) error {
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
	lost := end.SessionState == SessionLost
	ended, err := c.end(&run, from, ending{state: end.State, reason: end.Reason, summary: summaryOf(end.Final), resetsAt: end.ResetsAt,
		model: end.Model, usage: end.Usage, files: []core.RunFile(end.Files), filesMore: end.FilesMore, confirmed: true, tellLater: true,
		sessionLost: lost && end.State == core.RunFailed})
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
	if err := c.outcomeOfRun(run); err != nil {
		return err
	}
	if lost {
		if err := c.giveUpSession(store.Eq("id", run.SessionID)); err != nil {
			return err
		}
	}
	switch {
	case end.Reason == core.RunUsageLimit:
		return c.holdAccount(run, end.ResetsAt)
	case end.Reason == core.RunNotSignedIn:
		return c.signedOut(run)
	case run.AcceptedAt != 0:
		return c.unholdAccount(run)
	}
	return nil
}

// held reads the run a report names, refusing it as claimLost when the
// run is no longer held under the report's claim: it ended, went to
// another claim, or its claim no longer holds (ClaimHolds: never taken up
// in time, a stop asked too long ago, reaped), whether or not the clock
// has gone round since.
func (c *cx) held(rep Report) (core.Run, error) {
	return heldIn(c.ctx, c.tx, rep, c.at)
}

// heldIn is held, read through db at now.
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
	case run.ClaimID != rep.ClaimID || !ClaimHolds(run, now):
		return run, claimLost()
	}
	return run, nil
}

// report applies one report that changes the run, of type typ with args
// (what a resent report must repeat): a report whose id was applied already
// is answered as done; then the claim must still hold (held), and fn
// writes, as the engine in the agent's name.
func (e *Engine) report(ctx context.Context, workspaceID string, rep Report, typ string, args any, fn func(c *cx, run core.Run) error) error {
	return e.reportBy(ctx, e.st.Write, workspaceID, rep, typ, args, fn)
}

// writer is a write to one workspace: the store's own, or a fenced one
// (Hold.Write).
type writer func(ctx context.Context, workspaceID string, fn func(store.Tx) error) error

// reportBy is report, written by write.
func (e *Engine) reportBy(ctx context.Context, write writer, workspaceID string, rep Report, typ string, args any, fn func(c *cx, run core.Run) error) error {
	if !id.Valid(rep.ID) {
		return invalid("id", "a report needs an id of the agents' making (a lower-case UUID); sending it again with the same id is then safe")
	}
	// A report's id is its run's and claim's: the same id sent for another
	// of them is another report, refused.
	raw, err := json.Marshal(map[string]any{"run": rep.RunID, "claim": rep.ClaimID, "args": args})
	if err != nil {
		return err
	}
	hash := e.keyedHash(argsHash(Change{Type: typ, Args: raw}))
	return e.runWriteBy(ctx, write, workspaceID, typ, func(c *cx) error {
		c.change.ID = rep.ID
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
// go on (goOn): the agents drop it, and the clock ends it. A run asked
// to stop is the exception: its stop comes first, and the agents may go on
// reporting while they stop the program, to end it stopped.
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
// message.create's role, read-only, approvals and the task's project all
// hold. One that path refuses is not posted, and the run's last message
// stays on it as its summary. A task in the trash, or gone, gets none.
func (c *cx) reply(run core.Run, final string) error {
	t, there, err := WorkOf(c.ctx, c.tx, run.ThreadID, store.Live)
	if err != nil || !there {
		return err
	}
	var asker core.Member
	if err := c.tx.Get(c.ctx, &asker, store.Eq("user_id", run.AskedBy)); err != nil {
		return err
	}
	as := RunMember(c.actor, asker)
	b := &batch{ctx: c.ctx, e: c.e, tx: c.tx, member: as, scope: Effective(as, Actor{}), now: c.at, run: &run}
	ch := Change{ID: id.New(), Type: "message.create"}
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
	cm := core.Message{ID: id.New(), WorkspaceID: c.ws, Kind: core.MessagePlain, AuthorID: run.AgentID, Body: final, CreatedAt: c.at, RunID: run.ID}
	return rc.workMessage(cm, t, commentCreateArgs{Body: final})
}

// holdAccount holds the account a run used after a usage limit (design
// note v3.2, 3.3): until the limit resets when the program said (at most
// holdResetMost ahead), else for firstHold doubled with each usage limit
// in a row on the account (this one counted), at most longestHold. Only a
// limit of a sign-in observation later than the account's last word
// (limit_seq) writes: an older run's end changes nothing.
func (c *cx) holdAccount(run core.Run, resetsAt int64) error {
	var a core.Account
	if there, err := store.Find(c.ctx, c.tx, &a, store.Eq("id", run.AccountID)); err != nil || !there || a.LimitSeq >= run.LoginSeq {
		return err
	}
	until := min(resetsAt, c.at+holdResetMost.Milliseconds())
	if until <= c.at {
		hold := firstHold
		for i := 0; i < a.LimitStreak && hold < longestHold; i++ {
			hold *= 2
		}
		until = c.at + min(hold, longestHold).Milliseconds()
	}
	_, err := c.tx.Update(c.ctx, "accounts", map[string]any{"held_until": until, "held_reason": core.RunUsageLimit, "limit_streak": a.LimitStreak + 1,
		"limit_seq": run.LoginSeq}, store.Eq("id", a.ID), store.Lt("limit_seq", run.LoginSeq))
	return err
}

// unholdAccount is a success after an accept: the account's streak of
// usage limits ends, and a hold that has run out is cleared, when the run's
// sign-in observation is later than the account's last word.
func (c *cx) unholdAccount(run core.Run) error {
	var a core.Account
	if there, err := store.Find(c.ctx, c.tx, &a, store.Eq("id", run.AccountID)); err != nil || !there || a.LimitSeq >= run.LoginSeq ||
		a.HeldUntil > c.at {
		return err
	}
	_, err := c.tx.Update(c.ctx, "accounts", map[string]any{"held_until": nil, "held_reason": nil, "limit_streak": 0, "limit_seq": run.LoginSeq},
		store.Eq("id", a.ID), store.Lt("limit_seq", run.LoginSeq))
	return err
}

// signedOut marks a run's program not signed in on the host, at the
// run's sign-in observation and the end's phase: a later observation's
// word, or this one's at a later phase, stands.
func (c *cx) signedOut(run core.Run) error {
	set := map[string]any{"signed_in": false, "signed_seq": run.LoginSeq, "signed_phase": core.SignedByEnd, "checked_at": c.at}
	if _, err := c.tx.Update(c.ctx, "host_logins", set, store.Eq("account_id", run.AccountID), store.Lt("signed_seq", run.LoginSeq)); err != nil {
		return err
	}
	_, err := c.tx.Update(c.ctx, "host_logins", set, store.Eq("account_id", run.AccountID), store.Eq("signed_seq", run.LoginSeq),
		store.Lt("signed_phase", core.SignedByEnd))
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
	return e.runWriteBy(ctx, e.st.Write, workspaceID, typ, fn)
}

// runWriteBy is runWrite, written by write.
func (e *Engine) runWriteBy(ctx context.Context, write writer, workspaceID, typ string, fn func(c *cx) error) error {
	var seq int64
	moved := false
	err := write(ctx, workspaceID, func(tx store.Tx) error {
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
// outside any Engine: it seals nothing.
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
