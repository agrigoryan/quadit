// Threads: the timeline every owner (a task, a chat, an epic, a page) has
// one of, and that its messages, decisions, agents' sessions, runs, files
// and inbox items hang on.

package core

// ThreadID is a thread's id. It is never an owner's id: a value of this
// type comes from a thread row or an owner's ThreadID, so that an owner's
// id cannot stand in for its thread's by mistake.
type ThreadID string

// ChatID is a chat's id.
type ChatID string

// Kinds of thread: the table its owner is in.
const (
	ThreadTask = "task"
	ThreadChat = "chat"
	ThreadEpic = "epic"
	ThreadDoc  = "doc"
)

// Owner is a row that owns a thread: made together with it, by one
// function (the engine's insertOwned).
type Owner interface {
	// RowID is the owner's own id.
	RowID() string
	// ThreadKind is the kind of the owner's thread.
	ThreadKind() string
	// ProjectOf is the owner's project, "" for a page with none: its
	// thread's copy.
	ProjectOf() string
}

func (t Task) RowID() string     { return t.ID }
func (Task) ThreadKind() string  { return ThreadTask }
func (t Task) ProjectOf() string { return t.ProjectID }
func (e Epic) RowID() string     { return e.ID }
func (Epic) ThreadKind() string  { return ThreadEpic }
func (e Epic) ProjectOf() string { return e.ProjectID }
func (d Doc) RowID() string      { return d.ID }
func (Doc) ThreadKind() string   { return ThreadDoc }
func (d Doc) ProjectOf() string  { return d.ProjectID }
