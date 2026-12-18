package engine_test

// What a run's token reaches: the agent, held to the person the run is for,
// never more than a member, and only with the token of the run's present
// claim.

import (
	"errors"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestARunIsHeldToItsPerson: what a run's token does is held to the person
// the run is for: their role and projects bound the agent's; a run
// administers no one; their leaving ends what the run may do, and the
// clock ends the run. The changes it made are counted.
func TestARunIsHeldToItsPerson(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		alpha := w.do(w.owner.ID, "agent.create", M{"program": "claude", "name": "Alpha", "handle": "alpha", "role": "admin", "scope": M{"needs_approval": []string{}}}).Ref
		mia := w.person("mia")
		w.do(w.owner.ID, "member.update", M{"id": "@mia", "scope": M{"projects": []string{"SVA"}}})
		key := w.do(mia, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		ops := w.do(w.owner.ID, "task.create", M{"project": "OPS", "title": "Rotate the keys"}).Key
		comp := w.computer(mia, "SVA")
		c := w.claim(comp)

		if _, err := w.asRun(alpha, c.Run.ID, "message.create", M{"task": key, "body": "On it."}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.asRun(alpha, c.Run.ID, "task.update", M{"id": key, "title": "Draw the big boss"}); err != nil {
			t.Fatal(err)
		}
		for typ, args := range map[string]M{
			"message.create": {"task": ops, "body": "outside Mia's projects"},
			"member.update":  {"id": "@mia", "title": "Boss"},
			"agent.update":   {"id": "@alpha", "description": "mine now"},
			"project.create": {"key": "NEW", "name": "Above Mia's role"},
		} {
			if _, err := w.asRun(alpha, c.Run.ID, typ, args); err == nil {
				t.Errorf("%s in Mia's run was taken", typ)
			}
		}
		// Another agent's run is not this agent's to act with.
		beta := w.agent("beta")
		if _, err := w.asRun(beta, c.Run.ID, "message.create", M{"task": key, "body": "borrowed"}); err == nil {
			t.Fatalf("another agent acted with the run")
		}
		if got := w.run(c.Run.ID).Changes; got != 2 {
			t.Fatalf("changes counted: %d", got)
		}

		// Mia is suspended: the run may do nothing more, and the clock ends it.
		w.do(w.owner.ID, "member.update", M{"id": "@mia", "suspended": true})
		_, err := w.asRun(alpha, c.Run.ID, "message.create", M{"task": key, "body": "Still here."})
		if ee := (*engine.Error)(nil); !errors.As(err, &ee) || ee.Code != engine.CodeForbidden {
			t.Fatalf("a suspended person's run acted: %v", err)
		}
		if err := w.e.ExpireRuns(w.ctx()); err != nil {
			t.Fatal(err)
		}
		if r := w.run(c.Run.ID); r.State != core.RunFailed || r.Reason != core.RunInterrupted {
			t.Fatalf("a run of a suspended person: %+v", r)
		}
	})
}

// TestARunActsAsAMemberAtMost: a run's role is the lowest of its agent's,
// its person's and member, whoever asked: an admin agent run for an admin
// changes nothing of the workspace's and deletes no one else's comment;
// run for a member, it does no more than that member.
func TestARunActsAsAMemberAtMost(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.do(w.owner.ID, "agent.create", M{"program": "claude", "name": "Alpha", "handle": "alpha", "role": "admin", "scope": M{"needs_approval": []string{}}}).Ref
		mia := w.person("mia")
		key := w.do(mia, "task.create", M{"project": "SVA", "title": "Draw the boss"}).Key
		ownersWords := w.do(w.owner.ID, "message.create", M{"task": key, "body": "The owner's words."}).Ref
		miasWords := w.do(mia, "message.create", M{"task": key, "body": "Mia's words."}).Ref

		// Run for the owner, an admin.
		w.do(w.owner.ID, "task.update", M{"id": key, "assignee": "@alpha"})
		ownComp := w.computer(w.owner.ID, "SVA")
		forOwner := w.claim(ownComp)
		for typ, args := range map[string]M{
			"workspace.update": {"name": "Renamed"},
			"message.delete":   {"id": miasWords},
			"project.create":   {"key": "NEW", "name": "New"},
		} {
			if _, err := w.asRun(alpha, forOwner.Run.ID, typ, args); err == nil {
				t.Errorf("%s in the owner's run was taken", typ)
			}
		}
		w.finish(ownComp, forOwner, "")

		// Run for Mia, a member.
		w.do(mia, "message.create", M{"task": key, "body": "@alpha your turn"})
		forMia := w.claim(w.computer(mia, "SVA"))
		if _, err := w.asRun(alpha, forMia.Run.ID, "message.delete", M{"id": ownersWords}); err == nil {
			t.Errorf("Mia's run deleted the owner's comment")
		}
	})
}

// TestOnlyThePresentClaimsTokenActs: a request made with the token of a
// claim that lapsed, when another claim took the run since, is refused,
// though the run is under way again; the present claim's token acts.
func TestOnlyThePresentClaimsTokenActs(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		first := w.claim(comp)
		old := w.tokenOf(first.Run.ID)
		k.pass(46 * time.Second)
		if err := w.e.ExpireRuns(w.ctx()); err != nil {
			t.Fatal(err)
		}
		w.online(comp)
		second := w.claim(comp)
		if _, err := w.asRunToken(alpha, second.Run.ID, old, "message.create", M{"task": key, "body": "late"}); err == nil {
			t.Fatalf("the lapsed claim's token acted under the next claim")
		}
		if _, err := w.asRun(alpha, second.Run.ID, "message.create", M{"task": key, "body": "on time"}); err != nil {
			t.Fatal(err)
		}
	})
}

// TestARunStaysInItsPersonsProjects: a run for Mia, who may read SVA alone,
// moves no task of OPS into SVA, sends no one a note about a task of OPS,
// and marks in the agent's inbox only the items asked by Mia herself: an
// item another person asked stays as it was.
func TestARunStaysInItsPersonsProjects(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		alpha := w.agent("alpha")
		w.agent("beta")
		mia := w.person("mia")
		w.do(w.owner.ID, "member.update", M{"id": "@mia", "scope": M{"projects": []string{"SVA"}}})
		ops := w.do(w.owner.ID, "task.create", M{"project": "OPS", "title": "Rotate the keys", "assignee": "@alpha"}).Key
		key := w.do(mia, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(w.computer(mia, "SVA"))

		if _, err := w.asRun(alpha, c.Run.ID, "task.move", M{"id": ops, "project": "SVA"}); err == nil {
			t.Errorf("Mia's run moved a task of OPS into SVA")
		}
		if _, err := w.asRun(alpha, c.Run.ID, "notify", M{"user": "@beta", "task": ops, "message": "look at this"}); err == nil {
			t.Errorf("Mia's run sent a note about a task of OPS")
		}
		if _, err := w.asRun(alpha, c.Run.ID, "notification.read", M{"all": true, "archive": true}); err != nil {
			t.Fatal(err)
		}
		var items []core.Notification
		if err := w.db().List(w.ctx(), &items, store.Where(store.Eq("user_id", alpha))); err != nil {
			t.Fatal(err)
		}
		for _, n := range items {
			mine := n.AskedBy == mia && n.ThreadID == w.task(key).ThreadID
			if archived := n.ArchivedAt != 0; archived != mine {
				t.Errorf("archive all in Mia's run: item %s of %s on %s archived %v", n.Type, n.AskedBy, n.ThreadID, archived)
			}
		}
	})
}
