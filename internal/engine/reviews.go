// Reviews: another agent checks a task's change before it merges, when a
// person asked for it or the project is set so (the owner's rule: nothing
// is reviewed unless somebody wants it). Everything of it is decided here:
//
//	reviewOf      whether a task's change is reviewed, why, and how it stands
//	settleDone    what follows once a task is done and nobody works on it:
//	              its review is asked, or the chats hear that it is done and
//	              it merges
//	reviewEnded   what a reviewer's run that ended leaves: the verdict taken,
//	              another try, or a person asked
//	sendBack      a change that must be worked on again, to its builder or,
//	              past core.ReviewRounds, to a person
//
// A review is of one version of the change (its head). It is a conversation
// of its own on the task's thread (AgentSession.ReviewID): the reviewer
// starts fresh, works in the task's worktree while nobody else does, and
// neither carries nor hears what others write to that agent on the task.
// Its runs count in no cap: a review ends after two tries, and a change
// goes to a person after core.ReviewRounds.

package engine

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("review.finish", core.RoleMember, reviewFinish)
}

// causeReview is the cause of a review's run: no inbox item asks it.
const causeReview = "review"

// reviewAsker asks a reviewer's runs, which say what they have to with their
// verdict.
var reviewAsker = asker{
	asked:   func(run core.Run) bool { return run.ReviewID != "" },
	asks:    runReads.reviewsAsk,
	alone:   true,
	answers: func(runReads, core.Run) (bool, error) { return false, nil },
}

// reviewTries is how many runs a review gets to come to a verdict.
const reviewTries = 2

// ReviewStanding is whether a task's change is reviewed before it merges,
// why, and how far that is, as a read shows it and a merge asks it.
type ReviewStanding struct {
	// Applies says reviews are on for the task: it is reviewed, or, with a
	// project that skips small changes, may turn out to be.
	Applies bool `json:"applies"`
	// Needed says the change as it is now waits for a review to pass, or
	// did; Why is the reason either way (core.ReviewWhys), By who said so.
	Needed bool   `json:"needed"`
	Why    string `json:"why"`
	By     string `json:"by,omitempty"`
	// Lines are the change's added and removed lines, Small how many a
	// small one has at most here.
	Lines *int `json:"lines,omitempty"`
	Small int  `json:"small"`
	// Passed says this version's review passed; Unreviewed, that a person
	// merged it without.
	Passed     bool `json:"passed,omitempty"`
	Unreviewed bool `json:"unreviewed,omitempty"`
	// Last is the task's latest review.
	Last *core.Review `json:"last,omitempty"`

	tree core.Worktree
}

// ReviewOf is reviewOf for a read.
func ReviewOf(ctx context.Context, db store.DB, t core.Task, now int64) (ReviewStanding, error) {
	return runReads{ctx: ctx, db: db, at: now}.reviewOf(t)
}

// reviewOf says how task t stands with reviews. What was said of the task
// itself goes before what was said of its epic's goal, and that before the
// project's rule. Once a version of the change was reviewed, every later one
// is too (a fix, a conflict resolved), however small, unless a person said
// not to.
func (r runReads) reviewOf(t core.Task) (ReviewStanding, error) {
	var out ReviewStanding
	var pr core.Project
	if err := r.db.Get(r.ctx, &pr, store.Eq("id", t.ProjectID)); err != nil {
		return out, err
	}
	out.Small = pr.Settings.SmallLines()
	var trees []core.Worktree
	if err := r.db.List(r.ctx, &trees, store.Q{Where: []store.Cond{store.Eq("task_id", t.ID)}, Order: "-generation", Limit: 1}); err != nil {
		return out, err
	}
	if len(trees) > 0 {
		out.tree = trees[0]
		out.Lines = out.tree.Lines
		var err error
		if out.Unreviewed, err = r.mergedUnreviewed(out.tree); err != nil {
			return out, err
		}
	}
	var reviews []core.Review
	if err := r.db.List(r.ctx, &reviews, store.Q{Where: []store.Cond{store.Eq("task_id", t.ID)}, Order: "-created_at,-id", Limit: 1}); err != nil {
		return out, err
	}
	if len(reviews) > 0 {
		out.Last = &reviews[0]
	}
	goal, agreedBy, check, err := r.goalReview(t)
	if err != nil {
		return out, err
	}
	rule := pr.Settings.ReviewRule()
	small := out.Lines != nil && *out.Lines <= out.Small
	switch {
	case t.Review == core.ReviewNo:
		out.Why, out.By = core.ReviewWhyAsked, t.ReviewBy
	case t.Review == core.ReviewYes:
		out.Applies, out.Needed, out.Why, out.By = true, true, core.ReviewWhyAsked, t.ReviewBy
	case check && out.tree.Ahead == 0: // it changed nothing, as it should
		out.Why = core.ReviewWhyNone
	case goal == core.ReviewNo:
		out.Why, out.By = core.ReviewWhyGoal, agreedBy
	case goal == core.ReviewYes:
		out.Applies, out.Needed, out.Why, out.By = true, true, core.ReviewWhyGoal, agreedBy
	case rule == core.ReviewEvery:
		out.Applies, out.Needed, out.Why = true, true, core.ReviewWhyEvery
	case rule == core.ReviewLarge:
		out.Applies, out.Needed, out.Why = true, !small, core.ReviewWhyLarge
		if small {
			out.Why = core.ReviewWhySmall
		}
	default:
		out.Why = core.ReviewWhyNone
	}
	tree := out.tree
	if l := out.Last; l != nil && l.WorktreeID == tree.ID {
		out.Passed = l.State == core.ReviewPassed && l.Head == tree.RunHead
		reviewed := l.State == core.ReviewNeedsFix || l.State == core.ReviewPassed || l.Round > 1
		saidNo := t.Review == core.ReviewNo || t.Review == "" && goal == core.ReviewNo
		if reviewed && !saidNo && !out.Needed {
			out.Applies, out.Needed, out.Why = true, true, core.ReviewWhyFix
		}
	}
	// With no branch, nothing on it, or it merged already, there is nothing
	// to review. A branch git could not compare with its base (Lines nil,
	// none ahead) may hold something.
	empty := tree.RunHead == "" || tree.RunHead == tree.BaseOID || tree.Ahead == 0 && tree.Lines != nil
	if out.Needed && !out.Passed && (tree.ID == "" || empty || !tree.Live()) {
		out.Needed = false
	}
	return out, nil
}

