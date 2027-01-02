package engine_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

var headH2 = strings.Repeat("4", 40)

// reviewScene is an autoScene whose project is set about reviews: @alpha's
// run on the task is under way, and @beta, of another program, is there too.
type reviewScene struct{ *autoScene }

func reviewWorld(t *testing.T, st store.Store, settings M) *reviewScene {
	t.Helper()
	rs := &reviewScene{autoWorld(t, st, core.MergeAuto)}
	rs.do(rs.owner.ID, "agent.create", M{"program": "codex", "name": "Beta", "handle": "beta", "role": "member"})
	if settings != nil {
		rs.do(rs.owner.ID, "project.update", M{"id": "SVA", "settings": settings})
	}
	return rs
}

// status has the owner move the task.
func (rs *reviewScene) status(status string) {
	rs.t.Helper()
	rs.do(rs.owner.ID, "task.update", M{"id": rs.key, "status": status})
}

// built ends the builder's run done, at head with lines changed, reaped.
func (rs *reviewScene) built(head string, lines int) {
	rs.t.Helper()
	rs.ok("end", rs.r.End(rs.g.Ref, seam.Ended{ID: id.New(), State: core.RunDone, Final: "Drawn.",
		Tree: &wire.Tree{Head: head, Ahead: 1, Lines: &lines}, SessionGen: rs.g.Session.Generation}))
	rs.reaped()
	rs.k.pass(time.Second)
}

func (rs *reviewScene) standing() engine.ReviewStanding {
	rs.t.Helper()
	s, err := engine.ReviewOf(rs.ctx(), rs.db(), rs.task(rs.key), rs.e.Now())
	rs.ok("standing", err)
	return s
}

// last is the task's last review, failing when there is none.
func (rs *reviewScene) last() core.Review {
	rs.t.Helper()
	l := rs.standing().Last
	if l == nil {
		rs.t.Fatal("no review")
	}
	return *l
}

// verdict has the review's run give verdict and end at head, reaped.
func (rs *reviewScene) verdict(verdict, body, head string) {
	rs.t.Helper()
	if rs.g.Review == nil {
		rs.t.Fatalf("not a review's run: %+v", rs.g)
	}
	run := rs.run(rs.g.Ref.Run)
	if verdict != "" {
		args := M{"verdict": verdict, "body": body}
		if verdict == core.VerdictFix {
			what, shown, _ := strings.Cut(body, "::")
			args = M{"verdict": verdict, "problems": []M{{"what": what, "shown": shown}}}
		}
		_, err := rs.asRun(run.AgentID, run.ID, "review.finish", args)
		rs.ok("the verdict", err)
	}
	rs.ok("end", rs.r.End(rs.g.Ref, seam.Ended{ID: id.New(), State: core.RunDone, Final: "Reviewed.", Tree: &wire.Tree{Head: head}, SessionGen: rs.g.Session.Generation}))
	rs.reaped()
	rs.k.pass(time.Second)
}

// mergedAt has the runner carry out merge op, listed for it, of the branch
// at head.
func (rs *reviewScene) mergedAt(op, head string) {
	rs.t.Helper()
	q, there := rs.pendingOp(op)
	if !there {
		rs.t.Fatal("the merge is not listed")
	}
	rs.ok("start", rs.r.Start(rs.fence(), seam.OpStart{ID: op, Kind: seam.OpMerge, Tree: q.Tree, Version: q.Version}))
	rs.ok("checked", rs.r.Step(rs.fence(), op, seam.StepNone, seam.StepChecked, seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: baseB0, Head: head, PreviewTree: previewT1}}))
	rs.ok("merging", rs.r.Step(rs.fence(), op, seam.StepChecked, seam.StepMergingBefore, seam.StepFacts{}))
	rs.ok("merged", rs.r.Step(rs.fence(), op, seam.StepMergingBefore, seam.StepMerged,
		seam.StepFacts{Merged: &seam.MergeResult{OID: mergeM1, Tree: previewT1, Parents: []string{baseB0, head}}}))
	rs.ok("finish", rs.r.Finish(rs.fence(), op, seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: core.NotPushedNever}))
}

func (rs *reviewScene) category() string {
	rs.t.Helper()
	var st core.Status
	rs.ok("status", rs.db().Get(rs.ctx(), &st, store.Eq("id", rs.task(rs.key).StatusID)))
	return st.Category
}

// TestNothingIsReviewedUnlessSomeoneWantsIt: with the project as it comes
// and nothing said of the task, a done task merges as it did before
// reviews; and under "every change except small ones" a small one does,
// its task saying why, while one a line larger is reviewed first.
func TestNothingIsReviewedUnlessSomeoneWantsIt(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		settings M
		lines    int
		why      string
		reviewed bool
	}{
		{"as it comes", nil, 4000, core.ReviewWhyNone, false},
		{"small", M{"review": "large"}, 20, core.ReviewWhySmall, false},
		{"not small", M{"review": "large"}, 21, core.ReviewWhyLarge, true},
		{"small as the project says", M{"review": "large", "review_small": 50}, 50, core.ReviewWhySmall, false},
		{"every", M{"review": "every"}, 1, core.ReviewWhyEvery, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			testdb.Each(t, func(t *testing.T, st store.Store) {
				rs := reviewWorld(t, st, c.settings)
				rs.status("Done")
				rs.built(headH1, c.lines)
				s := rs.standing()
				if s.Why != c.why || s.Needed != c.reviewed || s.Lines == nil || *s.Lines != c.lines {
					t.Fatalf("the standing: %+v", s)
				}
				ops := rs.merges()
				if (len(ops) == 1) == c.reviewed || (s.Last != nil) != c.reviewed {
					t.Fatalf("merges %+v, last review %+v", ops, s.Last)
				}
				if len(ops) == 1 {
					rs.mergedAt(ops[0].ID, headH1)
					if again := rs.merges(); len(again) != 1 {
						t.Fatalf("merged again: %+v", again)
					}
				}
			})
		})
	}
}

