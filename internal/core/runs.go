// Runs: the queue of agents' work. A conversation is one agent on one
// task; a run is one turn of it, which the server's agents claim and
// start the agent's program for. The rules that move them live in the
// engine (internal/engine/runs.go).

package core

import "encoding/json"

// Run states. requested, claimed and running are open: a conversation has
// at most one open run. not_started is a run that never opened: the wake
// rule or a claim said why nothing started (Reason).
const (
	RunRequested  = "requested"   // waiting for a computer of the person it is for
	RunClaimed    = "claimed"     // a computer took it; its program has not taken the prompt yet
	RunRunning    = "running"     // the program took the prompt
	RunDone       = "done"        // the program finished
	RunFailed     = "failed"      // Reason says why
	RunStopped    = "stopped"     // a person asked it to stop (StopRequestedBy)
	RunNotStarted = "not_started" // never opened; Reason says why
)

// OpenRunStates are the states of an open run.
var OpenRunStates = []string{RunRequested, RunClaimed, RunRunning}

// EndedRunStates are the states of a run that opened and ended.
var EndedRunStates = []string{RunDone, RunFailed, RunStopped}

// Why a run did not start or failed (Run.Reason).
const (
	// not_started
	RunNoAsker          = "no_asker"          // the item was made by an agent outside any run: nobody it is for
	RunNoProgram        = "no_program"        // the agent has no program chosen
	RunCircles          = "circles"           // agents went round and round in its line of work (Run.Root)
	RunCapped           = "run_cap"           // of old rows alone: an hourly limit there was
	RunNoProgress       = "no_progress"       // of old rows alone: the agent's last two runs on the task changed nothing
	RunNoLongerAsked    = "no_longer_asked"   // when a computer took it, nothing it carried still asked anything
	RunWorkspaceDeleted = "workspace_deleted" // its workspace went to the trash before it started
	// failed
	RunStartFailed  = "start_failed"  // it could not be started, three times
	RunProgramError = "program_error" // the program failed after it began to work
	RunIdle         = "idle"          // no output for the idle limit
	RunTimeLimit    = "time_limit"    // past its time limit
	RunInterrupted  = "interrupted"   // the agents stopped, or lost it, while it worked
	RunUsageLimit   = "usage_limit"   // the program's usage limit (ResetsAt when known)
	RunNotSignedIn  = "not_signed_in" // the program is not signed in on the host
)

// Why a requested run waits: the agents have not taken it yet, and this
// says why (WaitsFor.Reason). The first four keep it from starting
// whatever the install offers; the rest are the install's, each closer to
// taking it than the one before (design note v3.2, 3.4; the hold's own,
// agents_elsewhere and quiet, and source_changing come with them).
const (
	WaitsAgentOff            = "agent_off"             // its agent is suspended or no longer a member
	WaitsNoProgram           = "no_program"            // its agent has no program chosen
	WaitsNoLongerAsked       = "no_longer_asked"       // nothing asks it any more, or its task, project or person no longer stands: it ends without starting
	WaitsBlocked             = "blocked"               // a task that blocks its task is not closed, or its work is not in its base yet (WaitsFor.Task)
	WaitsGoal                = "goal"                  // nobody has agreed yet to what its task's epic must deliver
	WaitsNoSource            = "no_source"             // its project has no source
	WaitsSourceNotReady      = "source_not_ready"      // its project's source is not ready
	WaitsAgentsOff           = "agents_off"            // the install's agents are turned off
	WaitsNotInstalled        = "not_installed"         // the agent's program is not installed on the host
	WaitsNotSignedIn         = "not_signed_in"         // the program is not signed in there
	WaitsNoAccountKey        = "no_account_key"        // its agent's API-key account has no key that can be read, or one that was refused
	WaitsPaused              = "paused"                // the install's agents are paused
	WaitsWorkspaceNotAllowed = "workspace_not_allowed" // the install admin has not allowed agents in this workspace
	WaitsWorkspaceOff        = "workspace_off"         // the workspace's admins turned agents off
	WaitsAccountHeld         = "account_held"          // the program's account is held (Until)
	WaitsWorkspaceBusy       = "workspace_busy"        // the workspace runs as many runs at once as its limit allows
	WaitsBusy                = "busy"                  // the agents run as many runs as they take at once
	WaitsChatBusy            = "chat_busy"             // another reply is in progress in its chat
	WaitsSourceBusy          = "source_busy"           // another run works in the source's folder itself
	WaitsTreeBusy            = "tree_busy"             // another run works in the task's worktree

	// The host's own reasons (design note v3.2, 3.4).
	WaitsSourceChanging  = "source_changing"  // the project's source is being changed (an open source_* request)
	WaitsAgentsElsewhere = "agents_elsewhere" // another server holds the agents
	WaitsQuiet           = "quiet"            // the agents were just taken: their recovery pass, and the 30 s after a rebind or a restore
	WaitsTreeUnknown     = "tree_unknown"     // the task's worktree is not known to be as Quadit made it
	WaitsTreeForeign     = "tree_foreign"     // the task's worktree is of another binding
	WaitsTreeLost        = "tree_lost"        // the task's worktree was lost, and no one accepted the loss
	WaitsMergeUnresolved = "merge_unresolved" // a merge into the source's checkout is unresolved
	// Container isolation waits (Phase 5D, E46).
	WaitsNeedsAPIKeyAccount = "needs_api_key_account" // container isolation requires an api_key account, not host_login
	WaitsNoContainerImage   = "no_container_image"    // container isolation is on, but neither the account nor install sets an image
)

