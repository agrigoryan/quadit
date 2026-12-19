// chat.create, chat.update, chat.delete, chat.restore: a chat is an
// agent's conversation with its person about a project, above the
// project's tasks, in a table of its own (core.Chat), keyed C-<number>. It
// has a thread like a task's: messages, its agent's runs and transcript,
// replies, decisions, files on its messages. It is never a task to work
// on, list or plan.

package engine

import (
	"context"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("chat.create", core.RoleMember, chatCreate)
	register("chat.standing", core.RoleMember, chatStanding)
	register("chat.update", core.RoleMember, chatUpdate)
	register("chat.delete", core.RoleMember, chatDelete)
	register("chat.restore", core.RoleMember, chatRestore)
}

type chatCreateArgs struct {
	ID string `json:"id"`
	// Project is optional (C18a): omitted or empty starts a private chat
	// with no project, visible only to its starter and its own agent run.
	Project string `json:"project"`
	// Agent is the chat's agent, for good: it answers every message.
	Agent   string `json:"agent" quadit:"required,handler"`
	Message string `json:"message" quadit:"required,handler"`
	// Title is the message's first line, cut to core.ChatTitleMax, when
	// it is left out.
	Title string `json:"title"`
	// Files the person uploaded, on the first message.
	Files []attachArgs `json:"files"`
}

type chatStandingArgs struct {
	ID      string       `json:"id"`
	Agent   string       `json:"agent" quadit:"required,handler"`
	Message string       `json:"message" quadit:"required,handler"`
	Files   []attachArgs `json:"files"`
}

// ReasonChat refuses a change a chat does not take: it is not a task.
const ReasonChat = "chat"

