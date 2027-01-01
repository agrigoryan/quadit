package core

import "encoding/json"

// RunSource is a source a claim may work in (run_sources): its own (the
// run's project's, with the task's tree in a worktree source) or, for a
// chat of no project, one attached. The rows are the claim's: they go when
// the claim goes back to requested, and stay with an ended run.
type RunSource struct {
	RunID       string `json:"run_id" db:"run_id"`
	ClaimID     string `json:"-" db:"claim_id"`
	WorkspaceID string `json:"-" db:"workspace_id"`
	SourceID    string `json:"source_id" db:"source_id"`
	ProjectID   string `json:"project_id" db:"project_id"`
	Rev         int    `json:"rev" db:"rev"` // the source's rev it was granted at
	Role        string `json:"role" db:"role"`
	WorktreeID  string `json:"worktree_id,omitempty" db:"worktree_id,null"`
}

// The roles of a run's source.
const (
	SourceOwn      = "own"
	SourceAttached = "attached"
)

// Operation is what Quadit itself does in a worktree, a merge, a
// removal of it or a measurement, done by the holder in one attempt: queued, then running through its steps (Step), then ended.
type Operation struct {
	ID          string          `json:"id" db:"id"`
	WorkspaceID string          `json:"-" db:"workspace_id"`
	Kind        string          `json:"kind" db:"kind"`
	Origin      string          `json:"origin" db:"origin"`
	SourceID    string          `json:"source_id" db:"source_id"`
	WorktreeID  string          `json:"worktree_id" db:"worktree_id"`
	TaskID      string          `json:"task_id,omitempty" db:"task_id,null"` // "" once the task is purged
	Binding     int64           `json:"-" db:"binding"`
	State       string          `json:"state" db:"state"`
	Step        string          `json:"step,omitempty" db:"step"`
	Steps       int             `json:"steps" db:"steps"`
	Outcome     string          `json:"outcome,omitempty" db:"outcome"`
	Result      json.RawMessage `json:"result,omitempty" db:"result,json"`
	Diagnostics string          `json:"diagnostics,omitempty" db:"diagnostics"`
	AskedBy     string          `json:"asked_by,omitempty" db:"asked_by,null"`
	RequestID   string          `json:"-" db:"request_id"`
	Intent      string          `json:"-" db:"intent"`
	InventoryID string          `json:"inventory_id,omitempty" db:"inventory_id,null"`
	EndedBy     string          `json:"ended_by,omitempty" db:"ended_by,null"`
	CreatedAt   int64           `json:"created_at" db:"created_at"`
	StartedAt   int64           `json:"started_at,omitempty" db:"started_at,null"`
	EndedAt     int64           `json:"ended_at,omitempty" db:"ended_at,null"`
	UpdatedSeq  int64           `json:"updated_seq" db:"updated_seq"`
}

// The kinds and origins of an operation.
const (
	OpMerge   = "merge"
	OpRemove  = "remove"
	OpMeasure = "measure"

	OpByRun      = "run"
	OpByApproval = "approval"
	OpByPerson   = "person"
	OpBySystem   = "system"
)

// OpKinds are the kinds of operation.
var OpKinds = []string{OpMerge, OpRemove, OpMeasure}

// The states of an operation: open while queued, running or unresolved.
const (
	OpQueued     = "queued"
	OpRunning    = "running"
	OpDone       = "done"
	OpFailed     = "failed"
	OpUnresolved = "unresolved"
	OpCanceled   = "canceled"
	OpClosed     = "closed"
)

// OpenOpStates are the states of an operation not ended.
var OpenOpStates = []string{OpQueued, OpRunning, OpUnresolved}

// OperationStep is one step record of an operation's one attempt, in
// order (N from 1).
type OperationStep struct {
	OperationID string          `json:"operation_id" db:"operation_id"`
	WorkspaceID string          `json:"-" db:"workspace_id"`
	N           int             `json:"n" db:"n"`
	Step        string          `json:"step" db:"step"`
	Data        json.RawMessage `json:"data,omitempty" db:"data,json"`
	At          int64           `json:"at" db:"at"`
}

// Inventory is what a removal's inspection found, written once: what a
// confirming removal is asked for by.
type Inventory struct {
	ID          string          `json:"id" db:"id"`
	WorkspaceID string          `json:"-" db:"workspace_id"`
	OperationID string          `json:"operation_id" db:"operation_id"`
	Kind        string          `json:"-" db:"kind"` // always OpRemove, for the key to the operation
	WorktreeID  string          `json:"worktree_id" db:"worktree_id"`
	Binding     int64           `json:"-" db:"binding"`
	Mode        string          `json:"mode" db:"mode"`
	Digest      string          `json:"digest" db:"digest"`
	Facts       json.RawMessage `json:"facts" db:"facts,json"`
	At          int64           `json:"at" db:"at"`
}

// OperationMerge is what a merge operation merges: the tree's branch at
// head into base, from a run's ask or a person's approval.
type OperationMerge struct {
	OperationID  string   `json:"operation_id" db:"operation_id"`
	Kind         string   `json:"-" db:"kind"` // always OpMerge
	Origin       string   `json:"origin" db:"origin"`
	WorkspaceID  string   `json:"-" db:"workspace_id"`
	WorktreeID   string   `json:"worktree_id" db:"worktree_id"`
	SourceID     string   `json:"source_id" db:"source_id"`
	SourceRev    int      `json:"source_rev" db:"source_rev"`
	Branch       string   `json:"branch" db:"branch"`
	Head         string   `json:"head" db:"head"`
	Base         string   `json:"base" db:"base"`
	MayPush      bool     `json:"may_push" db:"may_push"`
	Ask          bool     `json:"ask" db:"ask"`
	ChatThreadID ThreadID `json:"chat_thread_id,omitempty" db:"chat_thread_id,null"` // "" once the chat is purged
	ChatKind     string   `json:"-" db:"chat_kind"`                                  // always ThreadChat
	RunID        string   `json:"run_id,omitempty" db:"run_id,null"`
	DecisionID   string   `json:"decision_id,omitempty" db:"decision_id,null"`
	// Unreviewed: a person merged it though its review had not passed.
	Unreviewed bool `json:"unreviewed,omitempty" db:"unreviewed"`
}

// MergeApproval is a person's merge decision on a chat: the merge a run
// asked for, as it was asked, and its answer.
type MergeApproval struct {
	DecisionID     string `json:"decision_id" db:"decision_id"`
	DecisionKind   string `json:"-" db:"decision_kind"` // always merge
	WorkspaceID    string `json:"-" db:"workspace_id"`
	ThreadID       string `json:"thread_id" db:"thread_id"`
	AskOperationID string `json:"ask_operation_id" db:"ask_operation_id"`
	Ask            bool   `json:"-" db:"ask"` // always true
	WorktreeID     string `json:"worktree_id" db:"worktree_id"`
	SourceID       string `json:"source_id" db:"source_id"`
	SourceRev      int    `json:"source_rev" db:"source_rev"`
	Branch         string `json:"branch" db:"branch"`
	Head           string `json:"head" db:"head"`
	Base           string `json:"base" db:"base"`
	MayPush        bool   `json:"may_push" db:"may_push"`
	Answer         string `json:"answer,omitempty" db:"answer"`
	AnsweredAt     int64  `json:"answered_at,omitempty" db:"answered_at,null"`
}
