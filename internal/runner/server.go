// What a runner asks of Quadit, and what Quadit answers: the Server
// interface and the shapes of its calls (runs-1a2-brief.md section 4).

package runner

import (
	"context"
	"errors"
	"time"
)

// Server is everything a runner asks of Quadit. The HTTP implementation
// (NewHTTPServer) is the only one now; an in-process one comes with the
// server-side runner.
//
// Errors are of three kinds (judge). ErrNotYours (errors.Is) says the run
// is no longer this computer's: its claim lapsed or the server ended it;
// the runner stops what it runs for it, reports nothing more of it and
// forgets it. ErrComputerGone, which is ErrNotYours too, says the server
// no longer takes the computer at all (removed, its token replaced, its
// owner no longer in the workspace): the runner stops serving. A
// RefusedError is a call refused as it is: it is not sent again. Any
// other error is the server not reached, or not answering as it should:
// the call is tried again later. Every call has a deadline of its own.
type Server interface {
	// Register says what this computer is and has, and answers it as the
	// server holds it (PUT /runner).
	Register(ctx context.Context, r Registration) (Computer, error)
	// SetFolder adds or replaces the computer's folder for a project, by
	// its key or id; RemoveFolder removes it.
	SetFolder(ctx context.Context, project, label string) (Folder, error)
	RemoveFolder(ctx context.Context, project string) error
	// Claim takes the next run there is for this computer, waiting for one
	// up to wait; nil when there was none.
	Claim(ctx context.Context, wait time.Duration) (*Claim, error)
	// Renew keeps the claim of a run, and answers how long it holds from
	// when the renewal was asked for (0: not said).
	Renew(ctx context.Context, run, claim string) (time.Duration, error)
	// Watch answers as soon as a stop was asked or the server ended the
	// run, or after wait with neither.
	Watch(ctx context.Context, run, claim string, wait time.Duration) (Watched, error)
	// Accept, Steps and End are the run's reports. Each carries an id the
	// runner made, so one sent again after its answer was lost is applied
	// once.
	Accept(ctx context.Context, run, claim string, a Accepted) error
	Steps(ctx context.Context, run, claim string, s StepBatch) error
	End(ctx context.Context, run, claim string, e Ended) error
	// Remove removes the computer itself (DELETE /runner), as its owner's
	// removal does; ErrComputerGone when it was removed already.
	Remove(ctx context.Context) error
}

// ErrNotYours is the server saying a run, or the computer, is no longer
// this runner's to work on or report for.
var ErrNotYours = errors.New("no longer this computer's")

// ErrNotKeptClosed is a runner that stopped serving because it could not
// write down that a folder stays closed (something of a program may still
// run there): serving on would open it at the next start.
var ErrNotKeptClosed = errors.New("a folder that must stay closed could not be written down as closed")

// ErrComputerGone is the server refusing the computer itself. An error
// that is it is ErrNotYours too: every run it held is no longer its.
var ErrComputerGone = errors.New("the server no longer takes this computer: it was removed, its token was replaced, or its owner left the workspace")

// Registration is what a computer says of itself when it starts serving.
type Registration struct {
	MachineID string         `json:"machine_id"`         // 16 lower-case hex, made once (Setup)
	Computer  string         `json:"computer,omitempty"` // the computer the token is taken to be for (join): another's is refused before any write
	Name      string         `json:"name,omitempty"`     // when given, the computer is renamed
	Version   string         `json:"version,omitempty"`
	Programs  []ProgramFound `json:"programs"`
}

// ProgramFound is an agent program found on the computer.
type ProgramFound struct {
	Program  string `json:"program"` // a core.Programs name
	Version  string `json:"version,omitempty"`
	SignedIn bool   `json:"signed_in"`
	SignIn   string `json:"-"` // its kind of sign-in (SignInSubscription…): said here, never sent
	path     string // where it is: never sent
}

// Computer is the computer as the server holds it.
type Computer struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Parallel int      `json:"parallel"` // how many runs it takes at once
	Paused   bool     `json:"paused"`
	Online   bool     `json:"online"`
	Folders  []Folder `json:"folders"`
	// Workspace is the workspace it is in, as a registration's answer
	// says it beside the computer.
	Workspace SetupWorkspace `json:"-"`
}

// Folder is a computer's folder for a project, as the server knows it:
// its label, never its path.
type Folder struct {
	ProjectID  string `json:"project_id"`
	ProjectKey string `json:"project_key"`
	Label      string `json:"label"`
}

