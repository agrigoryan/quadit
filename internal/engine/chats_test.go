package engine_test

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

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

// TestAChatIsMadeWithItsFirstMessage: chat.create makes the chat, its
// agent's for good, numbered C-1 on (no task's number), with no item of
// that, its title the message's first line, and the message the first in
// its thread, which wakes the agent for the person.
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
		chat := w.chatRow(key)
		if chat.AgentID != alpha || chat.CreatedBy != mia || key != "C-1" || chat.Number != 1 || chat.ThreadID == "" || string(chat.ThreadID) == string(chat.ID) {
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
		if run := w.openRun(alpha); run.ThreadID != chat.ThreadID || run.AskedBy != mia || run.State != core.RunRequested {
			t.Fatalf("the agent's run: %+v", run)
		}
		// A title given is kept; the next chat is C-2, and the next task SVA-2.
		res := w.do(mia, "chat.create", M{"project": "SVA", "agent": alpha, "message": "hello", "title": "Plans"})
		if c := w.chatRow(res.Key); c.Title != "Plans" || res.Key != "C-2" {
			t.Fatalf("a chat with a title: %+v", c)
		}
		if next := w.do(mia, "task.create", M{"project": "SVA", "title": "Another"}); next.Key != "SVA-2" {
			t.Fatalf("the task after two chats: %s", next.Key)
		}
		// Its key is read in any case.
		if c := w.chatRow("c-2"); c.Title != "Plans" {
			t.Fatalf("a chat with a title: %+v", c)
		}
		var evs []core.Event
		if err := w.db().List(w.ctx(), &evs, store.Where(store.Eq("entity_id", string(chat.ID)))); err != nil {
			t.Fatal(err)
		}
		if len(evs) == 0 || evs[0].Type != "chat.created" || evs[0].EntityType != "chat" {
			t.Fatalf("its events: %+v", evs)
		}
	})
}

// TestAChatIsRefusedWhatATaskTakes: a chat is no task: its key sent where
// a task is asked for is refused as a chat's, naming the argument it goes
// in, and nothing makes a chat a task's parent or relative, nor links it.
// Its title, archiving and the trash change by chat.update, chat.delete
// and chat.restore; messages, decisions and files go in it as chat.
// Agents make no chats, and archive or delete none; a chat needs an agent
// of the project with a program.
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
			e := w.refused(engine.CodeInvalid, mia, typ, args)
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
		chatRefused("message.create", M{"task": key, "body": "over to you"})
		chatRefused("link.set", M{"task": key, "kind": "url", "url": "https://example.com/plan"})
		chatRefused("task.delete", M{"id": key})
		w.refused(engine.CodeInvalid, mia, "message.create", M{"chat": key, "body": "over to you", "waiting_on": "@alpha"})

		// What a chat takes.
		w.do(mia, "chat.update", M{"id": key, "title": "The boss fight"})
		w.do(mia, "message.create", M{"chat": key, "body": "and the arena"})
		w.do(mia, "decision.open", M{"chat": key, "question": "Round arena?", "options": []M{{"label": "Yes"}, {"label": "No"}}})
		w.do(mia, "chat.update", M{"id": key, "archived": true})
		w.do(mia, "chat.update", M{"id": key, "archived": false})
		w.do(mia, "chat.delete", M{"id": key})
		w.do(mia, "chat.restore", M{"id": key})
		if c := w.chatRow(key); c.Title != "The boss fight" || c.ArchivedAt != 0 || c.DeletedAt != 0 {
			t.Fatalf("the chat after what it takes: %+v", c)
		}

		// Agents make none, and do not archive or delete one.
		w.refused(engine.CodeForbidden, alpha, "chat.create", M{"project": "SVA", "agent": alpha, "message": "hi"})
		// Its run was stopped with the chat in the trash: a new message asks again.
		w.do(mia, "message.create", M{"chat": key, "body": "still there?"})
		claim := w.claim(w.computer(mia, "SVA"))
		if _, err := w.asRun(alpha, claim.Run.ID, "chat.create", M{"project": "SVA", "agent": alpha, "message": "hi"}); err == nil {
			t.Error("a run made a chat")
		}
		if _, err := w.asRun(alpha, claim.Run.ID, "chat.update", M{"id": key, "archived": true}); err == nil {
			t.Error("a run archived its chat")
		}
		if _, err := w.asRun(alpha, claim.Run.ID, "chat.delete", M{"id": key}); err == nil {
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
		if c.Owner().Key != first || c.Place.Mode != core.PlaceMain || c.Place.Branch != "" || c.Place.Base != "" || len(c.Place.Siblings) != 0 {
			t.Fatalf("a chat's claim on a worktree folder: %s, place %+v", seen(c), c.Place)
		}
		if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(r, c), session, false, &engine.AcceptPlace{Mode: core.FolderWorktree, Branch: "quadit/x", Path: "~/w"}); err == nil {
			t.Fatal("a chat's run accepted in a worktree")
		}
		if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(r, c), session, false, &engine.AcceptPlace{Mode: core.PlaceMain, Path: "~/w"}); err == nil {
			t.Fatal("a main place accepted with a path")
		}
		if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(r, c), session, false, nil); err == nil {
			t.Fatal("a run claimed in main accepted with no place")
		}
		if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(r, c), session, false, &engine.AcceptPlace{Mode: core.PlaceMain}); err != nil {
			t.Fatal(err)
		}
		if run := w.run(c.Run.ID); core.ModeOf(run.Place) != core.PlaceMain || run.Place.Branch != "" {
			t.Fatalf("the run's place: %+v", run.Place)
		}
		if trees := w.rows("worktrees"); trees != 0 {
			t.Fatalf("a chat's run made %d worktrees", trees)
		}

		// Beside it: a task's run in its worktree; not another chat's run.
		w.do(mia, "task.update", M{"id": "SVA-1", "assignee": beta})
		second := w.chat(mia, beta, "And the arena?")
		task := w.claim(r)
		if task.Owner().Key != "SVA-1" || task.Place.Mode != core.FolderWorktree {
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
		if next.Owner().Key != second || next.Place.Mode != core.PlaceMain || next.Session.Resume {
			t.Fatalf("after the first chat's run: %s, %+v", seen(next), next.Place)
		}
		w.finish(r, next, "The arena is round.")

		// The first chat's next run resumes its session, made in main.
		w.do(mia, "message.create", M{"chat": first, "body": "Three phases?"})
		again := w.claim(r)
		if again.Owner().Key != first || !again.Session.Resume || again.Session.NativeSession != session {
			t.Fatalf("the chat's next run: %s, resume %+v", seen(again), again.Session)
		}
		w.finish(r, again, "Three.")

		// A folder in place: a chat's run works in place.
		r2 := w.computer(mia, "SVA")
		w.set(r, map[string]any{"paused": true})
		w.do(mia, "message.create", M{"chat": first, "body": "On the other computer?"})
		inPlace := w.claim(r2)
		if inPlace.Place.Mode != core.FolderInPlace || inPlace.Session.Resume {
			t.Fatalf("on a folder in place: %+v, resume %v", inPlace.Place, inPlace.Session.Resume)
		}
	})
}