// mergedUnreviewed says that tree was merged by a person's word that its
// review could be left out.
func (r runReads) mergedUnreviewed(tree core.Worktree) (bool, error) {
	if tree.EndState != core.TreeMerged {
		return false, nil
	}
	var anyway []core.OperationMerge
	if err := r.db.List(r.ctx, &anyway, store.Where(store.Eq("worktree_id", tree.ID), store.Eq("unreviewed", true))); err != nil || len(anyway) == 0 {
		return false, err
	}
	ids := make([]string, len(anyway))
	for i, m := range anyway {
		ids[i] = m.OperationID
	}
	n, err := r.db.Count(r.ctx, "operations", store.In("id", ids), store.In("state", []string{core.OpDone, core.OpClosed}))
	return n > 0, err
}

// waits says the change is held up by its review: it is needed and this
// version has not passed.
func (s ReviewStanding) waits() bool { return s.Needed && !s.Passed }

// worksOn says whether an agent works, or is to work, on t otherwise than
// reviewing it.
func (r runReads) worksOn(t core.Task) (bool, error) {
	n, err := r.db.Count(r.ctx, "runs", store.Eq("thread_id", t.ThreadID), store.In("state", core.OpenRunStates), store.Null("review_id"))
	return n > 0, err
}

// heldForReview says that t, done, is not yet done for the chats that
// handed it off: it waits for its review, or may still turn out to need
// one, once the run that works on it ends. settleDone tells them then.
func (c *cx) heldForReview(t core.Task) (bool, error) {
	st, err := c.reads().reviewOf(t)
	if err != nil || !st.Applies {
		return false, err
	}
	working, err := c.reads().worksOn(t)
	return working || st.waits(), err
}

// settleDone is what follows a change of task t, or the end of a run of it
// (run, nil for a change). Neither done nor handed back, a review under way
// is given up. Done with nobody at work on it: its review is asked when it
// needs one that has not passed; otherwise the chats that handed it off
// hear that it is done, and it merges by itself where it may
// (mergeWhenDone).
func (c *cx) settleDone(t core.Task, run *core.Run) error {
	if c.quiet || c.settling {
		return nil
	}
	if there, err := store.Find(c.ctx, c.tx, &t, store.Eq("id", t.ID), store.Live); err != nil || !there {
		return err
	}
	// An improvement under way is settled as it ends, on its best version.
	if _, under, err := c.reads().improving(t.ID); err != nil || under {
		return err
	}
	var status core.Status
	if err := c.tx.Get(c.ctx, &status, store.Eq("id", t.StatusID)); err != nil {
		return err
	}
	st, err := c.reads().reviewOf(t)
	if err != nil {
		return err
	}
	if status.Category != core.CatDone {
		// A result handed back is reviewed before its person has to look at
		// it. The task merges once somebody calls it done, all the same.
		back, err := c.handedBack(st)
		if err != nil {
			return err
		}
		if !back || !st.waits() || !core.OpenCategory(status.Category) {
			return c.dropReview(t)
		}
		if l := st.Last; run == nil && l != nil && l.State != core.ReviewAsked && l.Head == st.tree.RunHead && l.WorktreeID == st.tree.ID {
			return nil // reviewed as it is: the next move is the builder's or a person's
		}
	}
	if st.waits() {
		if l := st.Last; l != nil && l.Head == st.tree.RunHead && l.WorktreeID == st.tree.ID {
			switch l.State {
			case core.ReviewAsked:
				return nil
			case core.ReviewFailed:
				return nil // it waits for a person: review it again, or merge it anyway
			}
		}
		if err := c.dropReview(t); err != nil {
			return err
		}
		if working, err := c.reads().worksOn(t); err != nil || working {
			return err
		}
		// One that merges without its review is not reviewed.
		if n, err := c.tx.Count(c.ctx, "operations", store.Eq("worktree_id", st.tree.ID), store.In("state", core.OpenOpStates)); err != nil || n > 0 {
			return err
		}
		return c.askReview(t, st)
	}
	if err := c.dropReview(t); err != nil {
		return err
	}
	// The chats hear it now if they did not as it was called done; reviews
	// may have been turned off since.
	if working, err := c.reads().worksOn(t); err != nil || working {
		return err
	}
	if err := c.tellDone(t, st); err != nil {
		return err
	}
	return c.mergeWhenDone(t, run)
}

