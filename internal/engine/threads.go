// Threads and their owners, as the engine meets them: one function makes
// an owner with its thread, one keeps the thread's project the owner's,
// and Work is what runs, sessions, decisions and messages of a task or a
// chat are on.

package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// insertOwned writes a new owner (a task, a chat, an epic, a page) with
// its own thread, in the change's transaction: the thread row first, with
// a fresh id and the owner's project, then the owner on it. An owner id
// already taken is refused as in use. It is the one place an owner is
// made.
func (c *cx) insertOwned(o core.Owner) error {
	tid, err := c.claimID("thread_id", "thread", "")
	if err != nil {
		return err
	}
	th := core.Thread{ID: core.ThreadID(tid), WorkspaceID: c.ws, ProjectID: o.ProjectOf(), Kind: o.ThreadKind(), CreatedAt: c.at}
	if err := c.tx.Insert(c.ctx, th); err != nil {
		return err
	}
	o.SetThread(th.ID)
	if err := c.tx.Insert(c.ctx, o); err != nil {
		return alreadyInUse(err, "id", o.RowID())
	}
	return nil
}

// setThreadProject keeps a thread's project its owner's, when the owner
// moves to projectID ("" for a page with none). The owner's key on
// (thread_id, project_id) is checked when the change commits, so the two
// writes may come in either order.
func (c *cx) setThreadProject(thread core.ThreadID, projectID string) error {
	var p any = projectID
	if projectID == "" {
		p = nil
	}
	_, err := c.tx.Update(c.ctx, "threads", map[string]any{"project_id": p}, store.Eq("id", thread))
	return err
}

// followProject keeps the thread of the owner ownerID, of table, in the
// owner's project when patch p, written to it, moves it: the one caller of
// setThreadProject, from every write of an owner's project.
func (c *cx) followProject(table, ownerID string, p *patch) error {
	to, moved := p.set["project_id"]
	if !moved {
		return nil
	}
	tb, ok := store.TableNamed(table)
	if !ok || !isOwnerTable(table) {
		return nil
	}
	row := reflect.New(tb.Type)
	if err := c.tx.Get(c.ctx, row.Interface(), store.Eq("id", ownerID)); err != nil {
		return err
	}
	o, ok := reflect.TypeAssert[core.Owner](row)
	if !ok {
		return fmt.Errorf("engine: %s is not a table of owners", table)
	}
	projectID, _ := to.(string)
	return c.setThreadProject(threadOf(o), projectID)
}

// threadOf is the thread of owner o.
func threadOf(o core.Owner) core.ThreadID {
	switch o := o.(type) {
	case *core.Task:
		return o.ThreadID
	case *core.Chat:
		return o.ThreadID
	case *core.Epic:
		return o.ThreadID
	case *core.Doc:
		return o.ThreadID
	}
	return ""
}

// isOwnerTable reports whether table holds owners of threads.
func isOwnerTable(table string) bool {
	for _, t := range ownerTables {
		if t == table {
			return true
		}
	}
	return false
}

// ownerTables are the tables of owners, by the kind of their thread.
var ownerTables = map[string]string{core.ThreadTask: "tasks", core.ThreadChat: "chats", core.ThreadEpic: "epics", core.ThreadDoc: "docs"}

// OrphanThreads is how many threads have no owner row of their kind, in
// their workspace and their project (store.Unowned): none, while every
// owner is made by insertOwned, purged with its thread, and moved to
// another project with it.
func OrphanThreads(ctx context.Context, db store.DB) (int, error) {
	return db.Count(ctx, "threads", store.Unowned())
}

// Work is what a run is on, and what its agent's session, its items, its
// decisions and its messages are in: a task, or a chat. It carries what
// the run code reads of either; Task or Chat is the row itself.
type Work struct {
	ID          string
	WorkspaceID string
	ThreadID    core.ThreadID
	Key         string // a task's key, or a chat's C-<number>
	Title       string
	ProjectID   string
	// AssigneeID is the task's assignee; a chat's agent, who answers every
	// message in it.
	AssigneeID string
	// AskedBy is the person an agent works the task for; a chat's person,
	// who made it.
	AskedBy     string
	CreatedBy   string
	StatusID    string // "" for a chat, which has no status
	WaitingOnID string // "" for a chat, which waits on no one
	ArchivedAt  int64
	DeletedAt   int64
	Task        *core.Task
	Chat        *core.Chat
}