// Claim is a run the computer took, with everything it needs to start it.
type Claim struct {
	Run struct {
		ID           string `json:"id"`
		Attempt      int    `json:"attempt"`
		ClaimID      string `json:"claim_id"`
		ClaimedUntil int64  `json:"claimed_until"` // Unix milliseconds, by the server's clock: never compared with this computer's
		// LeaseMS is how long the claim holds without a renewal, and
		// AcceptMS how long after the claim the accept may come: both
		// counted from when the claim was asked for (0: not said).
		LeaseMS  int64 `json:"lease_ms"`
		AcceptMS int64 `json:"accept_ms"`
	} `json:"run"`
	// Token is the run token: what the program's quadit commands act with,
	// for this run only. It goes to the program in its environment alone:
	// never in its arguments, nor in the run's records, reports or logs,
	// where it is masked. A process of the person's can read a program's
	// environment.
	Token string `json:"token"`
	Agent struct {
		Handle       string `json:"handle"`
		Name         string `json:"name"`
		Program      string `json:"program"`
		Model        string `json:"model"`
		Effort       string `json:"effort"`
		Instructions string `json:"instructions"`
	} `json:"agent"`
	Task struct {
		Key        string `json:"key"`
		Title      string `json:"title"`
		ProjectKey string `json:"project"`
		ProjectID  string `json:"project_id"` // what the computer's folder is found by
	} `json:"task"`
	FolderLabel  string `json:"folder"`   // the label the computer registered for the project
	AskedBy      string `json:"asked_by"` // the handle of the person the run is for
	Conversation struct {
		NativeSession string `json:"native_session"`
		Generation    int    `json:"generation"`
		// Resume is true only when the session is known good and was made
		// on this computer, in this folder, by this program.
		Resume bool `json:"resume"`
	} `json:"conversation"`
	Interrupted  bool   `json:"interrupted"`   // the conversation's last run was cut short
	ContinuesRun string `json:"continues_run"` // the run this one goes on with, after a usage limit or a sign-in
	Items        []Item `json:"items"`
	ItemsLeft    int    `json:"items_left"` // the items the server left out of the claim: in the agent's inbox
}

// Item is one inbox item a run carries: what was asked of the agent.
type Item struct {
	ID       string `json:"id"`
	Seq      int64  `json:"seq"`
	Type     string `json:"type"`
	Author   string `json:"author"` // a handle
	Text     string `json:"text"`
	Decision string `json:"decision,omitempty"` // the decision an answer is about
}

// Watched is what Watch saw.
type Watched struct {
	State string `json:"state"` // the run's state on the server
	Stop  bool   `json:"stop"`  // a member asked the run to stop
	// Ended is the server having ended the run (its state no longer
	// requested, claimed or running): it is no longer this computer's.
	Ended bool `json:"-"`
}

// Accepted says the program took the prompt.
type Accepted struct {
	ID             string `json:"id"`              // the report's own id
	ProgramSession string `json:"program_session"` // the program's own session id
	Fresh          bool   `json:"fresh"`           // a new session, not the conversation's
}

// StepBatch is steps of a run, at most 50, sent together.
type StepBatch struct {
	ID    string `json:"id"`
	Steps []Step `json:"steps"`
}

// Ended is how a run ended.
type Ended struct {
	ID           string `json:"id"`
	State        string `json:"state"`            // done, stopped or failed
	Reason       string `json:"reason,omitempty"` // a failed run's: start_failed, program_error, …
	Final        string `json:"final,omitempty"`  // the program's last final message
	SessionState string `json:"session_state,omitempty"`
	ResetsAt     int64  `json:"resets_at,omitempty"` // usage_limit: when the account may work again (Unix milliseconds)
}

// The end states and session states a runner reports.
const (
	StateDone    = "done"
	StateStopped = "stopped"
	StateFailed  = "failed"

	SessionOK   = "ok"   // the session can be resumed
	SessionLost = "lost" // the program could not find it
)

// The reasons a failed run gives.
const (
	ReasonStartFailed  = "start_failed"
	ReasonProgramError = "program_error"
	ReasonIdle         = "idle"
	ReasonInterrupted  = "interrupted"
	ReasonUsageLimit   = "usage_limit"
	ReasonNotSignedIn  = "not_signed_in"
)