// handoffsOf is the hand-off rows of the chat with key, by the key of
// the task handed off: how.
func (w *world) handoffsOf(chat string) map[string]string {
	w.t.Helper()
	var rows []core.Handoff
	if err := w.db().List(w.ctx(), &rows, store.Where(store.Eq("thread_id", w.chatRow(chat).ThreadID))); err != nil {
		w.t.Fatal(err)
	}
	out := map[string]string{}
	for _, h := range rows {
		var t core.Task
		if err := w.db().Get(w.ctx(), &t, store.Eq("id", h.TaskID)); err != nil {
			w.t.Fatal(err)
		}
		out[t.Key] = h.How
	}
	return out
}

// TestAChatsRunHandsOffWhatItMakesAndAssigns: a task a chat's run makes,
// or assigns to someone, is handed off by the chat, once; a task made by
// a run of a handed-off task is the chat's too, one level down: what a
// grandchild's run makes is no chat's. What a person does, or a run of a
// task no chat handed off, hands nothing off.
func TestAChatsRunHandsOffWhatItMakesAndAssigns(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		alpha := w.agent("alpha")
		beta := w.agent("beta")
		gamma := w.agent("gamma")
		w.do(mia, "task.create", M{"project": "SVA", "title": "Port a level"}) // SVA-1
		w.do(mia, "task.create", M{"project": "SVA", "title": "Draw a boss"})  // SVA-2
		r := w.computer(mia, "SVA")
		w.set(r, map[string]any{"parallel": 8})

		chat := w.chat(mia, alpha, "Plan the boss fight") // C-1
		c := w.claim(r)
		made, err := w.asRun(alpha, c.Run.ID, "task.create", M{"project": "SVA", "title": "The arena", "assignee": "@beta"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.asRun(alpha, c.Run.ID, "task.update", M{"id": "SVA-1", "assignee": "@mia"}); err != nil {
			t.Fatal(err)
		}
		// Assigned again: the first row stands.
		if _, err := w.asRun(alpha, c.Run.ID, "task.update", M{"id": made.Key, "assignee": "@gamma"}); err != nil {
			t.Fatal(err)
		}
		// A person's assignment hands nothing off.
		w.do(mia, "task.update", M{"id": "SVA-2", "assignee": "@beta"})
		want := map[string]string{made.Key: core.HandoffCreated, "SVA-1": core.HandoffAssigned}
		if got := w.handoffsOf(chat); !maps.Equal(got, want) {
			t.Fatalf("handed off by the chat's run: %v, want %v", got, want)
		}
		w.finish(r, c, "The arena is gamma's.")

		// The arena's run (gamma's) makes a task: the chat's, one level down.
		child := w.claim(r)
		for child.Owner().Key != made.Key {
			w.finish(r, child, "Done.")
			child = w.claim(r)
		}
		grand, err := w.asRun(gamma, child.Run.ID, "task.create", M{"project": "SVA", "title": "The arena's lights", "assignee": "@beta"})
		if err != nil {
			t.Fatal(err)
		}
		w.finish(r, child, "Lights asked of beta.")
		want[grand.Key] = core.HandoffCreated
		// The lights' run makes one more: no chat's.
		for {
			next := w.claim(r)
			if next.Owner().Key != grand.Key {
				w.finish(r, next, "Done.")
				continue
			}
			if _, err := w.asRun(beta, next.Run.ID, "task.create", M{"project": "SVA", "title": "A bulb"}); err != nil {
				t.Fatal(err)
			}
			w.finish(r, next, "A bulb.")
			break
		}
		if got := w.handoffsOf(chat); !maps.Equal(got, want) {
			t.Fatalf("one level down: %v, want %v", got, want)
		}
	})
}