// handedBack says that the last run on the task's branch ended done and
// posted a result, which is how an agent hands back work it leaves for
// somebody else to call done.
func (c *cx) handedBack(st ReviewStanding) (bool, error) {
	if st.tree.ID == "" {
		return false, nil
	}
	last, there, err := c.lastIn(st.tree)
	if err != nil || !there || last.State != core.RunDone {
		return false, err
	}
	return c.postedResult(last)
}

// reviewAfterMerge asks for the review of a task that a queued merge, which
// will not be, kept from being asked.
func (c *cx) reviewAfterMerge(taskID string) error {
	var t core.Task
	if there, err := store.Find(c.ctx, c.tx, &t, store.Eq("id", taskID), store.Live); err != nil || !there {
		return err
	}
	ref, key := c.ref, c.key
	err := c.settleDone(t, nil)
	c.ref, c.key = ref, key
	return err
}

// mergedDone is what follows the merge of a task: a review still under way
// is given up, and the chats that handed the task off hear that it is done,
// which waited for the review a person merged it without. Its worktree has
// ended.
func (c *cx) mergedDone(taskID string) error {
	var t core.Task
	if there, err := store.Find(c.ctx, c.tx, &t, store.Eq("id", taskID), store.Live); err != nil || !there {
		return err
	}
	st, err := c.reads().reviewOf(t)
	if err != nil {
		return err
	}
	if err := c.dropReview(t); err != nil {
		return err
	}
	if t.CompletedAt == 0 {
		return nil
	}
	return c.tellDone(t, st)
}

// tellDone tells the chats that handed t off that it is done, as its save
// would have, had it not been held for its review.
func (c *cx) tellDone(t core.Task, st ReviewStanding) error {
	o := core.HandoffOutcome{Outcome: core.OutcomeDone, By: st.tree.AgentID}
	if st.Passed {
		o.Reviewer = st.Last.ReviewerID
	}
	return c.tellOutcome(t, o, nil, core.OutcomeCancelled)
}

// askReview asks for a review of the version of t its tree holds: a review,
// its conversation and its first run. It is run for the person the change
// was made for, or, when they can no longer work there, for who calls it
// done now. With no agent to review it, that person is asked.
func (c *cx) askReview(t core.Task, st ReviewStanding) error {
	tree := st.tree
	builder, built, asker, err := c.workedBy(t, tree)
	if err != nil || builder == "" {
		return err
	}
	may, err := c.writesIn(asker, t.ProjectID)
	if err != nil {
		return err
	}
	if !may && c.actor.Kind == core.KindPerson {
		asker = c.actor.UserID
		if may, err = c.writesIn(asker, t.ProjectID); err != nil {
			return err
		}
	}
	if !may {
		return nil
	}
	reviewer, err := c.chooseReviewer(t, builder, built)
	if err != nil {
		return err
	}
	if reviewer == "" {
		return c.toPerson(t, asker, "No agent can review this change now. Mark the task done once one can, or merge it as it is.")
	}
	rv := core.Review{ID: id.New(), WorkspaceID: c.ws, TaskID: t.ID, WorktreeID: tree.ID, Head: tree.RunHead, Round: 1, ReviewerID: reviewer,
		BuilderID: builder, AskedBy: asker, Why: st.Why, State: core.ReviewAsked, CreatedAt: c.at}
	if l := st.Last; l != nil && l.WorktreeID == tree.ID {
		switch {
		case l.State == core.ReviewNeedsFix && l.Round < core.ReviewRounds:
			rv.Round = l.Round + 1
		case l.State == core.ReviewSuperseded:
			rv.Round = l.Round
		}
	}
	return c.aside(func() error {
		// A chat told that it was done, before anyone wanted it reviewed, is
		// told again once the review passes.
		if err := c.untell(t.ID, core.OutcomeDone); err != nil {
			return err
		}
		if err := ClaimID(c.ctx, c.tx, c.ws, "review", rv.ID); err != nil {
			return err
		}
		rv.UpdatedSeq = c.tx.NextSeq()
		if err := c.tx.Insert(c.ctx, rv); err != nil {
			return err
		}
		if err := c.touchTask(t.ID, rv.UpdatedSeq); err != nil {
			return err
		}
		if err := c.emit(event{seq: rv.UpdatedSeq, typ: "review.created", entity: "review", entityID: rv.ID, place: inTask(t),
			data: core.EventData{Row: rv, Key: &t.Key}}); err != nil {
			return err
		}
		conv := core.AgentSession{ID: id.New(), WorkspaceID: c.ws, ThreadID: t.ThreadID, AgentID: reviewer, ReviewID: rv.ID,
			SessionState: core.SessionNone, CreatedAt: c.at, UpdatedSeq: c.tx.Seq()}
		if err := c.tx.Insert(c.ctx, conv); err != nil {
			return err
		}
		root, err := c.reads().rootOn(t.ThreadID)
		if err != nil {
			return err
		}
		return c.openRun(c.newRun(conv, t.ProjectID, asker, root, false, 0, causeReview, verdict{}))
	})
}

