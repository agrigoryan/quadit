// The shapes the runner and the engine share across the seam: a run's
// accept, its items, its end, the programs found, and the forms its keys
// and branches must have.

package wire

import "regexp"

// ProgramFound is an agent program found on the computer.
type ProgramFound struct {
	Program  string `json:"program"` // a core.Programs name
	Version  string `json:"version,omitempty"`
	SignedIn bool   `json:"signed_in"`
	SignIn   string `json:"-"` // its kind of sign-in (SignInSubscription…): said here, never sent
	Path     string `json:"-"` // where it is: never sent
	// SignInCommand is what a person types on this computer to sign it in
	// for its runs: said here, never sent.
	SignInCommand string `json:"-"`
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

// ClaimOwner is the task or the chat a run works on, as its claim says it.
type ClaimOwner struct {
	ID    string `json:"id"` // what a task's worktree is told by (none from a server that does not say it)
	Key   string `json:"key"`
	Title string `json:"title"`
	// ProjectKey and ProjectID are the project's; a workspace chat
	// says neither: it works in a folder of its own (Anywhere).
	ProjectKey string `json:"project,omitempty"`
	ProjectID  string `json:"project_id,omitempty"` // what the computer's folder is found by
	// ThreadID is its thread's id: server-made and never reused, what a
	// chat of no project's own folder is kept by.
	ThreadID string `json:"thread_id,omitempty"`
}

// ChatKeyForm is the form of a chat's key: C-N, from the workspace's
// counter (C16).
var ChatKeyForm = regexp.MustCompile(`^C-[1-9][0-9]{0,9}$`)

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
	Reviewer string `json:"reviewer,omitempty"` // whose review it passed
	Goal     string `json:"goal,omitempty"`     // the epic whose goal the task checked
	Decision string `json:"decision"`
	On       string `json:"on"` // the person it waits on; older servers say none
	Reason   string `json:"reason"`
	// Result is whether the run that left the task open posted a result.
	Result bool `json:"result"`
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
	ID       string `json:"id"`
	Seq      int64  `json:"seq"`
	Type     string `json:"type"`
	Author   string `json:"author"` // a handle
	Text     string `json:"text"`
	Decision string `json:"decision,omitempty"` // the decision an answer is about
	// Question is the agent's own question, still open, that a comment is on.
	Question string `json:"question,omitempty"`
	// Scheduled says a schedule posted it, as its author.
	Scheduled bool     `json:"scheduled,omitempty"`
	Outcome   *Outcome `json:"outcome,omitempty"` // of an item of type handoff
	// Given says it was given to the agent while an earlier run of it
	// worked, whose program never said that it took it.
	Given bool `json:"given,omitempty"`
	// Retried is, on the first item of a run that asks another again, the
	// state that one ended in.
	Retried string `json:"retried,omitempty"`
}

// Accepted says the program took the prompt.
type Accepted struct {
	ID             string `json:"id"`              // the report's own id
	ProgramSession string `json:"program_session"` // the program's own session id
	Fresh          bool   `json:"fresh"`           // a new session, not the conversation's
	// SessionGen is the session generation the grant gave: the engine
	// applies what the run says of its session to that generation alone.
	SessionGen int `json:"session_gen"`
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

// Tree is what a worktree holds as a run ends (place.TreeAtEnd): its
// branch's commit, its commits ahead of and behind its base, its paths
// not committed, whether a remote branch holds its commit and whether
// its base does.
type Tree struct {
	Head   string `json:"head"`
	Ahead  int    `json:"ahead"`
	Behind int    `json:"behind"`
	Dirty  int    `json:"dirty"`
	// Lines are those the branch adds and removes since it left its base,
	// binary files not counted; nil when they could not be.
	Lines  *int `json:"lines,omitempty"`
	Pushed bool `json:"pushed"`
	Merged bool `json:"merged"`
}

// PlanTask is one entry of an agent's to-do list: the program's id of it,
// its subject and its status.
type PlanTask struct {
	ID      string `json:"id"`
	Subject string `json:"subject"`
	Status  string `json:"status"`
}

// SessionPlan is a session's to-do list as its run left it: kept on the
// session's row, so a resumed session goes on from it.
type SessionPlan struct {
	Tasks []PlanTask `json:"tasks"`
}

// SessionMark is a session file as its run left it: one written since by
// something else (a person going on in a terminal) is not resumed at once.
type SessionMark struct {
	MTime int64 `json:"mtime"` // Unix milliseconds
	Size  int64 `json:"size"`
}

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
	// Plan and Mark are the run's session as it left it, for the session's
	// row (written only while the run's session_gen is the row's).
	Plan *SessionPlan `json:"plan,omitempty"`
	Mark *SessionMark `json:"mark,omitempty"`
	// SessionGen is the session generation the grant gave: Plan and Mark
	// are of that generation alone.
	SessionGen int `json:"session_gen"`
	// WorkedMS is how long its program was there, the time the computer
	// slept left out; 0 for one that never started.
	WorkedMS int64 `json:"worked_ms,omitempty"`
}

// FileChange is a file that changed in a run's folder, by its path in the
// folder (with /), and its lines added and removed (0 and 0 for a binary
// file).
type FileChange struct {
	// Project is the key of the project whose folder the file is in, for
	// a workspace chat, which has every project's folder; none for a run in one project's folder.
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
	// Batch is the write's id: a write that did not commit is sent again
	// as it was, under the same id, so the server takes it once (and
	// refuses the id reused with other contents).
	Batch string    `json:"batch"`
	Items []RunItem `json:"items"`
	Usage *Usage    `json:"usage,omitempty"`
	Stage string    `json:"stage,omitempty"`
	// Plan is the session's to-do list as it is now, when it changed since
	// the last write: for the session's row, as End's.
	Plan *SessionPlan `json:"plan,omitempty"`
	// SessionGen is the session generation the grant gave: Plan is of
	// that generation alone.
	SessionGen int `json:"session_gen"`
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
	// ReasonSourceNotReady is a source whose path or identity is not the
	// grant's as the program was to start (§9).
	ReasonSourceNotReady = "source_not_ready"
	// ReasonSourceBusy and ReasonTreeBusy are a lock another holds: a
	// try that found it busy (§6.2).
	ReasonSourceBusy = "source_busy"
	ReasonTreeBusy   = "tree_busy"
	// ReasonTreeUnknown is a tree whose facts are not those of a made
	// tree (§5.1).
	ReasonTreeUnknown = "tree_unknown"
	// ReasonInternal is a run ended by a fault of the runner's own (a
	// panic recovered, §2.2).
	ReasonInternal = "internal"
)

// The forms a project key, a task key, a branch of Quadit's and a base
// must have to be used in a path, a branch or the prompt.
var (
	ProjectKeyForm = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)
	TaskKeyForm    = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}-[1-9][0-9]{0,9}$`)
	BaseForm       = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/-]{0,199}$`)
)