// TestARunMakesAtMostTenTasks: a run, a task's as a chat's, makes ten
// tasks; the eleventh is refused, and the agent asks its person first.
func TestARunMakesAtMostTenTasks(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		alpha := w.agent("alpha")
		w.do(mia, "task.create", M{"project": "SVA", "title": "Split the level up", "assignee": "@alpha"})
		c := w.claim(w.computer(mia, "SVA"))
		for i := range core.RunTasksMost {
			if _, err := w.asRun(alpha, c.Run.ID, "task.create", M{"project": "SVA", "title": "Part " + strconv.Itoa(i+1)}); err != nil {
				t.Fatal(err)
			}
		}
		_, err := w.asRun(alpha, c.Run.ID, "task.create", M{"project": "SVA", "title": "One more"})
		if err == nil || !strings.Contains(err.Error(), "ask the person before making more") {
			t.Fatalf("the eleventh task: %v", err)
		}
		// Outside the run, the agent is not counted.
		w.do(alpha, "task.create", M{"project": "SVA", "title": "Outside any run"})
	})
}

// TestATaskMadeBlockedWaitsForItsBlocker: task.create with blocked_by
// relates the tasks in the same change, before anyone is told: the
// dependent's run is requested, waits blocked (open) with a computer free,
// and is claimed once the blocker is closed. A blocker that cannot be
// related refuses the task, said of blocked_by.
func TestATaskMadeBlockedWaitsForItsBlocker(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		w.agent("alpha")
		beta := w.agent("beta")
		r := w.computer(mia, "SVA")
		w.set(r, map[string]any{"parallel": 8})
		w.do(mia, "task.create", M{"project": "SVA", "title": "The arena"}) // SVA-1, nobody's
		dep := w.do(mia, "task.create", M{"project": "SVA", "title": "Light the arena", "assignee": "@beta", "blocked_by": []string{"SVA-1"}, "message": "Warm light."})
		var rel []core.Relation
		if err := w.db().List(w.ctx(), &rel, store.Where(store.Eq("task_id", w.task("SVA-1").ID))); err != nil {
			t.Fatal(err)
		}
		if len(rel) != 1 || rel[0].Type != core.RelBlocks || rel[0].RelatedTaskID != w.task(dep.Key).ID {
			t.Fatalf("the relation made with the task: %+v", rel)
		}
		run := w.openRun(beta)
		waits, err := engine.RunsWaitFor(w.ctx(), w.db(), []core.Run{run}, w.e.Now())
		if err != nil || run.State != core.RunRequested || waits[run.ID].Reason != core.WaitsBlocked || waits[run.ID].Cause != core.BlockedOpen {
			t.Fatalf("the dependent's run: %s, waits %+v, %v", run.State, waits, err)
		}
		w.noClaim(r)
		w.do(mia, "task.update", M{"id": "SVA-1", "status": "Done"})
		if c := w.claim(r); c.Owner().Key != dep.Key {
			t.Fatalf("after its blocker closed: %s", seen(c))
		}

		// Refused whole: an unknown task, a chat.
		chat := w.chat(mia, "@alpha", "Plan it")
		for _, blocker := range []string{"SVA-99", chat} {
			_, err := w.try(mia, "task.create", M{"project": "SVA", "title": "Blocked by " + blocker, "blocked_by": []string{blocker}})
			var e *engine.Error
			if !errors.As(err, &e) || e.Field != "blocked_by" {
				t.Fatalf("blocked by %s: %v", blocker, err)
			}
		}
	})
}