// TestAChangeMergesOnceItsReviewPassed: the review is asked by Quadit once
// the builder ended, of an agent with another program, in the builder's
// tree, for the person the work was for; the merge waits for it, by
// itself or by a person; its verdict is on the task and tells no one; and
// it merges at the head reviewed. No cap counts it, and what is written to
// the reviewer on the task is not the review's.
func TestAChangeMergesOnceItsReviewPassed(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "every"})
		rs.status("Done")
		if s := rs.standing(); s.Last != nil {
			t.Fatalf("reviewed while it is worked on: %+v", s.Last)
		}
		rs.built(headH1, 5)
		if ops := rs.merges(); len(ops) != 0 {
			t.Fatalf("merged unreviewed: %+v", ops)
		}
		rv := rs.last()
		if rv.State != core.ReviewAsked || rv.Head != headH1 || rv.Round != 1 || rs.member(rv.ReviewerID).Handle != "beta" ||
			rs.member(rv.BuilderID).Handle != "alpha" || rv.AskedBy != rs.owner.ID {
			t.Fatalf("the review asked: %+v", rv)
		}
		if e := rs.refused("conflict", rs.owner.ID, "task.merge", M{"task": rs.key, "request_id": id.New()}); e.Reason != "not_reviewed" {
			t.Fatalf("a person's merge: %+v", e)
		}
		tree := rs.g.Tree.ID
		rs.start()
		g := rs.g
		if g.Agent.Handle != "@beta" || g.Review == nil || g.Review.Head != headH1 || g.Review.Builder != "@alpha" || g.Tree == nil || g.Tree.ID != tree ||
			len(g.Items) != 0 || g.Session.Resume {
			t.Fatalf("the review's grant: %+v, tree %+v", g, g.Tree)
		}
		if run := rs.run(g.Ref.Run); run.ByAgent || run.ReviewID != rv.ID {
			t.Fatalf("the review's run: %+v", run)
		}
		if items := rs.give(g); len(items) != 0 {
			t.Fatalf("given to the review: %+v", items)
		}
		before := len(rs.inbox(rs.owner.ID))
		rs.verdict("pass", "It does what was asked: ran the checks.", headH1)
		if n := len(rs.inbox(rs.owner.ID)); n != before {
			t.Fatalf("a passed review told the person: %+v", rs.inbox(rs.owner.ID))
		}
		rv = rs.last()
		if said := rs.comment(rv.MessageID); rv.State != core.ReviewPassed || said.AuthorID != rv.ReviewerID || !strings.Contains(said.Body, "ran the checks") {
			t.Fatalf("passed: %+v", rv)
		}
		ops := rs.merges()
		if len(ops) != 1 {
			t.Fatalf("not merged: %+v", ops)
		}
		var m core.OperationMerge
		rs.ok("the merge", rs.db().Get(rs.ctx(), &m, store.Eq("operation_id", ops[0].ID)))
		if m.Head != headH1 || m.Unreviewed {
			t.Fatalf("the merge: %+v", m)
		}
		rs.mergedAt(ops[0].ID, headH1)
		if ops := rs.merges(); len(ops) != 1 {
			t.Fatalf("merged again: %+v", ops)
		}
		if s := rs.standing(); !s.Passed || s.Unreviewed {
			t.Fatalf("after the merge: %+v", s)
		}
	})
}

