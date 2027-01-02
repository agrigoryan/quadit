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
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// atWork is a claim of a new task for @alpha whose agent works, and the
// task's key.
func (sw *seamWorld) atWork() (*seam.Grant, string) {
	sw.t.Helper()
	key := sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha", "message": "Draw it."}).Key
	g := sw.grant()
	sw.ok("preparing", sw.r.Preparing(g.Ref))
	sw.ok("launched", sw.r.Launched(g.Ref))
	_, err := sw.r.Accept(g.Ref, seam.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true})
	sw.ok("accept", err)
	return g, key
}

// say is the owner writing on the task.
func (sw *seamWorld) say(key, body string) string {
	sw.t.Helper()
	return sw.do(sw.owner.ID, "message.create", M{"task": key, "body": body}).Ref
}

func (sw *seamWorld) give(g *seam.Grant) []seam.Item {
	sw.t.Helper()
	items, err := sw.r.Give(g.Ref)
	sw.ok("give", err)
	return items
}

func (sw *seamWorld) finished(g *seam.Grant, end seam.Ended) {
	sw.t.Helper()
	end.ID = id.New()
	sw.ok("end", sw.r.End(g.Ref, end))
	sw.ok("reaped", sw.r.Reaped(sw.fence(), g.Ref.ClaimID))
}

func texts(items []seam.Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Text)
	}
	return out
}

// TestAnAgentAtWorkIsGivenWhatItsPersonWrites: what a run's person writes
// while the agent works is listed for the runner, given to it once, and
// the run's once its program took it: it starts no run after.
func TestAnAgentAtWorkIsGivenWhatItsPersonWrites(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		g, key := sw.atWork()
		if w := sw.pending(); len(w.Messages) != 0 {
			t.Fatalf("messages of nobody: %v", w.Messages)
		}
		sw.say(key, "Draw it red.")
		sw.say(key, "And large.")
		if w := sw.pending(); !slices.Equal(w.Messages, []string{g.Ref.ClaimID}) {
			t.Fatalf("the claims to give messages: %v", w.Messages)
		}
		items := sw.give(g)
		if got := texts(items); !slices.Equal(got, []string{"Draw it red.", "And large."}) || items[0].Given {
			t.Fatalf("given %+v", items)
		}
		if again := sw.give(g); len(again) != 0 || len(sw.pending().Messages) != 0 {
			t.Fatalf("given again: %+v", again)
		}
		if heard := sw.run(g.Ref.Run).HeardAt; heard != 0 {
			t.Fatal("heard before its program took it")
		}
		sw.k.pass(time.Second) // when it was taken is not when it was written
		sw.ok("taken", sw.r.Taken(g.Ref, []string{items[0].ID, items[1].ID}))
		var second core.Notification
		sw.ok("read the item", sw.db().Get(sw.ctx(), &second, store.Eq("id", items[1].ID)))
		if heard := sw.run(g.Ref.Run).HeardAt; heard != second.CreatedAt {
			t.Fatalf("heard at %d, the last message written at %d", heard, second.CreatedAt)
		}
		sw.finished(g, seam.Ended{State: core.RunDone, Final: "Drawn, red and large."})
		sw.noGrant()
	})
}

// TestAMessageGivenAndNotTakenGoesToTheNextRun: a program that ended
// before it took a message leaves it to the run after, which is told that
// it may have been read.
func TestAMessageGivenAndNotTakenGoesToTheNextRun(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		g, key := sw.atWork()
		sw.say(key, "Draw it red.")
		sw.give(g)
		sw.say(key, "And large.") // after, never given
		sw.finished(g, seam.Ended{State: core.RunDone, Final: "Drawn."})
		next := sw.grant()
		if got := texts(next.Items); !slices.Equal(got, []string{"Draw it red.", "And large."}) || !next.Items[0].Given || next.Items[1].Given {
			t.Fatalf("the next run's items: %+v", next.Items)
		}
	})
}

// TestAnAgentAtWorkIsGivenItsPersonsWordsAlone: what another person
// writes, and what an agent does, waits for a run of its own.
func TestAnAgentAtWorkIsGivenItsPersonsWordsAlone(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		beta := sw.agent("beta")
		bea := sw.person("bea")
		g, key := sw.atWork()
		sw.do(bea, "message.create", M{"task": key, "body": "@alpha make it blue."})
		sw.do(beta, "message.create", M{"task": key, "body": "@alpha I inked the sword."})
		if w := sw.pending(); len(w.Messages) != 0 {
			t.Fatalf("listed: %v", w.Messages)
		}
		if items := sw.give(g); len(items) != 0 {
			t.Fatalf("given %+v", items)
		}
	})
}

