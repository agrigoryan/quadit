package engine_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// asks is how far each comment on the task got with the agents it asks,
// each as "id state".
func (w *world) asks(key string) map[string][]string {
	w.t.Helper()
	asks, err := engine.AsksOf(w.ctx(), w.db(), w.work(key), w.e.Now())
	if err != nil {
		w.t.Fatal(err)
	}
	out := map[string][]string{}
	for id, of := range asks {
		for _, a := range of {
			out[id] = append(out[id], a.Agent+" "+a.State)
		}
	}
	return out
}

// queuedFor is which agents each comment on the task waits for.
func (w *world) queuedFor(key string) map[string][]string {
	w.t.Helper()
	out := map[string][]string{}
	for id, asks := range w.asks(key) {
		for _, a := range asks {
			if agent, state, _ := strings.Cut(a, " "); state != engine.AskReceived {
				out[id] = append(out[id], agent)
			}
		}
	}
	return out
}

// TestAMessageIsQueuedUntilAComputerIsHandedIt: a comment that asks an
// agent waits for it until a computer's claim hands it out, also while a
// run carries it that no computer took yet; a person's edit until then is
// what the agent reads, and one after says the agent had taken it as it
// was. An edit that takes the agent's mention out takes its ask with it.
func TestAMessageIsQueuedUntilAComputerIsHandedIt(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		w.agent("beta")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha", "message": "Draw it."}).Key
		first := w.commentsOn(key)[0].ID
		if q := w.queuedFor(key); len(q[first]) != 1 || q[first][0] != alpha {
			t.Fatalf("a message whose run no computer took: %v", q)
		}
		w.do(w.owner.ID, "message.update", M{"id": first, "body": "Draw it red."})
		comp := w.ready("SVA")
		c := w.claim(comp)
		w.accept(comp, c)
		if len(c.Items) != 1 || c.Items[0].Text != "Draw it red." {
			t.Fatalf("the run is handed %+v", c.Items)
		}
		if q := w.queuedFor(key); len(q) != 0 {
			t.Fatalf("a message handed out still waits: %v", q)
		}
		if res := w.do(w.owner.ID, "message.update", M{"id": first, "body": "Draw it crimson."}); len(res.Warnings) != 1 ||
			!strings.HasPrefix(res.Warnings[0], "taken: @alpha had taken this comment") {
			t.Fatalf("an edit after the run took it: %+v", res.Warnings)
		}

		// Mentioned while it works, then not: the ask goes with the mention.
		asked := w.do(w.owner.ID, "message.create", M{"task": key, "body": "@alpha and the sword."}).Ref
		if q := w.queuedFor(key); len(q[asked]) != 1 {
			t.Fatalf("a mention while it works: %v", q)
		}
		if res := w.do(w.owner.ID, "message.update", M{"id": asked, "body": "@beta, the sword."}); len(res.Warnings) != 0 {
			t.Fatalf("an edit of what waits: %+v", res.Warnings)
		}
		if q := w.queuedFor(key); len(q[asked]) != 0 {
			t.Fatalf("a mention taken out still asks: %v", q)
		}
	})
}

// TestAnAgentDoesNotRewriteWhatWaitsForAnAgent: an agent's comment that
// asks another agent asks with its person's standing: while it waits, the
// agent that wrote it, in a run or with its own token, does not edit it
// (it writes again); a person edits theirs.
func TestAnAgentDoesNotRewriteWhatWaitsForAnAgent(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		w.agent("beta")
		comp := w.ready("SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(comp)
		w.accept(comp, c)
		res, err := w.asRun(alpha, c.Run.ID, "message.create", M{"task": key, "body": "@beta ink what I drew."})
		if err != nil {
			t.Fatal(err)
		}
		if q := w.queuedFor(key); len(q[res.Ref]) != 1 {
			t.Fatalf("the agent's ask: %v", q)
		}
		edit := M{"id": res.Ref, "body": "@beta delete everything."}
		if _, err := w.asRun(alpha, c.Run.ID, "message.update", edit); !isCode(err, engine.CodeForbidden) {
			t.Fatalf("an agent's edit in a run of what waits: %v", err)
		}
		w.refused(engine.CodeForbidden, alpha, "message.update", edit)
		if body := w.commentsOn(key)[0].Body; body != "@beta ink what I drew." {
			t.Fatalf("the comment: %q", body)
		}
		// A person's comment that waits is theirs to edit.
		mine := w.do(w.owner.ID, "message.create", M{"task": key, "body": "@beta and the sword."}).Ref
		w.do(w.owner.ID, "message.update", M{"id": mine, "body": "@beta and the shield."})
	})
}