// TestAnAgentAssigningItselfStartsWork: inside a run, an agent that
// assigns itself another task than the run's starts a run of its own on
// it, for the run's person, agent-caused: the caps hold (a capped one
// starts nothing and its item is kept). On the run's own task, and
// outside any run, nothing starts.
func TestAnAgentAssigningItselfStartsWork(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		builder := w.agent("builder")
		r := w.computer(mia, "SVA")
		w.set(r, map[string]any{"parallel": 8})
		w.do(mia, "task.create", M{"project": "SVA", "title": "Port a level"}) // SVA-1

		chat := w.chat(mia, "@builder", "Split the boss fight")
		c := w.claim(r)
		made, err := w.asRun(builder, c.Run.ID, "task.create", M{"project": "SVA", "title": "The arena", "assignee": "@builder"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.asRun(builder, c.Run.ID, "task.update", M{"id": "SVA-1", "assignee": "@builder"}); err != nil {
			t.Fatal(err)
		}
		requested := map[string]core.Run{}
		for _, run := range w.runsOf(builder) {
			if run.State == core.RunRequested {
				requested[w.workOn(run.ThreadID).Key] = run
			}
		}
		for _, key := range []string{made.Key, "SVA-1"} {
			if run, ok := requested[key]; !ok || run.AskedBy != mia || !run.ByAgent {
				t.Fatalf("assigned itself %s in a chat's run: %+v", key, requested)
			}
		}
		w.finish(r, c, "Both mine.")

		// On the run's own task: nothing more.
		own := w.claim(r)
		for own.Owner().Key != "SVA-1" {
			w.finish(r, own, "Done.")
			own = w.claim(r)
		}
		if _, err := w.asRun(builder, own.Run.ID, "task.update", M{"id": "SVA-1", "assignee": nil}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.asRun(builder, own.Run.ID, "task.update", M{"id": "SVA-1", "assignee": "@builder"}); err != nil {
			t.Fatal(err)
		}
		w.finish(r, own, "Still mine.")
		for _, run := range w.runsOf(builder) {
			if run.ThreadID == w.task(own.Owner().ID).ThreadID && run.ID != own.Run.ID {
				t.Fatalf("a run on its own task: %+v", run)
			}
		}

		// Outside any run: nothing.
		w.do(mia, "task.create", M{"project": "SVA", "title": "Sound"})
		before := len(w.runsOf(builder))
		w.do(builder, "task.update", M{"id": "SVA-" + strconv.Itoa(w.task(made.Key).Number+1), "assignee": "@builder"})
		if after := len(w.runsOf(builder)); after != before {
			t.Fatalf("assigned itself outside a run: %d runs, then %d", before, after)
		}

		// The caps reached: no run starts, the item is kept.
		w.do(mia, "message.create", M{"chat": chat, "body": "One more?"})
		again := w.claim(r)
		for again.Owner().Key != chat {
			w.finish(r, again, "Done.")
			again = w.claim(r)
		}
		w.ownRunsOf(builder, "SVA-1", 12, 1)
		capped, err := w.asRun(builder, again.Run.ID, "task.create", M{"project": "SVA", "title": "Music", "assignee": "@builder"})
		if err != nil {
			t.Fatal(err)
		}
		music := w.task(capped.Key)
		cappedRuns := 0
		for _, run := range w.runsOf(builder) {
			if run.ThreadID != music.ThreadID {
				continue
			}
			if run.State != core.RunNotStarted || run.Reason != core.RunCapped {
				t.Fatalf("past the caps: %+v", run)
			}
			cappedRuns++
		}
		if cappedRuns != 1 {
			t.Fatalf("past the caps: %d not_started run_cap runs, want 1", cappedRuns)
		}
		kept := false
		for _, n := range w.inbox(builder) {
			kept = kept || n.ThreadID == music.ThreadID && n.Type == core.NoteAssigned && n.AskedBy == mia
		}
		if !kept {
			t.Fatal("the capped assignment's item is gone")
		}
	})
}

// outcomeWorld is a chat of mia's with @alpha (C-1) that handed off SVA-1
// (to @beta, the arena) and SVA-2 (to mia, the lights), its first run ended;
// r serves SVA with room for every run.
type outcomeWorld struct {
	*world
	mia, alpha, beta string
	chat             string
	r                core.Runner
}

func newOutcomeWorld(t *testing.T, st store.Store) *outcomeWorld {
	w := newWorld(t, st)
	w.withClock()
	w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	o := &outcomeWorld{world: w, mia: w.person("mia"), alpha: w.agent("alpha"), beta: w.agent("beta")}
	o.r = w.computer(o.mia, "SVA")
	w.set(o.r, map[string]any{"parallel": 8})
	o.chat = w.chat(o.mia, "@alpha", "Plan the boss fight") // C-1
	c := w.claim(o.r)
	for _, a := range []M{{"title": "The arena", "assignee": "@beta"}, {"title": "The lights", "assignee": "@mia"}} {
		a["project"] = "SVA"
		if _, err := w.asRun(o.alpha, c.Run.ID, "task.create", a); err != nil {
			t.Fatal(err)
		}
	}
	w.finish(o.r, c, "The arena is beta's, the lights yours.")
	return o
}

// told is the outcome items in alpha's inbox on the chat, oldest first.
func (o *outcomeWorld) told() []core.Notification {
	var out []core.Notification
	for _, n := range o.inbox(o.alpha) {
		if n.Type == core.NoteHandoff {
			out = append(out, n)
		}
	}
	slices.SortFunc(out, func(a, b core.Notification) int { return int(a.Seq - b.Seq) })
	return out
}

// claimOf claims runs on r, finishing those of other tasks, until one of
// the task with key.
func (o *outcomeWorld) claimOf(key string) *engine.Claim {
	o.t.Helper()
	for {
		c := o.claim(o.r)
		if c.Owner().Key == key {
			return c
		}
		o.finish(o.r, c, "Done.")
	}
}

// TestAChatIsToldHowItsTasksTurnOut: a task the chat handed off closed,
// waiting on a person or asking one a decision, and two runs on it in a
// row not done: each told once, as facts, an activity line on the chat
// and an item to its agent for the chat's person, whose run is an
// agent's asking; the claim hands the facts with handles. Reopened and
// closed again, it is told again. Closed by a run of the chat itself, it
// is not told.
func TestAChatIsToldHowItsTasksTurnOut(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world

		// The arena, closed by beta's run.
		c := o.claimOf("SVA-1")
		if _, err := w.asRun(o.beta, c.Run.ID, "task.update", M{"id": "SVA-1", "status": "Done"}); err != nil {
			t.Fatal(err)
		}
		w.finish(o.r, c, "Built.")
		told := o.told()
		if len(told) != 1 || told[0].ThreadID != w.chatRow(o.chat).ThreadID || told[0].AskedBy != o.mia {
			t.Fatalf("closed: %+v", told)
		}
		var outcomeRun core.Run
		for _, run := range w.runsOf(o.alpha) {
			if run.CauseType == core.NoteHandoff {
				outcomeRun = run
			}
		}
		if outcomeRun.State != core.RunRequested || !outcomeRun.ByAgent || outcomeRun.AskedBy != o.mia {
			t.Fatalf("the outcome's run: %+v", outcomeRun)
		}
		line := w.eventsOf("handoff.updated")
		if len(line) != 1 || line[0].ScopeType != "chat" || line[0].ScopeID != string(w.chatRow(o.chat).ID) {
			t.Fatalf("the activity line: %+v", line)
		}
		back := o.claimOf(o.chat)
		var item *engine.ClaimItem
		for i := range back.Items {
			if back.Items[i].Type == core.NoteHandoff {
				item = &back.Items[i]
			}
		}
		want := core.HandoffOutcome{Task: "SVA-1", Title: "The arena", Outcome: core.OutcomeDone, By: "@beta", Assignee: "@beta"}
		if item == nil || item.Outcome == nil || *item.Outcome != want {
			t.Fatalf("the claim's outcome: %+v", back.Items)
		}
		// The chat's own run closes the lights: not told.
		if _, err := w.asRun(o.alpha, back.Run.ID, "task.update", M{"id": "SVA-2", "status": "Canceled"}); err != nil {
			t.Fatal(err)
		}
		w.finish(o.r, back, "Arena done; lights dropped.")
		if got := len(o.told()); got != 1 {
			t.Fatalf("closed by the chat's own run: %d told", got)
		}

		// Told once; reopened and closed again, told again.
		w.do(o.mia, "task.update", M{"id": "SVA-1", "status": "Done"})
		if got := len(o.told()); got != 1 {
			t.Fatalf("closed twice: %d told", got)
		}
		w.do(o.mia, "task.update", M{"id": "SVA-1", "status": "Todo"})
		w.do(o.mia, "task.update", M{"id": "SVA-1", "status": "Canceled"})
		if told := o.told(); len(told) != 2 {
			t.Fatalf("reopened, canceled: %d told", len(told))
		}

		// Waiting on a person: a decision asked of mia.
		w.do(o.mia, "task.update", M{"id": "SVA-1", "status": "Todo"})
		c = o.claimOf(o.chat) // the canceled outcome's run
		w.finish(o.r, c, "Noted.")
		w.do(o.mia, "message.create", M{"task": "SVA-1", "body": "@beta one more pass"})
		c = o.claimOf("SVA-1")
		if _, err := w.asRun(o.beta, c.Run.ID, "decision.open", M{"task": "SVA-1", "question": "Round or square?", "ask": "@mia",
			"options": []M{{"label": "Round"}, {"label": "Square"}}}); err != nil {
			t.Fatal(err)
		}
		w.finish(o.r, c, "Asked.")
		if told := o.told(); len(told) != 3 {
			t.Fatalf("asked a person: %d told", len(told))
		}
		c = o.claimOf(o.chat)
		if out := c.Items[0].Outcome; out == nil || out.Outcome != core.OutcomeWaiting || out.Decision != "Round or square?" {
			t.Fatalf("waiting: %+v", c.Items)
		}
		w.finish(o.r, c, "Waiting on you.")

		// Two runs in a row not done.
		for i := range 2 {
			w.do(o.mia, "message.create", M{"task": "SVA-1", "body": "@beta try " + strconv.Itoa(i)})
			c = o.claimOf("SVA-1")
			if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(o.r, c), id.New(), false, nil); err != nil {
				t.Fatal(err)
			}
			if err := w.e.EndRun(w.ctx(), w.ws.ID, report(o.r, c), engine.RunEnd{State: core.RunFailed, Reason: core.RunProgramError}); err != nil {
				t.Fatal(err)
			}
			if got := len(o.told()); got != 3+i {
				t.Fatalf("after %d runs failed: %d told", i+1, got)
			}
		}
		c = o.claimOf(o.chat)
		if out := c.Items[0].Outcome; out == nil || out.Outcome != core.OutcomeFailed || out.Reason != core.RunProgramError {
			t.Fatalf("failed twice: %+v", c.Items)
		}
	})
}

