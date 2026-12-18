// What a runner asks of Quadit, and what Quadit answers: the Server
// interface and the shapes of its calls (runs-1a2-brief.md section 4).

package wire

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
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
	SetFolder(ctx context.Context, project string, f FolderSpec) (Folder, error)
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
	// Accept and End are the run's reports. Each carries an id the runner
	// made, so one sent again after its answer was lost is applied once.
	Accept(ctx context.Context, run, claim string, a Accepted) error
	End(ctx context.Context, run, claim string, e Ended) error
	// Items writes the run's transcript: each item sent replaces the one
	// of its ordinal, so sending one again is harmless. It is taken while
	// the claim holds, a stop asked or not; its answer says whether one
	// was.
	Items(ctx context.Context, run, claim string, w ItemsWrite) (ItemsTaken, error)
	// Remove removes the computer itself (DELETE /runner), as its owner's
	// removal does; ErrComputerGone when it was removed already.
	Remove(ctx context.Context) error
	// Worktrees tells the server the worktrees this computer holds and
	// those it removed (POST /runner/worktrees), and answers which of the
	// tasks held are closed.
	Worktrees(ctx context.Context, w WorktreesReport) (WorktreesAnswer, error)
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
	Path     string `json:"-"` // where it is: never sent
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
	Mode       string `json:"mode,omitempty"`
	Base       string `json:"base,omitempty"`
	Merge      string `json:"merge,omitempty"` // none: MergeAuto
	Push       string `json:"push,omitempty"`  // none: PushAfterMerge
}

// FolderSpec is a folder as it is added: its label, its mode (ModeInPlace
// or ModeWorktree) and, in worktree mode, the base branch asked for ("":
// the remote's default) and how a chat merges its tasks' branches and
// pushes them (C8b), always said.
type FolderSpec struct {
	Label string `json:"label"`
	Mode  string `json:"mode"`
	Base  string `json:"base,omitempty"`
	Merge string `json:"merge,omitempty"`
	Push  string `json:"push,omitempty"`
}

// The modes of a folder: the agent works in the folder itself, one run at
// a time, or each task in a worktree of its own. ModeMain is no folder's:
// a claim's place for a chat on a folder of worktree mode, which works in
// the main checkout itself, one run at a time, beside the worktrees (C7).
const (
	ModeInPlace  = "in_place"
	ModeWorktree = "worktree"
	ModeMain     = "main"
)

// How a chat's agent in the main checkout of a folder of worktree mode
// merges its tasks' branches into the base, and whether it pushes the base
// after (C8b): by default it merges a finished task's branch without
// asking, and pushes.
const (
	MergeAuto      = "auto"
	MergeAsk       = "ask"
	PushAfterMerge = "after_merge"
	PushNever      = "never"
)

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
	// Task or Chat is what the run works on: exactly one of them is set
	// (Owner gives it). A chat is a person and an agent planning above the
	// project's tasks; its key is C-N.
	Task        ClaimOwner `json:"task,omitzero"`
	Chat        ClaimOwner `json:"chat,omitzero"`
	FolderLabel string     `json:"folder"` // the label the computer registered for the project
	Place       ClaimPlace `json:"place"`
	AskedBy     string     `json:"asked_by"` // the handle of the person the run is for
	// Session is the agent's session the run goes on in.
	Session struct {
		NativeSession string `json:"native_session"`
		Generation    int    `json:"generation"`
		// Resume is true only when the session is known good and was made
		// on this computer, in this folder, by this program.
		Resume bool `json:"resume"`
	} `json:"session"`
	Interrupted  bool   `json:"interrupted"`   // the session's last run was cut short
	ContinuesRun string `json:"continues_run"` // the run this one goes on with, after a usage limit or a sign-in
	Items        []Item `json:"items"`
	ItemsLeft    int    `json:"items_left"` // the items the server left out of the claim: in the agent's inbox
	// NextOrdinal is the ordinal the run's transcript goes on from: past
	// what an earlier claim of it wrote (1, or 0, for none).
	NextOrdinal int `json:"next_ordinal"`
	// Of a chat: the project's work in progress (WorkMore the tasks left
	// out); and on a fresh session, the chat's last messages, oldest
	// first, none of them in Items (HistoryMore: it has older ones).
	Work        []WorkItem `json:"work"`
	WorkMore    int        `json:"work_more"`
	History     []Item     `json:"history"`
	HistoryMore bool       `json:"history_more"`
}