// TestWhatAReviewFindsGoesBackToTheBuilder: the task is open again and the
// builder starts in its session with the findings, for the same person,
// however often agents were asked; the next version is reviewed too, even
// a small one; and the third review that fails stops at the person.
func TestWhatAReviewFindsGoesBackToTheBuilder(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "large"})
		rs.status("Done")
		rs.built(headH1, 90)
		const found = "The boss has no head.\n\nDraw it: the neck ends in nothing."
		for round := 1; round <= core.ReviewRounds; round++ {
			rs.start()
			if rs.g.Review == nil || rs.g.Review.Round != round || (rs.g.Review.Since == "") != (round == 1) || round > 1 && rs.g.Review.Found != found {
				t.Fatalf("round %d: %+v", round, rs.g.Review)
			}
			rs.verdict("fix", "The boss has no head.::Draw it: the neck ends in nothing.", headH1)
			if rv := rs.last(); rv.State != core.ReviewNeedsFix {
				t.Fatalf("round %d: %+v", round, rv)
			}
			if c := rs.category(); c != core.CatStarted {
				t.Fatalf("round %d: the task is %s", round, c)
			}
			if round == core.ReviewRounds {
				break
			}
			rs.start()
			if g := rs.g; g.Agent.Handle != "@alpha" || g.Review != nil || len(g.Items) != 1 || g.Items[0].Type != core.NoteReview ||
				g.Items[0].Author != "@beta" || g.Items[0].Text != found || g.AskedBy != "@aram" {
				t.Fatalf("round %d, back to the builder: %+v", round, g)
			}
			rs.status("Done")
			rs.built(headH1, 90-40*round) // at last a small one
		}
		if task := rs.task(rs.key); task.WaitingOnID != rs.owner.ID || task.WaitingOnNote == "" {
			t.Fatalf("after the last: %+v", task)
		}
		rs.noGrant()
		if ops := rs.merges(); len(ops) != 0 {
			t.Fatalf("merged: %+v", ops)
		}
		// Told how to go on, it begins again.
		rs.do(rs.owner.ID, "message.create", M{"task": rs.key, "body": "@alpha draw a head"})
		rs.start()
		rs.status("Done")
		rs.built(headH2, 3)
		if rv := rs.last(); rv.State != core.ReviewAsked || rv.Round != 1 || rv.Head != headH2 || rv.Why != core.ReviewWhyFix {
			t.Fatalf("begun again: %+v", rv)
		}
	})
}

// TestAResultHandedBackIsReviewed: an agent that posts its result and
// leaves its task open for its person has the change reviewed at once; what
// the review finds is the builder's move, not the person's; and what passed
// merges only once the task is done, with no second review.
func TestAResultHandedBackIsReviewed(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "every"})
		result := func() {
			run := rs.run(rs.g.Ref.Run)
			_, err := rs.asRun(run.AgentID, run.ID, "message.create", M{"task": rs.key, "kind": "result", "body": "The boss is drawn."})
			rs.ok("the result", err)
		}
		result()
		if task := rs.task(rs.key); task.WaitingOnID != rs.owner.ID {
			t.Fatalf("handed back: %+v", task)
		}
		rs.built(headH1, 5)
		if rv := rs.last(); rv.State != core.ReviewAsked {
			t.Fatalf("not reviewed: %+v", rv)
		}
		rs.start()
		rs.verdict("fix", "No head.::Try it.", headH1)
		if task := rs.task(rs.key); task.WaitingOnID != "" {
			t.Fatalf("still the person's move: %+v", task)
		}
		rs.start()
		if rs.g.Review != nil || len(rs.g.Items) != 1 || rs.g.Items[0].Type != core.NoteReview {
			t.Fatalf("back to the builder: %+v", rs.g)
		}
		result()
		rs.built(headH2, 6)
		rs.start()
		rs.verdict("pass", "It has a head.", headH2)
		if task := rs.task(rs.key); rs.last().State != core.ReviewPassed || task.WaitingOnID != rs.owner.ID || len(rs.merges()) != 0 {
			t.Fatalf("passed: %+v, %+v", rs.last(), task)
		}
		rs.status("Done")
		if ops := rs.merges(); len(ops) != 1 || rs.last().Round != 2 {
			t.Fatalf("done: %+v, %+v", ops, rs.last())
		}
	})
}

// TestAVerdictIsOfTheVersionReviewed: a reviewer that moved the branch
// passes nothing: the task goes back to its builder.
func TestAVerdictIsOfTheVersionReviewed(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "every"})
		rs.status("Done")
		rs.built(headH1, 5)
		rs.start()
		rs.verdict("pass", "Fine, I fixed a little.", headH2)
		if rv := rs.last(); rv.State != core.ReviewNeedsFix || rv.Verdict != core.VerdictFix {
			t.Fatalf("a branch moved in review: %+v", rv)
		}
		if ops := rs.merges(); len(ops) != 0 {
			t.Fatalf("merged: %+v", ops)
		}
		rs.start()
		if len(rs.g.Items) != 1 || !strings.Contains(rs.g.Items[0].Text, "the branch changed while it was being reviewed") {
			t.Fatalf("back to the builder: %+v", rs.g.Items)
		}
	})
}

// TestAReviewWithNoVerdictIsTriedOnceMore: then it is the person's move;
// done again, another is asked.
func TestAReviewWithNoVerdictIsTriedOnceMore(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "every"})
		rs.status("Done")
		rs.built(headH1, 5)
		for range 2 {
			rs.start()
			rs.verdict("", "", headH1)
		}
		if rv := rs.last(); rv.State != core.ReviewFailed || rv.Reason != core.ReviewNoVerdict {
			t.Fatalf("after two tries: %+v", rv)
		}
		if task := rs.task(rs.key); task.WaitingOnID != rs.owner.ID || rs.category() != core.CatStarted {
			t.Fatalf("whose move: %+v", task)
		}
		rs.noGrant()
		rs.status("Done")
		if rv := rs.last(); rv.State != core.ReviewAsked {
			t.Fatalf("done again: %+v", rv)
		}
	})
}