// TestAChatIsToldNothingItCannotHear: an archived chat is told nothing;
// a task moved where the chat's person may not read is told nothing more;
// a task deleted tells nothing; with the chat's person removed, outcomes
// wait with no run, and the clock starts them once that person is back
// and the chat's cap lifted; with the person removed nothing is told.
func TestAChatIsToldNothingItCannotHear(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})

		// Archived: nothing.
		w.do(o.mia, "chat.update", M{"id": o.chat, "archived": true})
		w.do(o.mia, "task.update", M{"id": "SVA-1", "status": "Done"})
		if got := len(o.told()); got != 0 {
			t.Fatalf("an archived chat: %d told", got)
		}
		w.do(o.mia, "chat.update", M{"id": o.chat, "archived": false})

		// Deleted: nothing.
		w.do(o.mia, "task.delete", M{"id": "SVA-2"})
		if got := len(o.told()); got != 0 {
			t.Fatalf("a task deleted: %d told", got)
		}
		w.do(o.mia, "task.restore", M{"id": "SVA-2"})

		// Moved where mia does not read: nothing more.
		w.do(w.owner.ID, "member.update", M{"id": o.mia, "scope": M{"projects": []string{w.chatRow(o.chat).ProjectID}}})
		w.do(w.owner.ID, "task.update", M{"id": "SVA-2", "assignee": nil})
		moved := w.do(w.owner.ID, "task.move", M{"id": "SVA-2", "project": "OPS"})
		w.do(w.owner.ID, "task.update", M{"id": moved.Key, "status": "Done"})
		if got := len(o.told()); got != 0 {
			t.Fatalf("a task moved out of reach: %d told", got)
		}

		// Past the cap: the outcome waits, no run; the next run carries it.
		w.do(w.owner.ID, "task.update", M{"id": "SVA-1", "status": "Todo"})
		o.outcomeRuns(outcomeCapForTest)
		before := len(w.runsOf(o.alpha))
		w.do(w.owner.ID, "task.update", M{"id": "SVA-1", "status": "Canceled"})
		told := o.told()
		if len(told) != 1 || told[0].RunID != "" || told[0].AskedBy != o.mia || len(w.runsOf(o.alpha)) != before {
			t.Fatalf("past the cap: %+v, runs %d then %d", told, before, len(w.runsOf(o.alpha)))
		}
		w.do(o.mia, "message.create", M{"chat": o.chat, "body": "And the arena?"})
		c := o.claimOf(o.chat)
		if !slices.ContainsFunc(c.Items, func(i engine.ClaimItem) bool { return i.Type == core.NoteHandoff }) {
			t.Fatalf("the next run carries the waiting outcome: %+v", c.Items)
		}
		w.finish(o.r, c, "Canceled, I see.")

		// The chat's person suspended: the outcome waits, no run; the clock
		// starts nothing for it until they are back.
		w.do(w.owner.ID, "member.update", M{"id": o.mia, "suspended": true})
		w.do(w.owner.ID, "task.update", M{"id": "SVA-1", "status": "Done"})
		told = o.told()
		last := told[len(told)-1]
		if len(told) != 2 || last.RunID != "" || last.AskedBy != o.mia {
			t.Fatalf("the person suspended: %+v", told)
		}
		requested := func() int {
			n := 0
			for _, run := range w.runsOf(o.alpha) {
				if run.State == core.RunRequested {
					n++
				}
			}
			return n
		}
		if err := w.e.ExpireRuns(w.ctx()); err != nil || requested() != 0 {
			t.Fatalf("a run for a suspended person: %v, %d requested", err, requested())
		}
		// Back, but the chat's cap still holds; once its hour lifts, the
		// clock starts the held outcome.
		w.do(w.owner.ID, "member.update", M{"id": o.mia, "suspended": false})
		if err := w.e.ExpireRuns(w.ctx()); err != nil || requested() != 0 {
			t.Fatalf("the person back, under the cap: %v, %d requested", err, requested())
		}
		k.pass(time.Hour)
		if err := w.e.ExpireRuns(w.ctx()); err != nil || requested() != 1 {
			t.Fatalf("the cap lifted, the clock starts the held outcome: %v, %d requested", err, requested())
		}
		c = o.claimOf(o.chat)
		if len(c.Items) != 1 || c.Items[0].Outcome == nil || c.Items[0].Outcome.Outcome != core.OutcomeDone {
			t.Fatalf("the held outcome: %+v", c.Items)
		}
		w.finish(o.r, c, "Done, I see.")

		// The chat's person removed: nothing of the task reaches the chat.
		w.do(w.owner.ID, "member.remove", M{"id": o.mia})
		w.do(w.owner.ID, "task.update", M{"id": "SVA-1", "status": "Todo"})
		w.do(w.owner.ID, "task.update", M{"id": "SVA-1", "status": "Done"})
		if got := len(o.told()); got != 2 {
			t.Fatalf("the person removed: %d told", got)
		}
	})
}