// workedBy is the agent that last worked in tree, with which program, and
// the person it was for: who a review's findings go back to.
func (c *cx) workedBy(t core.Task, tree core.Worktree) (agent, program, person string, err error) {
	last, there, err := c.lastIn(tree)
	if err != nil {
		return "", "", "", err
	}
	if !there {
		return tree.AgentID, "", t.AskedBy, nil
	}
	return last.AgentID, last.Program, cmp.Or(last.AskedBy, t.AskedBy), nil
}

// lastIn is the last run that ended working in tree as its own source, a
// reviewer's aside.
func (c *cx) lastIn(tree core.Worktree) (core.Run, bool, error) {
	var own []core.RunSource
	if err := c.tx.List(c.ctx, &own, store.Where(store.Eq("worktree_id", tree.ID), store.Eq("role", core.SourceOwn))); err != nil || len(own) == 0 {
		return core.Run{}, false, err
	}
	ids := make([]string, len(own))
	for i, s := range own {
		ids[i] = s.RunID
	}
	var last []core.Run
	if err := c.tx.List(c.ctx, &last, store.Q{Where: []store.Cond{store.In("id", ids), store.In("state", core.EndedRunStates), store.Null("review_id")},
		Order: "-ended_at, -id", Limit: 1}); err != nil || len(last) == 0 {
		return core.Run{}, false, err
	}
	return last[0], true, nil
}

// chooseReviewer is who reviews a change builder made with program built
// ("" for the one it is set to) in t's project: the agent the project names,
// while it can work there; else one that runs another program, which sees
// what that one misses, builder itself the last of them; else another agent;
// else the builder itself, whose review starts with nothing of its own work
// in mind. "" when none of them can work there now.
func (c *cx) chooseReviewer(t core.Task, builder, built string) (string, error) {
	var pr core.Project
	if err := c.tx.Get(c.ctx, &pr, store.Eq("id", t.ProjectID)); err != nil {
		return "", err
	}
	return c.e.reviewerFor(c.reads(), pr, builder, built)
}

func (e *Engine) reviewerFor(r runReads, pr core.Project, builder, built string) (string, error) {
	var agents []core.Member
	if err := r.db.List(r.ctx, &agents, store.Q{Where: []store.Cond{store.Eq("kind", core.KindAgent), store.Null("removed_at"), store.Null("suspended_at")},
		Order: "created_at,user_id"}); err != nil {
		return "", err
	}
	agents = slices.DeleteFunc(agents, func(a core.Member) bool { return a.Program == "" || !mayWorkIn(a, pr.ID) })
	o, err := e.readOffer(r, nil)
	if err != nil {
		return "", err
	}
	for _, a := range agents {
		if a.UserID == builder {
			built = cmp.Or(built, a.Program)
		}
	}
	var other, itsOther, same, itself string
	for _, a := range agents {
		switch {
		case pr.Settings != nil && a.UserID == pr.Settings.Reviewer:
			return a.UserID, nil // chosen: it waits for its sign-in, as any run does
		case a.UserID == builder && a.Program != built && o.able(a, a.Program):
			itsOther = a.UserID
		case a.UserID == builder:
			itself = a.UserID
		case other == "" && a.Program != built && o.able(a, a.Program):
			other = a.UserID
		case same == "" && a.Program == built && o.able(a, a.Program):
			same = a.UserID
		}
	}
	return cmp.Or(other, itsOther, same, itself), nil
}

// openReview is the review of t under way, if there is one.
func (c *cx) openReview(t core.Task) (core.Review, bool, error) {
	var rv core.Review
	there, err := store.Find(c.ctx, c.tx, &rv, store.Eq("task_id", t.ID), store.Eq("state", core.ReviewAsked))
	return rv, there, err
}

// dropReview gives up the review of t under way: the task is open again,
// its branch moved, or nobody wants it reviewed any more. Its run is
// stopped; what follows for the task is the caller's.
func (c *cx) dropReview(t core.Task) error {
	rv, there, err := c.openReview(t)
	if err != nil || !there {
		return err
	}
	if err := c.endReview(t, &rv, core.ReviewSuperseded, ""); err != nil {
		return err
	}
	was := c.settling
	c.settling = true
	defer func() { c.settling = was }()
	var open []core.Run
	if err := c.tx.List(c.ctx, &open, store.Where(store.Eq("review_id", rv.ID), store.In("state", core.OpenRunStates))); err != nil {
		return err
	}
	for _, run := range open {
		if err := c.aside(func() error { return c.stopRun(run, false) }); err != nil {
			return err
		}
	}
	return nil
}

