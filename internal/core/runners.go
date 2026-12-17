// Runners: a person's computer that runs agents for them, the folders it
// works in, and the accounts of the programs it starts there.

package core

import "time"

// How a runner works in a folder (RunnerFolder.Mode): in the folder
// itself, one run at a time; or in a worktree of the folder's repository
// for each task, on the task's own branch, tasks side by side.
const (
	FolderInPlace  = "in_place"
	FolderWorktree = "worktree"
)

// FolderModes are every mode a folder may have.
var FolderModes = []string{FolderInPlace, FolderWorktree}

// What a chat's agent does with the finished branches of a worktree
// folder's tasks (RunnerFolder.Merge): merges one into the base by itself
// once it has read the result and closed the task (the default), or asks
// its person first with an approval.
const (
	MergeAuto = "auto"
	MergeAsk  = "ask"
)

// MergeModes are every merge setting a worktree folder may have.
var MergeModes = []string{MergeAuto, MergeAsk}

// Whether it then pushes the base to origin (RunnerFolder.Push): after its
// merge, never forced (the default), or never, the person pushing.
const (
	PushAfterMerge = "after_merge"
	PushNever      = "never"
)

// PushModes are every push setting a worktree folder may have.
var PushModes = []string{PushAfterMerge, PushNever}

// PlaceMain is where a chat's run works in a folder in worktree mode: the
// folder itself, its main checkout (RunPlace.Mode), holding the folder's
// own lock as a run in place does, while the tasks' worktrees go on
// beside it. A folder's mode is never PlaceMain.
const PlaceMain = "main"

// Account kinds and what an account is billed by.
const (
	AccountCLILogin = "cli_login" // the program's own sign-in on the computer
	BillingUnknown  = "unknown"
)

// Runner is a computer of a person's (its owner) that runs agents for
// them: it takes only the runs that person asked for. People call it a
// computer. It is made by its owner and holds its own token (TokenRunner).
type Runner struct {
	ID          string `json:"id" db:"id"`
	WorkspaceID string `json:"-" db:"workspace_id"`
	OwnerID     string `json:"owner_id" db:"owner_id"`
	Name        string `json:"name" db:"name"`
	// MachineID is the computer's own id (16 lower-case hex), "" until it
	// first registers. A workspace has one runner of a machine at a time.
	MachineID string          `json:"-" db:"machine_id"`
	Version   string          `json:"version,omitempty" db:"version"` // of the runner, as it said when it last registered
	Programs  []RunnerProgram `json:"programs,omitempty" db:"programs,json"`
	Parallel  int             `json:"parallel" db:"parallel"` // how many runs it takes at once, 1 to RunnerParallelMost
	Paused    bool            `json:"paused" db:"paused"`
	SeenAt    int64           `json:"seen_at,omitempty" db:"seen_at,null"` // when it last called; written without an event
	CreatedAt int64           `json:"created_at" db:"created_at"`
	RemovedAt int64           `json:"removed_at,omitempty" db:"removed_at,null"`
}

// How many runs a runner takes at once: by default, and at most.
const (
	RunnerParallelDefault = 2
	RunnerParallelMost    = 8
)

// RunnerProgram is a program a runner found on its computer when it last
// registered.
type RunnerProgram struct {
	Program   string `json:"program"` // one of Programs
	Version   string `json:"version,omitempty"`
	SignedIn  bool   `json:"signed_in"`
	CheckedAt int64  `json:"checked_at"`
}

// RunnerFolder is the folder a runner works in for one project. Label is
// what it shows of it ("~/devel/game"); the path stays on the computer.
type RunnerFolder struct {
	ID          string `json:"id" db:"id"`
	WorkspaceID string `json:"-" db:"workspace_id"`
	RunnerID    string `json:"runner_id" db:"runner_id"`
	ProjectID   string `json:"project_id" db:"project_id"`
	Label       string `json:"label" db:"label"`
	Mode        string `json:"mode" db:"mode"` // one of FolderModes
	// Base is the branch a worktree folder's worktrees are made from, as
	// its computer was told when the folder was added; "" lets the
	// computer choose (the remote's default branch).
	Base string `json:"base,omitempty" db:"base"`
	// Merge and Push are a worktree folder's (MergeModes, PushModes), as
	// its computer told them; a folder in place has neither.
	Merge     string `json:"merge,omitempty" db:"merge_mode"`
	Push      string `json:"push,omitempty" db:"push_mode"`
	CreatedAt int64  `json:"created_at" db:"created_at"`
}

