package core

import "encoding/json"

// AgentHold is the install's one hold on the agents (agent_hold, id 1):
// the machine whose data folder runs them (HostID, "" never taken), the
// fence every take raises and every agent-side write compares, and the
// binding every rebind and restore raises, which every row about a
// physical thing carries. Nothing is admitted for HoldQuiet after
// BoundAt. It has no owner clock: no expiry, renewal or release.
type AgentHold struct {
	HostID  string `json:"host_id,omitempty" db:"host_id,null"`
	Fence   int64  `json:"fence" db:"fence"`
	Binding int64  `json:"binding" db:"binding"`
	TakenAt int64  `json:"taken_at,omitempty" db:"taken_at,null"`
	BoundAt int64  `json:"bound_at,omitempty" db:"bound_at,null"`
	// OpenedFence is the fence whose holder ended its recovery pass and
	// admits work; another than Fence: the pass is still running.
	OpenedFence int64 `json:"opened_fence,omitempty" db:"opened_fence"`
}

// Quarantine is a group of a claim or an operation the holder could not
// reap: its record under the data folder's groups, for the binding whose
// folder holds it. A close is cleared (a person's request) or gone (found
// gone by a later reap); both need the group empty and its .hold free.
type Quarantine struct {
	ID         string `json:"id" db:"id"`
	Binding    int64  `json:"binding" db:"binding"`
	Record     string `json:"record" db:"record"`
	Words      string `json:"words" db:"words"`
	Everything bool   `json:"everything" db:"everything"` // an unreadable record: all of the agents' folder
	Since      int64  `json:"since" db:"since"`
	ClearedAt  int64  `json:"cleared_at,omitempty" db:"cleared_at,null"`
	ClearedWhy string `json:"cleared_why,omitempty" db:"cleared_why,null"`
	ClearedBy  string `json:"cleared_by,omitempty" db:"cleared_by,null"`
}

// How a quarantine closed.
const (
	QuarantineCleared = "cleared"
	QuarantineGone    = "gone"
)

// QuarantinePlace is a place a quarantine keeps: a path, and the source,
// tree and run it is of, by value (any workspace's).
type QuarantinePlace struct {
	QuarantineID string `json:"quarantine_id" db:"quarantine_id"`
	N            int    `json:"n" db:"n"`
	Path         string `json:"path" db:"path"`
	SourceID     string `json:"source_id,omitempty" db:"source_id,null"`
	WorktreeID   string `json:"worktree_id,omitempty" db:"worktree_id,null"`
	RunID        string `json:"run_id,omitempty" db:"run_id,null"`
}

// HostRequest is a person's act that needs the host, made by whichever
// server took it and done by the holder: taken by its fence, then answered
// done or refused. One of another binding than the hold's is dead.
type HostRequest struct {
	ID          string          `json:"id" db:"id"`
	Kind        string          `json:"kind" db:"kind"`
	Args        json.RawMessage `json:"args" db:"args,json"`
	AskedBy     string          `json:"asked_by,omitempty" db:"asked_by,null"` // "" for a purge's chat_folder_remove
	WorkspaceID string          `json:"workspace_id,omitempty" db:"workspace_id,null"`
	ProjectID   string          `json:"project_id,omitempty" db:"project_id,null"`
	Binding     int64           `json:"binding" db:"binding"`
	State       string          `json:"state" db:"state"`
	Reason      string          `json:"reason,omitempty" db:"reason"`
	TakenFence  int64           `json:"taken_fence" db:"taken_fence"`
	Answer      json.RawMessage `json:"answer,omitempty" db:"answer,json"`
	AskedAt     int64           `json:"asked_at" db:"asked_at"`
	TakenAt     int64           `json:"taken_at,omitempty" db:"taken_at,null"`
	AnsweredAt  int64           `json:"answered_at,omitempty" db:"answered_at,null"`
}

// The kinds of host request.
const (
	RequestSourceSet       = "source_set"
	RequestSourceClear     = "source_clear"
	RequestSourceRepin     = "source_repin"
	RequestProbe           = "probe"
	RequestQuarantineClear = "quarantine_clear"
	RequestLeftovers       = "leftovers"
	RequestTreeInspect     = "tree_inspect"
	RequestOpClose         = "op_close"
	RequestChatFolder      = "chat_folder_remove"
)

// SourceRequests are the kinds that change a project's source: one is
// open per project and binding, and it keeps new grants off the project.
var SourceRequests = []string{RequestSourceSet, RequestSourceClear, RequestSourceRepin}

// The states of a host request.
const (
	RequestOpen    = "open"
	RequestDone    = "done"
	RequestRefused = "refused"
)
