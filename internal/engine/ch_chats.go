// chat.set_agent, chat.set_model, chat.reset: a chat (core.Chat) is made
// with its owner, a project or a person, as the owner's main one, and stays
// as long as the owner does: what people change of it is who answers, with
// what model and reasoning level, and where the agents' context starts. It
// has a thread like a task's: messages, runs and their transcripts,
// decisions, files on its messages. It is never a task to work on, list or
// plan.

package engine

import (
	"context"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("chat.set_agent", core.RoleMember, chatSetAgent)
	register("chat.set_model", core.RoleMember, chatSetModel)
	register("chat.reset", core.RoleMember, chatReset)
}

// ReasonChat refuses a change a chat does not take: it is not a task.
const ReasonChat = "chat"

// ReasonNoAgent refuses a message in a chat nobody chose an agent for, or
// whose agent can answer there no more.
const ReasonNoAgent = "no_agent"

// ReasonAgentChanged refuses a message written for an agent that does not
// answer in the chat now.
const ReasonAgentChanged = "agent_changed"

// openMainChat gives an owner its main chat, projectID's or personID's
// (one of the two), in the write that makes the owner; one that has it
// already (a member coming back) keeps it. It has no agent until a person
// chooses one.
func (c *cx) openMainChat(projectID, personID string) error {
	if _, there, err := MainChat(c.ctx, c.tx, projectID, personID); err != nil || there {
		return err
	}
	cid, err := c.claimID("id", "chat", "")
	if err != nil {
		return err
	}
	n, err := c.tx.Incr(c.ctx, "workspaces", "chat_counter", 1, store.Eq("id", c.ws))
	if err != nil {
		return err
	}
	seq := c.tx.NextSeq()
	ch := core.Chat{ID: core.ChatID(cid), WorkspaceID: c.ws, ProjectID: projectID, PersonID: personID, Main: true, Number: n,
		CreatedAt: c.at, CreatedSeq: seq, UpdatedSeq: seq, ActivitySeq: seq}
	if err := c.insertOwned(&ch); err != nil {
		return err
	}
	// The change's own ref and key stay the owner's.
	return c.asEngine(func() error {
		return c.emit(event{seq: seq, typ: "chat.created", entity: "chat", entityID: string(ch.ID), place: inChat(ch), data: core.EventData{Row: ch}})
	})
}

// MainChat is the main chat of an owner, projectID's or personID's (one of
// the two): the one place that says which of an owner's chats that is.
func MainChat(ctx context.Context, db store.DB, projectID, personID string) (core.Chat, bool, error) {
	var ch core.Chat
	owner := store.Eq("person_id", personID)
	if projectID != "" {
		owner = store.Eq("project_id", projectID)
	}
	there, err := store.Find(ctx, db, &ch, owner, store.Eq("main", true))
	return ch, there, err
}

type chatSetAgentArgs struct {
	ID    string `json:"id" quadit:"required,handler"`
	Agent string `json:"agent" quadit:"required,handler"`
}

// chatSetAgent makes an agent the one that answers in a chat from now on.
// A reply its agent of before is at goes on, and is posted; everything
// that waits for that agent there is the new one's (passOn). The new one's
// replies work as it is set, until a model is chosen for them.
func chatSetAgent(c *cx, a chatSetAgentArgs) error {
	ch, err := c.personsChat(a.ID)
	if err != nil {
		return err
	}
	agent, err := c.memberRef("agent", a.Agent)
	if err != nil {
		return err
	}
	if err := c.canChat(agent, ch); err != nil {
		return err
	}
	c.ref, c.key = string(ch.ID), ch.Key()
	if agent.UserID == ch.AgentID {
		return nil
	}
	before := ch.AgentID
	p := newPatch()
	p.putRef("agent_id", before, agent.UserID)
	if before != "" {
		// What the replies work with was chosen for the agent before.
		p.put("program", ch.Program, "")
		p.put("model", ch.Model, "")
		p.put("effort", ch.Effort, "")
	}
	if err := c.saveChat(&ch, p); err != nil || before == "" {
		return err
	}
	return c.passAll(ch, before)
}

type chatSetModelArgs struct {
	ID string `json:"id" quadit:"required,handler"`
	// Program, Model and Effort are what the replies work with; null or
	// default for as the agent is set, left out to stay.
	Program Opt[string] `json:"program"`
	Model   Opt[string] `json:"model"`
	Effort  Opt[string] `json:"effort"`
}

// chatSetModel sets the program, the model and the reasoning level of the
// replies in a chat, from the next one on.
func chatSetModel(c *cx, a chatSetModelArgs) error {
	ch, err := c.personsChat(a.ID)
	if err != nil {
		return err
	}
	own, err := c.programOf(ch.AgentID)
	if err != nil {
		return err
	}
	with, err := c.choose(own, ch.Chosen(), saidChoice{ifSaid(a.Program), ifSaid(a.Model), ifSaid(a.Effort)})
	if err != nil {
		return err
	}
	p := newPatch()
	p.put("program", ch.Program, with.Program)
	p.put("model", ch.Model, with.Model)
	p.put("effort", ch.Effort, with.Effort)
	return c.saveChat(&ch, p)
}

// canChat refuses an agent that could not answer in chat ch.
func (c *cx) canChat(agent core.Member, ch core.Chat) error {
	switch {
	case agent.Kind != core.KindAgent:
		return invalid("agent", "@%s is not an agent: a chat is with an agent", agent.Handle)
	case !agent.Scope.MayRead(ch.ProjectID):
		return invalid("agent", "@%s's access does not include this project, so it cannot chat about it", agent.Handle)
	case agent.SuspendedAt != 0:
		return invalid("agent", "@%s is suspended: it answers no chat until it is resumed", agent.Handle)
	case agent.Program == "":
		return invalid("agent", "@%s has no program to run: give it one in its settings first", agent.Handle)
	}
	return nil
}