// Why a task that blocks a run's task keeps it waiting (WaitsFor.Cause):
// it is open; or it is closed and its work may not be in its base yet: a
// run of it is at work (working), its live worktree holds commits not in
// its base (not_merged), or what its worktree holds is not known
// (not_known); or its work was merged into another branch than the one the
// waiting task goes into, and has not reached that yet (elsewhere).
const (
	BlockedOpen      = "open"
	BlockedWorking   = "working"
	BlockedNotMerged = "not_merged"
	BlockedNotKnown  = "not_known"
	BlockedElsewhere = "elsewhere"
)

// BlockedCauses are every cause of a blocked wait: the web app has words
// for each (cmd/webtypes writes them out for it).
var BlockedCauses = []string{BlockedOpen, BlockedWorking, BlockedNotMerged, BlockedNotKnown, BlockedElsewhere}

// RunStates are every state a run can be in; RunReasons every reason a run
// did not start or failed; WaitsReasons every reason a requested run waits,
// in the order above (the engine ranks a computer's reasons by it). The web
// app has words for each: cmd/webtypes writes them out for it.
var (
	RunStates    = []string{RunRequested, RunClaimed, RunRunning, RunDone, RunFailed, RunStopped, RunNotStarted}
	RunReasons   = []string{RunNoAsker, RunNoProgram, RunCircles, RunCapped, RunNoProgress, RunNoLongerAsked, RunStartFailed, RunProgramError, RunIdle, RunTimeLimit, RunInterrupted, RunUsageLimit, RunNotSignedIn, RunWorkspaceDeleted}
	WaitsReasons = []string{WaitsAgentOff, WaitsNoProgram, WaitsNoLongerAsked, WaitsBlocked, WaitsGoal, WaitsNoSource, WaitsSourceNotReady,
		WaitsSourceChanging, WaitsAgentsOff, WaitsAgentsElsewhere, WaitsQuiet, WaitsNotInstalled, WaitsNeedsAPIKeyAccount, WaitsNoAccountKey, WaitsNotSignedIn,
		WaitsNoContainerImage, WaitsPaused,
		WaitsWorkspaceNotAllowed, WaitsWorkspaceOff, WaitsAccountHeld, WaitsWorkspaceBusy,
		WaitsBusy, WaitsChatBusy, WaitsSourceBusy, WaitsTreeBusy, WaitsTreeUnknown, WaitsTreeForeign, WaitsTreeLost, WaitsMergeUnresolved}
)

// ClaimGiveUp is a claim given up (Run.ClaimEnd): its run goes back to
// requested at its reap, unless it was launched.
const ClaimGiveUp = "give_up"

// Conversation session states.
const (
	SessionNone = "none" // no program session yet
	SessionOK   = "ok"   // the program's session can be resumed where it was made, under its binding
)

// TokenRun is the kind of a run's own token (APIToken.RunID): it acts as
// the run's agent, held to the person the run is for, while the run is
// claimed or running.
const TokenRun = "run"