// TestAPersonMergesWithoutTheReview: said so, the review under way is
// stopped and the change merges once its claim is gone, marked so; an
// agent may not say it.
func TestAPersonMergesWithoutTheReview(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "every"})
		rs.status("Done")
		rs.built(headH1, 5)
		rs.start()
		op := rs.do(rs.owner.ID, "task.merge", M{"task": rs.key, "without_review": true, "request_id": id.New()}).Ref
		if rv := rs.last(); rv.State != core.ReviewSuperseded || rs.run(rs.g.Ref.Run).StopRequestedAt == 0 {
			t.Fatalf("the review: %+v", rv)
		}
		if _, there := rs.pendingOp(op); there {
			t.Fatal("listed while the reviewer is in the tree")
		}
		rs.ok("end", rs.r.End(rs.g.Ref, seam.Ended{ID: id.New(), State: core.RunStopped, Tree: &wire.Tree{Head: headH1}, SessionGen: rs.g.Session.Generation}))
		rs.reaped()
		if rv := rs.last(); rv.State != core.ReviewSuperseded {
			t.Fatalf("asked again under the merge: %+v", rv)
		}
		rs.mergedAt(op, headH1)
		if s := rs.standing(); !s.Unreviewed || s.Needed {
			t.Fatalf("after the merge: %+v", s)
		}
		if rv := rs.last(); rv.State != core.ReviewSuperseded || len(rs.merges()) != 0 {
			t.Fatalf("asked for more after the merge: %+v, %+v", rv, rs.merges())
		}
	})
}

// TestWhoSaysWhetherAChangeIsReviewed: a person's word on the task goes
// before the project's rule, either way; an agent on the task may ask for a
// review, never take one away nor go against a person's no; a chat's agent
// answering a person says that person's word. Said of a done task, it holds
// at once.
func TestWhoSaysWhetherAChangeIsReviewed(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "every"})
		run := rs.run(rs.g.Ref.Run)
		agent := func(review any) error {
			_, err := rs.asRun(run.AgentID, run.ID, "task.update", M{"id": rs.key, "review": review})
			return err
		}
		for _, no := range []any{"no", "default", nil} {
			rs.do(rs.owner.ID, "task.update", M{"id": rs.key, "review": "yes"})
			if err := agent(no); err == nil {
				t.Fatalf("an agent said %v", no)
			}
		}
		rs.do(rs.owner.ID, "task.update", M{"id": rs.key, "review": nil})
		rs.ok("an agent asks for one", agent("yes"))
		if s := rs.standing(); s.Why != core.ReviewWhyAsked || s.By != run.AgentID {
			t.Fatalf("asked by the agent: %+v", s)
		}
		rs.do(rs.owner.ID, "task.update", M{"id": rs.key, "review": "no"})
		if err := agent("yes"); err == nil {
			t.Fatal("an agent went against a person's no")
		}
		rs.status("Done")
		rs.built(headH1, 500)
		if len(rs.merges()) != 1 {
			t.Fatal("not merged, though the person said without a review")
		}
	})
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, nil)
		rs.status("Done")
		rs.do(rs.owner.ID, "task.update", M{"id": rs.key, "review": "yes"})
		rs.built(headH1, 1)
		if len(rs.merges()) != 0 || rs.last().Why != core.ReviewWhyAsked {
			t.Fatalf("a review asked for: %+v", rs.standing())
		}
		// Taken back, its review is given up and it merges.
		rs.do(rs.owner.ID, "task.update", M{"id": rs.key, "review": nil})
		if len(rs.merges()) != 1 || rs.last().State != core.ReviewSuperseded {
			t.Fatalf("taken back: %+v", rs.standing())
		}
		rs.do(rs.owner.ID, "operation.cancel", M{"id": rs.merges()[0].ID})
		// A chat's agent, answering its person, sets it as that person.
		chat := rs.chat(rs.owner.ID, "@alpha", "Draw the gate, and have it reviewed")
		rs.start()
		run := rs.run(rs.g.Ref.Run)
		if run.ThreadID != rs.threadOf(chat) {
			t.Fatalf("not the chat's run: %+v", run)
		}
		res, err := rs.asRun(run.AgentID, run.ID, "task.create", M{"project": "SVA", "title": "Draw the gate", "review": "no"})
		rs.ok("made by the chat", err)
		if task := rs.task(res.Key); task.Review != core.ReviewNo || task.ReviewBy != rs.owner.ID {
			t.Fatalf("the chat's task: %q by %s", task.Review, task.ReviewBy)
		}
	})
}

// TestAChatHearsOfATaskOnceItsReviewPassed: not as it is marked done, and
// then with who reviewed it; the chat's merge is refused until then.
func TestAChatHearsOfATaskOnceItsReviewPassed(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "every"})
		chat := rs.chat(rs.owner.ID, "@alpha", "Watch the boss")
		rs.ok("handed off", rs.db().Insert(rs.ctx(), core.Handoff{ID: id.New(), WorkspaceID: rs.ws.ID, ThreadID: rs.threadOf(chat), TaskID: rs.task(rs.key).ID,
			How: "assigned", AskedBy: rs.owner.ID, CreatedAt: rs.e.Now(), UpdatedSeq: 1}))
		told := func() []*core.HandoffOutcome {
			var out []*core.HandoffOutcome
			for _, ev := range rs.eventsOf("handoff.updated") {
				if data, _ := ev.Payload(); data.Outcome != nil && data.Outcome.Outcome == core.OutcomeDone {
					out = append(out, data.Outcome)
				}
			}
			return out
		}
		builder := rs.g
		rs.start() // the chat's own run, ended, so that it is free
		rs.ok("the chat's end", rs.r.End(rs.g.Ref, seam.Ended{ID: id.New(), State: core.RunDone, Final: "Watching.", SessionGen: rs.g.Session.Generation}))
		rs.reaped()
		rs.g = builder
		rs.status("Done")
		rs.built(headH1, 5)
		if got := told(); len(got) != 0 {
			t.Fatalf("told before its review: %+v", got[0])
		}
		rs.start()
		rs.verdict("pass", "Good.", headH1)
		got := told()
		if len(got) != 1 || rs.member(got[0].Reviewer).Handle != "beta" {
			t.Fatalf("told: %+v", got)
		}
		rs.start()
		if items := rs.g.Items; rs.g.Chat.Key != chat || len(items) != 1 || items[0].Outcome == nil || items[0].Outcome.Reviewer != "@beta" {
			t.Fatalf("the chat's run: %+v", rs.g)
		}
	})
}