// TestAnAgentAtWorkIsNotGivenWhatAScheduleSays: a schedule's message is its
// person's by name alone: it waits for a run of its own, while what they
// write themself beside it is given.
func TestAnAgentAtWorkIsNotGivenWhatAScheduleSays(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		chat := sw.mainChat("SVA")
		sw.do(sw.owner.ID, "chat.set_agent", M{"id": chat, "agent": "@alpha"})
		hourly := sw.do(sw.owner.ID, "schedule.create", M{"chat": chat, "body": "Look at the open tasks", "timing": M{"kind": "every", "minutes": 60}}).Ref
		sw.do(sw.owner.ID, "message.create", M{"chat": chat, "body": "Plan the boss."})
		g := sw.grant()
		sw.ok("preparing", sw.r.Preparing(g.Ref))
		sw.ok("launched", sw.r.Launched(g.Ref))
		_, err := sw.r.Accept(g.Ref, seam.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true})
		sw.ok("accept", err)
		sw.do(sw.owner.ID, "schedule.run", M{"id": hourly})
		if w := sw.pending(); len(w.Messages) != 0 {
			t.Fatalf("listed: %v", w.Messages)
		}
		sw.do(sw.owner.ID, "message.create", M{"chat": chat, "body": "Make it red."})
		items := sw.give(g)
		if got := texts(items); !slices.Equal(got, []string{"Make it red."}) {
			t.Fatalf("given %v", got)
		}
		sw.ok("taken", sw.r.Taken(g.Ref, []string{items[0].ID}))
		sw.finished(g, seam.Ended{State: core.RunDone, Final: "Planned."})
		next := sw.grant()
		if got := texts(next.Items); !slices.Equal(got, []string{"Look at the open tasks"}) || !next.Items[0].Scheduled {
			t.Fatalf("the next run's items: %+v", next.Items)
		}
	})
}

// TestAStoppedRunIsGivenNothing: once a stop is asked, what waited and
// what is written after are left for the next run, in the same session:
// that is how a person has an agent read now what they write.
func TestAStoppedRunIsGivenNothing(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		g, key := sw.atWork()
		sw.say(key, "Draw it red.")
		sw.do(sw.owner.ID, "run.stop", M{"id": g.Ref.Run})
		if w := sw.pending(); len(w.Messages) != 0 {
			t.Fatalf("listed %v", w.Messages)
		}
		if items, err := sw.r.Give(g.Ref); err == nil || len(items) != 0 {
			t.Fatalf("given %+v, %v", items, err)
		}
		sw.say(key, "Stop. Draw a cat.")
		sw.finished(g, seam.Ended{State: core.RunStopped})
		next := sw.grant()
		if got := texts(next.Items); !slices.Equal(got, []string{"Draw it red.", "Stop. Draw a cat."}) {
			t.Fatalf("the next run's items: %q", got)
		}
		if next.Session.NativeSession == "" || !next.Session.Resume {
			t.Fatalf("the next run goes on in the same session: %+v", next.Session)
		}
	})
}

// TestOnlyWhatWasGivenCanBeTaken: an item of another agent, or one never
// given, is not a run's to take, whatever a program says.
func TestOnlyWhatWasGivenCanBeTaken(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		beta := sw.agent("beta")
		g, key := sw.atWork()
		sw.say(key, "@beta ink it.")
		var theirs []string
		for _, n := range sw.inbox(beta) {
			theirs = append(theirs, n.ID)
		}
		sw.say(key, "Draw it red.")
		for _, n := range sw.inbox(sw.run(g.Ref.Run).AgentID) {
			theirs = append(theirs, n.ID)
		}
		sw.ok("taken", sw.r.Taken(g.Ref, theirs))
		if sw.run(g.Ref.Run).HeardAt != 0 {
			t.Fatal("it heard what it was not given")
		}
		if items := sw.give(g); len(items) == 0 || !strings.Contains(strings.Join(texts(items), " "), "Draw it red.") {
			t.Fatalf("what was not taken is still given: %+v", items)
		}
	})
}

