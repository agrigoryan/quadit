// Folders: where a computer works for a project, and how: in place or in
// a worktree for each task, and what a chat's agent does with the
// finished branches of a folder of worktrees.

package core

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