// ClaimOwner is the task or the chat a run works on, as its claim says it.
type ClaimOwner struct {
	ID    string `json:"id"` // what a task's worktree is told by (none from a server that does not say it)
	Key   string `json:"key"`
	Title string `json:"title"`
	// ProjectKey and ProjectID are the project's; a chat of no project
	// (C18f) says neither: it works in a folder of its own (Anywhere).
	ProjectKey string `json:"project,omitempty"`
	ProjectID  string `json:"project_id,omitempty"` // what the computer's folder is found by
	// ThreadID is its thread's id: server-made and never reused, what a
	// chat of no project's own folder is kept by.
	ThreadID string `json:"thread_id,omitempty"`
}

// IsChat is whether the run is a chat's.
func (c *Claim) IsChat() bool { return c.Chat != ClaimOwner{} }

// Anywhere is whether the run is a chat's of no project (C18c): it works
// in a folder of its own, with every project folder of this computer
// open to it, and takes no project folder's turn.
func (c *Claim) Anywhere() bool {
	return c.IsChat() && c.Chat.ProjectID == "" && c.Chat.ProjectKey == ""
}

// Owner is the task or the chat the run works on.
func (c *Claim) Owner() ClaimOwner {
	if c.IsChat() {
		return c.Chat
	}
	return c.Task
}

// ChatKeyForm is the form of a chat's key: C-N, from the workspace's
// counter (C16).
var ChatKeyForm = regexp.MustCompile(`^C-[1-9][0-9]{0,9}$`)

// CheckOwner is why the claim's task or chat cannot be worked on: ""
// when exactly one is set, with its key of its form and its project.
func (c *Claim) CheckOwner() string {
	switch {
	case c.IsChat() == (c.Task != ClaimOwner{}):
		return "a claim must name exactly one of a task and a chat"
	case c.IsChat() && !ChatKeyForm.MatchString(c.Chat.Key):
		return fmt.Sprintf("the chat's key %q is not C-N", c.Chat.Key)
	case !c.IsChat() && (c.Task.Key == "" || ChatKeyForm.MatchString(c.Task.Key)):
		return fmt.Sprintf("the task's key %q is not a task's", c.Task.Key)
	case c.Anywhere() && !id.Valid(c.Chat.ThreadID):
		return "the claim of a chat of no project says no thread id, which its folder is kept by"
	case c.Anywhere():
	case c.Owner().ProjectID == "":
		return "the claim names no project"
	}
	return ""
}

// WorkItem is a task of the project in progress, as a chat's claim tells
// it: its state in a word, its branch when it has one, and whether the
// chat handed it off.
type WorkItem struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	Assignee string `json:"assignee"`
	State    string `json:"state"`
	Branch   string `json:"branch"`
	FromChat bool   `json:"from_chat"`
}

// Outcome is what a task handed off from a chat came to, as facts: an
// item of type handoff carries it (C10).
type Outcome struct {
	Task     string `json:"task"`
	Title    string `json:"title"`
	Outcome  string `json:"outcome"`
	By       string `json:"by"`
	Assignee string `json:"assignee"`
	Branch   string `json:"branch"`
	Ahead    *int   `json:"ahead"`
	Pushed   *bool  `json:"pushed"`
	Merged   *bool  `json:"merged"`
	Decision string `json:"decision"`
	On       string `json:"on"` // the person it waits on; older servers say none
	Reason   string `json:"reason"`
	// Result is whether the run that left the task open posted a result.
	Result bool `json:"result"`
}

// ClaimPlace is where the claim says the run works: its folder's mode,
// the task's worktree branch on this computer when the server knows one
// (a runner that lost its record finds it again), the base, and the
// other tasks of the project working in worktrees of their own.
type ClaimPlace struct {
	Mode     string    `json:"mode"`
	Branch   string    `json:"branch"`
	Base     string    `json:"base"`
	Siblings []Sibling `json:"siblings"`
}

// Sibling is another open task of the project with a worktree or a run.
type Sibling struct {
	Key    string `json:"key"`
	Title  string `json:"title"`
	Agent  string `json:"agent"`
	Branch string `json:"branch"`
}

// Item is one inbox item a run carries: what was asked of the agent.
type Item struct {
	ID       string   `json:"id"`
	Seq      int64    `json:"seq"`
	Type     string   `json:"type"`
	Author   string   `json:"author"` // a handle
	Text     string   `json:"text"`
	Decision string   `json:"decision,omitempty"` // the decision an answer is about
	Outcome  *Outcome `json:"outcome,omitempty"`  // of an item of type handoff
}