// TestAMessageSaysHowFarItGot: a message waits for the agent at work until
// its program took it, then is received while that run goes on; one the
// run is not given, another person's or one written once a stop was asked,
// is for the next run; what a run begins with says nothing.
func TestAMessageSaysHowFarItGot(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		bea := sw.person("bea")
		g, key := sw.atWork()
		alpha := sw.run(g.Ref.Run).AgentID
		is := func(when string, want map[string]string) {
			t.Helper()
			got := sw.asks(key)
			for id, state := range want {
				if !slices.Equal(got[id], []string{alpha + " " + state}) {
					t.Fatalf("%s: %v, want %s %s", when, got, id, state)
				}
			}
			if len(got) != len(want) {
				t.Fatalf("%s: %v, want %v", when, got, want)
			}
		}
		is("the message it began with", nil)
		mine := sw.say(key, "Draw it red.")
		theirs := sw.do(bea, "message.create", M{"task": key, "body": "@alpha make it blue."}).Ref
		is("written", map[string]string{mine: engine.AskWaiting, theirs: engine.AskNextRun})
		sw.k.pass(time.Second)
		items := sw.give(g)
		is("given", map[string]string{mine: engine.AskWaiting, theirs: engine.AskNextRun})
		sw.ok("taken", sw.r.Taken(g.Ref, []string{items[0].ID}))
		is("taken", map[string]string{mine: engine.AskReceived, theirs: engine.AskNextRun})
		sw.do(sw.owner.ID, "run.stop", M{"id": g.Ref.Run})
		late := sw.say(key, "Draw a cat.")
		is("stopped", map[string]string{mine: engine.AskReceived, theirs: engine.AskNextRun, late: engine.AskNextRun})
		sw.finished(g, seam.Ended{State: core.RunStopped})
		is("ended", map[string]string{theirs: engine.AskWaiting, late: engine.AskWaiting})
	})
}

// TestAnEditOfWhatAnAgentAtWorkWasGivenIsSaidNotToReachIt: from the moment
// it is given, and what the agent got is not said of the new words.
func TestAnEditOfWhatAnAgentAtWorkWasGivenIsSaidNotToReachIt(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		g, key := sw.atWork()
		msg := sw.say(key, "Draw it red.")
		taken := func(body string) bool {
			sw.k.pass(time.Second)
			return slices.ContainsFunc(sw.do(sw.owner.ID, "message.update", M{"id": msg, "body": body}).Warnings, func(w string) bool {
				return strings.HasPrefix(w, "taken: @alpha")
			})
		}
		if taken("Draw it green.") {
			t.Fatal("warned while it only waits")
		}
		items := sw.give(g)
		if len(items) != 1 || items[0].Text != "Draw it green." {
			t.Fatalf("given %+v", items)
		}
		if !taken("Draw it blue.") {
			t.Fatal("given as it was, and its writer was not told")
		}
		sw.ok("taken", sw.r.Taken(g.Ref, []string{items[0].ID}))
		if got := sw.asks(key); len(got) != 0 {
			t.Fatalf("the new words are said to have been received: %v", got)
		}
		if !taken("Draw it black.") {
			t.Fatal("taken as it was, and its writer was not told")
		}
	})
}

// TestWhatWasHeardAtWorkIsNotToldAgain: a chat's message its agent took as
// it worked is in its session: the run after, which goes on in it for
// another person, is told what else was said, not that; a session that
// starts anew is told it with the rest.
func TestWhatWasHeardAtWorkIsNotToldAgain(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		say := func(whom, body string) { w.do(whom, "message.create", M{"chat": o.chat, "body": body}) }
		told := func(c *claimed) []string {
			var out []string
			for _, it := range c.History {
				out = append(out, it.Text)
			}
			return out
		}
		say(o.mia, "First")
		first := o.claimOf(o.chat)
		w.accept(o.r, first)
		say(o.mia, "In red")
		items, err := w.agents().Give(first.Ref)
		if err != nil || len(items) != 1 || items[0].Text != "In red" {
			t.Fatalf("given %+v, %v", items, err)
		}
		if err := w.agents().Taken(first.Ref, []string{items[0].ID}); err != nil {
			t.Fatal(err)
		}
		// Whoever writes in a chat asks its agent, whether they name it or not.
		named := w.do(w.owner.ID, "message.create", M{"chat": o.chat, "body": "@alpha how is it going?"}).Ref
		w.do(w.owner.ID, "message.update", M{"id": named, "body": "How is it going?"})
		w.finish2(o.r, first, "Drawn, in red.")

		second := o.claimOf(o.chat)
		if !second.Session.Resume || second.AskedBy != "@aram" || !slices.Equal(itemTexts(second), []string{"How is it going?"}) {
			t.Fatalf("the run after: %+v", second.Grant)
		}
		if got := told(second); slices.Contains(got, "In red") || slices.Contains(got, "First") {
			t.Fatalf("told again what it heard as it worked: %q", got)
		}
		w.accept(o.r, second)
		w.finish2(o.r, second, "Well.")

		w.do(o.mia, "chat.set_agent", M{"id": o.chat, "agent": "@beta"})
		say(o.mia, "And you?")
		anew := o.claimOf(o.chat)
		if got := told(anew); !slices.Contains(got, "In red") {
			t.Fatalf("an agent new to the chat is not told all of it: %q", got)
		}
	})
}
