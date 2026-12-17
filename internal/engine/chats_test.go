package engine_test

import (
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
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

// TestAChatWorksInTheMainCheckout: on a folder of worktrees a chat's run
// works in the folder itself (place main: no branch, no worktree, no
// siblings), holding the folder's own lock: a task's run goes on in its
// worktree beside it, another chat's waits for it (folder_busy), and
// nothing else does. The session is made in main and resumed there; on a
// folder in place a chat's run works in place, as every run there does.
// A chat is no task's sibling.
func TestAChatWorksInTheMainCheckout(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		alpha := w.agent("alpha")
		beta := w.agent("beta")
		w.do(mia, "task.create", M{"project": "SVA", "title": "Port a level"})
		r := w.computer(mia, "SVA")
		w.set(r, map[string]any{"parallel": 4})
		w.worktrees(r, "SVA")

		first := w.chat(mia, alpha, "Plan the boss fight")
		session := id.New()
		c := w.claim(r)
		if c.Task.Key != first || c.Place.Mode != core.PlaceMain || c.Place.Branch != "" || c.Place.Base != "" || len(c.Place.Siblings) != 0 {
			t.Fatalf("a chat's claim on a worktree folder: %s, place %+v", seen(c), c.Place)
		}
		if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(r, c), session, false, &engine.AcceptPlace{Mode: core.FolderWorktree, Branch: "quadit/x", Path: "~/w"}); err == nil {
			t.Fatal("a chat's run accepted in a worktree")
		}
		if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(r, c), session, false, &engine.AcceptPlace{Mode: core.PlaceMain, Path: "~/w"}); err == nil {
			t.Fatal("a main place accepted with a path")
		}
		if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(r, c), session, false, &engine.AcceptPlace{Mode: core.PlaceMain}); err != nil {
			t.Fatal(err)
		}
		if run := w.run(c.Run.ID); core.ModeOf(run.Place) != core.PlaceMain || run.Place.Branch != "" {
			t.Fatalf("the run's place: %+v", run.Place)
		}
		if trees := w.worktreesOf(first); len(trees) != 0 {
			t.Fatalf("a chat's run made worktrees: %+v", trees)
		}

		// Beside it: a task's run in its worktree; not another chat's run.
		w.do(mia, "task.update", M{"id": "SVA-1", "assignee": beta})
		second := w.chat(mia, beta, "And the arena?")
		task := w.claim(r)
		if task.Task.Key != "SVA-1" || task.Place.Mode != core.FolderWorktree {
			t.Fatalf("beside a chat's run: %s, %+v", seen(task), task.Place)
		}
		// The task's siblings name no chat.
		for _, s := range task.Place.Siblings {
			if s.Key == first || s.Key == second {
				t.Fatalf("a chat is a sibling: %+v", task.Place.Siblings)
			}
		}
		w.noClaim(r)
		var waiting core.Run
		for _, run := range w.runsOf(beta) {
			if run.State == core.RunRequested {
				waiting = run
			}
		}
		waits, err := engine.RunsWaitFor(w.ctx(), w.db(), []core.Run{waiting}, w.e.Now())
		if err != nil {
			t.Fatal(err)
		}
		if len(waits) != 1 {
			t.Fatalf("why the second chat waits: %+v", waits)
		}
		for _, why := range waits {
			if why.Reason != core.WaitsFolderBusy {
				t.Fatalf("the second chat waits for %+v, want folder_busy", why)
			}
		}
		// The first chat's run ends: the second's takes the folder.
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(r, c), engine.RunEnd{State: core.RunDone, Final: "Two phases."}); err != nil {
			t.Fatal(err)
		}
		next := w.claim(r)
		if next.Task.Key != second || next.Place.Mode != core.PlaceMain || next.Conversation.Resume {
			t.Fatalf("after the first chat's run: %s, %+v", seen(next), next.Place)
		}
		w.finish(r, next, "The arena is round.")

		// The first chat's next run resumes its session, made in main.
		w.do(mia, "comment.create", M{"task": first, "body": "Three phases?"})
		again := w.claim(r)
		if again.Task.Key != first || !again.Conversation.Resume || again.Conversation.NativeSession != session {
			t.Fatalf("the chat's next run: %s, resume %+v", seen(again), again.Conversation)
		}
		w.finish(r, again, "Three.")

		// A folder in place: a chat's run works in place.
		r2 := w.computer(mia, "SVA")
		w.set(r, map[string]any{"paused": true})
		w.do(mia, "comment.create", M{"task": first, "body": "On the other computer?"})
		inPlace := w.claim(r2)
		if inPlace.Place.Mode != core.FolderInPlace || inPlace.Conversation.Resume {
			t.Fatalf("on a folder in place: %+v, resume %v", inPlace.Place, inPlace.Conversation.Resume)
		}
	})
}