// grantReview is what the run of review reviewID is told of it; nil for "".
func (c *cx) grantReview(reviewID string) (*seam.GrantReview, error) {
	if reviewID == "" {
		return nil, nil
	}
	var rv core.Review
	if err := c.tx.Get(c.ctx, &rv, store.Eq("id", reviewID)); err != nil {
		return nil, err
	}
	var builder core.Member
	if err := c.tx.Get(c.ctx, &builder, store.Eq("user_id", rv.BuilderID)); err != nil {
		return nil, err
	}
	g := &seam.GrantReview{Head: rv.Head, Builder: "@" + builder.Handle, Round: rv.Round}
	before, found, err := c.reviewBefore(rv)
	if err != nil || before.ID == "" {
		return g, err
	}
	g.Since = before.Head
	if before.State == core.ReviewNeedsFix {
		g.Found = found
	}
	return g, nil
}

// reviewBefore is the last review that came to a verdict on an earlier
// version in rv's tree, zero for none, and what its reviewer wrote: rv looks
// only at what that one found, and what was done since. One that did not
// count, as the branch moved under it (movedByReview), is none.
func (c *cx) reviewBefore(rv core.Review) (core.Review, string, error) {
	var before []core.Review
	if err := c.tx.List(c.ctx, &before, store.Q{Where: []store.Cond{store.Eq("worktree_id", rv.WorktreeID), store.Ne("id", rv.ID),
		store.In("state", []string{core.ReviewPassed, core.ReviewNeedsFix})}, Order: "-created_at,-id"}); err != nil {
		return core.Review{}, "", err
	}
	for _, b := range before {
		var said core.Message
		if there, err := store.Find(c.ctx, c.tx, &said, store.Eq("id", b.MessageID)); err != nil {
			return core.Review{}, "", err
		} else if there && said.RunID != "" {
			if said.DeletedAt != 0 {
				said.Body = "What it said was deleted since: the task says what is left to do."
			}
			return b, said.Body, nil
		}
	}
	return core.Review{}, "", nil
}

// endReview ends a review as state, for reason.
func (c *cx) endReview(t core.Task, rv *core.Review, state, reason string) error {
	p := newPatch()
	p.put("state", rv.State, state)
	p.put("reason", rv.Reason, reason)
	p.put("ended_at", rv.EndedAt, c.at)
	rv.State, rv.Reason, rv.EndedAt = state, reason, c.at
	return c.saveReview(t, *rv, p)
}

func (c *cx) saveReview(t core.Task, rv core.Review, p *patch) error {
	return c.aside(func() error {
		return c.save(p, target{table: "reviews", entity: "review", id: rv.ID, place: inTask(t), extra: core.EventData{Key: &t.Key}})
	})
}

// problemArgs is one thing that holds a change up, and how it shows.
type problemArgs struct {
	What  string `json:"what"`
	Shown string `json:"shown"`
}

// reviewFinishArgs are review.finish's: the verdict, and with pass what was
// checked (Body), with fix what must be fixed (Problems).
type reviewFinishArgs struct {
	Verdict  string        `json:"verdict" quadit:"required"`
	Body     string        `json:"body"`
	Problems []problemArgs `json:"problems"`
	// Notes hold nothing up: at most a few, for whoever cares to read them.
	Notes []string `json:"notes"`
}

// words is what the verdict says on the task. A problem holds a change up
// only with how it shows, so that a suspicion does not.
func (a reviewFinishArgs) words() (string, error) {
	if a.Verdict == core.VerdictPass {
		switch {
		case len(a.Problems) > 0:
			return "", invalid("problems", "a change that passes has no problem that holds it up: say fix, or leave them out")
		case strings.TrimSpace(a.Body) == "":
			return "", invalid("body", "say what you checked")
		}
		return a.Body, nil
	}
	if strings.TrimSpace(a.Body) != "" {
		return "", invalid("body", "what must be fixed is said as problems, each with how it shows")
	}
	if len(a.Problems) == 0 {
		return "", invalid("problems", "say each problem and how it shows (WHAT::HOW IT SHOWS); with none that you can show, the change passes")
	}
	out := make([]string, len(a.Problems))
	for i, p := range a.Problems {
		what, shown := strings.TrimSpace(p.What), strings.TrimSpace(p.Shown)
		if what == "" || shown == "" {
			return "", invalid("problems", "problem %d does not say how it shows (WHAT::HOW IT SHOWS): the exact steps, input or failing test, what comes out and what should. One you could not show does not hold the change up", i+1)
		}
		out[i] = what + "\n\n" + shown
		if len(a.Problems) > 1 {
			out[i] = strconv.Itoa(i+1) + ". " + strings.ReplaceAll(strings.ReplaceAll(out[i], "\n", "\n   "), "\n   \n", "\n\n")
		}
	}
	return strings.Join(out, "\n\n"), nil
}

