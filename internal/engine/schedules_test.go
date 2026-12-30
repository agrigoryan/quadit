package engine_test

import (
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// scheduled is a workspace whose clock stands still, with alpha answering
// in SVA's main chat and one schedule of the owner's there, every hour.
type scheduled struct {
	*world
	clock *clock
	alpha string
	chat  string
	id    string
	on    host
}

func newScheduled(t *testing.T, st store.Store) *scheduled {
	w := newWorld(t, st)
	s := &scheduled{world: w, clock: w.withClock()}
	w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	s.alpha, s.chat = w.agent("alpha"), w.mainChat("SVA")
	s.on = w.ready("SVA")
	w.do(w.owner.ID, "chat.set_agent", M{"id": s.chat, "agent": "@alpha"})
	s.id = w.do(w.owner.ID, "schedule.create", M{"chat": s.chat, "body": "Look at the open tasks", "timing": M{"kind": "every", "minutes": 60}}).Ref
	return s
}

// pass moves the clock on and lets it post what is due, as two servers.
func (s *scheduled) pass(d time.Duration) {
	s.t.Helper()
	s.clock.pass(d)
	for range 2 {
		if err := s.e.PostSchedules(s.ctx()); err != nil {
			s.t.Fatal(err)
		}
	}
}

func (s *scheduled) row() core.Schedule {
	s.t.Helper()
	var row core.Schedule
	if err := s.db().Get(s.ctx(), &row, store.Eq("id", s.id)); err != nil {
		s.t.Fatal(err)
	}
	return row
}

func (s *scheduled) posted(want int) {
	s.t.Helper()
	if n := s.rows("messages", store.Eq("schedule_id", s.id)); n != want {
		s.t.Fatalf("the schedule posted %d messages, want %d", n, want)
	}
}

// fail ends the open run as failed once its program took the prompt.
func (s *scheduled) fail() {
	s.t.Helper()
	c := s.claim(s.on)
	s.accept(s.on, c)
	if err := s.endRun(c, engine.RunEnd{State: core.RunFailed, Reason: core.RunProgramError}); err != nil {
		s.t.Fatal(err)
	}
}

// TestAScheduleAsksAsItsPerson: when it is due, a schedule posts its
// message once, whatever number of servers look, as its person, and their
// agent is asked as by any message of theirs, told that it was scheduled;
// the times missed meanwhile come to one message.
func TestAScheduleAsksAsItsPerson(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newScheduled(t, st)
		s.pass(59 * time.Minute)
		s.posted(0)
		s.pass(5*time.Hour + 2*time.Minute)
		s.posted(1)
		if at := s.row(); at.PostedAt != s.clock.at.UnixMilli() || at.NextAt != s.clock.at.Add(59*time.Minute).UnixMilli() {
			t.Fatalf("after it posted: %+v", at)
		}
		c := s.claim(s.on)
		if c.AskedBy != "@aram" || len(c.Items) != 1 || !c.Items[0].Scheduled || c.Items[0].Author != "@aram" || c.Items[0].Text != "Look at the open tasks" {
			t.Fatalf("the run carries: %+v", c)
		}
		s.finish(s.on, c, "Three are open.")
		s.do(s.owner.ID, "schedule.run", M{"id": s.id})
		s.posted(2)
		if at := s.row(); at.NextAt != s.clock.at.Add(59*time.Minute).UnixMilli() {
			t.Fatalf("run now moved its next time: %+v", at)
		}
	})
}