// Watched is what Watch saw.
type Watched struct {
	State string `json:"state"` // the run's state on the server
	Stop  bool   `json:"stop"`  // a member asked the run to stop
	Force bool   `json:"force"` // and to stop it at once: its program killed
	// Ended is the server having ended the run (its state no longer
	// requested, claimed or running): it is no longer this computer's.
	Ended bool `json:"-"`
}

// Accepted says the program took the prompt.
type Accepted struct {
	ID             string `json:"id"`              // the report's own id
	ProgramSession string `json:"program_session"` // the program's own session id
	Fresh          bool   `json:"fresh"`           // a new session, not the conversation's
	// Place is where the run works, in worktree mode: none in place.
	Place *Place `json:"place,omitempty"`
}

// Place is a run's worktree as its accept tells it: its path as a label
// (the home folder written ~); of a run in the main checkout, its mode
// alone.
type Place struct {
	Mode       string `json:"mode"`
	Branch     string `json:"branch,omitempty"`
	Base       string `json:"base,omitempty"`
	BaseCommit string `json:"base_commit,omitempty"`
	Path       string `json:"path,omitempty"`
}

// Tree is what a worktree holds as a run ends: its HEAD, its commits
// ahead of and behind its base, its files not committed (untracked ones
// git does not ignore among them), whether HEAD is on a remote branch and
// whether it is in the base.
type Tree struct {
	Head   string `json:"head"`
	Ahead  int    `json:"ahead"`
	Behind int    `json:"behind"`
	Dirty  int    `json:"dirty"`
	Pushed bool   `json:"pushed"`
	Merged bool   `json:"merged"`
}

// WorktreesReport is the sweep's report: the worktrees held, at most
// MaxHeldReport a call, and the tasks whose worktree was removed.
type WorktreesReport struct {
	Held    []HeldWorktree `json:"held"`
	Removed []string       `json:"removed"`
}

// WorktreesAnswer is the server's answer to the sweep: of the tasks held,
// those closed (W10), and the entries it refused, with why: a worktree
// refused is never removed on that answer.
type WorktreesAnswer struct {
	Closed  []string      `json:"closed"`
	Refused []RefusedHeld `json:"refused,omitempty"`
}

// RefusedHeld is an entry of the sweep's report the server did not take.
type RefusedHeld struct {
	Task string `json:"task"`
	Why  string `json:"why"`
}

// HeldWorktree is a worktree as the sweep tells it: its tree, its size,
// and why it is kept when it is ("": not kept for anything).
type HeldWorktree struct {
	Task   string `json:"task"`
	Key    string `json:"key"`
	Branch string `json:"branch"`
	Base   string `json:"base"`
	Tree
	Bytes int64  `json:"bytes"`
	Kept  string `json:"kept"`
}

// MaxHeldReport is the most worktrees one sweep call tells.
const MaxHeldReport = 500

// Why a worktree is kept.
const (
	KeptNotCommitted = "not_committed"
	KeptNotPushed    = "not_pushed"
	KeptInUse        = "in_use"
	KeptStuck        = "stuck"
)

// Ended is how a run ended.
type Ended struct {
	ID     string `json:"id"`
	State  string `json:"state"`            // done, stopped or failed
	Reason string `json:"reason,omitempty"` // a failed run's: start_failed, program_error, …
	// Final is a done run's final message; of a run that ended otherwise,
	// the last words its program said, or what the runner says of it.
	Final        string `json:"final,omitempty"`
	SessionState string `json:"session_state,omitempty"`
	ResetsAt     int64  `json:"resets_at,omitempty"` // usage_limit: when the account may work again (Unix milliseconds)
	// Usage and Model are what the program told of its use, the last it
	// told; Files what changed in the folder while it ran (MaxFiles at
	// most, FilesMore the others), none when the folder is not a git
	// repository.
	Usage     *Usage       `json:"usage,omitempty"`
	Model     string       `json:"model,omitempty"`
	Files     []FileChange `json:"files,omitempty"`
	FilesMore int          `json:"files_more,omitempty"`
	// Tree is the run's worktree as it ended, in worktree mode alone.
	Tree *Tree `json:"tree,omitempty"`
}

