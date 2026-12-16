// Runs: the queue of agents' work. A conversation is one agent on one
// task; a run is one turn of it, which a person's computer claims and
// starts the agent's program for. The rules that move them live in the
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
// first three keep every computer from it, whatever each has; the rest are
// a computer's, each closer to taking it than the one before.
const (
	WaitsAgentOff      = "agent_off"       // its agent is suspended or no longer a member
	WaitsNoProgram     = "no_program"      // its agent has no program chosen
	WaitsNoLongerAsked = "no_longer_asked" // nothing asks it any more, or its task, project or person no longer stands: it ends without starting
	WaitsNoComputer    = "no_computer"     // the person has no computer that runs agents
	WaitsNoFolder      = "no_folder"       // no computer of theirs has a folder for the project
	WaitsNotInstalled  = "not_installed"   // the agent's program is not installed on the computer
	WaitsNotSignedIn   = "not_signed_in"   // the program is not signed in there
	WaitsPaused        = "paused"          // the computer is paused
	WaitsAccountHeld   = "account_held"    // the program's account there is held (Until)
	WaitsBusy          = "busy"            // the computer runs as many runs as it takes at once
	WaitsFolderBusy    = "folder_busy"     // another run works in that folder
	WaitsOffline       = "offline"         // the computers that would take it once online are not running (Offline)
)

// RunStates are every state a run can be in; RunReasons every reason a run
// did not start or failed; WaitsReasons every reason a requested run waits,
// in the order above (the engine ranks a computer's reasons by it). The web
// app has words for each: cmd/webtypes writes them out for it.
var (
	RunStates    = []string{RunRequested, RunClaimed, RunRunning, RunDone, RunFailed, RunStopped, RunNotStarted}
	RunReasons   = []string{RunNoAsker, RunNoProgram, RunCapped, RunNoProgress, RunNoLongerAsked, RunStartFailed, RunProgramError, RunIdle, RunTimeLimit, RunInterrupted, RunUsageLimit, RunNotSignedIn}
	WaitsReasons = []string{WaitsAgentOff, WaitsNoProgram, WaitsNoLongerAsked, WaitsNoComputer, WaitsNoFolder, WaitsNotInstalled, WaitsNotSignedIn, WaitsPaused, WaitsAccountHeld, WaitsBusy, WaitsFolderBusy, WaitsOffline}
)

// Conversation session states.
const (
	SessionNone = "none" // no program session yet
	SessionOK   = "ok"   // the program's session can be resumed where it was made
	SessionLost = "lost" // the program could not find it any more
)

// ConversationTask is the one kind of conversation for now: an agent on a
// task.
const ConversationTask = "task"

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
	Kind          string `json:"kind" db:"kind"` // ConversationTask
	TaskID        string `json:"task_id" db:"task_id"`
	AgentID       string `json:"agent_id" db:"agent_id"`
	ProjectID     string `json:"project_id" db:"project_id"` // the task's, as of its latest run
	Program       string `json:"program,omitempty" db:"program"`
	NativeSession string `json:"native_session,omitempty" db:"native_session"` // the program's own session id
	SessionState  string `json:"session_state" db:"session_state"`             // one of the Session* states
	RunnerID      string `json:"runner_id,omitempty" db:"runner_id,null"`      // the computer the session was made on
	FolderLabel   string `json:"folder_label,omitempty" db:"folder_label"`
	Generation    int    `json:"generation" db:"generation"`
	CreatedAt     int64  `json:"created_at" db:"created_at"`
	UpdatedSeq    int64  `json:"updated_seq" db:"updated_seq"`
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
	Changes         int    `json:"changes" db:"changes"`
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
	MachineName  string          `json:"machine_name,omitempty" db:"machine_name"`
	FolderLabel  string          `json:"-" db:"folder_label"`
	Steps        json.RawMessage `json:"steps,omitempty" db:"steps,json"`
	StepsDropped int             `json:"steps_dropped,omitempty" db:"steps_dropped"`
	Summary      string          `json:"summary,omitempty" db:"summary"`
	Usage        json.RawMessage `json:"usage,omitempty" db:"usage,json"`
	UpdatedSeq   int64           `json:"updated_seq" db:"updated_seq"`
}

// RunHead is a run as the queue's scans read it (the clock, a claim): all
// that says where it stands, none of what it said (its steps, summary and
// usage), read from the same table in fewer columns.
type RunHead struct {
	ID              string `db:"id"`
	WorkspaceID     string `db:"workspace_id"`
	ConversationID  string `db:"conversation_id"`
	AgentID         string `db:"agent_id"`
	TaskID          string `db:"task_id"`
	ProjectID       string `db:"project_id"`
	State           string `db:"state"`
	Reason          string `db:"reason"`
	CauseSeq        int64  `db:"cause_seq"`
	CauseType       string `db:"cause_type"`
	ByAgent         bool   `db:"by_agent"`
	AskedBy         string `db:"asked_by,null"`
	ContinuesRun    string `db:"continues_run,null"`
	Line            string `db:"line,null"`
	RunnerID        string `db:"runner_id,null"`
	ClaimID         string `db:"claim_id,null"`
	ClaimedUntil    int64  `db:"claimed_until,null"`
	Attempt         int    `db:"attempt"`
	Program         string `db:"program"`
	RequestedAt     int64  `db:"requested_at"`
	ClaimedAt       int64  `db:"claimed_at,null"`
	AcceptedAt      int64  `db:"accepted_at,null"`
	StopRequestedAt int64  `db:"stop_requested_at,null"`
	MachineName     string `db:"machine_name"`
	FolderLabel     string `db:"folder_label"`
	UpdatedSeq      int64  `db:"updated_seq"`
}

// Run is the run h is the head of, with what it said left empty.
func (h RunHead) Run() Run {
	return Run{ID: h.ID, WorkspaceID: h.WorkspaceID, ConversationID: h.ConversationID, AgentID: h.AgentID, TaskID: h.TaskID, ProjectID: h.ProjectID,
		State: h.State, Reason: h.Reason, CauseSeq: h.CauseSeq, CauseType: h.CauseType, ByAgent: h.ByAgent, AskedBy: h.AskedBy, ContinuesRun: h.ContinuesRun, Line: h.Line,
		RunnerID: h.RunnerID, ClaimID: h.ClaimID, ClaimedUntil: h.ClaimedUntil, Attempt: h.Attempt, Program: h.Program, RequestedAt: h.RequestedAt,
		ClaimedAt: h.ClaimedAt, AcceptedAt: h.AcceptedAt, StopRequestedAt: h.StopRequestedAt, MachineName: h.MachineName, FolderLabel: h.FolderLabel,
		UpdatedSeq: h.UpdatedSeq}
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
