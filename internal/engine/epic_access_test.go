package engine_test

import (
	"context"
	"slices"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAnEpicIsKeptToItsProject: what is in an epic is of the epic's
// project, and what an actor may not read is not there for it.
func TestAnEpicIsKeptToItsProject(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		ctx := context.Background()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		combat := w.do(w.owner.ID, "epic.create", M{"project": "SVA", "name": "Combat"}).Ref
		w.do(w.owner.ID, "epic.create", M{"project": "SVA", "name": "Plan"})
		opsPlan := w.do(w.owner.ID, "epic.create", M{"project": "OPS", "name": "Plan"}).Ref
		beta := w.do(w.owner.ID, "milestone.create", M{"epic": combat, "name": "Beta"}).Ref
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Sword"})
		w.do(w.owner.ID, "task.create", M{"project": "OPS", "title": "Rotate keys"})
		ops := w.do(w.owner.ID, "agent.create", M{"program": "claude", "name": "Ops", "handle": "ops", "scope": M{"projects": []string{"OPS"}}}).Ref

		t.Run("a milestone of another project's epic is not a task's", func(t *testing.T) {
			w.refused(engine.CodeInvalid, w.owner.ID, "task.create", M{"project": "OPS", "title": "Sneak in", "milestone": beta})
			w.refused(engine.CodeInvalid, w.owner.ID, "task.update", M{"id": "OPS-1", "milestone": beta})
			if got := w.task("OPS-1"); got.EpicID != "" || got.MilestoneID != "" {
				t.Errorf("the OPS task is in epic %q, milestone %q", got.EpicID, got.MilestoneID)
			}
		})

		t.Run("a link's id names the link of that task or epic and kind alone", func(t *testing.T) {
			link := w.do(w.owner.ID, "link.set", M{"task": "SVA-1", "kind": "url", "url": "https://example.com/a", "title": "A"}).Ref
			w.refused(engine.CodeConflict, w.owner.ID, "link.set", M{"id": link, "epic": opsPlan, "kind": "url", "url": "https://example.com/b", "title": "Taken"})
			w.refused(engine.CodeConflict, w.owner.ID, "link.set", M{"id": link, "task": "OPS-1", "kind": "url", "url": "https://example.com/b", "title": "Taken"})
			var l core.TaskLink
			if err := w.db().Get(ctx, &l, store.Eq("id", link)); err != nil {
				t.Fatal(err)
			}
			if l.Title != "A" || l.URL != "https://example.com/a" {
				t.Errorf("the link was changed through another parent: %+v", l)
			}
		})

		t.Run("an epic of a project the actor may not read is neither found, counted nor suggested", func(t *testing.T) {
			refusal := w.refused(engine.CodeNotFound, ops, "comment.create", M{"epic": "Combat", "body": "Hello"})
			if slices.Contains(refusal.Allowed, "Combat") || refusal.Nearest == "Combat" {
				t.Errorf("the refusal names the hidden epic: %+v", refusal)
			}
			w.refused(engine.CodeNotFound, ops, "link.set", M{"epic": combat, "kind": "url", "url": "https://example.com"})
			// Two epics are called Plan; the one the agent may read is the one it means.
			cm := w.do(ops, "comment.create", M{"epic": "Plan", "body": "Keys rotate monthly."}).Ref
			if got := w.comment(cm); got.ThreadID != w.threadOf(opsPlan) {
				t.Errorf("the comment went to thread %s, want OPS's Plan's", got.ThreadID)
			}
			w.refused(engine.CodeInvalid, w.owner.ID, "comment.create", M{"epic": "Plan", "body": "Which?"})
		})
	})
}

// TestASuspendedMemberIsToldNothing: a member suspended is not told of what
// they follow.
func TestASuspendedMemberIsToldNothing(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		ann := w.person("ann")
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		epic := w.do(w.owner.ID, "epic.create", M{"project": "SVA", "name": "Combat"}).Ref
		w.do(ann, "watch.set", M{"type": "epic", "subject": epic})
		w.do(w.owner.ID, "member.update", M{"id": ann, "suspended": true})
		w.do(w.owner.ID, "comment.create", M{"epic": epic, "body": "@ann the plan changed"})
		w.do(w.owner.ID, "epic.update", M{"id": epic, "state": "active"})
		if news := w.epicNews(ann, epic); len(news) != 0 {
			t.Errorf("the suspended member was told %+v", news)
		}
	})
}