// TaskWork is the work of task t.
func TaskWork(t core.Task) Work {
	return Work{ID: t.ID, WorkspaceID: t.WorkspaceID, ThreadID: t.ThreadID, Key: t.Key, Title: t.Title, ProjectID: t.ProjectID, AssigneeID: t.AssigneeID, AskedBy: t.AskedBy,
		CreatedBy: t.CreatedBy, StatusID: t.StatusID, WaitingOnID: t.WaitingOnID, ArchivedAt: t.ArchivedAt, DeletedAt: t.DeletedAt, Task: &t}
}

// ChatWork is the work of chat ch.
func ChatWork(ch core.Chat) Work {
	return Work{ID: string(ch.ID), WorkspaceID: ch.WorkspaceID, ThreadID: ch.ThreadID, Key: ch.Key(), Title: ch.Title, ProjectID: ch.ProjectID, AssigneeID: ch.AgentID,
		AskedBy: ch.CreatedBy, CreatedBy: ch.CreatedBy, ArchivedAt: ch.ArchivedAt, DeletedAt: ch.DeletedAt, Chat: &ch}
}

// IsChat reports whether the work is a chat.
func (w Work) IsChat() bool { return w.Chat != nil }

// Kind is the kind of the work's thread.
func (w Work) Kind() string {
	if w.IsChat() {
		return core.ThreadChat
	}
	return core.ThreadTask
}

// place is where the work's own events belong.
func (w Work) place() place {
	if w.IsChat() {
		return inChat(*w.Chat)
	}
	return place{scopeType: w.Kind(), scopeID: w.ID, projectID: w.ProjectID}
}

// inChat places an event in a chat. A chat with no project (C18b) carries
// its starter as audience so other members never see it in the feed.
func inChat(ch core.Chat) place {
	p := place{scopeType: core.ThreadChat, scopeID: string(ch.ID), projectID: ch.ProjectID}
	if ch.ProjectID == "" {
		p.audience = ch.CreatedBy
	}
	return p
}

// WorkOf reads the work on thread th, with the conditions where on its
// row (store.Live: not in the trash); false when there is none: the
// thread is an epic's or a page's, or the row does not meet them.
func WorkOf(ctx context.Context, db store.DB, th core.ThreadID, where ...store.Cond) (Work, bool, error) {
	all, err := WorksOf(ctx, db, []core.ThreadID{th}, where...)
	w, ok := all[th]
	return w, ok, err
}

// WorksOf reads the work on each of the threads, by thread, with the
// conditions where on each row; a thread with none is left out.
func WorksOf(ctx context.Context, db store.DB, threads []core.ThreadID, where ...store.Cond) (map[core.ThreadID]Work, error) {
	out := map[core.ThreadID]Work{}
	if len(threads) == 0 {
		return out, nil
	}
	tasks, err := store.ListIn[core.Task](ctx, db, "thread_id", threads, where...)
	if err != nil {
		return nil, err
	}
	for _, t := range tasks {
		out[t.ThreadID] = TaskWork(t)
	}
	if len(tasks) == len(threads) {
		return out, nil
	}
	chats, err := store.ListIn[core.Chat](ctx, db, "thread_id", threads, where...)
	if err != nil {
		return nil, err
	}
	for _, ch := range chats {
		out[ch.ThreadID] = ChatWork(ch)
	}
	return out, nil
}

// work reads the work on thread th, live or in the trash; an error when
// there is none.
func (c *cx) work(th core.ThreadID) (Work, error) {
	w, ok, err := WorkOf(c.ctx, c.tx, th)
	if err == nil && !ok {
		err = fmt.Errorf("engine: thread %s has no task or chat", th)
	}
	return w, err
}

// owner is any owner of a thread, read whole: exactly one row is set.
type owner struct {
	kind string
	work Work // a task's or a chat's
	epic core.Epic
	doc  core.Doc
}

// ownerOf reads the owner of thread th, live or in the trash.
func (c *cx) ownerOf(th core.ThreadID) (owner, error) {
	var thread core.Thread
	if err := c.tx.Get(c.ctx, &thread, store.Eq("id", th)); err != nil {
		return owner{}, err
	}
	o := owner{kind: thread.Kind}
	switch thread.Kind {
	case core.ThreadTask, core.ThreadChat:
		w, err := c.work(th)
		o.work = w
		return o, err
	case core.ThreadEpic:
		return o, c.tx.Get(c.ctx, &o.epic, store.Eq("thread_id", th))
	case core.ThreadDoc:
		return o, c.tx.Get(c.ctx, &o.doc, store.Eq("thread_id", th))
	}
	return o, fmt.Errorf("engine: thread %s is of an unknown kind %q", th, thread.Kind)
}