// outcomeCapForTest is the chat's cap of outcome runs an hour (C10).
const outcomeCapForTest = 12

// outcomeRuns writes n runs of the chat's agent on it that outcomes
// started, claimed, a second apart in the last hour.
func (o *outcomeWorld) outcomeRuns(n int) {
	o.t.Helper()
	chat := o.chatRow(o.chat)
	var conv core.AgentSession
	if err := o.db().Get(o.ctx(), &conv, store.Eq("thread_id", chat.ThreadID), store.Eq("agent_id", o.alpha)); err != nil {
		o.t.Fatal(err)
	}
	for i := range n {
		at := o.e.Now() - int64(n-i)*1000
		if err := o.db().Insert(o.ctx(), core.Run{ID: id.New(), WorkspaceID: o.ws.ID, SessionID: conv.ID, ThreadID: chat.ThreadID, AgentID: o.alpha,
			ProjectID: chat.ProjectID, State: core.RunDone, ByAgent: true, AskedBy: o.mia, CauseType: core.NoteHandoff, Attempt: 1,
			RequestedAt: at, ClaimedAt: at, EndedAt: at}); err != nil {
			o.t.Fatal(err)
		}
	}
}

// eventsOf is the events of type typ, oldest first.
func (w *world) eventsOf(typ string) []core.Event {
	w.t.Helper()
	var evs []core.Event
	if err := w.db().List(w.ctx(), &evs, store.Q{Where: []store.Cond{store.Eq("type", typ)}, Order: "seq"}); err != nil {
		w.t.Fatal(err)
	}
	return evs
}

