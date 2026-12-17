package engine_test

import (
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// chat makes a chat of whom's with agent on SVA, returning its key.
func (w *world) chat(whom, agent, message string) string {
	w.t.Helper()
	return w.do(whom, "chat.create", M{"project": "SVA", "agent": agent, "message": message}).Key
}

// TestAChatIsMadeWithItsFirstMessage: chat.create makes the chat, given to
// its agent with no item of that, its title the message's first line, and
// the message its first comment, which wakes the agent for the person.
func TestAChatIsMadeWithItsFirstMessage(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		alpha := w.agent("alpha")
		w.do(mia, "task.create", M{"project": "SVA", "title": "A task"})
		long := strings.Repeat("dark mode ", 12)
		key := w.chat(mia, "@alpha", "\n  "+long+"\nand split it up")
		chat := w.task(key)
		if !chat.IsChat() || chat.AssigneeID != alpha || chat.AskedBy != mia || chat.CreatedBy != mia || key != "SVA-2" {
			t.Fatalf("the chat: %+v", chat)
		}
		if n := len([]rune(chat.Title)); n != core.ChatTitleMax || !strings.HasPrefix(chat.Title, "dark mode dark") || !strings.HasSuffix(chat.Title, "…") {
			t.Fatalf("its title, %d long: %q", n, chat.Title)
		}
		comments := w.commentsOn(key)
		if len(comments) != 1 || comments[0].AuthorID != mia || !strings.Contains(comments[0].Body, "and split it up") {
			t.Fatalf("its first message: %+v", comments)
		}
		var types []string
		for _, n := range w.inbox(alpha) {
			types = append(types, n.Type)
		}
		if strings.Join(types, ",") != core.NoteComment {
			t.Fatalf("the agent's items: %v, want the message alone", types)
		}
		if run := w.openRun(alpha); run.TaskID != chat.ID || run.AskedBy != mia || run.State != core.RunRequested {
			t.Fatalf("the agent's run: %+v", run)
		}
		// A title given is kept, and its row tells it is a chat.
		res := w.do(mia, "chat.create", M{"project": "SVA", "agent": alpha, "message": "hello", "title": "Plans"})
		if c := w.task(res.Key); c.Title != "Plans" || c.Kind != core.TaskChat {
			t.Fatalf("a chat with a title: %+v", c)
		}
		var evs []core.Event
		if err := w.db().List(w.ctx(), &evs, store.Where(store.Eq("entity_id", chat.ID))); err != nil {
			t.Fatal(err)
		}
		if len(evs) == 0 || evs[0].Type != "chat.created" || evs[0].EntityType != "chat" {
			t.Fatalf("its events: %+v", evs)
		}
	})
}

// TestAChatIsRefusedWhatATaskTakes: on a chat only its title, archiving,
// the trash, comments, decisions, files and links change; every other
// change of a task is refused as one of a chat, and nothing makes a chat a
// task's parent or relative. Agents make no chats, and archive or delete
// none; a chat needs an agent of the project with a program.
func TestAChatIsRefusedWhatATaskTakes(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		opsID := w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Ops"}).Ref
		mia := w.person("mia")
		alpha := w.agent("alpha")
		w.do(mia, "task.create", M{"project": "SVA", "title": "A task"})
		key := w.chat(mia, alpha, "Plan the boss fight")
		chatRefused := func(typ string, args M) {
			t.Helper()
			e := w.refused(engine.CodeConflict, mia, typ, args)
			if e.Reason != engine.ReasonChat || !strings.Contains(e.Message, "is a chat") {
				t.Errorf("%s %v: %+v", typ, args, e)
			}
		}
		for field, v := range map[string]any{"status": "done", "assignee": "me", "waiting_on": "me", "priority": 1, "description": "x",
			"parent": "SVA-1", "labels": []string{}, "due_on": "2027-01-01", "estimate": 1, "rank": "a", "epic": "none", "cycle": "none"} {
			chatRefused("task.update", M{"id": key, field: v})
		}
		chatRefused("task.move", M{"id": key, "project": "OPS"})
		chatRefused("task.take", M{"id": key})
		chatRefused("relation.add", M{"task": "SVA-1", "type": "blocks", "other": key})
		chatRefused("relation.add", M{"task": key, "type": "relates", "other": "SVA-1"})
		chatRefused("task.create", M{"project": "SVA", "title": "Sub", "parent": key})
		chatRefused("task.update", M{"id": "SVA-1", "parent": key})
		chatRefused("comment.create", M{"task": key, "body": "over to you", "waiting_on": "@alpha"})

		// What a chat takes.
		w.do(mia, "task.update", M{"id": key, "title": "The boss fight"})
		w.do(mia, "comment.create", M{"task": key, "body": "and the arena"})
		w.do(mia, "link.set", M{"task": key, "kind": "url", "url": "https://example.com/plan"})
		w.do(mia, "task.update", M{"id": key, "archived": true})
		w.do(mia, "task.update", M{"id": key, "archived": false})
		w.do(mia, "task.delete", M{"id": key})
		w.do(mia, "task.restore", M{"id": key})
		if c := w.task(key); c.Title != "The boss fight" || c.ArchivedAt != 0 || c.DeletedAt != 0 {
			t.Fatalf("the chat after what it takes: %+v", c)
		}

		// Agents make none, and do not archive or delete one.
		w.refused(engine.CodeForbidden, alpha, "chat.create", M{"project": "SVA", "agent": alpha, "message": "hi"})
		// Its run was stopped with the chat in the trash: a new message asks again.
		w.do(mia, "comment.create", M{"task": key, "body": "still there?"})
		claim := w.claim(w.computer(mia, "SVA"))
		if _, err := w.asRun(alpha, claim.Run.ID, "chat.create", M{"project": "SVA", "agent": alpha, "message": "hi"}); err == nil {
			t.Error("a run made a chat")
		}
		if _, err := w.asRun(alpha, claim.Run.ID, "task.update", M{"id": key, "archived": true}); err == nil {
			t.Error("a run archived its chat")
		}
		if _, err := w.asRun(alpha, claim.Run.ID, "task.delete", M{"id": key}); err == nil {
			t.Error("a run deleted its chat")
		}

		// The agent: one of the project's, with a program.
		ops := w.agent("ops")
		w.do(w.owner.ID, "agent.update", M{"id": ops, "scope": M{"projects": []string{opsID}}})
		w.refused(engine.CodeInvalid, mia, "chat.create", M{"project": "SVA", "agent": ops, "message": "hi"})
		idle := w.agent("idle")
		// An agent made before agents had programs.
		if _, err := w.db().Update(w.ctx(), "members", map[string]any{"program": ""}, store.Eq("user_id", idle)); err != nil {
			t.Fatal(err)
		}
		w.refused(engine.CodeInvalid, mia, "chat.create", M{"project": "SVA", "agent": idle, "message": "hi"})
		w.refused(engine.CodeInvalid, mia, "chat.create", M{"project": "SVA", "agent": mia, "message": "hi"})
		w.refused(engine.CodeInvalid, mia, "chat.create", M{"project": "SVA", "agent": alpha, "message": "  "})
	})
}