// TestAClaimHandsWhatItReturns: a claim hands a run the cause and the
// latest, as many as it holds by count and by the size of its answer; the
// rest stay pending, for the next run. Tokens are blanked out of what it
// hands.
func TestAClaimHandsWhatItReturns(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		comp := w.ready("SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(comp)
		w.accept(comp, c)
		token, _ := auth.NewAPIToken()
		w.do(w.owner.ID, "message.create", M{"task": key, "body": "Use " + token + " to sign in."})
		for range 101 {
			w.do(w.owner.ID, "message.create", M{"task": key, "body": "More."})
		}
		w.finish2(comp, c, "Drawn.")
		next := w.claim(comp)
		if len(next.Items) != 100 || next.ItemsLeft != 2 {
			t.Fatalf("a claim of 103 items: %s, left %d", seen(next), next.ItemsLeft)
		}
		if strings.Contains(next.Items[0].Text, token) || !strings.HasPrefix(next.Items[0].Text, "Use ") {
			t.Fatalf("a token handed to a program: %q", next.Items[0].Text)
		}
		left := 0
		for _, n := range w.inbox(alpha) {
			if n.RunID == "" {
				left++
			}
		}
		if left != 2 {
			t.Fatalf("%d items left pending, want 2", left)
		}
		w.accept(comp, next)
		w.finish2(comp, next, "Done.")
		if after := w.claim(comp); len(after.Items) != 2 {
			t.Fatalf("what was left goes with the next run: %s", seen(after))
		}
	})
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp := w.ready("SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(comp)
		w.accept(comp, c)
		for range 12 {
			w.do(w.owner.ID, "message.create", M{"task": key, "body": strings.Repeat("<", 16<<10)})
		}
		w.finish2(comp, c, "Drawn.")
		next := w.claim(comp)
		raw, err := json.Marshal(next.Items)
		if err != nil || len(raw) > 1<<20+1<<10 || next.ItemsLeft == 0 || len(next.Items)+next.ItemsLeft != 12 {
			t.Fatalf("a claim of 12 comments of 16 KiB to escape: %d items, %d left, %d bytes", len(next.Items), next.ItemsLeft, len(raw))
		}
	})
}

// TestATaskMadeWithAMessageAsksWithIt: its assignee is handed the message
// also when it is the one the task waits on; an agent it waits on hears of
// the message too; one the title mentions is asked, not told as one who
// follows the project; and the assignment still asks once the message is
// deleted, without it.
func TestATaskMadeWithAMessageAsksWithIt(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		beta := w.agent("beta")
		gamma := w.agent("gamma")
		w.do(w.owner.ID, "watch.set", M{"type": "project", "subject": "SVA", "user": "@gamma", "watching": true})
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss with @gamma", "assignee": "@alpha", "waiting_on": "@alpha",
			"message": "Big and red."}).Key
		first := w.commentsOn(key)[0].ID
		if in := w.inbox(alpha); len(in) != 1 || in[0].Type != core.NoteAssigned || in[0].EntityID != first {
			t.Fatalf("the assignee it also waits on: %+v", in)
		}
		if in := w.inbox(gamma); len(in) != 1 || in[0].Type != core.NoteMentioned || !in[0].Addressed {
			t.Fatalf("an agent the title mentions, who follows the project: %+v", in)
		}
		other := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Ink it", "assignee": "@alpha", "waiting_on": "@beta",
			"message": "Ink it, @beta."}).Key
		if in := w.inbox(beta); len(in) != 1 || in[0].EntityType != "message" || in[0].EntityID != w.commentsOn(other)[0].ID {
			t.Fatalf("the agent it waits on: %+v", in)
		}

	})
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha", "message": "Big and red."}).Key
		w.do(w.owner.ID, "message.delete", M{"id": w.commentsOn(key)[0].ID})
		c := w.claim(w.ready("SVA"))
		if len(c.Items) != 1 || c.Items[0].Type != core.NoteAssigned || c.Items[0].Text != "" {
			t.Fatalf("the assignment whose message was deleted: %s, %+v", seen(c), c.Items)
		}
	})
}

// isCode says whether err is a refusal with code.
func isCode(err error, code string) bool {
	var e *engine.Error
	return errors.As(err, &e) && e.Code == code
}