// chatCreate makes a chat: the row with its thread, numbered by the
// workspace, and the message as its first, which wakes the agent as a
// person's message to it does.
func chatCreate(c *cx, a chatCreateArgs) error {
	if c.run != nil || c.actor.Kind == core.KindAgent {
		return forbidden("agents make no chats: a chat is a person's, with an agent")
	}
	cid, err := c.claimID("id", "chat", a.ID)
	if err != nil {
		return err
	}
	message := strings.TrimSpace(a.Message)
	if message == "" {
		return invalid("message", "a chat starts with a message")
	}
	var projectID, projectKey string
	if strings.TrimSpace(a.Project) != "" {
		project, err := c.project(a.Project)
		if err != nil {
			return err
		}
		if project.ArchivedAt != 0 {
			return conflictErr("project %s is archived", project.Key)
		}
		projectID, projectKey = project.ID, project.Key
	}
	agent, err := c.memberRef("agent", a.Agent)
	if err != nil {
		return err
	}
	if agent.Kind != core.KindAgent {
		return invalid("agent", "@%s is not an agent: a chat is with an agent", agent.Handle)
	}
	if projectID != "" && !agent.Scope.MayRead(projectID) {
		return invalid("agent", "@%s's access does not include project %s, so it cannot chat about it", agent.Handle, projectKey)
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
	return c.openChat(cid, projectID, false, title, agent, message, a.Files)
}

// chatStanding sends a person's message to their one standing chat with
// an agent (C18h): finds it (un-archiving if archived) or creates it on
// the first message, then posts the message in the same write.
func chatStanding(c *cx, a chatStandingArgs) error {
	if c.run != nil || c.actor.Kind == core.KindAgent {
		return forbidden("agents make no chats: a chat is a person's, with an agent")
	}
	message := strings.TrimSpace(a.Message)
	if message == "" {
		return invalid("message", "a chat starts with a message")
	}
	agent, err := c.memberRef("agent", a.Agent)
	if err != nil {
		return err
	}
	if agent.Kind != core.KindAgent {
		return invalid("agent", "@%s is not an agent: a chat is with an agent", agent.Handle)
	}
	if agent.SuspendedAt != 0 {
		return invalid("agent", "@%s is suspended: it answers no chat until it is resumed", agent.Handle)
	}
	if agent.Program == "" {
		return invalid("agent", "@%s has no program to run: give it one in its settings first", agent.Handle)
	}
	var existing core.Chat
	there, err := store.Find(c.ctx, c.tx, &existing,
		store.Eq("created_by", c.actor.UserID),
		store.Eq("agent_id", agent.UserID),
		store.Eq("standing", true),
		store.Null("deleted_at"))
	if err != nil {
		return err
	}
	if there {
		if existing.ArchivedAt != 0 {
			p := newPatch()
			p.put("archived_at", existing.ArchivedAt, int64(0))
			p.set["archived_at"] = nil
			if err := c.saveChat(existing, p, core.EventData{}); err != nil {
				return err
			}
		}
		if err := c.postChatMessage(existing, message, a.Files); err != nil {
			return err
		}
		c.ref, c.key = string(existing.ID), existing.Key()
		return nil
	}
	cid, err := c.claimID("id", "chat", a.ID)
	if err != nil {
		return err
	}
	title := strings.TrimSpace(agent.Name)
	if title == "" {
		title = "@" + agent.Handle
	}
	return c.openChat(cid, "", true, title, agent, message, a.Files)
}

func (c *cx) openChat(cid, projectID string, standing bool, title string, agent core.Member, message string, files []attachArgs) error {
	n, err := c.tx.Incr(c.ctx, "workspaces", "chat_counter", 1, store.Eq("id", c.ws))
	if err != nil {
		return err
	}
	seq := c.tx.NextSeq()
	ch := core.Chat{ID: core.ChatID(cid), WorkspaceID: c.ws, ProjectID: projectID, Standing: standing, Number: n, Title: title, AgentID: agent.UserID,
		CreatedBy: c.actor.UserID, CreatedAt: c.at, CreatedSeq: seq, UpdatedSeq: seq, ActivitySeq: seq}
	if err := c.insertOwned(&ch); err != nil {
		return err
	}
	if err := c.created(seq, "chat", string(ch.ID), inChat(ch), ch); err != nil {
		return err
	}
	c.key = ch.Key()
	if err := c.watch(ch.CreatedBy, core.ThreadChat, string(ch.ID)); err != nil {
		return err
	}
	if err := c.postChatMessage(ch, message, files); err != nil {
		return err
	}
	c.ref, c.key = string(ch.ID), ch.Key()
	return nil
}

func (c *cx) postChatMessage(ch core.Chat, message string, files []attachArgs) error {
	first := map[string]any{"id": id.New(), "chat": string(ch.ID), "body": message}
	if len(files) > 0 {
		atts := make([]attachArgs, len(files))
		for i, f := range files {
			atts[i] = attachArgs{ID: f.ID, File: f.File, Caption: f.Caption}
		}
		first["attachments"] = atts
	}
	return c.applyNested("message.create", first)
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

type chatUpdateArgs struct {
	ID       string      `json:"id" quadit:"required,handler"`
	Title    Opt[string] `json:"title"`
	Archived Opt[bool]   `json:"archived"`
}

// chatUpdate renames a chat or archives it (or takes it out of the
// archive). An archived chat starts nothing: its open runs are asked to
// stop, what they were to carry settled with them.
func chatUpdate(c *cx, a chatUpdateArgs) error {
	if err := c.noAgentKeeps(); err != nil {
		return err
	}
	ch, err := c.liveChat("id", a.ID)
	if err != nil {
		return err
	}
	if err := c.chatIsPersons(ch); err != nil {
		return err
	}
	p := newPatch()
	if a.Title.Set {
		title := strings.TrimSpace(a.Title.V)
		if a.Title.Null || title == "" {
			return invalid("title", "a chat has a title")
		}
		if len([]rune(title)) > core.ChatTitleMax {
			return invalid("title", "a chat's title is at most %d characters", core.ChatTitleMax)
		}
		p.put("title", ch.Title, title)
	}
	archiving := false
	if a.Archived.Set {
		was, now := ch.ArchivedAt != 0, a.Archived.V && !a.Archived.Null
		switch {
		case now && !was:
			p.put("archived_at", ch.ArchivedAt, c.at)
			archiving = true
		case !now && was:
			p.put("archived_at", ch.ArchivedAt, int64(0))
			p.set["archived_at"] = nil
		}
	}
	if err := c.saveChat(ch, p, core.EventData{}); err != nil {
		return err
	}
	if archiving {
		return c.stopOpenRuns(ChatWork(ch))
	}
	return nil
}

type chatArgs struct {
	ID string `json:"id" quadit:"required,handler"`
}

func chatDelete(c *cx, a chatArgs) error {
	if err := c.noAgentKeeps(); err != nil {
		return err
	}
	ch, err := c.liveChat("id", a.ID)
	if err != nil {
		return err
	}
	if err := c.chatIsPersons(ch); err != nil {
		return err
	}
	p := newPatch()
	p.put("deleted_at", int64(0), c.at)
	p.set["deleted_by"] = c.actor.UserID
	if err := c.saveChat(ch, p, core.EventData{Deleted: true}); err != nil {
		return err
	}
	// Its open runs are asked to stop: there is nobody to answer.
	return c.stopOpenRuns(ChatWork(ch))
}

func chatRestore(c *cx, a chatArgs) error {
	if err := c.noAgentKeeps(); err != nil {
		return err
	}
	ch, err := c.anyChat("id", a.ID)
	if err != nil {
		return err
	}
	if err := c.chatIsPersons(ch); err != nil {
		return err
	}
	if ch.DeletedAt == 0 {
		c.ref, c.key = string(ch.ID), ch.Key()
		return nil // not in the trash: nothing to do
	}
	if ch.Standing {
		n, err := c.tx.Count(c.ctx, "chats",
			store.Eq("created_by", ch.CreatedBy),
			store.Eq("agent_id", ch.AgentID),
			store.Eq("standing", true),
			store.Null("deleted_at"))
		if err != nil {
			return err
		}
		if n > 0 {
			return conflictErr("you already have a standing chat with this agent: delete it first to restore %s", ch.Key())
		}
	}
	p := newPatch()
	p.put("deleted_at", ch.DeletedAt, int64(0))
	p.set["deleted_at"], p.set["deleted_by"] = nil, nil
	return c.saveChat(ch, p, core.EventData{Restored: true})
}

// saveChat writes a chat patch and emits chat.updated with the changes:
// chat.deleted into the trash, chat.restored with the whole row out of it.
// A chat's own fields changing counts as activity in it.
func (c *cx) saveChat(ch core.Chat, p *patch, extra core.EventData) error {
	c.ref, c.key = string(ch.ID), ch.Key()
	if p.empty() {
		return nil
	}
	seq := c.tx.NextSeq()
	p.set["updated_seq"], p.set["activity_seq"] = seq, seq
	if _, err := c.tx.Update(c.ctx, "chats", p.set, store.Eq("id", ch.ID)); err != nil {
		return err
	}
	data := extra
	key := ch.Key()
	data.ID, data.Key, data.Changes = string(ch.ID), &key, p.changes
	if data.Restored {
		var now core.Chat
		if err := c.tx.Get(c.ctx, &now, store.Eq("id", ch.ID)); err != nil {
			return err
		}
		data.Row = now
	}
	typ := "chat.updated"
	switch {
	case data.Deleted:
		typ = "chat.deleted"
	case data.Restored:
		typ = "chat.restored"
	}
	return c.emit(event{seq: seq, typ: typ, entity: "chat", entityID: string(ch.ID), place: inChat(ch), data: data})
}

// touchWork records that something happened inside a task or a chat.
func (c *cx) touchWork(w Work, seq int64) error {
	if w.IsChat() {
		_, err := c.tx.Update(c.ctx, "chats", map[string]any{"activity_seq": seq}, store.Eq("id", w.ID))
		return err
	}
	return c.touchTask(w.ID, seq)
}

// chatIsPersons refuses an agent's (a run's) renaming, archiving,
// deleting or restoring of a chat: that is for people. A caller who may
// not reach the chat's project is told that first.
func (c *cx) chatIsPersons(ch core.Chat) error {
	if err := c.mayWriteIn(ch.ProjectID); err != nil {
		return err
	}
	return c.noAgentKeeps()
}

// noAgentKeeps refuses an agent, in a run or not, what only a chat's
// person does to it: asked before the chat is looked up, so that the
// refusal is the same whichever chat is named.
func (c *cx) noAgentKeeps() error {
	if c.run != nil || c.actor.Kind == core.KindAgent {
		return forbidden("an agent cannot make %s: a chat is its person's to keep", c.change.Type)
	}
	return nil
}

// anyChat loads a chat by id or key (C-7, in any case), in the trash or
// not. A chat the caller may not reach is not found, in the words of one
// that is not there: one of a project its membership or its credential
// does not read, another chat than its run's (ChatReach), and for an
// agent outside any run, every chat but its own (a chat has one agent).
func (c *cx) anyChat(field, ref string) (core.Chat, error) {
	ch, err := findChat(c.ctx, c.tx, field, ref)
	if err != nil {
		return ch, err
	}
	if !c.reachesChat(ch) {
		return ch, ChatNotFound(field, ref)
	}
	return ch, nil
}

// reachesChat says whether the caller reaches chat ch: for a projectless
// chat (C18b), only its starter and its own agent in its own run (OwnChat);
// for a project chat, its project read by both the member and the
// credential, ChatReach for a run, and for an agent outside a run its own
// chats alone.
func (c *cx) reachesChat(ch core.Chat) bool {
	if c.system {
		return true
	}
	var runThread core.ThreadID
	if c.run != nil {
		runThread = c.run.ThreadID
	}
	if ch.ProjectID == "" {
		return OwnChat(c.actor.UserID, runThread, ch)
	}
	return c.actor.Scope.MayRead(ch.ProjectID) && c.scope.MayRead(ch.ProjectID) && ChatReach(runThread, ch.ThreadID) &&
		(c.actor.Kind != core.KindAgent || c.run != nil || ch.AgentID == c.actor.UserID)
}

// OwnChat is the reach rule for a chat with no project (C18b): only its
// starter (outside a run credential), or its own agent acting with a run
// credential on this chat's thread. Admins and owners have no exception.
func OwnChat(userID string, runThread core.ThreadID, ch core.Chat) bool {
	if ch.ProjectID != "" {
		return true
	}
	if runThread != "" {
		return runThread == ch.ThreadID && ch.AgentID == userID
	}
	return ch.CreatedBy == userID
}

// ChatReach is the one rule of what a run's credential reaches of chats,
// besides the projects it reads: its own run's chat alone. runThread is
// the thread of the run the credential is for, "" for a credential of no
// run, which reaches every chat of a project it reads. Reads, the starting
// copy, the feed and changes all ask it.
func ChatReach(runThread, chat core.ThreadID) bool {
	return runThread == "" || runThread == chat
}

// ChatNotFound is the refusal of a chat that is not there, and of one the
// caller may not reach: the same words for both, so that a refusal does
// not tell one from the other.
func ChatNotFound(field, ref string) *Error {
	e := notFound("chat", ref)
	e.Field = field
	return e
}

// findChat loads a chat by its key (C-7, in any case) or id, in the trash
// or not; field names the argument in a refusal.
func findChat(ctx context.Context, db store.DB, field, ref string) (core.Chat, error) {
	var ch core.Chat
	var cond store.Cond
	if n, ok := core.ChatNumber(ref); ok {
		cond = store.Eq("number", n)
	} else if isID(ref) {
		cond = store.Eq("id", ref)
	} else {
		return ch, invalid(field, "%q is not a chat: use its key (C-7) or id", ref)
	}
	there, err := store.Find(ctx, db, &ch, cond)
	if err != nil {
		return ch, err
	}
	if !there {
		return ch, ChatNotFound(field, ref)
	}
	return ch, nil
}

// liveChat loads a chat that is not in the trash.
func (c *cx) liveChat(field, ref string) (core.Chat, error) {
	ch, err := c.anyChat(field, ref)
	if err != nil {
		return ch, err
	}
	if ch.DeletedAt != 0 {
		return ch, conflictErr("chat %s is in the trash; restore it first", ch.Key())
	}
	return ch, nil
}

// notAChatRef refuses a chat's key given where a task is asked for,
// naming the argument a chat goes in.
func notAChatRef(field, ref string) *Error {
	if _, ok := core.ChatNumber(ref); !ok {
		return nil
	}
	e := invalid(field, "%s is a chat, not a task: send it as chat", strings.ToUpper(strings.TrimSpace(ref)))
	e.Reason = ReasonChat
	return e
}
