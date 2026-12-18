// Sources: how the agents work in a project's folder: in place or in a
// worktree for each task, and what a chat's agent does with the finished
// branches of a source of worktrees.

package core

// How the agents work in a source (its mode): in the folder
// itself, one run at a time; or in a worktree of the folder's repository
// for each task, on the task's own branch, tasks side by side.
const (
	FolderInPlace  = "in_place"
	FolderWorktree = "worktree"
)

// FolderModes are every mode a folder may have.
var FolderModes = []string{FolderInPlace, FolderWorktree}

// What a chat's agent does with the finished branches of a worktree
// folder's tasks (the source's merge policy): merges one into the base by itself
// once it has read the result and closed the task (the default), or asks
// its person first with an approval.
const (
	MergeAuto = "auto"
	MergeAsk  = "ask"
)

// MergeModes are every merge setting a worktree folder may have.
var MergeModes = []string{MergeAuto, MergeAsk}

// Whether it then pushes the base to origin (the source's push policy): after its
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
