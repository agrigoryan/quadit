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

// Why a merge that merged did not push (merged_not_pushed), or does not
// know whether it did (merged_push_unknown): the runner's code in its
// outcome's reason, which the public result says as why. NotPushedNever
// is the server's own (the merge may not push).
const (
	NotPushedNever       = "push_never"        // the source's push policy is never, or the merge was asked with no push
	NotPushedNoRemote    = "no_remote"         // the source has no origin to push to
	NotPushedBaseAhead   = "base_ahead"        // the base has commits no merge made, which a push would publish
	NotPushedRangeTooBig = "range_too_large"   // a push would publish more commits than can be checked
	NotPushedNoBase      = "origin_no_base"    // origin has no branch of the base's name
	NotPushedDestination = "destination"       // the source's push settings name a destination Quadit does not push to
	NotPushedOriginMoved = "origin_moved"      // origin's base is not in the result's history
	NotPushedUnreadable  = "origin_unreadable" // origin could not be fetched or read
	NotPushedRefused     = "push_refused"      // origin, or a hook, refused the push
	NotPushedOutOfTime   = "out_of_time"       // the merge's time ran out before the push
	NotPushedInterrupted = "interrupted"       // the holder stopped, or crashed, before the push was proven
	NotPushedUnknown     = "push_unknown"      // the push was made and is not proven
)

// NotPushedWhys are every code a merge that did not push may give.
var NotPushedWhys = []string{NotPushedNever, NotPushedNoRemote, NotPushedBaseAhead, NotPushedRangeTooBig, NotPushedNoBase,
	NotPushedDestination, NotPushedOriginMoved, NotPushedUnreadable, NotPushedRefused, NotPushedOutOfTime, NotPushedInterrupted, NotPushedUnknown}

// PlaceMain is where a chat's run works in a folder in worktree mode: the
// folder itself, its main checkout (RunPlace.Mode), holding the folder's
// own lock as a run in place does, while the tasks' worktrees go on
// beside it. A folder's mode is never PlaceMain.
const PlaceMain = "main"
