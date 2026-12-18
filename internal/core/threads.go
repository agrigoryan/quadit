// Threads: the timeline every owner (a task, a chat, an epic, a page) has
// one of, and that its messages, decisions, agents' sessions, runs, files
// and inbox items hang on.

package core

import (
	"encoding/json"
	"maps"
	"reflect"
	"strconv"
	"strings"
)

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

// Thread is the timeline of one owner. Kind says which table the owner is
// in; ProjectID is the owner's ("" for a page with none), kept with it by
// the database. It is the server's: no read shows the row, only its id on
// the owner and on what hangs on it.
type Thread struct {
	ID          ThreadID `json:"id" db:"id"`
	WorkspaceID string   `json:"-" db:"workspace_id"`
	ProjectID   string   `json:"project_id,omitempty" db:"project_id,null"`
	Kind        string   `json:"kind" db:"kind"`
	CreatedAt   int64    `json:"created_at" db:"created_at"`
}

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
	// SetThread gives the owner its thread, before it is written.
	SetThread(ThreadID)
}

// RowID is the task's own id (Owner).
func (t *Task) RowID() string { return t.ID }

// ThreadKind is the kind of a task's thread (Owner).
func (*Task) ThreadKind() string { return ThreadTask }

// ProjectOf is the task's project (Owner).
func (t *Task) ProjectOf() string { return t.ProjectID }

// SetThread gives the task its thread (Owner).
func (t *Task) SetThread(id ThreadID) { t.ThreadID = id }

// RowID is the chat's own id (Owner).
func (c *Chat) RowID() string { return string(c.ID) }

// ThreadKind is the kind of a chat's thread (Owner).
func (*Chat) ThreadKind() string { return ThreadChat }

// ProjectOf is the chat's project (Owner).
func (c *Chat) ProjectOf() string { return c.ProjectID }

// SetThread gives the chat its thread (Owner).
func (c *Chat) SetThread(id ThreadID) { c.ThreadID = id }

// RowID is the epic's own id (Owner).
func (e *Epic) RowID() string { return e.ID }

// ThreadKind is the kind of a epic's thread (Owner).
func (*Epic) ThreadKind() string { return ThreadEpic }

// ProjectOf is the epic's project (Owner).
func (e *Epic) ProjectOf() string { return e.ProjectID }

// SetThread gives the epic its thread (Owner).
func (e *Epic) SetThread(id ThreadID) { e.ThreadID = id }

// RowID is the page's own id (Owner).
func (d *Doc) RowID() string { return d.ID }

// ThreadKind is the kind of a page's thread (Owner).
func (*Doc) ThreadKind() string { return ThreadDoc }

// ProjectOf is the page's project (Owner).
func (d *Doc) ProjectOf() string { return d.ProjectID }

// SetThread gives the page its thread (Owner).
func (d *Doc) SetThread(id ThreadID) { d.ThreadID = id }

// ChatKeyPrefix starts a chat's key: C-<number>, numbered by its
// workspace.
const ChatKeyPrefix = "C-"

// ChatKey is the key of the chat numbered n.
func ChatKey(n int64) string { return ChatKeyPrefix + strconv.FormatInt(n, 10) }

// ChatNumber is the number of a chat's key, false when key is not one.
func ChatNumber(key string) (int64, bool) {
	rest, ok := strings.CutPrefix(strings.ToUpper(strings.TrimSpace(key)), ChatKeyPrefix)
	if !ok || rest == "" || rest[0] == '0' {
		return 0, false
	}
	n, err := strconv.ParseInt(rest, 10, 64)
	return n, err == nil && n > 0
}