// FileChange is a file that changed in a run's folder, by its path in the
// folder (with /), and its lines added and removed (0 and 0 for a binary
// file).
type FileChange struct {
	// Project is the key of the project whose folder the file is in, for
	// a chat of no project (C18d), which works in every project folder
	// of the computer; none for a run in one project's folder.
	Project string `json:"project,omitempty"`
	Path    string `json:"path"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

// Usage is what a program told of its use: every field it did not tell is
// left out. Codex tells its tokens for the whole session, not for the run.
type Usage struct {
	Model            string `json:"model,omitempty"`
	InputTokens      int64  `json:"input_tokens,omitempty"`
	OutputTokens     int64  `json:"output_tokens,omitempty"`
	CacheReadTokens  int64  `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int64  `json:"cache_write_tokens,omitempty"`
	// ContextTokens of ContextWindow are the meter: how much of the
	// model's window the conversation fills.
	ContextTokens int64 `json:"context_tokens,omitempty"`
	ContextWindow int64 `json:"context_window,omitempty"`
	// CostUSD is told only of a program billed by its key: under a plan
	// the program's figure is a price list's, not what is paid.
	CostUSD float64 `json:"cost_usd,omitempty"`
	Turns   int     `json:"turns,omitempty"`
}

// RunItem is one thing a run's program did, as its transcript holds it:
// the agent's words, a tool's call and its result, a subagent, its
// thinking, or a line of the runner's own. An item is written again, whole,
// each time it changes (a tool's call ends, a subagent's result comes).
type RunItem struct {
	Ordinal int    `json:"ordinal"` // 1 up, in the order things began
	Kind    string `json:"kind"`    // ItemText, ItemTool…
	// Parent is the ordinal of the subagent item it happened inside (0:
	// at the top).
	Parent int    `json:"parent,omitempty"`
	State  string `json:"state"`          // ItemRunning, ItemOK, ItemFailed
	Tool   string `json:"tool,omitempty"` // the program's name of the tool (a tool or a subagent)
	Title  string `json:"title,omitempty"`
	Body   string `json:"body,omitempty"`
	Meta   *Meta  `json:"meta,omitempty"`
	// StartedAt and EndedAt are by this computer's clock, in Unix
	// milliseconds; each left out when 0 (EndedAt while it runs).
	StartedAt int64 `json:"started_at,omitempty"`
	EndedAt   int64 `json:"ended_at,omitempty"`
}

// Meta is what an item says beside its body, each field only when told.
type Meta struct {
	Path    string `json:"path,omitempty"`    // the file an edit changed, in the folder
	Added   *int   `json:"added,omitempty"`   // an edit's lines
	Removed *int   `json:"removed,omitempty"` //
	Exit    *int   `json:"exit,omitempty"`    // a command's exit status
	Cut     bool   `json:"cut,omitempty"`     // the body is a part of what it was
	MS      int64  `json:"ms,omitempty"`      // how long it took
	Before  int64  `json:"before,omitempty"`  // a compaction's tokens
	After   int64  `json:"after,omitempty"`   //
}

// The kinds and states of an item.
const (
	ItemText     = "text"     // the agent's words, Markdown
	ItemTool     = "tool"     // a tool's call, with its result
	ItemSubagent = "subagent" // a subagent the agent started; what it did names it as parent
	ItemThinking = "thinking" // that it thought, and for how long: never its words
	ItemNotice   = "notice"   // the runner's own line
	ItemPlan     = "plan"     // the agent's to-do list, one a run: a line an entry, its title how many are done

	ItemRunning = "running"
	ItemOK      = "ok"
	ItemFailed  = "failed"
)

// The stages of a run before and as its program works, in order.
const (
	StagePreparing = "preparing" // its folder taken, its session waited for
	StageResuming  = "resuming"  // its program started on its session, nothing from it yet
	StageStarting  = "starting"  // its program started on a new session, nothing from it yet
	StageWorking   = "working"   // its program said something
)

// ItemsWrite is a write of a run's transcript: at most MaxItemsWrite
// items, and its usage and stage when they changed.
type ItemsWrite struct {
	Items []RunItem `json:"items"`
	Usage *Usage    `json:"usage,omitempty"`
	Stage string    `json:"stage,omitempty"`
}

// ItemsTaken is the server's answer to a write: whether a stop was asked,
// and a force stop.
type ItemsTaken struct {
	Stop  bool `json:"stop"`
	Force bool `json:"force"`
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

// SetupWorkspace is the workspace a computer works in.
type SetupWorkspace struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// The forms a project key, a task key, a branch of Quadit's and a base
// must have to be used in a path, a branch or the prompt.
var (
	ProjectKeyForm = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)
	TaskKeyForm    = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}-[1-9][0-9]{0,9}$`)
	BaseForm       = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/-]{0,199}$`)
)
