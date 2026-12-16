package engine_test

// Whom a run works for and what it may say: the person who asked for it,
// in every change it makes and in its reply.

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// asRunFor applies a change as agent with run's token, made for whom.
func (w *world) asRunFor(agent, run, whom, typ string, args any) (*engine.Result, error) {
	raw, _ := json.Marshal(args)
	return w.e.Apply(w.ctx(), w.ws.ID, engine.Actor{UserID: agent, Run: run, Token: w.tokenOf(run)},
		engine.Change{ID: id.New(), Type: typ, Args: raw, For: whom})
}

// TestARunWorksForItsOwnPersonOnly: a change made through a run is the
// run's person's: one made for someone else is refused, saying so; one
// made for that same person is taken, and a hand-off so made is carried
// to the next agent.
func TestARunWorksForItsOwnPersonOnly(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		w.agent("beta")
		w.person("bea")
		comp := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(comp)
		w.accept(comp, c)
		_, err := w.asRunFor(alpha, c.Run.ID, "@bea", "task.update", M{"id": "SVA-1", "assignee": "@beta"})
		var ee *engine.Error
		if !errors.As(err, &ee) || ee.Code != engine.CodeForbidden || !strings.Contains(ee.Message, "@aram") {
			t.Fatalf("a run's change for someone else: %v", err)
		}
		if _, err := w.asRunFor(alpha, c.Run.ID, "@aram", "task.update", M{"id": "SVA-1", "assignee": "@beta"}); err != nil {
			t.Fatalf("a run's change for its own person: %v", err)
		}
		if tk := w.task("SVA-1"); tk.AskedBy != w.owner.ID {
			t.Fatalf("the hand-off is asked by %q", tk.AskedBy)
		}
		comp2 := w.computer(w.owner.ID, "SVA")
		next := w.claim(comp2)
		if next.Agent.Handle != "@beta" || len(next.Items) != 1 || next.Items[0].Type != core.NoteAssigned {
			t.Fatalf("the hand-off's run: %s", seen(next))
		}
	})
}

// TestARunsCommentReadsOnlyItsPersonsItems: a comment made through a run
// marks read the agent's items on the task that its person asked, and
// leaves another person's request unread.
func TestARunsCommentReadsOnlyItsPersonsItems(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		bea := w.person("bea")
		comp := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		w.do(bea, "comment.create", M{"task": key, "body": "@alpha the colours too"})
		c := w.claim(comp)
		w.accept(comp, c)
		if _, err := w.asRun(alpha, c.Run.ID, "comment.create", M{"task": key, "body": "On it."}); err != nil {
			t.Fatal(err)
		}
		for _, n := range w.inbox(alpha) {
			if n.AskedBy == bea && n.ReadAt != 0 {
				t.Fatalf("another person's request was marked read by a run: %+v", n)
			}
			if n.AskedBy == w.owner.ID && n.ReadAt == 0 {
				t.Fatalf("the run's own person's item stayed unread: %+v", n)
			}
		}
	})
}

// TestARunShowsNoFileFromWhereItCannotRead: a run attaches the agent's
// upload only while it is shown nowhere yet, or shown where the run may
// read; one the agent put on a task out of the run's reach is not there
// for it.
func TestARunShowsNoFileFromWhereItCannotRead(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		alpha := w.agent("alpha")
		bea := w.person("bea")
		w.do(w.owner.ID, "member.update", M{"id": "@bea", "scope": M{"projects": []string{"SVA"}}})
		ops := w.do(w.owner.ID, "task.create", M{"project": "OPS", "title": "Rotate the keys", "assignee": "@alpha"}).Key
		mine := w.computer(w.owner.ID, "OPS")
		c := w.claim(mine)
		w.accept(mine, c)
		hidden := w.uploaded(alpha, "keys.png", "image/png", 3)
		if _, err := w.asRun(alpha, c.Run.ID, "attachment.add", M{"file": hidden, "task": ops}); err != nil {
			t.Fatal(err)
		}
		w.finish2(mine, c, "Rotated.")

		sva := w.do(bea, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		beas := w.computer(bea, "SVA")
		b := w.claim(beas)
		w.accept(beas, b)
		_, err := w.asRun(alpha, b.Run.ID, "attachment.add", M{"file": hidden, "task": sva})
		var ee *engine.Error
		if !errors.As(err, &ee) || ee.Code != engine.CodeNotFound {
			t.Fatalf("a run attached a file shown only out of its reach: %v", err)
		}
		fresh := w.uploaded(alpha, "boss.png", "image/png", 3)
		if _, err := w.asRun(alpha, b.Run.ID, "attachment.add", M{"file": fresh, "task": sva}); err != nil {
			t.Fatalf("a run's fresh upload: %v", err)
		}
		if _, err := w.asRun(alpha, b.Run.ID, "attachment.add", M{"file": fresh, "task": sva, "role": "after"}); err != nil {
			t.Fatalf("a run's upload shown where it reads: %v", err)
		}
	})
}

// TestARunsTokenAndReplyKeepToWhatTheRunMay: a run's token acts only while
// its run may go on, so an agent moved out of the run's project does
// nothing anywhere else with it; a reply is posted as any comment of the
// agent's within the run's reach would be, and an agent that may only
// read, or must ask before it comments, posts none: the run ends done, its
// last message kept on it.
func TestARunsTokenAndReplyKeepToWhatTheRunMay(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		alpha := w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		ops := w.do(w.owner.ID, "task.create", M{"project": "OPS", "title": "Rotate the keys"}).Key
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(comp)
		w.accept(comp, c)
		w.do(w.owner.ID, "agent.update", M{"id": "@alpha", "scope": M{"projects": []string{"OPS"}}})
		if _, err := w.asRun(alpha, c.Run.ID, "comment.create", M{"task": ops, "body": "Elsewhere."}); err == nil {
			t.Fatal("a run that may no longer go on acted elsewhere with its token")
		}
		w.do(w.owner.ID, "agent.update", M{"id": "@alpha", "scope": nil})
		w.finish2(comp, c, "Drawn.")

		for i, scope := range []M{{"read_only": true}, {"needs_approval": []string{"comment.create"}}} {
			key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Paint the sky", "assignee": "@alpha"}).Key
			c = w.claim(comp)
			w.accept(comp, c)
			w.do(w.owner.ID, "agent.update", M{"id": "@alpha", "scope": scope})
			w.finish2(comp, c, "Painted.")
			if r := w.run(c.Run.ID); r.State != core.RunDone || r.Summary != "Painted." {
				t.Fatalf("%d: the run whose reply may not be posted: %+v", i, r)
			}
			for _, cm := range w.commentsOn(key) {
				if cm.RunID != "" {
					t.Fatalf("%d: a reply past the agent's scope %v: %q", i, scope, cm.Body)
				}
			}
			w.do(w.owner.ID, "agent.update", M{"id": "@alpha", "scope": nil})
		}
	})
}