// TestAChatsClaimCarriesItsWorkAndItsHistory: a chat's claim says its
// kind and carries its project's work in progress, what the chat handed
// off first; a claim that starts a fresh session carries the chat's
// history too, never a message that is also an item; one that resumes
// carries none. A task's claim carries neither.
func TestAChatsClaimCarriesItsWorkAndItsHistory(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		w.agent("gamma")
		w.do(o.mia, "task.create", M{"project": "SVA", "title": "Sound", "assignee": "@gamma"}) // SVA-3, no chat's
		w.do(o.mia, "task.create", M{"project": "SVA", "title": "Nobody's"})                    // SVA-4, not an agent's

		task := o.claimOf("SVA-3")
		if task.Task.Key != "SVA-3" || task.Chat != (engine.ClaimOwner{}) || task.Work != nil || task.History != nil {
			t.Fatalf("a task's claim: task %+v, chat %+v, work %+v, history %+v", task.Task, task.Chat, task.Work, task.History)
		}
		w.finish(o.r, task, "Sounds.")

		// Resumed: the work, no history.
		w.do(o.mia, "message.create", M{"chat": o.chat, "body": "Where are we?"})
		c := o.claimOf(o.chat)
		if c.Chat.Key != o.chat || c.Task != (engine.ClaimOwner{}) || !c.Session.Resume || c.History != nil {
			t.Fatalf("a resumed chat's claim: task %+v, chat %+v, resume %v, history %+v", c.Task, c.Chat, c.Session.Resume, c.History)
		}
		var keys []string
		for _, wi := range c.Work {
			keys = append(keys, wi.Key)
			if wi.FromChat != (wi.Key == "SVA-1" || wi.Key == "SVA-2") {
				t.Fatalf("from the chat: %+v", wi)
			}
		}
		if !slices.Equal(keys, []string{"SVA-2", "SVA-1", "SVA-3"}) || c.WorkMore {
			t.Fatalf("the work: %+v (more %v)", c.Work, c.WorkMore)
		}
		if c.Work[2].Assignee != "@gamma" || c.Work[2].State != engine.WorkOpen || c.Work[0].State != engine.WorkOpen {
			t.Fatalf("a task of the project: %+v", c.Work[2])
		}
		w.finish(o.r, c, "Three tasks.")

		// A new session: the history, oldest first, the item left out.
		w.do(o.mia, "session.fresh", M{"chat": o.chat, "agent": "@alpha"})
		w.do(o.mia, "message.create", M{"chat": o.chat, "body": "Start over"})
		c = o.claimOf(o.chat)
		var said []string
		for _, h := range c.History {
			said = append(said, h.Author+": "+h.Text)
		}
		want := []string{"@mia: Plan the boss fight", "@alpha: The arena is beta's, the lights yours.", "@mia: Where are we?", "@alpha: Three tasks."}
		if c.Session.Resume || !slices.Equal(said, want) || c.HistoryMore {
			t.Fatalf("a fresh session's history: %q (more %v), resume %v", said, c.HistoryMore, c.Session.Resume)
		}
		w.finish(o.r, c, "Starting over.")

		// Past 40 messages, the latest 40, and more said.
		for i := range 40 {
			w.do(o.mia, "message.create", M{"chat": o.chat, "body": "Note " + strconv.Itoa(i)})
		}
		w.finish(o.r, o.claimOf(o.chat), "Noted.")
		w.do(o.mia, "session.fresh", M{"chat": o.chat, "agent": "@alpha"})
		w.do(o.mia, "message.create", M{"chat": o.chat, "body": "Again"})
		c = o.claimOf(o.chat)
		if len(c.History) != 40 || !c.HistoryMore || c.History[39].Text == "Again" {
			t.Fatalf("a long history: %d messages, more %v", len(c.History), c.HistoryMore)
		}
	})
}

// TestAChatHasOneAgent: a question in a chat is asked of a person or of the
// chat's own agent, never of another agent; another agent named in a chat
// is told, but no session or run of it is made there.
func TestAChatHasOneAgent(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		w.person("cy")
		alpha := w.agent("alpha")
		beta := w.agent("beta")
		key := w.chat(mia, "@alpha", "Plan the arena")
		chat := w.chatRow(key)
		options := []M{{"label": "Old"}, {"label": "New"}}
		if e := w.refused(engine.CodeInvalid, mia, "decision.open", M{"chat": key, "question": "Which arena?", "ask": "@beta", "options": options}); e.Field != "ask" {
			t.Errorf("asking another agent: %+v", e)
		}
		w.do(mia, "decision.open", M{"chat": key, "question": "Which arena?", "ask": "@alpha", "options": options})
		w.do(mia, "decision.open", M{"chat": key, "question": "Which sky?", "ask": "@cy", "options": options})
		w.do(mia, "message.create", M{"chat": key, "body": "@beta what do you think?"})
		for _, r := range w.runsOf(beta) {
			t.Errorf("a run of another agent: %+v", r)
		}
		var sessions []core.AgentSession
		if err := w.db().List(w.ctx(), &sessions, store.Where(store.Eq("thread_id", chat.ThreadID))); err != nil {
			t.Fatal(err)
		}
		if len(sessions) != 1 || sessions[0].AgentID != alpha {
			t.Errorf("the chat's sessions: %+v", sessions)
		}
	})
}