// TestAReviewedChangeThatNoLongerFitsGoesBack: its merge by itself meets a
// conflict: the builder is asked to work it out, and the task is open.
func TestAReviewedChangeThatNoLongerFitsGoesBack(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "every"})
		rs.status("Done")
		rs.built(headH1, 5)
		rs.start()
		rs.verdict("pass", "Good.", headH1)
		op := rs.merges()[0].ID
		q, _ := rs.pendingOp(op)
		rs.ok("start", rs.r.Start(rs.fence(), seam.OpStart{ID: op, Kind: seam.OpMerge, Tree: q.Tree, Version: q.Version}))
		rs.ok("finish", rs.r.Finish(rs.fence(), op, seam.Outcome{State: seam.OpFailed, Reason: "conflict", Paths: []string{"boss.go"}}))
		if c := rs.category(); c != core.CatStarted {
			t.Fatalf("the task is %s", c)
		}
		rs.start()
		if g := rs.g; g.Agent.Handle != "@alpha" || g.Review != nil || len(g.Items) != 1 || !strings.Contains(g.Items[0].Text, "boss.go") {
			t.Fatalf("back to the builder: %+v", g)
		}
		rs.status("Done")
		rs.built(headH2, 7)
		rs.start()
		if rv := rs.g.Review; rv == nil || rv.Head != headH2 || rv.Since != headH1 || rv.Found != "" {
			t.Fatalf("what was done since is reviewed, and no more: %+v", rv)
		}
	})
}

// TestAConflictGoesBackWhoeverHadItMerged: a merge a chat's agent asked
// for, one a person approved there and one of a change nobody reviewed
// meet a conflict: each time the builder is asked to work it out, once.
func TestAConflictGoesBackWhoeverHadItMerged(t *testing.T) {
	t.Parallel()
	conflict := seam.Outcome{State: seam.OpFailed, Reason: "conflict", Paths: []string{"boss.go"}}
	goesBack := func(rs *reviewScene, op string) {
		rs.t.Helper()
		var tree core.Worktree
		rs.ok("the tree", rs.db().Get(rs.ctx(), &tree, store.Eq("task_id", rs.task(rs.key).ID)))
		builder := tree.AgentID
		q, _ := rs.pendingOp(op)
		rs.ok("start", rs.r.Start(rs.fence(), seam.OpStart{ID: op, Kind: seam.OpMerge, Tree: q.Tree, Version: q.Version}))
		rs.ok("finish", rs.r.Finish(rs.fence(), op, conflict))
		if c := rs.category(); c != core.CatStarted {
			rs.t.Fatalf("the task is %s", c)
		}
		var runs []core.Run
		rs.ok("its runs", rs.db().List(rs.ctx(), &runs, store.Where(store.Eq("thread_id", rs.task(rs.key).ThreadID), store.Eq("state", core.RunRequested))))
		if len(runs) != 1 || runs[0].AgentID != builder {
			rs.t.Fatalf("back to the builder: %+v", runs)
		}
		var said []core.Message
		rs.ok("what the task says", rs.db().List(rs.ctx(), &said, store.Q{Where: []store.Cond{store.Eq("thread_id", rs.task(rs.key).ThreadID)}, Order: "-id", Limit: 1}))
		if len(said) != 1 || !strings.Contains(said[0].Body, "did not merge") || said[0].AuthorID != builder {
			rs.t.Fatalf("said as the builder, whoever asked for the merge: %+v", said)
		}
	}
	for _, review := range []M{{"review": "every"}, {}} {
		testdb.Each(t, func(t *testing.T, st store.Store) {
			rs := reviewWorld(t, st, review)
			rs.handedOff()
			rs.status("Done")
			rs.built(headH1, 5)
			if len(review) > 0 {
				rs.start()
				rs.verdict("pass", "Good.", headH1)
			}
			rs.start() // the chat hears of it
			run := rs.run(rs.g.Ref.Run)
			res, err := rs.asRun(run.AgentID, run.ID, "task.merge", M{"task": rs.key, "request_id": id.New()})
			rs.ok("the chat's merge", err)
			goesBack(rs, res.Ref)
		})
	}
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := &reviewScene{autoWorld(t, st, core.MergeAsk)}
		rs.handedOff()
		rs.status("Done")
		rs.built(headH1, 5)
		rs.start()
		run := rs.run(rs.g.Ref.Run)
		res, err := rs.asRun(run.AgentID, run.ID, "task.merge", M{"task": rs.key, "ask": true, "request_id": id.New()})
		rs.ok("the chat asks", err)
		q, _ := rs.pendingOp(res.Ref)
		rs.ok("start", rs.r.Start(rs.fence(), seam.OpStart{ID: q.ID, Kind: seam.OpMerge, Tree: q.Tree, Version: q.Version}))
		rs.ok("checked", rs.r.Step(rs.fence(), q.ID, seam.StepNone, seam.StepChecked, seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: baseB0, Head: headH1, PreviewTree: previewT1}}))
		rs.ok("asked", rs.r.Finish(rs.fence(), q.ID, seam.Outcome{State: seam.OpDone, Outcome: seam.Asked}))
		var link core.MergeApproval
		rs.ok("the decision", rs.db().Get(rs.ctx(), &link, store.Eq("ask_operation_id", q.ID)))
		rs.ok("the chat's end", rs.r.End(rs.g.Ref, seam.Ended{ID: id.New(), State: core.RunDone, Final: "Asked.", SessionGen: rs.g.Session.Generation}))
		rs.do(rs.owner.ID, "decision.merge.pick", M{"id": link.DecisionID, "answer": "yes"})
		var ops []core.Operation
		rs.ok("the merge", rs.db().List(rs.ctx(), &ops, store.Where(store.Eq("origin", core.OpByApproval))))
		if len(ops) != 1 {
			t.Fatalf("approved: %+v", ops)
		}
		goesBack(rs, ops[0].ID)
	})
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{})
		rs.status("Done")
		rs.built(headH1, 5)
		goesBack(rs, rs.merges()[0].ID)
	})
}