// kept are the notes as they are stored.
func (a reviewFinishArgs) kept() ([]string, error) {
	var out []string
	for _, n := range a.Notes {
		if n = strings.TrimSpace(n); n == "" {
			continue
		}
		if len([]rune(n)) > core.ReviewNoteTextMost {
			return nil, invalid("notes", "a note is one or two sentences, at most %d characters", core.ReviewNoteTextMost)
		}
		out = append(out, n)
	}
	if len(out) > core.ReviewNotesMost {
		return nil, invalid("notes", "at most %d notes: keep those a person would want to know", core.ReviewNotesMost)
	}
	return out, nil
}

// reviewFinish is a reviewer's verdict on the review its run carries out:
// its words go on the task, telling nobody, and what follows is done as
// the run ends (reviewEnded), when nothing works in the tree. Said again,
// the last one counts.
func reviewFinish(c *cx, a reviewFinishArgs) error {
	if c.run == nil || c.run.ReviewID == "" {
		return forbidden("a verdict is given by the run that reviews the change")
	}
	verdicts := []string{core.VerdictPass, core.VerdictFix}
	if !slices.Contains(verdicts, a.Verdict) {
		return oneOf("verdict", "verdict", a.Verdict, verdicts)
	}
	words, err := a.words()
	if err != nil {
		return err
	}
	notes, err := a.kept()
	if err != nil {
		return err
	}
	if c.run.State != core.RunRunning || c.run.StopRequestedAt != 0 {
		return conflictErr("the run has ended or is stopping: the verdict is not taken")
	}
	var rv core.Review
	if err := c.tx.Get(c.ctx, &rv, store.Eq("id", c.run.ReviewID)); err != nil {
		return err
	}
	if rv.State != core.ReviewAsked {
		return conflictErr("this review is no longer needed: end your turn")
	}
	var t core.Task
	if err := c.tx.Get(c.ctx, &t, store.Eq("id", rv.TaskID)); err != nil {
		return err
	}
	if err := c.mayWriteIn(t.ProjectID); err != nil {
		return err
	}
	mid, err := c.tellTask(t, words, c.run.ID)
	if err != nil {
		return err
	}
	p := newPatch()
	p.put("verdict", rv.Verdict, a.Verdict)
	p.putRef("message_id", rv.MessageID, mid)
	p.put("notes", rv.Notes, notes)
	if err := c.saveReview(t, rv, p); err != nil {
		return err
	}
	c.ref, c.key = rv.ID, t.Key
	return nil
}

// tellTask writes body on t in the actor's name, telling nobody: what
// follows from it tells whom it concerns.
func (c *cx) tellTask(t core.Task, body, runID string) (string, error) {
	mid, err := c.claimID("id", "message", "")
	if err != nil {
		return "", err
	}
	cm := core.Message{ID: mid, WorkspaceID: c.ws, Kind: core.MessagePlain, AuthorID: c.actor.UserID, Body: body, CreatedAt: c.at, RunID: runID}
	quietly := c.noNews
	c.noNews = true
	err = c.aside(func() error { return c.workMessage(cm, TaskWork(t), commentCreateArgs{Body: body}) })
	c.noNews = quietly
	return mid, err
}

// afterRun is what follows for a task once run, of it, ended and its tree
// is written: a reviewer's verdict taken, or the task settled if it is done.
// workedMS is how long it worked, as its runner says; 0 for one that ended
// without a word of its runner.
func (c *cx) afterRun(run core.Run, workedMS int64) error {
	if c.quiet || c.settling {
		return nil
	}
	var t core.Task
	if there, err := store.Find(c.ctx, c.tx, &t, store.Eq("thread_id", run.ThreadID), store.Live); err != nil || !there {
		return err
	}
	if run.ReviewID != "" {
		return c.reviewEnded(t, run)
	}
	if taken, err := c.improveRunEnded(t, run, workedMS); err != nil || taken {
		return err
	}
	if run.State != core.RunDone {
		// Such a run merges nothing, but a task its agent had called done may
		// still wait for its review.
		if st, err := c.reads().reviewOf(t); err != nil || !st.Applies {
			return err
		}
	}
	return c.settleDone(t, &run)
}

