// Worktrees: a task's own worktree of its project's source, as rows the
// server's agents write (design note v3.2, 2.5).

package core

import "time"

// Where a worktree stands on disk (Worktree.Disk): none before it is
// made, making while git makes it, made, gone, or unknown until an
// observation proves which.
const (
	DiskNone    = "none"
	DiskMaking  = "making"
	DiskMade    = "made"
	DiskGone    = "gone"
	DiskUnknown = "unknown"
)

// A worktree's setup (Worktree.Setup): none run yet, running, done or
// failed; one running or failed runs again before the next program.
const (
	SetupNone    = "none"
	SetupRunning = "running"
	SetupDone    = "done"
	SetupFailed  = "failed"
)

// DiskStates are every state of a worktree on disk.
var DiskStates = []string{DiskNone, DiskMaking, DiskMade, DiskGone, DiskUnknown}

// How a worktree ended (Worktree.EndState); "" is live.
const (
	TreeMerged    = "merged"
	TreeRemoved   = "removed"
	TreeAbandoned = "abandoned"
	TreeLost      = "lost"
)

// TreeEnds are every way a worktree ends.
var TreeEnds = []string{TreeMerged, TreeRemoved, TreeAbandoned, TreeLost}

// Worktree is one generation of a task's worktree in its project's source
// (one live per task), made under one binding of the hold.
type Worktree struct {
	ID          string `json:"id" db:"id"`
	WorkspaceID string `json:"-" db:"workspace_id"`
	ProjectID   string `json:"project_id" db:"project_id"`
	SourceID    string `json:"source_id" db:"source_id"`
	SourceRev   int    `json:"source_rev" db:"source_rev"`
	Binding     int64  `json:"-" db:"binding"`
	TaskID      string `json:"task_id,omitempty" db:"task_id,null"` // "" once the task is purged (ended trees only)
	Generation  int    `json:"generation" db:"generation"`
	// Slot is the tree's number among its source's live trees, kept for its
	// life: the lowest one free when it was made (QUADIT_SLOT).
	Slot      int    `json:"slot" db:"slot"`
	AgentID   string `json:"agent_id" db:"agent_id"`
	Branch    string `json:"branch" db:"branch"`
	Base      string `json:"base" db:"base"`
	BaseOID   string `json:"base_oid,omitempty" db:"base_oid"`
	Setup     string `json:"setup" db:"setup"`
	Isolation string `json:"isolation,omitempty" db:"isolation"` // IsolationHost, IsolationContainer
	EndState  string `json:"end_state,omitempty" db:"end_state"`
	Disk      string `json:"disk" db:"disk"`
	RunHead   string `json:"run_head,omitempty" db:"run_head"`
	RunHeadAt int64  `json:"run_head_at,omitempty" db:"run_head_at,null"`
	SeenHead  string `json:"seen_head,omitempty" db:"seen_head"`
	Ahead     int    `json:"ahead" db:"ahead"`
	Behind    int    `json:"behind" db:"behind"`
	Dirty     int    `json:"dirty" db:"dirty"`
	// Lines are the lines the branch adds and removes since its base, as its
	// last run ended; nil when not known, or when it changes a binary file.
	Lines     *int   `json:"lines,omitempty" db:"lines"`
	SeenAt    int64  `json:"seen_at,omitempty" db:"seen_at,null"`
	SeenWords string `json:"seen_words,omitempty" db:"seen_words"`
	CreatedAt int64  `json:"created_at" db:"created_at"`
	OpenedAt  int64  `json:"opened_at,omitempty" db:"opened_at,null"`
	EndedAt   int64  `json:"ended_at,omitempty" db:"ended_at,null"`
	EndedBy   string `json:"ended_by,omitempty" db:"ended_by,null"`
	EndWords  string `json:"end_words,omitempty" db:"end_words"`
	// Reached are the branches, besides its base, that its work was seen in
	// once merged.
	Reached    []string `json:"-" db:"reached,json"`
	UpdatedSeq int64    `json:"updated_seq" db:"updated_seq"`
}

// Live reports whether the worktree has not ended.
func (w Worktree) Live() bool { return w.EndState == "" }

// WorktreeRemovedKept is how long an ended worktree's row is kept once its
// task is purged, before it is pruned.
const WorktreeRemovedKept = 30 * 24 * time.Hour