// TestAVerdictShowsWhatItHoldsUp: a problem holds a change up only with how
// it shows; notes are few, kept beside the verdict's words, and the builder
// is not given them.
func TestAVerdictShowsWhatItHoldsUp(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "every"})
		rs.status("Done")
		rs.built(headH1, 5)
		rs.start()
		run := rs.run(rs.g.Ref.Run)
		try := func(args M) error {
			_, err := rs.asRun(run.AgentID, run.ID, "review.finish", args)
			return err
		}
		head := M{"what": "The boss has no head.", "shown": "Draw it."}
		for name, args := range map[string]M{
			"no problem":       {"verdict": "fix"},
			"one not shown":    {"verdict": "fix", "problems": []M{head, {"what": "The sword might bend.", "shown": " "}}},
			"words of its own": {"verdict": "fix", "body": "Redo it.", "problems": []M{head}},
			"passed with one":  {"verdict": "pass", "body": "Good.", "problems": []M{head}},
			"nothing checked":  {"verdict": "pass"},
			"too many notes":   {"verdict": "pass", "body": "Good.", "notes": []string{"a", "b", "c", "d"}},
			"a note too long":  {"verdict": "pass", "body": "Good.", "notes": []string{strings.Repeat("a", core.ReviewNoteTextMost+1)}},
		} {
			if err := try(args); err == nil {
				t.Errorf("%s: taken", name)
			}
		}
		rs.ok("two problems", try(M{"verdict": "fix", "problems": []M{head, {"what": "It has three arms.", "shown": "Count them:\n3"}}, "notes": []string{"The sky is grey.", " "}}))
		rs.verdict("", "", headH1)
		if rv := rs.last(); rv.State != core.ReviewNeedsFix || !slices.Equal(rv.Notes, []string{"The sky is grey."}) {
			t.Fatalf("the review: %+v", rv)
		}
		rs.start()
		if got := rs.g.Items[0].Text; got != "1. The boss has no head.\n\n   Draw it.\n\n2. It has three arms.\n\n   Count them:\n   3" {
			t.Fatalf("given to the builder: %q", got)
		}
	})
}

// TestAStoppedReviewWaitsForItsPerson: nothing starts by itself after it;
// asked for once more, another begins.
func TestAStoppedReviewWaitsForItsPerson(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "every"})
		rs.status("Done")
		rs.built(headH1, 5)
		var run core.Run
		rs.ok("its run", rs.db().Get(rs.ctx(), &run, store.Eq("review_id", rs.last().ID)))
		rs.do(rs.owner.ID, "run.stop", M{"id": run.ID})
		if rv := rs.last(); rv.State != core.ReviewFailed || rv.Reason != core.ReviewStopped {
			t.Fatalf("stopped: %+v", rv)
		}
		rs.noGrant()
		for range 2 {
			rs.do(rs.owner.ID, "task.update", M{"id": rs.key, "review": "yes"})
			rs.k.pass(time.Second)
			rv := rs.last()
			if rv.State != core.ReviewAsked {
				t.Fatalf("asked again: %+v", rv)
			}
			rs.ok("its run", rs.db().Get(rs.ctx(), &run, store.Eq("review_id", rv.ID)))
			rs.do(rs.owner.ID, "run.stop", M{"id": run.ID})
		}
	})
}