// reviewEnded takes what run, of a review of t, left as it ended: its
// verdict; with none, another try, and after reviewTries a person is asked.
// One a person stopped, or that was cut short and does not go on, waits for
// them. A review given up meanwhile only frees the tree.
func (c *cx) reviewEnded(t core.Task, run core.Run) error {
	var rv core.Review
	if err := c.tx.Get(c.ctx, &rv, store.Eq("id", run.ReviewID)); err != nil {
		return err
	}
	if rv.State != core.ReviewAsked {
		return c.settleDone(t, nil)
	}
	if open, err := c.reads().hasOpenRun(run.SessionID); err != nil || open {
		return err // it goes on
	}
	actor := c.actor
	defer func() { c.actor = actor }()
	if err := c.as(rv.ReviewerID); err != nil {
		return err
	}
	switch {
	case run.State == core.RunStopped || run.StopRequestedAt != 0: // stopped, however it then ended
		return c.endReview(t, &rv, core.ReviewFailed, core.ReviewStopped)
	case rv.Verdict != "":
		return c.takeVerdict(t, rv)
	case cutShort(run):
		if err := c.endReview(t, &rv, core.ReviewFailed, core.ReviewInterrupted); err != nil {
			return err
		}
		return c.toPerson(t, rv.AskedBy, "The review was cut short. Mark the task done to review it again, or merge it as it is.")
	}
	tries, err := c.tx.Count(c.ctx, "runs", store.Eq("review_id", rv.ID), store.NotIn("reason", []string{core.RunUsageLimit, core.RunNotSignedIn}))
	if err != nil {
		return err
	}
	if tries < reviewTries {
		var conv core.AgentSession
		if err := c.tx.Get(c.ctx, &conv, store.Eq("id", run.SessionID)); err != nil {
			return err
		}
		next := c.newRun(conv, t.ProjectID, rv.AskedBy, rootOf(run), false, 0, causeReview, verdict{})
		if may, err := c.reads().goOn(next); err != nil {
			return err
		} else if may {
			return c.aside(func() error { return c.openRun(next) })
		}
	}
	if err := c.endReview(t, &rv, core.ReviewFailed, core.ReviewNoVerdict); err != nil {
		return err
	}
	return c.toPerson(t, rv.AskedBy, "The review could not be finished. Mark the task done to review it again, or merge it as it is.")
}

// movedByReview is said to the builder when the reviewer changed the
// branch, which its verdict then says nothing of.
const movedByReview = "The review does not count: the branch changed while it was being reviewed. Check what is on the branch now, keep what belongs to the task and finish it again."

// takeVerdict does what the verdict of rv says, its reviewer done: a passed
// change settles as done; one that needs a fix goes back.
func (c *cx) takeVerdict(t core.Task, rv core.Review) error {
	var tree core.Worktree
	if err := c.tx.Get(c.ctx, &tree, store.Eq("id", rv.WorktreeID)); err != nil {
		return err
	}
	if tree.SeenHead != "" && tree.SeenHead != rv.Head {
		mid, err := c.tellTask(t, movedByReview, "")
		if err != nil {
			return err
		}
		p := newPatch()
		p.put("verdict", rv.Verdict, core.VerdictFix)
		p.putRef("message_id", rv.MessageID, mid)
		rv.Verdict, rv.MessageID = core.VerdictFix, mid
		if err := c.saveReview(t, rv, p); err != nil {
			return err
		}
	}
	if rv.Verdict == core.VerdictPass {
		if err := c.endReview(t, &rv, core.ReviewPassed, ""); err != nil {
			return err
		}
		return c.settleDone(t, nil)
	}
	if err := c.endReview(t, &rv, core.ReviewNeedsFix, ""); err != nil {
		return err
	}
	if rv.Round >= core.ReviewRounds {
		return c.toPerson(t, rv.AskedBy, strconv.Itoa(rv.Round)+" reviews in a row found something to fix. Read the last one and say how to go on.")
	}
	return c.sendBack(t, rv.BuilderID, rv.AskedBy, rv.MessageID)
}

// sendBack opens t again and asks builder, for person, to work on what
// message messageID of the task says. A builder that cannot leaves it to
// the person.
func (c *cx) sendBack(t core.Task, builder, person, messageID string) error {
	var agent core.Member
	there, err := store.Find(c.ctx, c.tx, &agent, store.Eq("user_id", builder), store.Eq("kind", core.KindAgent), store.Null("removed_at"), store.Null("suspended_at"))
	if err != nil {
		return err
	}
	if !there || agent.Program == "" || !agent.Scope.MayRead(t.ProjectID) {
		return c.toPerson(t, person, "The agent that made this change can no longer work on it. Say who fixes what the last message says.")
	}
	if t, err = c.openAgain(t); err != nil {
		return err
	}
	if t.WaitingOnID != "" {
		// A person was to look at the result: it is the builder's move again.
		if err := c.aside(func() error { return c.setWaitingOn(t, "", "") }); err != nil {
			return err
		}
	}
	var cm core.Message
	if err := c.tx.Get(c.ctx, &cm, store.Eq("id", messageID)); err != nil {
		return err
	}
	self, asks := c.selfNotify, c.asksFor
	defer func() { c.selfNotify, c.asksFor = self, asks }()
	c.selfNotify, c.asksFor = true, person
	delete(c.notified, noteKey(builder, core.Notification{ThreadID: t.ThreadID}))
	return c.asEngine(func() error {
		return c.notifyTask(builder, core.NoteReview, TaskWork(t), about{entity: "message", id: cm.ID, text: cm.Body})
	})
}

// toPerson opens t again and makes it person's move, with note.
func (c *cx) toPerson(t core.Task, person, note string) error {
	t, err := c.openAgain(t)
	if err != nil {
		return err
	}
	delete(c.notified, noteKey(person, core.Notification{ThreadID: t.ThreadID}))
	return c.aside(func() error {
		if err := c.setWaitingOn(t, person, note); err != nil {
			return err
		}
		return c.notifyTask(person, core.NoteWaitingOn, TaskWork(t), about{entity: "task", id: t.ID, text: note})
	})
}

