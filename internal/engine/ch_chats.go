// chat.create, and what a chat refuses: a chat is a task of kind chat
// (core.TaskChat), an agent's conversation with its person about a
// project, above the project's tasks. It has the task's conversation,
// runs, transcript, replies, decisions, files and links as they are; it
// is never a task to work on, list or plan.

package engine

import (
	"strconv"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/rank"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("chat.create", core.RoleMember, chatCreate)
}

type chatCreateArgs struct {
	ID      string `json:"id"`
	Project string `json:"project" quadit:"required,handler"`
	// Agent is the chat's agent, for good: it answers every message.
	Agent   string `json:"agent" quadit:"required,handler"`
	Message string `json:"message" quadit:"required,handler"`
	// Title is the message's first line, cut to core.ChatTitleMax, when
	// it is left out.
	Title string `json:"title"`
	// Files the person uploaded, on the first message.
	Files []attachArgs `json:"files"`
}

// ReasonChat refuses a change a chat does not take: it is not a task.
const ReasonChat = "chat"

// chatCreate makes a chat: the row, given to its agent with no item of
// that, and the message as its first comment, which wakes the agent as a
// person's comment to it does.
func chatCreate(c *cx, a chatCreateArgs) error {
	if c.run != nil || c.actor.Kind == core.KindAgent {
		return forbidden("agents make no chats: a chat is a person's, with an agent")
	}
	tid, err := newID("id", a.ID)
	if err != nil {
		return err
	}
	message := strings.TrimSpace(a.Message)
	if message == "" {
		return invalid("message", "a chat starts with a message")
	}
	project, err := c.project(a.Project)
	if err != nil {
		return err
	}
	if project.ArchivedAt != 0 {
		return conflictErr("project %s is archived", project.Key)
	}
	agent, err := c.memberRef("agent", a.Agent)
	if err != nil {
		return err
	}
	if agent.Kind != core.KindAgent {
		return invalid("agent", "@%s is not an agent: a chat is with an agent", agent.Handle)
	}
	if !agent.Scope.MayRead(project.ID) {
		return invalid("agent", "@%s's access does not include project %s, so it cannot chat about it", agent.Handle, project.Key)
	}
	if agent.SuspendedAt != 0 {
		return invalid("agent", "@%s is suspended: it answers no chat until it is resumed", agent.Handle)
	}
	if agent.Program == "" {
		return invalid("agent", "@%s has no program to run: give it one in its settings first", agent.Handle)
	}
	title := strings.TrimSpace(a.Title)
	if title == "" {
		title = chatTitle(message)
	}
	st, err := c.firstOpenStatus(project)
	if err != nil {
		return err
	}
	t := core.Task{ID: tid, WorkspaceID: c.ws, Kind: core.TaskChat, ProjectID: project.ID, Title: title, StatusID: st.ID,
		AssigneeID: agent.UserID, AskedBy: c.actor.UserID, CreatedBy: c.actor.UserID, CreatedAt: c.at, UpdatedAt: c.at}
	if t.Number, err = c.newTaskNumber(project, 0); err != nil {
		return err
	}
	t.Key = project.Key + "-" + strconv.Itoa(t.Number)
	t.Rank = rank.ForNumber(t.Number)
	stampStatus(&t.StartedAt, &t.CompletedAt, &t.CanceledAt, st.Category, c.at)
	seq := c.tx.NextSeq()
	t.CreatedSeq, t.UpdatedSeq, t.ActivitySeq = seq, seq, seq
	if err := c.tx.Insert(c.ctx, t); err != nil {
		return alreadyInUse(err, "id", t.ID)
	}
	c.chatIDs()[t.ID] = true
	if err := c.created(seq, "chat", t.ID, inTask(t), t); err != nil {
		return err
	}
	c.key = t.Key
	if err := c.watch(t.CreatedBy, "task", t.ID); err != nil {
		return err
	}
	first := map[string]any{"id": id.New(), "task": t.ID, "body": message}
	if len(a.Files) > 0 {
		files := make([]attachArgs, len(a.Files))
		for i, f := range a.Files {
			files[i] = attachArgs{ID: f.ID, File: f.File, Caption: f.Caption}
		}
		first["attachments"] = files
	}
	if err := c.applyNested("comment.create", first); err != nil {
		return err
	}
	c.ref, c.key = t.ID, t.Key
	return nil
}

