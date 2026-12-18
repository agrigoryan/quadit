package sqlstore_test

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestThreadsHoldWhatTheirRowsCopy: the keys of version 51 refuse a row
// that names a thread as what it is not, or copies what it holds of
// another row wrongly: an owner on a thread of another kind or project, a
// reply in another thread than its parent's, an option of another
// decision, a run in another thread than its session's. What they are
// given right, they take; and every type of inbox item the server writes
// is one the table takes.
func TestThreadsHoldWhatTheirRowsCopy(t *testing.T) {
	testdb.Each(t, func(t *testing.T, s store.Store) {
		ctx := context.Background()
		ws, me, project, other, status := id.New(), id.New(), id.New(), id.New(), id.New()
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		must(s.Insert(ctx, core.Workspace{ID: ws, Slug: "w" + ws[:8], Name: "W", CreatedAt: 1, UpdatedAt: 1}))
		must(s.Insert(ctx, core.User{ID: me, Kind: "person", Name: "Me", Email: me + "@example.com", CreatedAt: 1, UpdatedAt: 1}))
		for i, p := range []string{project, other} {
			must(s.In(ws).Insert(ctx, core.Project{ID: p, WorkspaceID: ws, Key: fmt.Sprintf("P%d", i), Name: "P", CreatedBy: me, CreatedAt: 1, UpdatedAt: 1, CreatedSeq: 1, UpdatedSeq: 1}))
		}
		must(s.In(ws).Insert(ctx, core.Status{ID: status, WorkspaceID: ws, ProjectID: project, Name: "Todo", Category: "unstarted", Rank: "a", IsDefault: true, CreatedAt: 1}))
		db := s.In(ws)
		thread := func(kind, project string) core.ThreadID {
			t.Helper()
			th := core.Thread{ID: core.ThreadID(id.New()), WorkspaceID: ws, ProjectID: project, Kind: kind, CreatedAt: 1}
			must(db.Insert(ctx, th))
			return th.ID
		}
		task := func(th core.ThreadID, n int) core.Task {
			return core.Task{ID: id.New(), WorkspaceID: ws, ThreadID: th, ProjectID: project, Number: n, Key: fmt.Sprintf("P0-%d", n), Title: "t",
				StatusID: status, Rank: "a", CreatedBy: me, CreatedAt: 1, UpdatedAt: 1}
		}
		// In one transaction, as the engine writes: a project's key is
		// checked at the commit.
		refused := func(what string, rows ...any) {
			t.Helper()
			err := s.Write(ctx, ws, func(tx store.Tx) error {
				for _, r := range rows {
					if err := tx.Insert(ctx, r); err != nil {
						return err
					}
				}
				return nil
			})
			if err == nil {
				t.Errorf("%s was taken", what)
			}
		}

		taskThread := thread(core.ThreadTask, project)
		done := task(taskThread, 1)
		must(db.Insert(ctx, done))
		// The thread goes in with the task, and with it when refused.
		unsaved := func(kind, project string) core.Thread {
			return core.Thread{ID: core.ThreadID(id.New()), WorkspaceID: ws, ProjectID: project, Kind: kind, CreatedAt: 1}
		}
		pageThread, elsewhere := unsaved(core.ThreadDoc, ""), unsaved(core.ThreadTask, other)
		refused("a task on a page's thread", pageThread, task(pageThread.ID, 2))
		refused("a task on a thread of another project", elsewhere, task(elsewhere.ID, 3))
		refused("a second task on a task's thread", task(taskThread, 4))

		msg := func(th core.ThreadID, parent string) core.Message {
			return core.Message{ID: id.New(), WorkspaceID: ws, ThreadID: th, ParentID: parent, Kind: core.MessagePlain, AuthorID: me, Body: "b", CreatedAt: 1, CreatedSeq: 1, UpdatedSeq: 1}
		}
		root := msg(taskThread, "")
		must(db.Insert(ctx, root))
		must(db.Insert(ctx, msg(taskThread, root.ID)))
		otherThread := thread(core.ThreadTask, project)
		must(db.Insert(ctx, task(otherThread, 5)))
		refused("a reply in another thread than its parent's", msg(otherThread, root.ID))

		decision := func(th core.ThreadID) core.Decision {
			return core.Decision{ID: id.New(), WorkspaceID: ws, ThreadID: th, Kind: core.DecisionChoice, Question: "q", State: core.StateOpen, Rank: "a",
				CreatedBy: me, CreatedAt: 1, UpdatedAt: 1, CreatedSeq: 1, UpdatedSeq: 1}
		}
		d1, d2 := decision(taskThread), decision(taskThread)
		must(db.Insert(ctx, d1))
		must(db.Insert(ctx, d2))
		opt := core.Option{ID: id.New(), WorkspaceID: ws, DecisionID: d1.ID, Label: "a", Rank: "a"}
		must(db.Insert(ctx, opt))
		onOption := msg(taskThread, "")
		onOption.DecisionID, onOption.OptionID = d1.ID, opt.ID
		must(db.Insert(ctx, onOption))
		wrong := msg(taskThread, "")
		wrong.DecisionID, wrong.OptionID = d2.ID, opt.ID
		refused("a message on an option of another decision", wrong)
		away := msg(otherThread, "")
		away.DecisionID = d1.ID
		refused("a message in another thread than its decision's", away)

		session := core.AgentSession{ID: id.New(), WorkspaceID: ws, ThreadID: taskThread, AgentID: me, SessionState: "none", CreatedAt: 1}
		must(db.Insert(ctx, session))
		run := func(th core.ThreadID) core.Run {
			return core.Run{ID: id.New(), WorkspaceID: ws, SessionID: session.ID, ThreadID: th, AgentID: me, ProjectID: project, State: core.RunRequested, RequestedAt: 1}
		}
		must(db.Insert(ctx, run(taskThread)))
		refused("a run in another thread than its session's", run(otherThread))

		for _, typ := range slices.Sorted(maps.Keys(core.NoteHeadlines)) {
			n := core.Notification{ID: id.New(), WorkspaceID: ws, UserID: me, Seq: 1, Type: typ, ActorID: me, ThreadID: taskThread, Title: "t", CreatedAt: 1}
			if err := db.Insert(ctx, n); err != nil {
				t.Errorf("an inbox item of type %s: %v", typ, err)
			}
		}
		refused("an inbox item of a type the server never writes", core.Notification{ID: id.New(), WorkspaceID: ws, UserID: me, Seq: 1, Type: "budget", Title: "t", CreatedAt: 1})

		bad := msg(taskThread, "")
		bad.Kind = "comment"
		refused("a message of the kind of before", bad)

		// A reply before its parent, and a retry and a continuation before
		// the run they follow, load in one write, as an archive or an
		// import may give them: those keys are checked at the commit.
		later := msg(taskThread, "")
		first, second := run(taskThread), run(taskThread)
		second.State, first.State = core.RunFailed, core.RunFailed
		second.EndedAt, first.EndedAt = 1, 1
		retry, cont := run(taskThread), run(taskThread)
		retry.State, cont.State = core.RunDone, core.RunDone
		retry.EndedAt, cont.EndedAt = 1, 1
		retry.RetryOf, cont.ContinuesRun = first.ID, second.ID
		must(s.Write(ctx, ws, func(tx store.Tx) error {
			for _, r := range []any{msg(taskThread, later.ID), later, retry, cont, first, second} {
				if err := tx.Insert(ctx, r); err != nil {
					return err
				}
			}
			return nil
		}))
		refused("a reply to a message never given", msg(taskThread, id.New()))

		// An owner's thread is of its own workspace.
		ws2 := id.New()
		must(s.Insert(ctx, core.Workspace{ID: ws2, Slug: "w" + ws2[len(ws2)-8:], Name: "W2", CreatedAt: 1, UpdatedAt: 1}))
		theirs := core.Thread{ID: core.ThreadID(id.New()), WorkspaceID: ws2, ProjectID: project, Kind: core.ThreadTask, CreatedAt: 1}
		must(s.In(ws2).Insert(ctx, theirs))
		refused("a task on another workspace's thread", task(theirs.ID, 6))

		// A page of no project on a thread of one: no key holds a NULL, so
		// the consistency check counts it.
		unowned := func() int {
			t.Helper()
			n, err := db.Count(ctx, "threads", store.Unowned())
			must(err)
			return n
		}
		loose := thread(core.ThreadDoc, project)
		before := unowned()
		must(db.Insert(ctx, core.Doc{ID: id.New(), WorkspaceID: ws, ThreadID: loose, Kind: "page", Title: "Loose", Rank: "a", CreatedBy: me, CreatedAt: 1, UpdatedAt: 1}))
		if n := unowned(); n != before {
			t.Errorf("a page of no project on a thread of one: %d threads counted unowned, then %d", before, n)
		}
		owned := thread(core.ThreadDoc, "")
		must(db.Insert(ctx, core.Doc{ID: id.New(), WorkspaceID: ws, ThreadID: owned, Kind: "page", Title: "Fine", Rank: "a", CreatedBy: me, CreatedAt: 1, UpdatedAt: 1}))
		if n := unowned(); n != before {
			t.Errorf("a page of no project on a thread of none: %d threads counted unowned, then %d", before, n)
		}
		// What is left wrong on purpose goes, for the harness's own check.
		for _, gone := range []struct {
			db    store.DB
			table string
			cond  store.Cond
		}{{db, "docs", store.Eq("thread_id", loose)}, {db, "threads", store.Eq("id", loose)}, {s.In(ws2), "threads", store.Eq("id", theirs.ID)}} {
			_, err := gone.db.Delete(ctx, gone.table, gone.cond)
			must(err)
		}
	})
}
