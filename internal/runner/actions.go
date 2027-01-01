// What the runner does itself in a project's folders, by kind of operation:
// the locks each needs and how its one attempt runs. The dispatcher
// (dispatch.go) takes the locks, starts it and writes its end; how one left
// running by a crash is judged is beside its steps (ops.Classify).

package runner

import (
	"context"

	"github.com/agrigoryan/quadit/internal/runner/ops"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// actions are the operations the runner can do.
var actions = map[seam.OpKind]action{
	seam.OpMerge:   {needs: needs{checkout: true}, lender: mergeLender, run: runMerge},
	seam.OpRemoval: {needs: needs{treeAlone: true}, run: runRemoval},
	seam.OpCleanup: {needs: needs{treeAlone: true}, run: runRemoval},
	seam.OpMeasure: {needs: needs{repositoryShortly: true, oneAtATime: "measuring"}, run: runMeasure},
}

// action is how the runner does one kind of operation.
type action struct {
	needs needs
	// lender is the claim whose hold on the checkout it may use instead of
	// waiting for its own, "" for none; nil when no claim lends to it.
	lender func(q seam.QueuedOp) string
	// run is its one attempt, its locks held and its start written; git runs
	// as groups of the operation's own. The error is seam.ErrFence alone.
	run func(ctx context.Context, o *opRun, git place.GitRun) (seam.Outcome, error)
}

// needs are how an operation takes locks besides its repository's and its
// tree's turn, which every one takes.
type needs struct {
	// repositoryShortly lets the repository's lock go once the tree's turn is
	// held: it may take long, and asks for the repository again for each act
	// that needs it (opRun.inRepository).
	repositoryShortly bool
	checkout          bool // the project's own checkout: its turn, and that it stays there
	treeAlone         bool // no one present in the tree either: it goes away
	// oneAtATime names what only one operation at a time does on this
	// computer, "" for none: two measurements would slow each other down.
	oneAtATime string
}

// unreadable is an operation failed before its attempt.
func unreadable(words string) seam.Outcome {
	return seam.Outcome{State: seam.OpFailed, Reason: ops.ReasonUnreadable, Words: words}
}

// mergeLender: the chat that asked a merge works in the checkout, and waits
// for it.
func mergeLender(q seam.QueuedOp) string {
	if q.Merge == nil {
		return ""
	}
	return q.Merge.Chat
}

func runMerge(ctx context.Context, o *opRun, git place.GitRun) (seam.Outcome, error) {
	r, q := o.r, o.q
	if q.Merge == nil || q.Source.Common == "" {
		return unreadable("the merge names no head, or its folder is no repository"), nil
	}
	tree := ""
	if dir := r.path(dirWork, q.Tree); dirThere(dir) {
		tree = dir
	}
	if q.Source.AuthMissing {
		return unreadable("configured git authentication secret could not be loaded"), nil
	}
	if q.Source.AuthToken != "" {
		if err := r.registerGitToken(q.Source.AuthToken); err != nil {
			return unreadable("git credentials could not be masked"), nil //nolint:nilerr // operation fails with Outcome rather than fence error
		}
	}
	m := &ops.Merge{
		Engine: r.eng, Fence: r.d.Fence, Op: q.ID,
		Git: git, Env: r.env, HooksEnv: place.ScriptEnv(r.env, nil, r.d.Quadit), AuthToken: q.Source.AuthToken, Mask: r.d.Masker.Text,
		Dir: q.Source.Path, Apart: func() string { return o.ownFolder("") }, FolderID: q.Source.FolderID, CommonID: q.Source.CommonID, Base: q.Source.Base,
		Key: q.Merge.Key, Branch: q.Branch, Head: q.Merge.Head, BaseCommit: q.BaseOID, Tree: tree, Isolation: q.Isolation,
		Push: q.Source.Push == wire.PushAfterMerge, Ask: q.Merge.Ask, Earlier: q.Merge.Earlier,
		Started: r.d.Clock.Now(), Now: r.d.Clock.Now,
	}
	return m.Run(ctx)
}

func runRemoval(ctx context.Context, o *opRun, git place.GitRun) (seam.Outcome, error) {
	r, q := o.r, o.q
	in := place.InspectInput{Git: git, ID: q.Tree, WorkDir: r.path(dirWork), WorkID: r.workID, RemovedDir: r.path(dirRemoved), RemovedID: r.removedID,
		Common: q.Source.Common, CommonID: q.Source.CommonID, Branch: q.Branch, Isolation: q.Isolation, Env: place.GitEnv(r.env)}
	rm := &ops.Removal{Engine: r.eng, Fence: r.d.Fence, Op: q.ID, In: in, Made: q.Made, Confirms: q.Confirms}
	return rm.Run(ctx)
}