// AgentSession is one agent on one task: the program's session the runs
// of it go on in, the folder it was made in and the binding whose program
// home keeps it, and a generation that grows each time the session is
// started afresh. It is the server's, not a synced row: a run carries what
// a page shows of it.
type AgentSession struct {
	ID            string   `json:"id" db:"id"`
	WorkspaceID   string   `json:"-" db:"workspace_id"`
	ThreadID      ThreadID `json:"thread_id" db:"thread_id"` // a task's or a chat's
	AgentID       string   `json:"agent_id" db:"agent_id"`
	Program       string   `json:"program,omitempty" db:"program"`
	NativeSession string   `json:"native_session,omitempty" db:"native_session"` // the program's own session id
	SessionState  string   `json:"session_state" db:"session_state"`             // one of the Session* states
	// Folder is the folder the session was made in, "" with no session: a
	// session is found by the path it was made in. Binding is the binding
	// whose program home keeps it (0, null, with none): another binding's
	// is not resumed.
	Folder  string `json:"folder,omitempty" db:"folder"`
	Binding int64  `json:"binding,omitempty" db:"binding,null"`
	// FileMark and Plan are what the session's last run left of its
	// transcript file and its plan, for the next run of the session.
	FileMark   string          `json:"-" db:"file_mark"`
	Plan       json.RawMessage `json:"-" db:"plan,json"`
	Generation int             `json:"generation" db:"generation"`
	// SeenSeq is the seq of the last message the program was given in this
	// session: a chat's next run is told what was said after it.
	SeenSeq int64 `json:"-" db:"seen_seq"`
	// ReviewID is the review this conversation is, "" for the agent's own
	// in the thread: the one its messages there go to.
	ReviewID   string `json:"-" db:"review_id,null"`
	CreatedAt  int64  `json:"created_at" db:"created_at"`
	UpdatedSeq int64  `json:"updated_seq" db:"updated_seq"`
}

// ParkedSession is a session a conversation has with another program than
// the one it goes on with now (AgentSession), its fields as they are there:
// it is gone on in when its program is chosen again.
type ParkedSession struct {
	SessionID     string          `json:"session_id" db:"session_id"`
	WorkspaceID   string          `json:"-" db:"workspace_id"`
	ThreadID      ThreadID        `json:"thread_id" db:"thread_id"`
	Program       string          `json:"program" db:"program"`
	NativeSession string          `json:"native_session" db:"native_session"`
	Folder        string          `json:"folder" db:"folder"`
	Binding       int64           `json:"binding" db:"binding"`
	FileMark      string          `json:"-" db:"file_mark"`
	Plan          json.RawMessage `json:"-" db:"plan,json"`
	SeenSeq       int64           `json:"-" db:"seen_seq"`
}