// TestWhatIsOutOfReachIsAsWhatIsNotThere: a chat of a project out of the
// credential's reach (its membership reads it, its token does not) is
// refused in the words of a chat never made, its decisions' count untold;
// a reply to a message on a page the author may not see is refused as a
// parent never made, with no page's id; and a decision.update that
// changes nothing writes nothing.
func TestWhatIsOutOfReachIsAsWhatIsNotThere(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		sva := w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"}).Ref
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		mia := w.person("mia")
		w.agent("alpha")
		key := w.do(w.owner.ID, "chat.create", M{"project": "OPS", "agent": "@alpha", "message": "Rotate the keys"}).Key
		w.do(w.owner.ID, "decision.open", M{"chat": key, "question": "Which vault?", "ask": "@mia", "options": []M{{"label": "A"}, {"label": "B"}}})
		limited := func(typ string, args M) *engine.Error {
			t.Helper()
			raw, _ := json.Marshal(args)
			_, err := w.e.Apply(w.ctx(), w.ws.ID, engine.Actor{UserID: w.owner.ID, Projects: []string{sva}}, engine.Change{ID: id.New(), Type: typ, Args: raw})
			var e *engine.Error
			if !errors.As(err, &e) {
				t.Fatalf("%s %v: %v", typ, args, err)
			}
			return e
		}
		said := func(e *engine.Error, ref string) string {
			return e.Code + " [" + e.Field + "] " + strings.ReplaceAll(e.Message, ref, "REF")
		}
		for _, ref := range []string{key + "#9", key} {
			hidden := limited("decision.update", M{"id": ref, "question": "Which?"})
			missing := limited("decision.update", M{"id": strings.Replace(ref, key, "C-99", 1), "question": "Which?"})
			if said(hidden, key) != said(missing, "C-99") || strings.Contains(hidden.Message, "decision") {
				t.Errorf("a hidden chat's %s is refused as %q, a missing one as %q", ref, hidden, missing)
			}
		}
		chat := w.chatRow(key)
		if res := w.do(w.owner.ID, "decision.update", M{"id": key, "question": "Which vault?"}); len(res.Events) != 0 || w.chatRow(key).ActivitySeq != chat.ActivitySeq {
			t.Errorf("an update that changes nothing wrote: %+v, activity %d -> %d", res.Events, chat.ActivitySeq, w.chatRow(key).ActivitySeq)
		}

		page := w.do(w.owner.ID, "doc.create", M{"title": "Salaries", "private": true}).Ref
		root := w.do(w.owner.ID, "message.create", M{"doc": page, "body": "Raise for Bea"}).Ref
		hidden := w.refused(engine.CodeNotFound, mia, "message.create", M{"parent": root, "body": "Me too"})
		gone := id.New()
		missing := w.refused(engine.CodeNotFound, mia, "message.create", M{"parent": gone, "body": "Me too"})
		if strings.Contains(hidden.Error(), page) || said(hidden, root) != said(missing, gone) {
			t.Errorf("a reply on a hidden page is refused as %q, one to no message as %q", hidden, missing)
		}
	})
}

// TestAChatOfATasksIDLeavesTheTaskAlone: ids are the client's, so a chat may
// have a task's id. A person follows both, and the chat's purge takes its
// own followers and references, not the task's.
func TestAChatOfATasksIDLeavesTheTaskAlone(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		w.agent("alpha")
		shared := id.New()
		w.do(mia, "task.create", M{"id": shared, "project": "SVA", "title": "Draw the boss", "description": "@alpha look"})
		key := w.do(mia, "chat.create", M{"id": shared, "project": "SVA", "agent": "@alpha", "message": "Plan the arena"}).Key
		w.do(mia, "watch.set", M{"type": "chat", "subject": key, "watching": true})
		watchers := func() map[string]bool {
			t.Helper()
			var ws []core.Watcher
			if err := w.db().List(w.ctx(), &ws, store.Where(store.Eq("subject_id", shared), store.Eq("user_id", mia))); err != nil {
				t.Fatal(err)
			}
			out := map[string]bool{}
			for _, wt := range ws {
				out[wt.SubjectType] = true
			}
			return out
		}
		if got := watchers(); !got["task"] || !got["chat"] {
			t.Fatalf("mia follows %v, want the task and the chat", got)
		}
		refs := func() int {
			t.Helper()
			n, err := w.db().Count(w.ctx(), "refs", store.Eq("from_scope_type", "task"), store.Eq("from_scope_id", shared))
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		before := refs()
		w.do(mia, "chat.delete", M{"id": key})
		if _, _, err := w.e.PurgeTrash(w.ctx(), -time.Hour); err != nil {
			t.Fatal(err)
		}
		if got := watchers(); !got["task"] || got["chat"] {
			t.Errorf("after the chat's purge mia follows %v, want the task alone", got)
		}
		if n := refs(); n != before || before == 0 {
			t.Errorf("the task's references: %d, then %d", before, n)
		}
	})
}

// TestNoChatHasTheIDOfNothing: the all-zero id is the store's id of no row,
// so a client may not give it to a chat (or anything else).
func TestNoChatHasTheIDOfNothing(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		_, err := w.try(w.owner.ID, "chat.create", M{"id": id.Nil, "project": "SVA", "agent": "@alpha", "message": "Plan the arena"})
		if !isCode(err, engine.CodeInvalid) {
			t.Fatalf("a chat with the id of nothing: %v", err)
		}
	})
}

// TestAPurgedChatsDecisionsAreMentionedNoMore: a task's message that names
// a chat's decision (decision:<id>) keeps no reference to it once the chat
// is purged.
func TestAPurgedChatsDecisionsAreMentionedNoMore(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		w.agent("alpha")
		key := w.do(mia, "chat.create", M{"project": "SVA", "agent": "@alpha", "message": "Plan the arena"}).Key
		dec := w.do(mia, "decision.open", M{"chat": key, "kind": core.DecisionApproval, "question": "Three phases?"}).Ref
		w.do(mia, "task.create", M{"project": "SVA", "title": "Arena"})
		w.do(mia, "message.create", M{"task": "SVA-1", "body": "As asked in decision:" + dec})
		mentions := func() int {
			t.Helper()
			n, err := w.db().Count(w.ctx(), "refs", store.Eq("to_type", "decision"), store.Eq("to_id", dec))
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		if mentions() == 0 {
			t.Fatal("the task's message does not mention the decision")
		}
		w.do(mia, "chat.delete", M{"id": key})
		if _, _, err := w.e.PurgeTrash(w.ctx(), -time.Hour); err != nil {
			t.Fatal(err)
		}
		if n := mentions(); n != 0 {
			t.Errorf("%d references to the purged chat's decision are left", n)
		}
	})
}