// TestAReviewCutShortGoesOn: Quadit stopped under it, the review goes on
// in its session.
func TestAReviewCutShortGoesOn(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "every"})
		rs.setContinues(true)
		rs.status("Done")
		rs.built(headH1, 5)
		rs.start()
		rs.quit(rs.g)
		if rv := rs.last(); rv.State != core.ReviewAsked {
			t.Fatalf("cut short: %+v", rv)
		}
		rs.start()
		if rs.g.Review == nil || rs.run(rs.g.Ref.Run).ReviewID != rs.last().ID {
			t.Fatalf("goes on: %+v", rs.g)
		}
		rs.verdict("pass", "Good.", headH1)
		if len(rs.merges()) != 1 {
			t.Fatal("not merged")
		}
	})
}

// TestReviewSettingsAreChecked: a rule and a size there is, and a reviewer
// that is an agent, kept by its id.
func TestReviewSettingsAreChecked(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		for _, bad := range []M{{"review": "always"}, {"review_small": -1}, {"review_small": core.ReviewSmallMost + 1}, {"reviewer": "@aram"}, {"reviewer": "@nobody"}} {
			if _, err := w.try(w.owner.ID, "project.update", M{"id": "SVA", "settings": bad}); err == nil {
				t.Errorf("taken: %v", bad)
			}
		}
		w.do(w.owner.ID, "project.update", M{"id": "SVA", "settings": M{"review": "large", "reviewer": "@alpha"}})
		var pr core.Project
		if err := w.db().Get(w.ctx(), &pr, store.Eq("key", "SVA")); err != nil || w.member(pr.Settings.Reviewer).Handle != "alpha" {
			t.Fatalf("%+v, %v", pr.Settings, err)
		}
	})
}

// TestABranchGitCouldNotCompareIsNotTakenForEmpty: a run that ended with
// its head read, but not what it holds, leaves a change to review.
func TestABranchGitCouldNotCompareIsNotTakenForEmpty(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "every"})
		rs.status("Done")
		rs.ok("end", rs.r.End(rs.g.Ref, seam.Ended{ID: id.New(), State: core.RunDone, Final: "Drawn.", Tree: &wire.Tree{Head: headH1}, SessionGen: rs.g.Session.Generation}))
		rs.reaped()
		if ops := rs.merges(); len(ops) != 0 || rs.last().State != core.ReviewAsked {
			t.Fatalf("merges %+v, %+v", ops, rs.standing())
		}
	})
}

// TestOnceReviewedEveryVersionIs: a fix is reviewed though it leaves a
// small change, and still is when the task is opened and closed under it.
func TestOnceReviewedEveryVersionIs(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "large"})
		rs.status("Done")
		rs.built(headH1, 90)
		rs.start()
		rs.verdict("fix", "It loses the score.::Try it.", headH1)
		rs.start()
		rs.status("Done")
		rs.built(headH2, 5)
		for range 2 {
			if rv := rs.last(); rv.State != core.ReviewAsked || rv.Round != 2 || rv.Head != headH2 || len(rs.merges()) != 0 {
				t.Fatalf("the fix: %+v, merges %+v", rv, rs.merges())
			}
			rs.status("In Progress")
			rs.k.pass(time.Second)
			rs.status("Done")
			rs.k.pass(time.Second)
		}
	})
}

// TestAReviewIsCalledOffByWhoAskedForIt: the same person's no, after their
// yes, ends the review under way.
func TestAReviewIsCalledOffByWhoAskedForIt(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, nil)
		rs.do(rs.owner.ID, "task.update", M{"id": rs.key, "review": "yes"})
		rs.status("Done")
		rs.built(headH1, 5)
		rs.do(rs.owner.ID, "task.update", M{"id": rs.key, "review": "no"})
		if rv := rs.last(); rv.State != core.ReviewSuperseded || len(rs.merges()) != 1 {
			t.Fatalf("called off: %+v, merges %+v", rv, rs.merges())
		}
	})
}

// TestAStoppedReviewsVerdictDoesNotCount: given before the stop, by a run
// that then crashed.
func TestAStoppedReviewsVerdictDoesNotCount(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "every"})
		rs.status("Done")
		rs.built(headH1, 5)
		rs.start()
		run := rs.run(rs.g.Ref.Run)
		_, err := rs.asRun(run.AgentID, run.ID, "review.finish", M{"verdict": "pass", "body": "Good."})
		rs.ok("the verdict", err)
		rs.do(rs.owner.ID, "run.stop", M{"id": run.ID})
		rs.ok("end", rs.r.End(rs.g.Ref, seam.Ended{ID: id.New(), State: core.RunFailed, Reason: core.RunInterrupted, Tree: &wire.Tree{Head: headH1}, SessionGen: rs.g.Session.Generation}))
		if rv := rs.last(); rv.State != core.ReviewFailed || rv.Reason != core.ReviewStopped || len(rs.merges()) != 0 {
			t.Fatalf("after the stop: %+v, merges %+v", rv, rs.merges())
		}
	})
}

// TestAReviewAskedAsTheMergeWaitsStarts: the merge, refused, makes way.
func TestAReviewAskedAsTheMergeWaitsStarts(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, nil)
		rs.status("Done")
		rs.built(headH1, 5)
		op := rs.merges()[0].ID
		rs.do(rs.owner.ID, "task.update", M{"id": rs.key, "review": "yes"})
		q, _ := rs.pendingOp(op)
		if err := rs.r.Start(rs.fence(), seam.OpStart{ID: op, Kind: seam.OpMerge, Tree: q.Tree, Version: q.Version}); err == nil {
			t.Fatal("merged unreviewed")
		}
		if rv := rs.last(); rv.State != core.ReviewAsked {
			t.Fatalf("not reviewed: %+v", rv)
		}
	})
}

