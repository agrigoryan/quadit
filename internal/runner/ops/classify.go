package ops

import (
	"context"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

// Step is one step record of an operation, as Recovery gives it.
type Step = seam.StepRecord

// Classified is Classify's answer: the outcome Finish writes, with the
// evidence it was proven by in Outcome.Recovered at the two boundaries
// (H19), and that evidence again here.
type Classified struct {
	Outcome   seam.Outcome
	Recovered *seam.Recovered
}

// Recovering is what Classify reads with: an operation of this binding
// left running, its step records in order, and where its evidence is.
type Recovering struct {
	Op    string
	Kind  seam.OpKind
	Steps []Step

	Git       place.GitRun
	Env       []string
	AuthToken string
	Dir       string // a merge's base checkout
	FolderID  string // its pinned identity
	CommonID  string // its common dir's
	Base      string
}

// Classify gives a running operation's class by evidence only (§6.3): nothing
// done, positively proven done, or unresolved. No class is decided by the
// absence of something; an error is unresolved.
func Classify(ctx context.Context, r Recovering) Classified {
	last := seam.StepNone
	if n := len(r.Steps); n > 0 {
		last = r.Steps[n-1].Name
	}
	if !slices.ContainsFunc(r.Steps, func(s Step) bool { return s.Name.IsIntent() }) {
		return Classified{Outcome: failed(seam.ReasonInterrupted, "the holder stopped before its first act")}
	}
	return begun[r.Kind](r, ctx, last)
}

// begun is how an operation left running after its first act is classed, by
// its kind and its last step.
var begun = map[seam.OpKind]func(r Recovering, ctx context.Context, last seam.StepName) Classified{
	seam.OpMerge:   Recovering.merge,
	seam.OpRemoval: Recovering.removal,
	seam.OpCleanup: Recovering.removal,
	seam.OpMeasure: Recovering.measure,
}

// facts are the facts of the step named, the zero value without it.
func (r Recovering) facts(name seam.StepName) seam.StepFacts {
	for _, s := range r.Steps {
		if s.Name == name {
			return s.Facts
		}
	}
	return seam.StepFacts{}
}

// measure: a measurement has no act that cannot be done again, so it never
// writes an intent and none is ever found begun.
func (r Recovering) measure(_ context.Context, last seam.StepName) Classified {
	return Classified{Outcome: unresolved(seam.ReasonInterrupted, "the holder stopped after "+string(last))}
}

func (r Recovering) removal(_ context.Context, last seam.StepName) Classified {
	inv := r.facts(seam.StepInspected).Inventory
	switch {
	case last == seam.StepBranchDeleted:
		return Classified{Outcome: removed}
	case last == seam.StepFolderRemoved && inv != nil && inv.OID == "":
		return Classified{Outcome: removed} // a mode with no branch
	}
	return Classified{Outcome: unresolved(seam.ReasonInterrupted, "the holder stopped after "+string(last))}
}

func (r Recovering) merge(ctx context.Context, last seam.StepName) Classified {
	switch last {
	case seam.StepMerged:
		return Classified{Outcome: seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: seam.NotPushedInterrupted, Merged: r.facts(seam.StepMerged).Merged}}
	case seam.StepPushed:
		return Classified{Outcome: seam.Outcome{State: seam.OpDone, Outcome: seam.MergedPushed, Merged: r.facts(seam.StepMerged).Merged, PushedCommits: r.carried()}}
	case seam.StepMergingBefore:
		return r.mergingBefore(ctx)
	case seam.StepPushingBefore:
		return r.pushingBefore(ctx)
	}
	return Classified{Outcome: unresolved(seam.ReasonInterrupted, "the holder stopped after "+string(last))}
}