// TestAScheduleDoesNotPileUp: while its last message waits, is being
// answered, or waits out a usage limit, a schedule skips its times and
// notes it; answered, it goes on.
func TestAScheduleDoesNotPileUp(t *testing.T) {
	t.Parallel()
	s := newScheduled(t, testdb.SQLite(t))
	s.pass(time.Hour)
	due := s.row().NextAt
	s.pass(time.Hour)
	s.posted(1)
	if at := s.row(); at.SkippedAt != due {
		t.Fatalf("the time it skipped is not noted: %+v", at)
	}
	s.refused(engine.CodeConflict, s.owner.ID, "schedule.run", M{"id": s.id})
	c := s.claim(s.on)
	s.accept(s.on, c)
	if err := s.endRun(c, engine.RunEnd{State: core.RunFailed, Reason: core.RunUsageLimit, ResetsAt: s.clock.at.Add(2 * time.Hour).UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	s.pass(time.Hour)
	s.posted(1)
	if s.row().Failures != 0 {
		t.Fatal("a usage limit counted as a failure")
	}
	// Stopped, it is not waited for.
	s.do(s.owner.ID, "run.stop", M{"id": s.openRun(s.alpha).ID})
	s.pass(time.Hour)
	s.posted(2)
}

// TestAScheduleThatKeepsFailingPauses: three failures in a row pause it and
// tell its person; one done between starts the count again, and so does
// resuming it; a run cut short is no failure of the schedule.
func TestAScheduleThatKeepsFailingPauses(t *testing.T) {
	t.Parallel()
	s := newScheduled(t, testdb.SQLite(t))
	step := func(end func()) {
		t.Helper()
		s.pass(time.Hour)
		end()
	}
	step(s.fail)
	step(s.fail)
	step(func() { s.finish(s.on, s.claim(s.on), "Done.") })
	step(s.fail)
	step(s.fail)
	step(func() {
		c := s.claim(s.on)
		s.accept(s.on, c)
		s.ok("cut short", s.endRun(c, engine.RunEnd{State: core.RunFailed, Reason: core.RunInterrupted}))
	})
	if at := s.row(); at.PausedAt != 0 || at.Failures != 2 {
		t.Fatalf("before the third in a row: %+v", at)
	}
	step(s.fail)
	if at := s.row(); at.PausedAt == 0 || at.PausedFor != core.ScheduleFailed || at.NextAt != 0 {
		t.Fatalf("after the third: %+v", at)
	}
	if n := s.lastItem(s.owner.ID); n.Type != core.NoteSchedulePaused || n.EntityID != s.id || n.Snippet != "Look at the open tasks" {
		t.Fatalf("its person was told: %+v", n)
	}
	s.pass(24 * time.Hour)
	s.posted(7)
	s.do(s.owner.ID, "schedule.update", M{"id": s.id, "paused": false})
	if at := s.row(); at.PausedAt != 0 || at.PausedFor != "" || at.Failures != 0 || at.NextAt != s.clock.at.Add(time.Hour).UnixMilli() {
		t.Fatalf("resumed: %+v", at)
	}
}

// TestAScheduleWaitsForSomebodyToAnswer: with no agent chosen, its project
// archived or its person gone, a schedule posts nothing, and posts once,
// late, when that no longer holds.
func TestAScheduleWaitsForSomebodyToAnswer(t *testing.T) {
	t.Parallel()
	s := newScheduled(t, testdb.SQLite(t))
	mia := s.person("mia")
	ops := s.do(s.owner.ID, "project.create", M{"key": "OPS", "name": "Ops"}).Ref
	chat := s.mainChat("OPS")
	s.id = s.do(mia, "schedule.create", M{"chat": chat, "body": "Check the servers", "timing": M{"kind": "every", "minutes": 60}}).Ref
	s.pass(time.Hour)
	s.posted(0)
	s.do(s.owner.ID, "chat.set_agent", M{"id": chat, "agent": "@alpha"})
	s.do(s.owner.ID, "project.update", M{"id": ops, "archived": true})
	s.pass(time.Hour)
	s.posted(0)
	s.do(s.owner.ID, "project.update", M{"id": ops, "archived": false})
	s.do(s.owner.ID, "member.update", M{"id": mia, "suspended": true})
	s.pass(time.Hour)
	s.posted(0)
	s.do(s.owner.ID, "member.update", M{"id": mia, "suspended": false})
	s.pass(time.Hour)
	s.posted(1)
}

// TestAOneTimeScheduleGoes: a schedule with no time left posts and is gone,
// its message still naming it; one whose time passed is refused.
func TestAOneTimeScheduleGoes(t *testing.T) {
	t.Parallel()
	s := newScheduled(t, testdb.SQLite(t))
	at := s.clock.at.UTC().Add(25 * time.Hour)
	once := M{"kind": "once", "date": at.Format("2006-01-02"), "time": at.Format("15:04"), "zone": "UTC"}
	s.do(s.owner.ID, "schedule.delete", M{"id": s.id})
	s.id = s.do(s.owner.ID, "schedule.create", M{"chat": s.chat, "body": "Merge it", "timing": once}).Ref
	s.pass(26 * time.Hour)
	s.posted(1)
	if s.row().DeletedAt == 0 {
		t.Fatal("a one-time schedule stayed once it posted")
	}
	if e := s.refused(engine.CodeInvalid, s.owner.ID, "schedule.create", M{"chat": s.chat, "body": "Merge it", "timing": once}); e.Field != "timing.date" {
		t.Fatalf("a time passed: %+v", e)
	}
}

// TestWhoseASchedulesWordsAre: a schedule speaks as its person: nobody else
// changes what it says, an admin may stop it, and nobody sees one of a chat
// they do not read. An agent makes one in a run, for the run's person; a
// run its schedule started makes none, and touches that one alone.
func TestWhoseASchedulesWordsAre(t *testing.T) {
	t.Parallel()
	s := newScheduled(t, testdb.SQLite(t))
	hourly := M{"kind": "every", "minutes": 60}
	mia := s.person("mia")
	s.refused(engine.CodeForbidden, mia, "schedule.update", M{"id": s.id, "paused": true})
	hers := s.do(mia, "schedule.create", M{"chat": s.chat, "body": "Hers", "timing": M{"kind": "every", "minutes": 600}}).Ref
	s.refused(engine.CodeForbidden, s.owner.ID, "schedule.update", M{"id": hers, "body": "His"})
	s.refused(engine.CodeForbidden, s.owner.ID, "schedule.run", M{"id": hers})
	s.do(s.owner.ID, "schedule.update", M{"id": hers, "paused": true})
	private := s.do(mia, "schedule.create", M{"chat": s.workspaceChat(mia), "body": "Mine", "timing": hourly}).Ref
	s.refused(engine.CodeNotFound, s.owner.ID, "schedule.delete", M{"id": private})
	if e := s.refused(engine.CodeInvalid, mia, "schedule.create", M{"chat": s.chat, "body": "x", "timing": M{"kind": "daily", "time": "09:00"}}); !strings.Contains(e.Message, "time zone") {
		t.Fatalf("no time zone known: %+v", e)
	}

	s.do(mia, "message.create", M{"chat": s.chat, "body": "Remind me every hour"})
	run := s.claim(s.on)
	s.accept(s.on, run)
	made, err := s.asRun(s.alpha, run.Run.ID, "schedule.create", M{"chat": s.chat, "body": "The reminder", "timing": hourly})
	if err != nil {
		t.Fatal(err)
	}
	var row core.Schedule
	if err := s.db().Get(s.ctx(), &row, store.Eq("id", made.Ref)); err != nil || row.PersonID != mia || row.CreatedBy != s.alpha {
		t.Fatalf("made in mia's run: %+v, %v", row, err)
	}
	if _, err := s.asRun(s.alpha, run.Run.ID, "schedule.update", M{"id": s.id, "paused": true}); err == nil {
		t.Fatal("mia's run paused the owner's schedule")
	}
	s.finish2(s.on, run, "I will.")

	s.do(s.owner.ID, "schedule.update", M{"id": s.id, "paused": true})
	s.id = made.Ref
	s.pass(time.Hour)
	s.posted(1)
	run = s.claim(s.on)
	s.accept(s.on, run)
	if _, err := s.asRun(s.alpha, run.Run.ID, "schedule.create", M{"chat": s.chat, "body": "Another", "timing": hourly}); err == nil {
		t.Fatal("a scheduled run made a schedule")
	}
	if _, err := s.asRun(s.alpha, run.Run.ID, "schedule.delete", M{"id": hers}); err == nil {
		t.Fatal("a scheduled run deleted another schedule")
	}
	if _, err := s.asRun(s.alpha, run.Run.ID, "schedule.update", M{"id": s.id, "timing": M{"kind": "every", "minutes": 120}}); err != nil {
		t.Fatalf("a scheduled run changes its own: %v", err)
	}
}

// TestAScheduleSeesWhatItsRunWasGiven: a person's message taken back before
// the run could read it lets the run schedule nothing, and is no message of
// a schedule's; one deleted once its run reads it is still being answered.
func TestAScheduleSeesWhatItsRunWasGiven(t *testing.T) {
	t.Parallel()
	s := newScheduled(t, testdb.SQLite(t))
	s.pass(time.Hour)
	s.do(s.owner.ID, "message.delete", M{"id": s.do(s.owner.ID, "message.create", M{"chat": s.chat, "body": "Never mind"}).Ref})
	run := s.claim(s.on)
	s.accept(s.on, run)
	if _, err := s.asRun(s.alpha, run.Run.ID, "schedule.create", M{"chat": s.chat, "body": "Another", "timing": M{"kind": "every", "minutes": 60}}); err == nil {
		t.Fatal("a run whose one person's message was taken back made a schedule")
	}
	var message core.Message
	if err := s.db().Get(s.ctx(), &message, store.Eq("schedule_id", s.id)); err != nil {
		t.Fatal(err)
	}
	s.do(s.owner.ID, "message.delete", M{"id": message.ID})
	s.pass(time.Hour)
	s.posted(1)
	s.finish2(s.on, run, "Done.")
	s.pass(time.Hour)
	s.posted(2)
}

// TestAScheduledRunsTasksBringNoSchedules: the news of a task a scheduled
// run handed off starts a run nobody's words asked for, and that makes no
// schedule either.
func TestAScheduledRunsTasksBringNoSchedules(t *testing.T) {
	t.Parallel()
	s := newScheduled(t, testdb.SQLite(t))
	s.pass(time.Hour)
	run := s.claim(s.on)
	s.accept(s.on, run)
	made, err := s.asRun(s.alpha, run.Run.ID, "task.create", M{"project": "SVA", "title": "Look closer", "assignee": "@aram"})
	if err != nil {
		t.Fatal(err)
	}
	s.finish2(s.on, run, "I made a task.")
	s.do(s.owner.ID, "task.update", M{"id": made.Ref, "status": "Done"})
	news := s.claim(s.on)
	if len(news.Items) != 1 || news.Items[0].Type != core.NoteHandoff {
		t.Fatalf("the run carries: %+v", news.Items)
	}
	s.accept(s.on, news)
	if _, err := s.asRun(s.alpha, news.Run.ID, "schedule.create", M{"chat": s.chat, "body": "Another", "timing": M{"kind": "every", "minutes": 60}}); err == nil {
		t.Fatal("news of a task made a schedule")
	}
}

// TestAScheduleWaitsForItsAgentsAccount: an agent whose account is disabled
// answers nothing, so nothing is posted for it.
func TestAScheduleWaitsForItsAgentsAccount(t *testing.T) {
	t.Parallel()
	s := newScheduled(t, testdb.SQLite(t))
	disabled := func(at any) {
		t.Helper()
		if _, err := s.st.Update(s.ctx(), "users", map[string]any{"disabled_at": at}, store.Eq("id", s.alpha)); err != nil {
			t.Fatal(err)
		}
	}
	disabled(s.clock.at.UnixMilli())
	s.pass(time.Hour)
	s.posted(0)
	disabled(nil)
	s.pass(time.Minute)
	s.posted(1)
}

// TestSchedulesThatPauseTogetherAreEachTold: one run that fails for the
// third time for two schedules tells their person of both. A run whose
// program never took the prompt counts as a failure too, and what it left
// is asked again, not said again.
func TestSchedulesThatPauseTogetherAreEachTold(t *testing.T) {
	t.Parallel()
	s := newScheduled(t, testdb.SQLite(t))
	s.do(s.owner.ID, "schedule.create", M{"chat": s.chat, "body": "And the pull requests", "timing": M{"kind": "every", "minutes": 60}})
	for range core.ScheduleFailuresMost {
		s.pass(time.Hour)
		c := s.claim(s.on)
		if len(c.Items) != 2 {
			t.Fatalf("the run carries %d messages, want one of each schedule", len(c.Items))
		}
		if err := s.endRun(c, engine.RunEnd{State: core.RunFailed, Reason: core.RunStartFailed}); err != nil {
			t.Fatal(err)
		}
	}
	s.posted(1)
	if s.row().PausedAt == 0 {
		t.Fatalf("not paused: %+v", s.row())
	}
	if n := s.rows("notifications", store.Eq("type", core.NoteSchedulePaused)); n != 2 {
		t.Fatalf("%d items say a schedule paused, want 2", n)
	}
}
