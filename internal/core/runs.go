// Runs: the queue of agents' work. A conversation is one agent on one
// task; a run is one turn of it, which a person's computer claims and
// starts the agent's program for. The rules that move them live in the
// engine (internal/engine/runs.go).

package core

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
	RunNoAsker       = "no_asker"        // the item was made by an agent outside any run: nobody it is for
	RunNoProgram     = "no_program"      // the agent has no program chosen
	RunCapped        = "run_cap"         // too many runs an agent asked for in the last hour (ResetsAt)
	RunNoProgress    = "no_progress"     // the agent's last two runs on the task changed nothing
	RunNoLongerAsked = "no_longer_asked" // when a computer took it, nothing it carried still asked anything
	// failed
	RunStartFailed  = "start_failed"  // it could not be started, three times
	RunProgramError = "program_error" // the program failed after it began to work
	RunIdle         = "idle"          // no output for the idle limit
	RunTimeLimit    = "time_limit"    // past its time limit
	RunInterrupted  = "interrupted"   // its computer stopped, or was lost, while it worked
	RunUsageLimit   = "usage_limit"   // the program's usage limit (ResetsAt when known)
	RunNotSignedIn  = "not_signed_in" // the program is not signed in on the computer
)

// Why a requested run waits: no computer of the person it is for has taken
// it yet, and the one closest to taking it says why (WaitsFor.Reason). The
// first four keep every computer from it, whatever each has; the rest are
// a computer's, each closer to taking it than the one before.
const (
	WaitsAgentOff      = "agent_off"       // its agent is suspended or no longer a member
	WaitsNoProgram     = "no_program"      // its agent has no program chosen
	WaitsNoLongerAsked = "no_longer_asked" // nothing asks it any more, or its task, project or person no longer stands: it ends without starting
	WaitsBlocked       = "blocked"         // a task that blocks its task is not closed, or its work is not in its base yet (WaitsFor.Task)
	WaitsNoComputer    = "no_computer"     // the person has no computer that runs agents
	WaitsNoFolder      = "no_folder"       // no computer of theirs has a folder for the project
	WaitsNotInstalled  = "not_installed"   // the agent's program is not installed on the computer
	WaitsNotSignedIn   = "not_signed_in"   // the program is not signed in there
	WaitsPaused        = "paused"          // the computer is paused
	WaitsAccountHeld   = "account_held"    // the program's account there is held (Until)
	WaitsBusy          = "busy"            // the computer runs as many runs as it takes at once
	WaitsFolderBusy    = "folder_busy"     // another run works in that folder (in a worktree folder: on the same task)
	WaitsOffline       = "offline"         // the computers that would take it once online are not running (Offline)
)

// Why a task that blocks a run's task keeps it waiting (WaitsFor.Cause):
// it is open; or it is closed and its work may not be in its base yet: a
// run of it is at work (working), a computer's worktree of it holds commits
// not in its base (not_merged), or has not told what it holds since a run
// took it (not_known).
const (
	BlockedOpen      = "open"
	BlockedWorking   = "working"
	BlockedNotMerged = "not_merged"
	BlockedNotKnown  = "not_known"
)

// BlockedCauses are every cause of a blocked wait: the web app has words
// for each (cmd/webtypes writes them out for it).
var BlockedCauses = []string{BlockedOpen, BlockedWorking, BlockedNotMerged, BlockedNotKnown}

// RunStates are every state a run can be in; RunReasons every reason a run
// did not start or failed; WaitsReasons every reason a requested run waits,
// in the order above (the engine ranks a computer's reasons by it). The web
// app has words for each: cmd/webtypes writes them out for it.
var (
	RunStates    = []string{RunRequested, RunClaimed, RunRunning, RunDone, RunFailed, RunStopped, RunNotStarted}
	RunReasons   = []string{RunNoAsker, RunNoProgram, RunCapped, RunNoProgress, RunNoLongerAsked, RunStartFailed, RunProgramError, RunIdle, RunTimeLimit, RunInterrupted, RunUsageLimit, RunNotSignedIn}
	WaitsReasons = []string{WaitsAgentOff, WaitsNoProgram, WaitsNoLongerAsked, WaitsBlocked, WaitsNoComputer, WaitsNoFolder, WaitsNotInstalled, WaitsNotSignedIn, WaitsPaused, WaitsAccountHeld, WaitsBusy, WaitsFolderBusy, WaitsOffline}
)

// Conversation session states.
const (
	SessionNone = "none" // no program session yet
	SessionOK   = "ok"   // the program's session can be resumed where it was made
	SessionLost = "lost" // the program could not find it any more
)

