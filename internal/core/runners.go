// Runners: a person's computer that runs agents for them, and the
// programs it found there. Its folders are in folders.go, its accounts in
// accounts.go, its worktrees in worktrees.go.

package core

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
