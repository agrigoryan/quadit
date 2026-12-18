package ops

import (
	"context"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

// Step is one step record of an operation, as the recovery pass reads it.
type Step struct {
	Name  seam.StepName
	Facts seam.StepFacts
}

// Recovered is the evidence a recovery read proves an operation's end by
// at the two boundaries with no later step to show it (H19): after
// merging:before, the merge commit read at the base tip; after
// pushing:before, the remote tip that names the result or a descendant.
type Recovered struct {
	Merged    *seam.MergeResult `json:"merged,omitempty"`
	RemoteTip string            `json:"remote_tip,omitempty"`
}

// Classified is Classify's answer: the outcome Finish writes, and the
// evidence it was proven by, if any.
type Classified struct {
	Outcome   seam.Outcome
	Recovered *Recovered
}

// Recovering is what Classify reads with: an operation of this binding
// left running, its step records in order, and where its evidence is.
type Recovering struct {
	Op    string
	Kind  seam.OpKind
	Steps []Step

	Git      string
	Env      []string
	Dir      string // a merge's base checkout
	FolderID string // its pinned identity
	CommonID string // its common dir's
	Base     string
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
	if r.Kind == seam.OpMerge {
		return r.merge(ctx, last)
	}
	return r.removal(last)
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

func (r Recovering) removal(last seam.StepName) Classified {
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
		return Classified{Outcome: seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Merged: r.facts(seam.StepMerged).Merged}}
	case seam.StepPushed:
		return Classified{Outcome: seam.Outcome{State: seam.OpDone, Outcome: seam.MergedPushed, Merged: r.facts(seam.StepMerged).Merged}}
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
	g := place.GitCall{Exe: r.Git, Dir: r.Dir, Env: r.Env}
	tip, err := ReadMerge(ctx, g, "refs/heads/"+r.Base)
	switch {
	case err != nil:
		return Classified{Outcome: unresolved(ReasonUnreadable, place.GitWords(err))}
	case !slices.Equal(tip.Parents, []string{checked.BaseBefore, checked.Head}) || tip.Trailer != r.Op:
		return Classified{Outcome: unresolved(seam.ReasonInterrupted, "the base tip is not proven this operation's merge")}
	}
	return Classified{
		Outcome:   seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Merged: tip},
		Recovered: &Recovered{Merged: tip},
	}
}

// pushingBefore: the remote's base names the result or a descendant (a
// commit here whose history holds it) → merged_pushed; anything else →
// merged_push_unknown. A push is never repeated.
func (r Recovering) pushingBefore(ctx context.Context) Classified {
	merged := r.facts(seam.StepMerged).Merged
	intent := r.facts(seam.StepPushingBefore).Push
	unknown := Classified{Outcome: seam.Outcome{State: seam.OpDone, Outcome: seam.MergedPushUnknown, Merged: merged}}
	if intent == nil {
		return unknown
	}
	if why := r.identities(ctx); why != "" {
		unknown.Outcome.Words = why
		return unknown
	}
	g := place.GitCall{Exe: r.Git, Dir: r.Dir, Env: r.Env, Network: true, Within: FetchWithin}
	out, err := g.Run(ctx, "ls-remote", "--", intent.URL, "refs/heads/"+intent.Base)
	if err != nil {
		unknown.Outcome.Words = place.GitWords(err)
		return unknown
	}
	tip, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\t")
	read := place.GitCall{Exe: r.Git, Dir: r.Dir, Env: r.Env}
	if tip == "" || tip != intent.Result && !read.OK(ctx, "merge-base", "--is-ancestor", intent.Result, tip) {
		return unknown
	}
	return Classified{
		Outcome:   seam.Outcome{State: seam.OpDone, Outcome: seam.MergedPushed, Merged: merged},
		Recovered: &Recovered{RemoteTip: tip},
	}
}

// identities is why the checkout is not the source's, "" when it is: verified
// before each physical read.
func (r Recovering) identities(ctx context.Context) string {
	if id, err := system.FolderIdentity(r.Dir); err != nil || id != r.FolderID {
		return "the checkout is not the source's folder"
	}
	common, err := place.GitCall{Exe: r.Git, Dir: r.Dir, Env: r.Env}.Line(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return place.GitWords(err)
	}
	if id, err := system.FolderIdentity(common); err != nil || id != r.CommonID {
		return "the checkout's repository is not the source's"
	}
	return ""
}