// Kinds of conversation: an agent on a task, or the agent of a chat. A
// chat's runs work in its folder itself, its main checkout, also in a
// folder of worktrees (PlaceMain).
const (
	ConversationTask = "task"
	ConversationChat = "chat"
)

// TokenRun is the kind of a run's own token (APIToken.RunID): it acts as
// the run's agent, held to the person the run is for, while the run is
// claimed or running.
const TokenRun = "run"

// Conversation is one agent on one task: the program's session the runs
// of it go on in, which computer and folder made it, and a generation
// that grows each time the session is started afresh. It is the server's,
// not a synced row: a run carries what a page shows of it.
type Conversation struct {
	ID            string `json:"id" db:"id"`
	WorkspaceID   string `json:"-" db:"workspace_id"`
	Kind          string `json:"kind" db:"kind"` // ConversationTask or ConversationChat
	TaskID        string `json:"task_id" db:"task_id"`
	AgentID       string `json:"agent_id" db:"agent_id"`
	ProjectID     string `json:"project_id" db:"project_id"` // the task's, as of its latest run
	Program       string `json:"program,omitempty" db:"program"`
	NativeSession string `json:"native_session,omitempty" db:"native_session"` // the program's own session id
	SessionState  string `json:"session_state" db:"session_state"`             // one of the Session* states
	RunnerID      string `json:"runner_id,omitempty" db:"runner_id,null"`      // the computer the session was made on
	FolderLabel   string `json:"folder_label,omitempty" db:"folder_label"`
	// FolderMode is the mode of that folder when the session was made: a
	// session made in place is not resumed in a worktree, nor the other
	// way (its path differs).
	FolderMode string `json:"folder_mode,omitempty" db:"folder_mode"`
	Generation int    `json:"generation" db:"generation"`
	CreatedAt  int64  `json:"created_at" db:"created_at"`
	UpdatedSeq int64  `json:"updated_seq" db:"updated_seq"`
}

// Run is one turn of a conversation, for one person (AskedBy): the
// inbox items it carries are attached to it (Notification.RunID).
type Run struct {
	ID             string `json:"id" db:"id"`
	WorkspaceID    string `json:"-" db:"workspace_id"`
	ConversationID string `json:"conversation_id" db:"conversation_id"`
	AgentID        string `json:"agent_id" db:"agent_id"`
	TaskID         string `json:"task_id" db:"task_id"`
	ProjectID      string `json:"project_id" db:"project_id"`
	State          string `json:"state" db:"state"`   // one of the Run* states
	Reason         string `json:"reason" db:"reason"` // not_started and failed: one of the reasons
	// The item that caused it: its feed position and type (0 and the type
	// of the run it continues, for a run that continues one).
	CauseSeq  int64  `json:"cause_seq,omitempty" db:"cause_seq"`
	CauseType string `json:"cause_type,omitempty" db:"cause_type"`
	// ByAgent says an agent's words caused it (in a run of its own): such
	// runs count against the caps.
	ByAgent bool `json:"by_agent" db:"by_agent"`
	// AskedBy is the person it is for, "" only for a run that did not
	// start for want of one (RunNoAsker).
	AskedBy string `json:"asked_by,omitempty" db:"asked_by,null"`
	// ContinuesRun is the run this one goes on from, after a usage limit or
	// a sign-in stopped it once its program had taken the prompt.
	ContinuesRun string `json:"continues_run,omitempty" db:"continues_run,null"`
	// RetryOf is the run a person asked again (run.retry) that this one
	// is: it is placed where it was asked again, and its prompt says so.
	RetryOf string `json:"retry_of,omitempty" db:"retry_of,null"`
	// Line is the first run of the chain of continuations this one is of,
	// set when it is made: its own id for an ordinary run (LineOf), its
	// predecessor's line for a continuation. What a line was asked is the
	// items of its runs.
	Line       string `json:"-" db:"line,null"`
	Generation int    `json:"generation" db:"generation"` // the conversation's, when it was accepted
	// The claim: which computer and account took it, the claim's own id
	// (each report names it), until when it holds, and which attempt it is.
	RunnerID     string `json:"runner_id,omitempty" db:"runner_id,null"`
	AccountID    string `json:"-" db:"account_id,null"`
	ClaimID      string `json:"-" db:"claim_id,null"`
	ClaimedUntil int64  `json:"-" db:"claimed_until,null"`
	Attempt      int    `json:"attempt" db:"attempt"`
	Program      string `json:"program,omitempty" db:"program"`
	// ProgramSession is the program's own session id. It is the computer's
	// business: no read of a task or the feed shows it.
	ProgramSession string `json:"-" db:"program_session"`
	// Changes is how many changes were made with its token, its own reply
	// and the computer's reports apart: 0 is a run that changed nothing.
	Changes int `json:"changes" db:"changes"`
	// TasksMade is how many tasks were made with its token: at most
	// RunTasksMost. The server's own count, sent nowhere.
	TasksMade       int    `json:"-" db:"tasks_made"`
	RequestedAt     int64  `json:"requested_at" db:"requested_at"`
	ClaimedAt       int64  `json:"claimed_at,omitempty" db:"claimed_at,null"`
	AcceptedAt      int64  `json:"accepted_at,omitempty" db:"accepted_at,null"`
	EndedAt         int64  `json:"ended_at,omitempty" db:"ended_at,null"`
	StopRequestedAt int64  `json:"stop_requested_at,omitempty" db:"stop_requested_at,null"`
	StopRequestedBy string `json:"stop_requested_by,omitempty" db:"stop_requested_by,null"`
	// ResetsAt is when a limit lifts: for usage_limit, when the program said
	// its limit resets; for run_cap, when the hourly cap lifts (no_progress
	// may still refuse an agent then).
	ResetsAt int64 `json:"resets_at,omitempty" db:"resets_at,null"`
	// MachineName is the computer's name, what "waits for Maya's laptop"
	// says; the folder's label is its owner's business, shown with the
	// computer to them, not with the run to the task's readers.
	MachineName string `json:"machine_name,omitempty" db:"machine_name"`
	FolderLabel string `json:"-" db:"folder_label"`
	// Place is where it works in that folder: the folder's mode when it
	// was claimed, and in a worktree folder the task's branch and its base
	// once its computer said (accept).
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

// RunPlace is where a run works in its computer's folder: in the folder
// itself (in_place), or in its task's worktree there on Branch, made from
// Base. Where the worktree is on the computer is its owner's business
// (Worktree.Path).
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
}