// reaches says whether the caller reaches owner o, so may act on what is in
// its thread: a chat by reachesChat; a task or an epic by the projects the
// member and the credential read; a page by who may see it and, with a
// project, by that project.
func (c *cx) reaches(o owner) bool {
	if c.system {
		return true
	}
	readable := func(projectID string) bool {
		return projectID == "" || c.actor.Scope.MayRead(projectID) && c.scope.MayRead(projectID)
	}
	switch o.kind {
	case core.ThreadChat:
		return o.work.Chat != nil && c.reachesChat(*o.work.Chat)
	case core.ThreadTask:
		return readable(o.work.ProjectID)
	case core.ThreadEpic:
		return readable(o.epic.ProjectID)
	case core.ThreadDoc:
		return CanSeeDoc(o.doc, c.actor.UserID) && readable(o.doc.ProjectID)
	}
	return false
}

// ownerInReach is the owner of what is in thread th, a row the caller
// named by its own id (what, ref): refused, when the caller does not reach
// the owner, as that row not being there, in the words of one never made.
func (c *cx) ownerInReach(th core.ThreadID, what, ref string) (owner, error) {
	o, err := c.ownerOf(th)
	if err != nil {
		return o, err
	}
	if !c.reaches(o) {
		e := notFound(what, ref)
		e.Field = "id"
		return o, e
	}
	return o, nil
}

// place is where events about what is in the owner's thread belong.
func (o owner) place() place {
	switch o.kind {
	case core.ThreadEpic:
		return inEpic(o.epic)
	case core.ThreadDoc:
		return inDoc(o.doc)
	}
	return o.work.place()
}

// thread is the owner's thread.
func (o owner) thread() core.ThreadID {
	switch o.kind {
	case core.ThreadEpic:
		return o.epic.ThreadID
	case core.ThreadDoc:
		return o.doc.ThreadID
	}
	return o.work.ThreadID
}

// audience is who alone sees events in the owner's thread: a private
// page's owner or a projectless chat's starter; "" for everyone the place
// lets see them.
func (o owner) audience() string {
	switch o.kind {
	case core.ThreadDoc:
		return docAudience(o.doc)
	case core.ThreadChat:
		if o.work.Chat != nil && o.work.Chat.ProjectID == "" {
			return o.work.Chat.CreatedBy
		}
	}
	return ""
}

// key is the key events in the owner's thread carry: the task's or the
// chat's, "" for an epic or a page.
func (o owner) key() *string {
	key := ""
	if o.kind == core.ThreadTask || o.kind == core.ThreadChat {
		key = o.work.Key
	}
	return &key
}

// readableOwner reads the owner of thread th, found through something in
// it (an anchor, a reply's parent) that the caller named as ref in field,
// as the actor may reach it, out of the trash: a thread whose owner they
// may not see is answered as that thing not being there, in the words of
// one never made, never with the owner's id.
func (c *cx) readableOwner(field, ref string, th core.ThreadID) (owner, error) {
	o, err := c.ownerOfReadable(field, th)
	if e, ok := errors.AsType[*Error](err); ok && (e.Code == CodeNotFound || e.Code == CodeForbidden) {
		what := map[string]string{"parent": "message", "id": "decision"}[field]
		missing := notFound(cmp.Or(what, field), ref)
		missing.Field = field
		return o, missing
	}
	return o, err
}

// ownerOfReadable is readableOwner's read, refusing in the owner's words.
func (c *cx) ownerOfReadable(field string, th core.ThreadID) (owner, error) {
	o, err := c.ownerOf(th)
	if err != nil {
		return o, err
	}
	switch o.kind {
	case core.ThreadTask:
		t, err := c.task(field, o.work.ID)
		return owner{kind: o.kind, work: TaskWork(t)}, err
	case core.ThreadChat:
		ch, err := c.liveChat(field, o.work.ID)
		return owner{kind: o.kind, work: ChatWork(ch)}, err
	case core.ThreadEpic:
		e, err := c.readableEpic(field, o.epic.ID)
		return owner{kind: o.kind, epic: e}, err
	default:
		d, err := c.loadDoc(field, o.doc.ID)
		return owner{kind: o.kind, doc: d}, err
	}
}