// Run is one turn of a conversation, for one person (AskedBy): the
// inbox items it carries are attached to it (Notification.RunID).
type Run struct {
	ID          string   `json:"id" db:"id"`
	WorkspaceID string   `json:"-" db:"workspace_id"`
	SessionID   string   `json:"session_id" db:"session_id"`
	ThreadID    ThreadID `json:"thread_id" db:"thread_id"`        // its session's
	AgentID     string   `json:"agent_id" db:"agent_id"`          // its session's
	ProjectID   string   `json:"project_id" db:"project_id,null"` // where it worked; "" for a chat of no project
	State       string   `json:"state" db:"state"`                // one of the Run* states
	Reason      string   `json:"reason" db:"reason"`              // not_started and failed: one of the reasons
	// The item that caused it: its feed position and type (0 and the type
	// of the run it continues, for a run that continues one).
	CauseSeq  int64  `json:"cause_seq,omitempty" db:"cause_seq"`
	CauseType string `json:"cause_type,omitempty" db:"cause_type"`
	// ByAgent says an agent's words caused it (in a run of its own): such
	// runs may go in circles.
	ByAgent bool `json:"by_agent" db:"by_agent"`
	// AskedBy is the person it is for, "" only for a run that did not
	// start for want of one (RunNoAsker).
	AskedBy string `json:"asked_by,omitempty" db:"asked_by,null"`
	// ContinuesRun is the run this one goes on from, in its session, after a
	// usage limit, a sign-in or a stop of Quadit ended it once its program had
	// taken the prompt.
	ContinuesRun string `json:"continues_run,omitempty" db:"continues_run,null"`
	// RetryOf is the run a person asked again (run.retry) that this one
	// is: it is placed where it was asked again, and its prompt says so.
	RetryOf string `json:"retry_of,omitempty" db:"retry_of,null"`
	// Restarts is how many times in a row its work went on by itself after
	// Quadit stopped under it: 0 for a run a person or an agent asked for.
	Restarts int `json:"restarts,omitempty" db:"restarts"`
	// QuietSince is since when nothing came of its agent, which Quadit asked
	// to look at what it waits for and which did not answer; 0 while the
	// agent is heard from. It means nothing once the run ended.
	QuietSince int64 `json:"quiet_since,omitempty" db:"quiet_since,null"`
	// Line is the first run of the chain of continuations this one is of,
	// set when it is made: its own id for an ordinary run (LineOf), its
	// predecessor's line for a continuation. What a line was asked is the
	// items of its runs.
	Line string `json:"-" db:"line,null"`
	// Root is the run its line of work goes back to: the one a person's own
	// words started, whichever agents and tasks came between; its own id for
	// that run. Moved says it left something new, or that its person wrote
	// to it as it worked; of one stopped in circles, that its line went on.
	Root       string `json:"-" db:"root,null"`
	Moved      bool   `json:"-" db:"moved"`
	Generation int    `json:"generation" db:"generation"` // the conversation's, when it was accepted
	// The claim: the account it runs under and the sign-in observation it
	// was granted at (LoginSeq), the claim's own id (each report names it),
	// the hold's fence and binding it was granted under, the session's
	// generation it was granted at, which every write of the run's to its
	// session names (SessionGen; the accept of a fresh session moves the
	// session's row, and Generation, one past it), ClaimEnd "give_up" when the
	// claim is to end, and which attempt it is. The claim's columns stay
	// until it is reaped (ReapedAt), the run ended or not.
	AccountID  string `json:"-" db:"account_id,null"`
	LoginSeq   int64  `json:"-" db:"login_seq"`
	ClaimID    string `json:"-" db:"claim_id,null"`
	Fence      int64  `json:"-" db:"fence"`
	Binding    int64  `json:"-" db:"binding"`
	ClaimEnd   string `json:"-" db:"claim_end"`
	SessionGen int    `json:"-" db:"session_gen"`
	// GivenSeq is the feed's position its grant read at: what was said in a
	// chat after it, the run was not told.
	GivenSeq int64  `json:"-" db:"given_seq"`
	Attempt  int    `json:"attempt" db:"attempt"`
	Program  string `json:"program,omitempty" db:"program"`
	// ProgramSession is the program's own session id. It is the computer's
	// business: no read of a task or the feed shows it.
	ProgramSession string `json:"-" db:"program_session"`
	// Changes is how many changes were made with its token, its own reply
	// and the computer's reports apart: 0 is a run that changed nothing.
	Changes int `json:"changes" db:"changes"`
	// TasksMade is how many tasks were made with its token: at most
	// RunTasksMost. The server's own count, sent nowhere.
	TasksMade   int   `json:"-" db:"tasks_made"`
	RequestedAt int64 `json:"requested_at" db:"requested_at"`
	ClaimedAt   int64 `json:"claimed_at,omitempty" db:"claimed_at,null"`
	PreparingAt int64 `json:"-" db:"preparing_at,null"`
	LaunchedAt  int64 `json:"-" db:"launched_at,null"`
	AcceptedAt  int64 `json:"accepted_at,omitempty" db:"accepted_at,null"`
	// HeardAt is when the last message its agent took while it worked was
	// written: of its person's, it heard those up to then.
	HeardAt int64 `json:"heard_at,omitempty" db:"heard_at,null"`
	EndedAt int64 `json:"ended_at,omitempty" db:"ended_at,null"`
	// ReapedAt is when nothing of the claim was left on its host: until
	// then a run that ended may still hold up new work. The feed tells it
	// only of a run stopped unconfirmed, whose readers wait to know.
	ReapedAt int64 `json:"reaped_at,omitempty" db:"reaped_at,null"`
	// ReviewID is the review the run carries out; "" for any other run.
	ReviewID string `json:"review_id,omitempty" db:"review_id,null"`
	// SessionLost says the program could not find the session the run was
	// to resume: the session was given up.
	SessionLost     bool  `json:"-" db:"session_lost"`
	StopRequestedAt int64 `json:"stop_requested_at,omitempty" db:"stop_requested_at,null"`
	// NotBefore is a busy host lock met before the launch: the claim was
	// given up and the run went back to requested, not granted again before
	// then; BusyReason (WaitsSourceBusy or WaitsTreeBusy) says which lock,
	// BusyCount how many times in a row, which the backoff grows with. Only
	// a requested run, or a claimed one not launched, carries it.
	NotBefore       int64  `json:"-" db:"not_before,null"`
	BusyReason      string `json:"-" db:"busy_reason,null"`
	BusyCount       int    `json:"-" db:"busy_count"`
	StopRequestedBy string `json:"stop_requested_by,omitempty" db:"stop_requested_by,null"`
	// ResetsAt is when a limit lifts: for usage_limit, when the program said
	// its limit resets.
	ResetsAt int64 `json:"resets_at,omitempty" db:"resets_at,null"`
	// Place is where it works in its project's source: the source's mode
	// when it was claimed, and in a worktree source the task's branch and
	// its base.
	Place   *RunPlace `json:"place,omitempty" db:"place,json"`
	Summary string    `json:"summary,omitempty" db:"summary"`
	// What its computer said of it: the model its program used (at accept
	// or at the end), the usage at the end, and the files that changed in
	// its folder while it ran, the first 200 of them, FilesMore
	// counting the rest.
	Model     string    `json:"model,omitempty" db:"model"`
	Usage     *RunUsage `json:"usage,omitempty" db:"usage,json"`
	Files     []RunFile `json:"files,omitempty" db:"files,json"`
	FilesMore int       `json:"files_more,omitempty" db:"files_more"`
	// Forced says a person asked the run killed at once (a force stop),
	// ForcedAt when, which the server's clock counts from. StopConfirmed,
	// on every run that ended stopped and on no other, says whether its
	// computer reported that end itself: false when the server ended it
	// (the claim ran out, or no program had started), which says nothing
	// of whether a program is gone.
	Forced        bool  `json:"forced,omitempty" db:"forced"`
	ForcedAt      int64 `json:"-" db:"forced_at,null"`
	StopConfirmed *bool `json:"stop_confirmed,omitempty" db:"stop_confirmed"`
	UpdatedSeq    int64 `json:"updated_seq" db:"updated_seq"`
}