// openAgain moves t, done, back to its project's first started status (or,
// with none, its first open one).
func (c *cx) openAgain(t core.Task) (core.Task, error) {
	if err := c.tx.Get(c.ctx, &t, store.Eq("id", t.ID)); err != nil {
		return t, err
	}
	var now core.Status
	if err := c.tx.Get(c.ctx, &now, store.Eq("id", t.StatusID)); err != nil || core.OpenCategory(now.Category) {
		return t, err
	}
	var pr core.Project
	if err := c.tx.Get(c.ctx, &pr, store.Eq("id", t.ProjectID)); err != nil {
		return t, err
	}
	st, err := c.status(pr, "status", core.CatStarted)
	if isRefusal(err) {
		st, err = c.defaultStatus(pr)
	}
	if err != nil {
		return t, err
	}
	p := newPatch()
	c.setStatus(p, &t, st)
	return t, c.asEngine(func() error { return c.saveOther(t, p, core.EventData{}) })
}

// reviewGuard refuses a merge of a change that waits for its review
// (opGuard), whoever asked it: but a person's who said to merge it anyway.
func (c *cx) reviewGuard(t core.Task, m core.OperationMerge) (*opRefusal, error) {
	if m.Unreviewed {
		return nil, nil
	}
	st, err := c.reads().reviewOf(t)
	if err != nil || !st.waits() {
		return nil, err
	}
	if m.ChatThreadID != "" {
		return refuseOp("not_reviewed", "%s is reviewed before it merges, and that has not passed: end your turn, this chat hears when it has", t.Key), nil
	}
	return refuseOp("not_reviewed", "%s is reviewed before it merges, and that has not passed", t.Key), nil
}

// personsWord says whether the change is a person's word, and whose: a
// person's own, or that of a chat's run answering its person's message,
// which passes on what they said. by is the actor otherwise.
func (c *cx) personsWord() (by string, persons bool, err error) {
	if c.actor.Kind == core.KindPerson || c.system {
		return c.actor.UserID, true, nil
	}
	if c.run == nil || c.run.ByAgent {
		return c.actor.UserID, false, nil
	}
	chat, err := c.tx.Count(c.ctx, "chats", store.Eq("thread_id", c.run.ThreadID))
	if err != nil || chat == 0 {
		return c.actor.UserID, false, err
	}
	return c.run.AskedBy, true, nil
}

// reviewWish applies what is said of one task's review, to its row's two
// columns: "yes", "no", or "" (null) to leave it to the project. A person
// says any (personsWord). Any other agent may only ask for a review, and never
// against a person's word.
func (c *cx) reviewWish(t *core.Task, wish string) error {
	wish = strings.ToLower(strings.TrimSpace(wish))
	if wish == "default" {
		wish = ""
	}
	if wish != "" && wish != core.ReviewYes && wish != core.ReviewNo {
		return oneOf("review", "review", wish, []string{core.ReviewYes, core.ReviewNo, "default"})
	}
	by, persons, err := c.personsWord()
	if err != nil {
		return err
	}
	if wish == t.Review && (wish != core.ReviewYes || t.ReviewBy == by) {
		return nil
	}
	if !persons {
		switch {
		case wish != core.ReviewYes:
			return forbidden("whether a change may skip its review is a person's to say: an agent may only ask for one (review=yes)")
		case t.Review == core.ReviewNo:
			return forbidden("a person said that %s merges without a review", cmp.Or(t.Key, "this task"))
		case t.Review == core.ReviewYes:
			return nil
		}
	}
	t.Review, t.ReviewBy = wish, by
	if wish == "" {
		t.ReviewBy = ""
	}
	return nil
}

// reviewAgain has the last review of t, when it could not be carried out,
// count no more: settleDone asks another.
func (c *cx) reviewAgain(t core.Task) error {
	var last []core.Review
	if err := c.tx.List(c.ctx, &last, store.Q{Where: []store.Cond{store.Eq("task_id", t.ID)}, Order: "-created_at,-id", Limit: 1}); err != nil ||
		len(last) == 0 || last[0].State != core.ReviewFailed {
		return err
	}
	return c.endReview(t, &last[0], core.ReviewSuperseded, last[0].Reason)
}

// reviewsAsk says of each of runs, all of reviews, by run, whether its
// review still has anything for it to do: it is asked, not given up
// meanwhile.
func (r runReads) reviewsAsk(runs []core.Run, _ map[core.ThreadID]Work) (map[string]bool, error) {
	ids := make([]string, len(runs))
	for i, run := range runs {
		ids[i] = run.ReviewID
	}
	reviews, err := store.ListIn[core.Review](r.ctx, r.db, "id", ids, store.Eq("state", core.ReviewAsked))
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, run := range runs {
		out[run.ID] = slices.ContainsFunc(reviews, func(rv core.Review) bool { return rv.ID == run.ReviewID })
	}
	return out, nil
}