type chatResetArgs struct {
	ID string `json:"id" quadit:"required,handler"`
}

// chatReset starts the agents' context in a chat afresh: the session of
// every agent there is given up, and none is given what was said before
// now: what was asked before asks nothing any more (askFacts.asks). People
// still read all of it. It is refused while a reply is in progress or
// waits to start, so that no message goes unanswered without a person
// having stopped its answer.
func chatReset(c *cx, a chatResetArgs) error {
	ch, err := c.personsChat(a.ID)
	if err != nil {
		return err
	}
	open, err := c.tx.Count(c.ctx, "runs", store.Eq("thread_id", ch.ThreadID), store.In("state", core.OpenRunStates))
	if err != nil {
		return err
	}
	if open > 0 {
		return conflictErr("a reply is in progress in %s or waits to start: stop it, or wait for it to end, and reset the context then", ch.Key())
	}
	if err := c.forgetSessions(store.Eq("thread_id", ch.ThreadID)); err != nil {
		return err
	}
	if err := c.waitsNoMore(ch.ThreadID, ""); err != nil {
		return err
	}
	p := newPatch()
	p.put("context_from_seq", ch.ContextFromSeq, c.tx.Seq())
	return c.saveChat(&ch, p)
}

// saveChat writes a patch of ch, reads the chat back into it and emits
// chat.updated with the changes.
func (c *cx) saveChat(ch *core.Chat, p *patch) error {
	c.ref, c.key = string(ch.ID), ch.Key()
	if p.empty() {
		return nil
	}
	seq := c.tx.NextSeq()
	p.set["updated_seq"], p.set["activity_seq"] = seq, seq
	if _, err := c.tx.Update(c.ctx, "chats", p.set, store.Eq("id", ch.ID)); err != nil {
		return err
	}
	if err := c.tx.Get(c.ctx, ch, store.Eq("id", ch.ID)); err != nil {
		return err
	}
	key := ch.Key()
	return c.emit(event{seq: seq, typ: "chat.updated", entity: "chat", entityID: string(ch.ID), place: inChat(*ch),
		data: core.EventData{ID: string(ch.ID), Key: &key, Changes: p.changes}})
}

// touchWork records that something happened inside a task or a chat.
func (c *cx) touchWork(w Work, seq int64) error {
	if w.IsChat() {
		_, err := c.tx.Update(c.ctx, "chats", map[string]any{"activity_seq": seq}, store.Eq("id", w.ID))
		return err
	}
	return c.touchTask(w.ID, seq)
}

// personsChat loads the chat a person changes. An agent, in a run or not,
// is refused before the chat is looked up, so that the refusal is the same
// whichever chat it names.
func (c *cx) personsChat(ref string) (core.Chat, error) {
	if c.run != nil || c.actor.Kind == core.KindAgent {
		return core.Chat{}, forbidden("an agent cannot make %s: who answers in a chat, and from where, is for people", c.change.Type)
	}
	ch, err := c.chat("id", ref)
	if err != nil {
		return ch, err
	}
	return ch, c.mayWriteIn(ch.ProjectID)
}

// chat loads a chat by id or key (C-7, in any case). One the caller may
// not reach (reachesChat) is not found, in the words of one that is not
// there.
func (c *cx) chat(field, ref string) (core.Chat, error) {
	ch, err := findChat(c.ctx, c.tx, field, ref)
	if err != nil {
		return ch, err
	}
	if !c.reachesChat(ch) {
		return ch, ChatNotFound(field, ref)
	}
	return ch, nil
}

// reachesChat says whether the caller reaches chat ch, to act in it: it
// reads it (ReadsChat), and an agent outside any run is the one that
// answers there.
func (c *cx) reachesChat(ch core.Chat) bool {
	if c.system {
		return true
	}
	var runThread core.ThreadID
	if c.run != nil {
		runThread = c.run.ThreadID
	}
	mayRead := func(projectID string) bool { return c.actor.Scope.MayRead(projectID) && c.scope.MayRead(projectID) }
	return ReadsChat(c.actor.UserID, runThread, mayRead, ch) &&
		(c.actor.Kind != core.KindAgent || c.run != nil || ch.AgentID == c.actor.UserID)
}

// ReadsChat is the one rule of who reads a chat: a project's, everyone who
// reads the project (mayRead); a person's, that person alone, admins and
// owners included in nobody else. With a run's credential, whose run is on
// runThread, it is the run's own chat alone, of either kind. Reads, the
// starting copy, the feed and changes all ask it.
func ReadsChat(userID string, runThread core.ThreadID, mayRead func(projectID string) bool, ch core.Chat) bool {
	if runThread != "" && runThread != ch.ThreadID {
		return false
	}
	if ch.ProjectID != "" {
		return mayRead(ch.ProjectID)
	}
	return runThread != "" || ch.PersonID == userID
}

// ChatNotFound is the refusal of a chat that is not there, and of one the
// caller may not reach: the same words for both, so that a refusal does
// not tell one from the other.
func ChatNotFound(field, ref string) *Error {
	e := notFound("chat", ref)
	e.Field = field
	return e
}

// findChat loads a chat by its key (C-7, in any case) or id; field names
// the argument in a refusal.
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