// RunPlace is where a run works in its project's source: in the folder
// itself (in_place), or in its task's worktree on Branch, made from Base.
type RunPlace struct {
	Mode   string `json:"mode"` // one of FolderModes, or PlaceMain for a chat's run in a worktree folder
	Branch string `json:"branch,omitempty"`
	Base   string `json:"base,omitempty"`
}

// ModeOf is the folder mode a run's place says, in_place for a run with
// none (claimed before folders had modes).
func ModeOf(p *RunPlace) string {
	if p == nil || p.Mode == "" {
		return FolderInPlace
	}
	return p.Mode
}

// RunUsage is what a run's program told of what it used. Every field is
// optional: one left out (or zero) was not told.
type RunUsage struct {
	Model            string  `json:"model,omitempty"`
	InputTokens      int64   `json:"input_tokens,omitempty"`
	OutputTokens     int64   `json:"output_tokens,omitempty"`
	CacheReadTokens  int64   `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int64   `json:"cache_write_tokens,omitempty"`
	ContextTokens    int64   `json:"context_tokens,omitempty"` // of the context window, in use: the meter
	ContextWindow    int64   `json:"context_window,omitempty"` // the meter's whole
	CostUSD          float64 `json:"cost_usd,omitempty"`       // only when the program tells it
	Turns            int     `json:"turns,omitempty"`
}

// RunFile is a file that changed in a run's folder while it ran, with the
// lines added and removed.
type RunFile struct {
	// Project is the key of the project whose folder the file is in, for
	// a workspace chat, which has every project's folder.
	Project string `json:"project,omitempty"`
	Path    string `json:"path"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

// Kinds of a run's transcript item (RunItem.Kind).
const (
	ItemText     = "text"     // the agent's words, Markdown
	ItemTool     = "tool"     // a tool call and its result
	ItemSubagent = "subagent" // a subagent the agent started; its items name it as parent
	ItemThinking = "thinking" // the agent thought (no text: programs do not tell it)
	ItemNotice   = "notice"   // the computer's own line: a stage, a retry, a compaction, a warning
	ItemPlan     = "plan"     // the agent's to-do list: an entry a line ([ ], [~], [x]), titled "N of M done"
)

// States of a transcript item (RunItem.State).
const (
	ItemRunning = "running"
	ItemOK      = "ok"
	ItemFailed  = "failed"
)

// Stages of a running run, as its computer tells them (RunTranscript.Stage).
const (
	StagePreparing = "preparing" // the folder and its lock
	StageResuming  = "resuming"  // the program started on its session, nothing from it yet
	StageStarting  = "starting"  // the program started afresh, nothing from it yet
	StageWorking   = "working"   // its first event came
)

// RunItemKinds, RunItemStates and RunStages are every kind, state and
// stage above.
var (
	RunItemKinds  = []string{ItemText, ItemTool, ItemSubagent, ItemThinking, ItemNotice, ItemPlan}
	RunItemStates = []string{ItemRunning, ItemOK, ItemFailed}
	RunStages     = []string{StagePreparing, StageResuming, StageStarting, StageWorking}
)

// RunItem is one thing a run's program did, in its transcript: kept beside
// the workspace's feed, written by the computer holding the run, which may
// write it again as it goes on (a tool call that ended, text that grew).
// Ordinal is the computer's, in the order things began; Rev is the run's
// rev at the item's last write (RunTranscript.Rev).
type RunItem struct {
	WorkspaceID string `json:"-" db:"workspace_id"`
	RunID       string `json:"-" db:"run_id"`
	Ordinal     int64  `json:"ordinal" db:"ordinal"`
	Rev         int64  `json:"rev" db:"rev"`
	Kind        string `json:"kind" db:"kind"` // one of RunItemKinds
	// Parent is the ordinal of the subagent item this happened inside; 0
	// (left out) at the top.
	Parent    int64        `json:"parent,omitempty" db:"parent,null"`
	State     string       `json:"state" db:"state"`              // one of RunItemStates
	Tool      string       `json:"tool,omitempty" db:"tool"`      // the program's name for the tool: tool and subagent items only
	Title     string       `json:"title,omitempty" db:"title"`    // one line: what it is
	Body      string       `json:"body,omitempty" db:"body"`      // the words, the end of a tool's output or an edit's diff, a subagent's result
	Meta      *RunItemMeta `json:"meta,omitempty" db:"meta,json"` // small facts, all optional
	StartedAt int64        `json:"started_at,omitempty" db:"started_at,null"`
	EndedAt   int64        `json:"ended_at,omitempty" db:"ended_at,null"`
}

// RunItemMeta is the small facts of a transcript item, every one optional.
type RunItemMeta struct {
	Path    string `json:"path,omitempty"`    // the file an edit or a read is of
	Added   int    `json:"added,omitempty"`   // an edit's lines added
	Removed int    `json:"removed,omitempty"` // and removed
	Exit    *int   `json:"exit,omitempty"`    // a command's exit code: 0 is told
	Cut     bool   `json:"cut,omitempty"`     // the body is a part of what was said
	MS      int64  `json:"ms,omitempty"`      // how long it took
	Before  int64  `json:"before,omitempty"`  // a compaction's tokens before
	After   int64  `json:"after,omitempty"`   // and after
}

// RunItemHead is a transcript item as a write's checks read it: where it
// is and what kind, none of what it says.
type RunItemHead struct {
	RunID   string `db:"run_id"`
	Ordinal int64  `db:"ordinal"`
	Kind    string `db:"kind"`
}

// RunTranscript is the head of a run's transcript: its rev (each write to
// the transcript takes the next), the latest usage and stage its computer
// told, and when it was last written.
type RunTranscript struct {
	RunID       string    `json:"run_id" db:"run_id"`
	WorkspaceID string    `json:"-" db:"workspace_id"`
	Rev         int64     `json:"rev" db:"rev"`
	Usage       *RunUsage `json:"usage,omitempty" db:"usage,json"`
	Stage       string    `json:"stage,omitempty" db:"stage"` // one of RunStages
	UpdatedAt   int64     `json:"updated_at" db:"updated_at"`
	// Batches are the runner's last writes, by batch id: one sent again
	// is taken once, the id with other contents refused.
	Batches []TranscriptBatch `json:"-" db:"batches,json"`
}

// TranscriptBatch is a transcript write the runner sent: its id and a
// digest of what it carried.
type TranscriptBatch struct {
	ID     string `json:"id"`
	Digest string `json:"digest"`
}

// TranscriptBatchesKept is how many of a run's last writes are kept by
// their batch: the runner has one in flight at most, and a write of its
// session's list between.
const TranscriptBatchesKept = 8

// RunHead is a run as the queue's scans read it (the clock, a claim): all
// that says where it stands, none of what it said (its summary, usage
// and files), read from the same table in fewer columns.
type RunHead struct {
	ID              string    `db:"id"`
	WorkspaceID     string    `db:"workspace_id"`
	SessionID       string    `db:"session_id"`
	ThreadID        ThreadID  `db:"thread_id"`
	AgentID         string    `db:"agent_id"`
	ProjectID       string    `db:"project_id,null"`
	State           string    `db:"state"`
	Reason          string    `db:"reason"`
	CauseSeq        int64     `db:"cause_seq"`
	CauseType       string    `db:"cause_type"`
	ByAgent         bool      `db:"by_agent"`
	AskedBy         string    `db:"asked_by,null"`
	ContinuesRun    string    `db:"continues_run,null"`
	RetryOf         string    `db:"retry_of,null"`
	Restarts        int       `db:"restarts"`
	Line            string    `db:"line,null"`
	Root            string    `db:"root,null"`
	AccountID       string    `db:"account_id,null"`
	LoginSeq        int64     `db:"login_seq"`
	ClaimID         string    `db:"claim_id,null"`
	Fence           int64     `db:"fence"`
	Binding         int64     `db:"binding"`
	ClaimEnd        string    `db:"claim_end"`
	SessionGen      int       `db:"session_gen"`
	Attempt         int       `db:"attempt"`
	Program         string    `db:"program"`
	RequestedAt     int64     `db:"requested_at"`
	ClaimedAt       int64     `db:"claimed_at,null"`
	PreparingAt     int64     `db:"preparing_at,null"`
	LaunchedAt      int64     `db:"launched_at,null"`
	AcceptedAt      int64     `db:"accepted_at,null"`
	ReapedAt        int64     `db:"reaped_at,null"`
	StopRequestedAt int64     `db:"stop_requested_at,null"`
	ForcedAt        int64     `db:"forced_at,null"`
	QuietSince      int64     `db:"quiet_since,null"`
	NotBefore       int64     `db:"not_before,null"`
	BusyReason      string    `db:"busy_reason,null"`
	BusyCount       int       `db:"busy_count"`
	Place           *RunPlace `db:"place,json"`
	ReviewID        string    `db:"review_id,null"`
	UpdatedSeq      int64     `db:"updated_seq"`
}

// Run is the run h is the head of, with what it said left empty.
func (h RunHead) Run() Run {
	return Run{ID: h.ID, WorkspaceID: h.WorkspaceID, SessionID: h.SessionID, ThreadID: h.ThreadID, AgentID: h.AgentID, ProjectID: h.ProjectID,
		State: h.State, Reason: h.Reason, CauseSeq: h.CauseSeq, CauseType: h.CauseType, ByAgent: h.ByAgent, AskedBy: h.AskedBy, ContinuesRun: h.ContinuesRun, RetryOf: h.RetryOf, Restarts: h.Restarts, Line: h.Line, Root: h.Root,
		AccountID: h.AccountID, LoginSeq: h.LoginSeq, ClaimID: h.ClaimID, Fence: h.Fence, Binding: h.Binding, ClaimEnd: h.ClaimEnd, SessionGen: h.SessionGen,
		Attempt: h.Attempt, Program: h.Program, RequestedAt: h.RequestedAt, ClaimedAt: h.ClaimedAt, PreparingAt: h.PreparingAt, LaunchedAt: h.LaunchedAt,
		AcceptedAt: h.AcceptedAt, ReapedAt: h.ReapedAt, StopRequestedAt: h.StopRequestedAt, Forced: h.ForcedAt != 0, ForcedAt: h.ForcedAt, QuietSince: h.QuietSince,
		NotBefore: h.NotBefore, BusyReason: h.BusyReason, BusyCount: h.BusyCount, Place: h.Place, ReviewID: h.ReviewID, UpdatedSeq: h.UpdatedSeq}
}

// LineOf is the line run is of (Run.Line): a run made before lines were
// kept, with none, is its own.
func LineOf(run Run) string {
	if run.Line != "" {
		return run.Line
	}
	return run.ID
}

// Open reports whether the run is open: requested, claimed or running.
func (r Run) Open() bool {
	return r.State == RunRequested || r.State == RunClaimed || r.State == RunRunning
}