// TestWhoReviews: with no other program, another agent; with no agent that
// can, the person is asked.
func TestWhoReviews(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "every"})
		rs.do(rs.owner.ID, "agent.create", M{"program": rs.member(rs.run(rs.g.Ref.Run).AgentID).Program, "name": "Gamma", "handle": "gamma", "role": "member"})
		rs.do(rs.owner.ID, "member.update", M{"id": "@beta", "suspended": true})
		rs.status("Done")
		rs.built(headH1, 5)
		if rv := rs.last(); rs.member(rv.ReviewerID).Handle != "gamma" {
			t.Fatalf("reviewed by @%s", rs.member(rv.ReviewerID).Handle)
		}
		rs.status("In Progress")
		rs.do(rs.owner.ID, "member.update", M{"id": "@gamma", "suspended": true})
		rs.do(rs.owner.ID, "member.update", M{"id": "@alpha", "suspended": true})
		rs.status("Done")
		if task := rs.task(rs.key); rs.category() != core.CatStarted || task.WaitingOnID != rs.owner.ID || len(rs.merges()) != 0 {
			t.Fatalf("with nobody to review it: %+v", task)
		}
	})
}

// TestTheProgramThatBuiltDecidesWhoReviews: a change made with another
// program than its agent's own is reviewed by one with a third, or that
// agent with its own, not by an agent with the program that made it.
func TestTheProgramThatBuiltDecidesWhoReviews(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "every"})
		if _, err := rs.db().Update(rs.ctx(), "runs", map[string]any{"program": core.ProgramCodex}, store.Eq("id", rs.g.Ref.Run)); err != nil {
			t.Fatal(err)
		}
		rs.status("Done")
		rs.built(headH1, 5)
		if rv := rs.last(); rs.member(rv.ReviewerID).Handle != "alpha" {
			t.Fatalf("reviewed by @%s", rs.member(rv.ReviewerID).Handle)
		}
	})
}

// handedOff gives the task to a chat that hears how it goes, and returns
// what it was told: each time the task was done.
func (rs *reviewScene) handedOff() func() []*core.HandoffOutcome {
	rs.t.Helper()
	builder := rs.g
	chat := rs.chat(rs.owner.ID, "@alpha", "Watch the boss")
	rs.ok("handed off", rs.db().Insert(rs.ctx(), core.Handoff{ID: id.New(), WorkspaceID: rs.ws.ID, ThreadID: rs.threadOf(chat), TaskID: rs.task(rs.key).ID,
		How: "assigned", AskedBy: rs.owner.ID, CreatedAt: rs.e.Now(), UpdatedSeq: 1}))
	rs.start() // the chat's own run, ended, so that it is free
	rs.ok("the chat's end", rs.r.End(rs.g.Ref, seam.Ended{ID: id.New(), State: core.RunDone, Final: "Watching.", SessionGen: rs.g.Session.Generation}))
	rs.reaped()
	rs.g = builder
	return func() []*core.HandoffOutcome {
		var out []*core.HandoffOutcome
		for _, ev := range rs.eventsOf("handoff.updated") {
			if data, _ := ev.Payload(); data.Outcome != nil && data.Outcome.Outcome == core.OutcomeDone {
				out = append(out, data.Outcome)
			}
		}
		return out
	}
}

// TestAChatHearsWhatAReviewHeldBack: once, when reviews are turned off
// meanwhile; and that it is merged, when a person merged it without.
func TestAChatHearsWhatAReviewHeldBack(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "every"})
		told := rs.handedOff()
		rs.status("Done")
		rs.do(rs.owner.ID, "project.update", M{"id": "SVA", "settings": M{}})
		rs.built(headH1, 5)
		if got := told(); len(got) != 1 {
			t.Fatalf("turned off: told %+v", got)
		}
	})
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "every"})
		told := rs.handedOff()
		rs.status("Done")
		rs.built(headH1, 5)
		op := rs.do(rs.owner.ID, "task.merge", M{"task": rs.key, "without_review": true, "request_id": id.New()}).Ref
		rs.mergedAt(op, headH1)
		if got := told(); len(got) != 1 || got[0].Merged == nil || !*got[0].Merged {
			t.Fatalf("merged without it: told %+v", got)
		}
	})
}

// TestAMergeWithoutReviewThatWasCanceledIsForgotten: reviewed and merged
// after it, the change does not say it was not.
func TestAMergeWithoutReviewThatWasCanceledIsForgotten(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, M{"review": "every"})
		rs.status("Done")
		rs.built(headH1, 5)
		op := rs.do(rs.owner.ID, "task.merge", M{"task": rs.key, "without_review": true, "request_id": id.New()}).Ref
		rs.do(rs.owner.ID, "operation.cancel", M{"id": op}) // and it is reviewed after all
		rs.start()
		rs.verdict("pass", "Good.", headH1)
		rs.mergedAt(rs.merges()[0].ID, headH1)
		if s := rs.standing(); s.Unreviewed || !s.Passed {
			t.Fatalf("reviewed: %+v", s)
		}
	})
}