// Why a computer keeps a worktree whose task is closed (Worktree.Kept), as
// it says when it looks at its worktrees.
const (
	KeptNotCommitted = "not_committed" // it has files not committed
	KeptNotPushed    = "not_pushed"    // it has commits on no remote branch and not in its base
	KeptInUse        = "in_use"        // a run works in it
	KeptStuck        = "stuck"         // a program left there could not be stopped
)

// KeptReasons are every reason a computer keeps a worktree.
var KeptReasons = []string{KeptNotCommitted, KeptNotPushed, KeptInUse, KeptStuck}

// Worktree is a task's own worktree on a computer, in a worktree folder
// (W3): one per computer and task, on the task's branch there (a run's
// accept that gives another branch moves the row to it). Its computer's
// reports alone write it: the run's accept says where it is, the run's
// end and the computer's look at its worktrees what it holds. Path is its
// folder's label on the computer, its owner's business like a folder's
// (shown with the computer, not the task). A removed one is kept
// WorktreeRemovedKept, then dropped.
type Worktree struct {
	ID          string `json:"id" db:"id"`
	WorkspaceID string `json:"-" db:"workspace_id"`
	RunnerID    string `json:"runner_id" db:"runner_id"`
	ProjectID   string `json:"project_id" db:"project_id"` // the project whose folder it was made from
	TaskID      string `json:"task_id" db:"task_id"`
	Path        string `json:"-" db:"path"`
	Branch      string `json:"branch" db:"branch"`
	Base        string `json:"base,omitempty" db:"base"`               // the branch it was made from
	BaseCommit  string `json:"base_commit,omitempty" db:"base_commit"` // and the commit
	// What it holds, as its computer last told: its HEAD, the commits
	// ahead of and behind its base, the files not committed (untracked
	// ones git does not ignore among them), whether HEAD is on a remote
	// branch and whether it is in the base; its size on disk; and, its
	// task closed, why the computer keeps it (one of KeptReasons).
	Head   string `json:"head,omitempty" db:"head"`
	Ahead  int    `json:"ahead" db:"ahead"`
	Behind int    `json:"behind" db:"behind"`
	Dirty  int    `json:"dirty" db:"dirty"`
	Pushed bool   `json:"pushed" db:"pushed"`
	Merged bool   `json:"merged" db:"merged"`
	Bytes  int64  `json:"bytes,omitempty" db:"bytes"`
	Kept   string `json:"kept,omitempty" db:"kept"`
	// ToldAt is when its computer last told what it holds; 0 (null) is
	// not known: not told since a run's accept, whatever the counts say.
	// RemovedAt is when it said the worktree is gone, or its computer was.
	ToldAt     int64 `json:"told_at,omitempty" db:"told_at,null"`
	CreatedAt  int64 `json:"created_at" db:"created_at"`
	RemovedAt  int64 `json:"removed_at,omitempty" db:"removed_at,null"`
	UpdatedSeq int64 `json:"updated_seq" db:"updated_seq"`
}

// Known reports whether its computer told what the worktree holds since
// a run's accept last made or took it.
func (w Worktree) Known() bool { return w.ToldAt != 0 }

// Unmerged reports whether the worktree, not removed, holds commits that
// are not in its base, or may: what it holds is not known.
func (w Worktree) Unmerged() bool {
	return w.RemovedAt == 0 && (!w.Known() || w.Ahead > 0 && !w.Merged)
}

// WorktreeRemovedKept is how long a worktree is kept once removed: its
// branch is still the one a claim of its task names on its computer.
const WorktreeRemovedKept = 30 * 24 * time.Hour

// Account is what one program on one runner works under: made when the
// runner registers with the program found. A hold (HeldUntil) keeps runs
// off it until then, with the reason.
type Account struct {
	ID          string `json:"id" db:"id"`
	WorkspaceID string `json:"-" db:"workspace_id"`
	Kind        string `json:"kind" db:"kind"` // AccountCLILogin
	Program     string `json:"program" db:"program"`
	RunnerID    string `json:"runner_id" db:"runner_id"`
	OwnerID     string `json:"owner_id" db:"owner_id"`
	Billing     string `json:"billing" db:"billing"` // BillingUnknown
	HeldUntil   int64  `json:"held_until,omitempty" db:"held_until,null"`
	HeldReason  string `json:"held_reason,omitempty" db:"held_reason"`
}