// RunHead is a run as the queue's scans read it (the clock, a claim): all
// that says where it stands, none of what it said (its summary, usage
// and files), read from the same table in fewer columns.
type RunHead struct {
	ID              string    `db:"id"`
	WorkspaceID     string    `db:"workspace_id"`
	ConversationID  string    `db:"conversation_id"`
	AgentID         string    `db:"agent_id"`
	TaskID          string    `db:"task_id"`
	ProjectID       string    `db:"project_id"`
	State           string    `db:"state"`
	Reason          string    `db:"reason"`
	CauseSeq        int64     `db:"cause_seq"`
	CauseType       string    `db:"cause_type"`
	ByAgent         bool      `db:"by_agent"`
	AskedBy         string    `db:"asked_by,null"`
	ContinuesRun    string    `db:"continues_run,null"`
	RetryOf         string    `db:"retry_of,null"`
	Line            string    `db:"line,null"`
	RunnerID        string    `db:"runner_id,null"`
	ClaimID         string    `db:"claim_id,null"`
	ClaimedUntil    int64     `db:"claimed_until,null"`
	Attempt         int       `db:"attempt"`
	Program         string    `db:"program"`
	RequestedAt     int64     `db:"requested_at"`
	ClaimedAt       int64     `db:"claimed_at,null"`
	AcceptedAt      int64     `db:"accepted_at,null"`
	StopRequestedAt int64     `db:"stop_requested_at,null"`
	ForcedAt        int64     `db:"forced_at,null"`
	MachineName     string    `db:"machine_name"`
	FolderLabel     string    `db:"folder_label"`
	Place           *RunPlace `db:"place,json"`
	UpdatedSeq      int64     `db:"updated_seq"`
}

// Run is the run h is the head of, with what it said left empty.
func (h RunHead) Run() Run {
	return Run{ID: h.ID, WorkspaceID: h.WorkspaceID, ConversationID: h.ConversationID, AgentID: h.AgentID, TaskID: h.TaskID, ProjectID: h.ProjectID,
		State: h.State, Reason: h.Reason, CauseSeq: h.CauseSeq, CauseType: h.CauseType, ByAgent: h.ByAgent, AskedBy: h.AskedBy, ContinuesRun: h.ContinuesRun, RetryOf: h.RetryOf, Line: h.Line,
		RunnerID: h.RunnerID, ClaimID: h.ClaimID, ClaimedUntil: h.ClaimedUntil, Attempt: h.Attempt, Program: h.Program, RequestedAt: h.RequestedAt,
		ClaimedAt: h.ClaimedAt, AcceptedAt: h.AcceptedAt, StopRequestedAt: h.StopRequestedAt, Forced: h.ForcedAt != 0, ForcedAt: h.ForcedAt, MachineName: h.MachineName, FolderLabel: h.FolderLabel,
		Place: h.Place, UpdatedSeq: h.UpdatedSeq}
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
