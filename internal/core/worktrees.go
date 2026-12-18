// Worktrees: a task's own worktree on a computer, as the computer's
// reports tell it.

package core

import "time"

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
