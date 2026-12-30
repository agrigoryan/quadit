package engine_test

import (
	"cmp"
	"slices"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// chatWorld is a world held by this process with alpha answering in SVA's
// main chat and a schedule of the owner's there.
type chatWorld struct {
	*seamWorld
	chat, daily string
}

func newChatWorld(t *testing.T, st store.Store) *chatWorld {
	t.Helper()
	sw := held(t, st, "SVA")
	cw := &chatWorld{seamWorld: sw, chat: sw.mainChat("SVA")}
	sw.do(sw.owner.ID, "chat.set_agent", M{"id": cw.chat, "agent": "@alpha"})
	cw.daily = sw.do(sw.owner.ID, "schedule.create", M{"chat": cw.chat, "body": "Daily check", "timing": M{"kind": "every", "minutes": 1440}}).Ref
	return cw
}

func (cw *chatWorld) write(body string) string {
	cw.t.Helper()
	return cw.do(cw.owner.ID, "message.create", M{"chat": cw.chat, "body": body}).Ref
}

func (cw *chatWorld) begin(g *seam.Grant) {
	cw.t.Helper()
	cw.ok("preparing", cw.r.Preparing(g.Ref))
	cw.ok("launched", cw.r.Launched(g.Ref))
	_, err := cw.r.Accept(g.Ref, seam.Accepted{ID: id.New(), ProgramSession: cmp.Or(g.Session.NativeSession, id.New()), Fresh: !g.Session.Resume, SessionGen: g.Session.Generation})
	cw.ok("accept", err)
}

func (cw *chatWorld) next(want ...string) *seam.Grant {
	cw.t.Helper()
	g := cw.grant()
	if got := texts(g.Items); !slices.Equal(got, want) {
		cw.t.Fatalf("the next run's items: %q, want %q", got, want)
	}
	return g
}

// TestAStopEndsOneReply: what waits as a reply is stopped, a schedule's
// message and its person's own, starts the next; nothing is asked twice.
func TestAStopEndsOneReply(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		cw := newChatWorld(t, st)
		cw.write("Plan the boss.")
		g := cw.next("Plan the boss.")
		cw.begin(g)
		cw.do(cw.owner.ID, "schedule.run", M{"id": cw.daily})
		cw.write("In red.")
		cw.do(cw.owner.ID, "run.stop", M{"id": g.Ref.Run})
		cw.finished(g, seam.Ended{State: core.RunStopped})
		next := cw.next("Daily check", "In red.")
		cw.begin(next)
		cw.finished(next, seam.Ended{State: core.RunDone, Final: "All well, and red."})
		cw.noGrant()
	})
}

// TestAStopOfAQueuedReplyDropsWhatItWasFor: a run not started is stopped
// with what caused it and what its person wrote; a schedule's message that
// waited beside it starts one of its own, which a stop ends in
// turn.
func TestAStopOfAQueuedReplyDropsWhatItWasFor(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		cw := newChatWorld(t, st)
		alpha := cw.chatRow(cw.chat).AgentID
		cw.write("Plan the boss.")
		cw.do(cw.owner.ID, "schedule.run", M{"id": cw.daily})
		cw.write("In red.")
		cw.do(cw.owner.ID, "run.stop", M{"id": cw.openRun(alpha).ID})
		if waits := cw.openRun(alpha); waits.State != core.RunRequested {
			t.Fatalf("the schedule's run: %+v", waits)
		}
		cw.do(cw.owner.ID, "run.stop", M{"id": cw.openRun(alpha).ID})
		cw.noGrant()
	})
}

// TestAStopBeforeTheProgramBeganFreesWhatWasCarried: a claim carries what
// waits at once; stopped before its program had it, the schedule's message
// is not lost with it.
func TestAStopBeforeTheProgramBeganFreesWhatWasCarried(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		cw := newChatWorld(t, st)
		cw.write("Plan the boss.")
		cw.do(cw.owner.ID, "schedule.run", M{"id": cw.daily})
		g := cw.next("Plan the boss.", "Daily check")
		cw.do(cw.owner.ID, "run.stop", M{"id": g.Ref.Run})
		cw.ok("reaped", cw.r.Reaped(g.Ref.Fence, g.Ref.ClaimID))
		cw.next("Daily check")
	})
}

// TestATrashedTaskStartsNothingOnceBack: what waited as a task went to the
// trash is settled there, also when it is restored before its run ended.
func TestATrashedTaskStartsNothingOnceBack(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		g, key := sw.atWork()
		sw.say(key, "Draw it red.")
		sw.do(sw.owner.ID, "task.delete", M{"id": key})
		sw.do(sw.owner.ID, "task.restore", M{"id": key})
		sw.finished(g, seam.Ended{State: core.RunStopped})
		sw.noGrant()
	})
}

// TestAStopKeepsATasksOutcome: the outcome of a task handed off, told as
// the chat's reply is stopped, starts the next.
func TestAStopKeepsATasksOutcome(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		w.worktrees(o.r, "SVA")
		work := o.claimOf("SVA-1")
		w.do(o.mia, "message.create", M{"chat": o.chat, "body": "Another thing"})
		reply := o.claimOf(o.chat)
		w.accept(o.r, reply)
		if _, err := w.asRun(o.beta, work.Run.ID, "task.update", M{"id": "SVA-1", "status": "Done"}); err != nil {
			t.Fatal(err)
		}
		w.finish(o.r, work, "Built.")
		w.do(o.mia, "run.stop", M{"id": reply.Run.ID})
		if err := w.endRun(reply, engine.RunEnd{State: core.RunStopped}); err != nil {
			t.Fatal(err)
		}
		if next := o.claimOf(o.chat); len(next.Items) != 1 || next.Items[0].Outcome == nil || next.Items[0].Outcome.Task != "SVA-1" {
			t.Fatalf("the run after the stop: %+v", next.Items)
		}
	})
}

// TestWhatAsksNothingIsNotListed: the runner is told of a claim to give
// messages to only while there is one it would be given.
func TestWhatAsksNothingIsNotListed(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		cw := newChatWorld(t, st)
		cw.write("Plan the boss.")
		g := cw.grant()
		cw.begin(g)
		red := cw.write("In red.")
		if w := cw.pending(); len(w.Messages) != 1 {
			t.Fatalf("listed: %v", w.Messages)
		}
		cw.do(cw.owner.ID, "message.delete", M{"id": red})
		if w := cw.pending(); len(w.Messages) != 0 {
			t.Fatalf("a deleted message is listed: %v", w.Messages)
		}
	})
}

// TestRunNowFinishesAOneTimeSchedule: a schedule of one time, run now, has
// posted and is gone: its time posts nothing more.
func TestRunNowFinishesAOneTimeSchedule(t *testing.T) {
	t.Parallel()
	s := newScheduled(t, testdb.SQLite(t))
	at := s.clock.at.UTC().Add(25 * time.Hour)
	s.do(s.owner.ID, "schedule.delete", M{"id": s.id})
	s.id = s.do(s.owner.ID, "schedule.create", M{"chat": s.chat, "body": "Merge it",
		"timing": M{"kind": "once", "date": at.Format("2006-01-02"), "time": at.Format("15:04"), "zone": "UTC"}}).Ref
	s.do(s.owner.ID, "schedule.run", M{"id": s.id})
	if s.row().DeletedAt == 0 {
		t.Fatal("it stayed once run")
	}
	s.finish(s.on, s.claim(s.on), "Merged.")
	s.pass(26 * time.Hour)
	s.posted(1)
}