// mergingBefore: the base tip's parents exactly base_before and head, and
// its trailer this operation's id. Anything else, an unchanged tip
// included, is unresolved (G1). Recovery never starts a push.
func (r Recovering) mergingBefore(ctx context.Context) Classified {
	checked := r.facts(seam.StepChecked).Checked
	if checked == nil {
		return Classified{Outcome: unresolved(seam.ReasonInterrupted, "no checked step")}
	}
	if why := r.identities(ctx); why != "" {
		return Classified{Outcome: unresolved(ReasonCheckoutChanged, why)}
	}
	g := r.Git.In(r.Dir, r.Env)
	if why := r.overridden(ctx); why != "" {
		return Classified{Outcome: unresolved(ReasonUnreadable, why)}
	}
	tip, err := ReadMerge(ctx, g, "refs/heads/"+r.Base)
	switch {
	case err != nil:
		return Classified{Outcome: unresolved(ReasonUnreadable, place.GitWords(err))}
	case !slices.Equal(tip.Parents, []string{checked.BaseBefore, checked.Head}) || tip.Trailer != r.Op:
		return Classified{Outcome: unresolved(seam.ReasonInterrupted, "the base tip is not proven this operation's merge")}
	}
	countMerged(ctx, g, tip)
	ev := &seam.Recovered{Merged: tip}
	return Classified{Outcome: seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: seam.NotPushedInterrupted, Merged: tip, Recovered: ev}, Recovered: ev}
}

// pushingBefore: the remote's base names the result or a descendant (a
// commit here whose history holds it) → merged_pushed; anything else →
// merged_push_unknown. A push is never repeated.
func (r Recovering) pushingBefore(ctx context.Context) Classified {
	merged := r.facts(seam.StepMerged).Merged
	intent := r.facts(seam.StepPushingBefore).Push
	unknown := Classified{Outcome: seam.Outcome{State: seam.OpDone, Outcome: seam.MergedPushUnknown, Reason: seam.NotPushedUnknown, Merged: merged}}
	if intent == nil {
		return unknown
	}
	if why := r.identities(ctx); why != "" {
		unknown.Outcome.Words = why
		return unknown
	}
	g := r.Git.In(r.Dir, r.Env)
	g.Network, g.Within, g.AuthToken = true, FetchWithin, r.AuthToken
	out, err := g.Run(ctx, "ls-remote", "--", intent.URL, "refs/heads/"+intent.Base)
	if err != nil {
		unknown.Outcome.Words = place.GitWords(err)
		return unknown
	}
	// The record of exactly the base's ref: ls-remote's pattern matches
	// any ref ending so (refs/heads/archive/refs/heads/main).
	tip := ""
	for line := range strings.Lines(string(out)) {
		oid, name, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		if ok && name == "refs/heads/"+intent.Base {
			tip = oid
		}
	}
	if why := r.overridden(ctx); why != "" {
		unknown.Outcome.Words = why
		return unknown
	}
	read := r.Git.In(r.Dir, r.Env)
	if tip == "" {
		return unknown
	}
	if in, err := read.Ancestor(ctx, intent.Result, tip); err != nil || !in {
		return unknown
	}
	ev := &seam.Recovered{RemoteTip: tip}
	return Classified{Outcome: seam.Outcome{State: seam.OpDone, Outcome: seam.MergedPushed, Merged: merged, Recovered: ev, PushedCommits: new(intent.Commits)},
		Recovered: ev}
}

// carried is how many commits a pushed step's push carried, as its
// intent counted them: 0 when origin held them already, nil unwritten.
func (r Recovering) carried() *int {
	intent := r.facts(seam.StepPushingBefore).Push
	switch pushed := r.facts(seam.StepPushed).Pushed; {
	case pushed != nil && pushed.Already:
		return new(0)
	case intent != nil:
		return new(intent.Commits)
	}
	return nil
}

// overridden is why the repository's history cannot be proven (its
// grafts), "" when it can.
func (r Recovering) overridden(ctx context.Context) string {
	common, err := r.Git.In(r.Dir, r.Env).Line(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return place.GitWords(err)
	}
	return place.HistoryOverridden(common)
}

// identities is why the checkout is not the source's, "" when it is: verified
// before each physical read.
func (r Recovering) identities(ctx context.Context) string {
	if id, err := system.FolderIdentity(r.Dir); err != nil || id != r.FolderID {
		return "the checkout is not the source's folder"
	}
	common, err := r.Git.In(r.Dir, r.Env).Line(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return place.GitWords(err)
	}
	if id, err := system.FolderIdentity(common); err != nil || id != r.CommonID {
		return "the checkout's repository is not the source's"
	}
	return ""
}