// chatTitle is a chat's title from its first message: the first line with
// words in it, cut to core.ChatTitleMax characters.
func chatTitle(message string) string {
	for line := range strings.SplitSeq(message, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			if r := []rune(line); len(r) > core.ChatTitleMax {
				return strings.TrimSpace(string(r[:core.ChatTitleMax-1])) + "…"
			}
			return line
		}
	}
	return "Chat"
}

// firstOpenStatus is the status a chat stays in: the project's first that
// is neither done nor canceled. A chat's status is never shown.
func (c *cx) firstOpenStatus(project core.Project) (core.Status, error) {
	all, err := c.statuses(project.ID)
	if err != nil {
		return core.Status{}, err
	}
	for _, s := range all {
		if core.OpenCategory(s.Category) {
			return s, nil
		}
	}
	return core.Status{}, conflictErr("project %s has no open status for a chat to be in", project.Key)
}

// notAChat refuses a change a chat does not take, of field when it is one
// field of it. A caller who may not reach the chat's project is told
// that, as of any task there, before anything that says it is a chat.
func (c *cx) notAChat(t core.Task, field string) error {
	if !t.IsChat() {
		return nil
	}
	if err := c.mayWriteIn(t.ProjectID); err != nil {
		return err
	}
	e := &Error{Code: CodeConflict, Field: field, Reason: ReasonChat,
		Message: t.Key + " is a chat: on a chat only its title, archiving, the trash, comments, decisions, files, reactions and links change"}
	return e
}

// chatIDs is the chats this change has met, by id, read once each.
func (c *cx) chatIDs() map[string]bool {
	if c.chats == nil {
		c.chats = map[string]bool{}
	}
	return c.chats
}

// isChat reports whether the task with this id is a chat.
func (c *cx) isChat(taskID string) (bool, error) {
	if taskID == "" {
		return false, nil
	}
	seen := c.chatIDs()
	if chat, ok := seen[taskID]; ok {
		return chat, nil
	}
	var t core.Task
	there, err := store.Find(c.ctx, c.tx, &t, store.Eq("id", taskID))
	if err != nil {
		return false, err
	}
	seen[taskID] = there && t.IsChat()
	return seen[taskID], nil
}

// taskEntity is the entity a task's own events are of: a chat's are a
// chat's, so that its row travels apart from the tasks.
func taskEntity(t core.Task) string {
	if t.IsChat() {
		return "chat"
	}
	return "task"
}

// chatTakes refuses a task.update of a chat that changes more than its
// title and whether it is archived, and an agent's renaming or archiving
// of one; a caller who may not reach its project is told that first.
func (c *cx) chatTakes(t core.Task, a taskUpdateArgs) error {
	if !t.IsChat() {
		return nil
	}
	if err := c.mayWriteIn(t.ProjectID); err != nil {
		return err
	}
	for _, f := range []struct {
		name string
		set  bool
	}{{"description", a.Description.Set}, {"status", a.Status.Set}, {"priority", a.Priority.Set}, {"assignee", a.Assignee.Set},
		{"waiting_on", a.WaitingOn.Set || a.WaitingOnNote.Set}, {"parent", a.Parent.Set}, {"epic", a.Epic.Set}, {"milestone", a.Milestone.Set},
		{"cycle", a.Cycle.Set}, {"estimate", a.Estimate.Set}, {"due_on", a.DueOn.Set}, {"rank", a.Rank.Set},
		{"labels", a.Labels.Set || len(a.AddLabels) > 0 || len(a.RemoveLabels) > 0}, {"handoff_limit", a.HandoffLimit.Set}} {
		if f.set {
			return c.notAChat(t, f.name)
		}
	}
	if a.Title.Set {
		if err := c.chatIsPersons(t, "rename"); err != nil {
			return err
		}
	}
	if a.Archived.Set {
		return c.chatIsPersons(t, "archive")
	}
	return nil
}

// chatIsPersons refuses an agent's (a run's) renaming, archiving,
// deleting or restoring of a chat: that is for people. A caller who may
// not reach the chat's project is told that first.
func (c *cx) chatIsPersons(t core.Task, what string) error {
	if !t.IsChat() {
		return nil
	}
	if err := c.mayWriteIn(t.ProjectID); err != nil {
		return err
	}
	if c.run != nil || c.actor.Kind == core.KindAgent {
		return forbidden("agents do not %s a chat: that is for its person", what)
	}
	return nil
}