// Chat is an agent's conversation with its person about a project, above
// the project's tasks: never a task to work on, list or plan. Its agent
// answers every message, for good; its person (CreatedBy) is the one it
// works for.
type Chat struct {
	ID          ChatID   `json:"id" db:"id"`
	WorkspaceID string   `json:"-" db:"workspace_id"`
	ThreadID    ThreadID `json:"thread_id" db:"thread_id"`
	ProjectID   string   `json:"project_id" db:"project_id,null"` // "" for a standing chat of no project (C18)
	Number      int64    `json:"number" db:"number"`
	Title       string   `json:"title" db:"title"`
	AgentID     string   `json:"agent_id" db:"agent_id"`
	CreatedBy   string   `json:"created_by" db:"created_by"`
	// Extras is what a chat keeps that is not worth a column yet: never
	// filtered, joined, sorted or checked by the server's SQL.
	Extras      ChatExtras `json:"extras,omitzero" db:"extras,json"`
	CreatedAt   int64      `json:"created_at" db:"created_at"`
	CreatedSeq  int64      `json:"created_seq" db:"created_seq"`
	UpdatedSeq  int64      `json:"updated_seq" db:"updated_seq"`
	ActivitySeq int64      `json:"activity_seq" db:"activity_seq"` // the last event on it or in it
	ArchivedAt  int64      `json:"archived_at,omitempty" db:"archived_at,null"`
	DeletedAt   int64      `json:"deleted_at,omitempty" db:"deleted_at,null"`
	DeletedBy   string     `json:"deleted_by,omitempty" db:"deleted_by,null"`
	// Standing says it is its person's standing chat with its agent, of no
	// project (C18): one per person and agent.
	Standing bool `json:"standing,omitempty" db:"standing"`
}

// Key is the chat's key, C-<number>.
func (c Chat) Key() string { return ChatKey(c.Number) }

// MarshalJSON writes the chat with its key.
func (c Chat) MarshalJSON() ([]byte, error) {
	type row Chat
	return json.Marshal(struct {
		row
		Key string `json:"key"`
	}{row(c), c.Key()})
}

// TaskExtras is a task's extras. It names no key yet; keys it does not
// name are kept as they are.
type TaskExtras struct {
	Other map[string]json.RawMessage `json:"-"`
}

// ChatExtras is a chat's extras. It names no key yet; keys it does not
// name are kept as they are.
type ChatExtras struct {
	Other map[string]json.RawMessage `json:"-"`
}

// MessageExtras is a message's extras: a result's evidence. Keys it does
// not name are kept as they are.
type MessageExtras struct {
	Evidence *Evidence                  `json:"evidence,omitempty"`
	Other    map[string]json.RawMessage `json:"-"`
}

// MarshalJSON writes the extras as one object, the keys it does not name among them.
func (x TaskExtras) MarshalJSON() ([]byte, error) { return marshalExtras(x, x.Other) }

// UnmarshalJSON reads the extras, keeping the keys it does not name.
func (x *TaskExtras) UnmarshalJSON(b []byte) error { return unmarshalExtras(b, x, &x.Other) }

// MarshalJSON writes the extras as one object, the keys it does not name among them.
func (x ChatExtras) MarshalJSON() ([]byte, error) { return marshalExtras(x, x.Other) }

// UnmarshalJSON reads the extras, keeping the keys it does not name.
func (x *ChatExtras) UnmarshalJSON(b []byte) error { return unmarshalExtras(b, x, &x.Other) }

// MarshalJSON writes the extras as one object, the keys it does not name among them.
func (x MessageExtras) MarshalJSON() ([]byte, error) { return marshalExtras(x, x.Other) }

// UnmarshalJSON reads the extras, keeping the keys it does not name.
func (x *MessageExtras) UnmarshalJSON(b []byte) error { return unmarshalExtras(b, x, &x.Other) }

// marshalExtras writes extras as one object: the keys its struct names,
// then the others it keeps (a key named wins).
func marshalExtras(known any, other map[string]json.RawMessage) ([]byte, error) {
	out := map[string]json.RawMessage{}
	maps.Copy(out, other)
	v := reflect.ValueOf(known)
	for i := range v.NumField() {
		f := v.Type().Field(i)
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" || name == "" {
			continue
		}
		if strings.Contains(opts, "omitempty") && v.Field(i).IsZero() {
			delete(out, name)
			continue
		}
		raw, err := json.Marshal(v.Field(i).Interface())
		if err != nil {
			return nil, err
		}
		out[name] = raw
	}
	return json.Marshal(out)
}

// unmarshalExtras reads extras into the struct x points to, keeping every
// key it does not name in other.
func unmarshalExtras(b []byte, x any, other *map[string]json.RawMessage) error {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	v := reflect.ValueOf(x).Elem()
	v.SetZero()
	for i := range v.NumField() {
		f := v.Type().Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" || name == "" {
			continue
		}
		raw, ok := all[name]
		if !ok {
			continue
		}
		if err := json.Unmarshal(raw, v.Field(i).Addr().Interface()); err != nil {
			return err
		}
		delete(all, name)
	}
	if len(all) > 0 {
		*other = all
	}
	return nil
}
