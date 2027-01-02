// message.*: messages in threads: of tasks, chats, pages and epics.

package engine

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("message.create", core.RoleMember, commentCreate)
	register("message.update", core.RoleMember, commentUpdate)
	register("message.delete", core.RoleMember, commentDelete)
}

type commentCreateArgs struct {
	ID   string `json:"id"`
	Task string `json:"task"`
	Chat string `json:"chat"`
	Doc  string `json:"doc"`
	Epic string `json:"epic"`
	Body string `json:"body" quadit:"required,handler"`
	// What the comment is about, when it is not the task or doc as a whole.
	Decision string `json:"decision"`
	Option   string `json:"option"`
	Block    string `json:"block"`
	Parent   string `json:"parent"` // the comment this replies to
	// Agent, in a chat, is who the words are for (@handle or id): refused
	// (agent_changed) when another agent answers there by now.
	Agent string `json:"agent"`
	// A thread on words of a page: the words (quote) in block, and where
	// they are: start and end, in characters of the block's text (a
	// mention counting as its @handle), end in end_block when they run on
	// past block. With quote alone they are found in the block; occurrence
	// (1 for the first) says which when they are there more than once.
	Quote      string   `json:"quote"`
	Start      Opt[int] `json:"start"`
	End        Opt[int] `json:"end"`
	EndBlock   string   `json:"end_block"`
	Occurrence int      `json:"occurrence"`
	// Kind "result" is what an agent delivers: the body says what was done
	// and evidence says how it was checked.
	Kind        string         `json:"kind"`
	Evidence    *core.Evidence `json:"evidence"`
	Attachments []attachArgs   `json:"attachments"`
	// WaitingOn hands the task to someone in the same change. A result with
	// no waiting_on goes back to whoever answered the last decision.
	WaitingOn     Opt[string] `json:"waiting_on"`
	WaitingOnNote string      `json:"waiting_on_note"`
}

// commentCreate adds a comment: to a page or one of its blocks, to an
// epic, or to a task or a decision or option on it.
func commentCreate(c *cx, a commentCreateArgs) error {
	cid, err := c.claimID("id", "message", a.ID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(a.Body) == "" {
		return invalid("body", "a comment needs text")
	}
	kind, err := commentKind(a)
	if err != nil {
		return err
	}
	if err := oneOwner(a); err != nil {
		return err
	}
	cm := core.Message{ID: cid, WorkspaceID: c.ws, Kind: kind, Extras: core.MessageExtras{Evidence: a.Evidence}, AuthorID: c.actor.UserID, Body: a.Body, CreatedAt: c.at}
	if c.schedule != nil {
		cm.ScheduleID = c.schedule.ID
	}
	if a.Parent != "" {
		if err := c.replyTo(&cm, &a); err != nil {
			return err
		}
	}
	if a.Epic != "" {
		return c.epicComment(cm, a)
	}
	if a.Doc != "" || (a.Block != "" && a.Task == "" && a.Chat == "") {
		return c.docComment(cm, a)
	}
	thread := cm
	w, err := c.commentSubject(&cm, a)
	if err != nil {
		return err
	}
	if err := inThread(thread, w.ThreadID); err != nil {
		return err
	}
	return c.workMessage(cm, w, a)
}

// oneOwner refuses a message named in more than one place (5.1: at most
// one owner argument), and an anchor named with an owner it cannot be in:
// a block is a page's, a decision or an option a task's or a chat's.
func oneOwner(a commentCreateArgs) error {
	var named []string
	for _, o := range []struct{ field, ref string }{{"task", a.Task}, {"chat", a.Chat}, {"doc", a.Doc}, {"epic", a.Epic}} {
		if o.ref != "" {
			named = append(named, o.field)
		}
	}
	if len(named) > 1 {
		return invalid(named[1], "a message is in one place: give one of task, chat, doc or epic, not %s", strings.Join(named, " and "))
	}
	if a.Block != "" && (a.Task != "" || a.Chat != "" || a.Epic != "") {
		return invalid("block", "a block is a page's: give it with doc, or alone")
	}
	for _, anchor := range []struct{ field, ref string }{{"decision", a.Decision}, {"option", a.Option}} {
		if anchor.ref != "" && (a.Doc != "" || a.Epic != "" || a.Block != "") {
			return invalid(anchor.field, "a %s is a task's or a chat's: give it with task or chat, or alone", anchor.field)
		}
	}
	return nil
}

// commentKind is the kind of a new comment: the one given, or else a result
// when it comes with evidence and a plain comment when not.
func commentKind(a commentCreateArgs) (string, error) {
	kind := a.Kind
	if kind == "" {
		kind = core.MessagePlain
		if a.Evidence != nil {
			kind = core.MessageResult
		}
	}
	if kind != core.MessagePlain && kind != core.MessageResult {
		return "", oneOf("kind", "kind", a.Kind, []string{core.MessagePlain, core.MessageResult})
	}
	return kind, nil
}

// replyTo makes a comment a reply. It joins its parent's thread, and where
// the caller named nothing it is about what the parent is about.
func (c *cx) replyTo(cm *core.Message, a *commentCreateArgs) error {
	parent, err := loadLive[core.Message](c, "message", "parent", a.Parent)
	if err != nil {
		return err
	}
	cm.ParentID = parent.ID
	root := parent
	if parent.ParentID != "" {
		cm.ParentID = parent.ParentID // threads are one level deep
		if _, err := store.Find(c.ctx, c.tx, &root, store.Eq("id", parent.ParentID)); err != nil {
			return err
		}
		// A root in the trash with live replies (an archive or an import
		// may hold one) heads no new reply: its thread goes to its first
		// live reply first, as a deletion does, and the reply answers that.
		if root.DeletedAt != 0 {
			row, err := c.commentTarget(root)
			if err != nil {
				return err
			}
			head, ok, err := c.promoteReplies(root, row)
			if err != nil {
				return err
			}
			if ok {
				root, cm.ParentID = head, head.ID
			}
		}
	}
	// The reply is where its thread is; the task, chat, page or epic the
	// caller names is checked against this once it is found (inThread).
	cm.ThreadID = parent.ThreadID
	if a.Task == "" && a.Chat == "" && a.Doc == "" && a.Epic == "" {
		o, err := c.readableOwner("parent", a.Parent, parent.ThreadID)
		if err != nil {
			return err
		}
		switch o.kind {
		case core.ThreadTask:
			a.Task = o.work.ID
		case core.ThreadChat:
			a.Chat = o.work.ID
		case core.ThreadEpic:
			a.Epic = o.epic.ID
		case core.ThreadDoc:
			a.Doc = o.doc.ID
		}
	}
	// A reply is on what its root is on, always: an anchor named with it
	// that is not the root's is refused, not obeyed.
	if err := c.rootsAnchor(root, *a); err != nil {
		return err
	}
	a.Decision, a.Option, a.Block = "", "", ""
	switch {
	case root.OptionID != "":
		a.Option = root.OptionID
	case root.DecisionID != "":
		a.Decision = root.DecisionID
	case root.BlockID != "":
		// The thread's block, even one taken out of the page since: a
		// thread outlives its block, and only a new one needs it there.
		cm.BlockID = root.BlockID
	}
	return nil
}

// rootsAnchor refuses a reply's decision, option or block that is not
// what its thread's root is on.
func (c *cx) rootsAnchor(root core.Message, a commentCreateArgs) error {
	refuse := func(field string) error {
		return invalid(field, "a reply is on what its thread is on: leave %s out, or name the thread's own", field)
	}
	if a.Option != "" {
		o, err := loadLive[core.Option](c, "option", "option", a.Option)
		if err != nil {
			return err
		}
		if o.ID != root.OptionID {
			return refuse("option")
		}
	}
	if a.Decision != "" {
		d, err := loadLive[core.Decision](c, "decision", "decision", a.Decision)
		if err != nil {
			return err
		}
		if d.ID != root.DecisionID {
			return refuse("decision")
		}
	}
	if a.Block != "" && a.Block != root.BlockID {
		return refuse("block")
	}
	return nil
}

// inThread refuses a reply put in another thread (th) than its parent is
// in, as a parent that is not there: the parent's page may be one the
// author cannot see. A comment that starts a thread is anywhere.
func inThread(cm core.Message, th core.ThreadID) error {
	if cm.ParentID == "" || cm.ThreadID == th {
		return nil
	}
	e := notFound("message", cm.ParentID)
	e.Field = "parent"
	return e
}

// workMessage adds a message to a task or a chat (t), or to a decision or
// an option there, tells the people it concerns and hands the task on. An
// agent is told only of a message for it: one that mentions it, hands it
// the task or is on a task it follows by choice; or a person's message
// that mentions nobody, on work that is with the agent, on an open question
// it asked, or in a thread it wrote in.
func (c *cx) workMessage(cm core.Message, t Work, a commentCreateArgs) error {
	before := c.tx.Seq()
	if t.IsChat() && a.WaitingOn.Set {
		return invalid("waiting_on", "a chat waits on no one: hand a task on instead")
	}
	cm.ThreadID = t.ThreadID
	seq := c.tx.NextSeq()
	cm.CreatedSeq, cm.UpdatedSeq = seq, seq
	if err := c.tx.Insert(c.ctx, cm); err != nil {
		return alreadyInUse(err, "id", cm.ID)
	}
	atts, err := c.attachAll(cm, a.Attachments)
	if err != nil {
		return err
	}
	// A comment is activity on its task: this is what lets "what is new on
	// my tasks" see it.
	if err := c.touchWork(t, seq); err != nil {
		return err
	}
	data := core.EventData{Row: cm, Key: &t.Key, Attachments: atts}
	c.ref, c.key = cm.ID, t.Key
	if err := c.emit(event{seq: seq, typ: "message.created", entity: "message", entityID: cm.ID, place: t.place(), data: data}); err != nil {
		return err
	}
	mentioned, err := c.commentReaches(cm, t)
	if err != nil {
		return err
	}
	note := core.NoteComment
	if cm.Kind == core.MessageResult {
		note = core.NoteResult
	}
	if t.Task != nil {
		if err := c.handOn(cm, *t.Task, a, note); err != nil {
			return err
		}
	}
	// A person's comment reaches whom the task is with, whether or not they
	// follow it: its assignee, whoever it waits on, and whoever asked the
	// open question it is on; an agent among them when the comment is for
	// it (notFor). An agent's reaches only its
	// followers, and whom it mentions or hands the task to.
	what := about{entity: "message", id: cm.ID, text: cm.Body}
	// A run's reply is for the person the run was for.
	if cm.RunID != "" && c.run != nil {
		if err := c.notifyTask(c.run.AskedBy, note, t, what); err != nil {
			return err
		}
	}
	if c.actor.Kind != core.KindAgent {
		asker, err := c.askerToAnswer(cm, t)
		if err != nil {
			return err
		}
		for _, with := range []string{t.AssigneeID, t.WaitingOnID, asker} {
			skip, err := c.notFor(with, mentioned)
			if err != nil {
				return err
			}
			// In a chat every person's message is for its agent, whoever
			// it mentions.
			if skip && (!t.IsChat() || with != t.AssigneeID) {
				continue
			}
			if err := c.notifyTask(with, note, t, what); err != nil {
				return err
			}
		}
	}
	if t.Task != nil && cm.Kind != core.MessageResult && len(mentioned) == 0 {
		if err := c.chatSendsBack(*t.Task, note, what); err != nil {
			return err
		}
	}
	if err := c.notifyWatchers(t, note, what); err != nil {
		return err
	}
	if err := c.readWrittenOn(t.ThreadID, before); err != nil {
		return err
	}
	// A result moves on from the author's answers sent back, and is told
	// to the chats that handed the task off.
	if cm.Kind == core.MessageResult {
		if err := c.settleSentBack(t); err != nil {
			return err
		}
	}
	if t.IsChat() {
		return nil // a chat is not searched for, nor what is said in it
	}
	if cm.Kind == core.MessageResult {
		if err := c.outcomeOfResult(*t.Task); err != nil {
			return err
		}
	}
	return c.index(taskCommentEntry(*t.Task, cm))
}

// attachAll attaches the files given with message cm, on it. A file given
// with a message is shown on that message alone: one that names a place of
// its own (a task, a chat, a page, a message, a decision, an option) is
// refused, not quietly put on the message.
func (c *cx) attachAll(cm core.Message, files []attachArgs) ([]core.Attachment, error) {
	for _, aa := range files {
		for _, named := range []struct{ field, ref string }{{"task", aa.Task}, {"chat", aa.Chat}, {"doc", aa.Doc}, {"message", aa.Message}, {"decision", aa.Decision}, {"option", aa.Option}} {
			if named.ref != "" {
				return nil, invalid("attachments", "a file given with a message is shown on that message: leave %s out of attachments[]", named.field)
			}
		}
	}
	var atts []core.Attachment
	for _, aa := range files {
		at, err := c.attach(aa, core.Attachment{ThreadID: cm.ThreadID, MessageID: cm.ID})
		if err != nil {
			return nil, err
		}
		atts = append(atts, at)
	}
	return atts, nil
}

// commentSubject works out what a message on a task or a chat is about:
// an option, a decision, or the task or chat itself. A decision or an
// option says its thread, and an owner named with it must be that
// thread's; a reply's parent says it too.
func (c *cx) commentSubject(cm *core.Message, a commentCreateArgs) (Work, error) {
	if a.Option != "" {
		o, err := loadLive[core.Option](c, "option", "option", a.Option)
		if err != nil {
			return Work{}, err
		}
		if a.Decision != "" {
			d, err := loadLive[core.Decision](c, "decision", "decision", a.Decision)
			if err != nil {
				return Work{}, err
			}
			if d.ID != o.DecisionID {
				return Work{}, invalid("option", "that option is another decision's: give the option alone")
			}
		}
		cm.OptionID, a.Decision = o.ID, o.DecisionID
	}
	var decision core.Decision
	if a.Decision != "" {
		var err error
		if decision, err = loadLive[core.Decision](c, "decision", "decision", a.Decision); err != nil {
			return Work{}, err
		}
		cm.DecisionID = decision.ID
	}
	var w Work
	switch {
	case a.Chat != "":
		if a.Task != "" {
			return Work{}, invalid("chat", "a message is in one place: give task or chat")
		}
		ch, err := c.chat("chat", a.Chat)
		if err != nil {
			return Work{}, err
		}
		w = ChatWork(ch)
	case a.Task != "":
		t, err := c.task("task", a.Task)
		if err != nil {
			return Work{}, err
		}
		w = TaskWork(t)
	case decision.ID != "":
		o, err := c.readableOwner("decision", a.Decision, decision.ThreadID)
		if err != nil {
			return Work{}, err
		}
		w = o.work
	default:
		return Work{}, invalid("task", "say where the comment goes: task, chat, doc or epic")
	}
	if decision.ID != "" && decision.ThreadID != w.ThreadID {
		return Work{}, invalid("decision", "that decision belongs to another %s", w.Kind())
	}
	return w, c.isAnswered(w, a.Agent)
}

// isAnswered refuses a person's message in chat w that no agent would
// answer, or, with agent given, that another than that one would.
func (c *cx) isAnswered(w Work, agent string) error {
	if !w.IsChat() {
		if agent != "" {
			return invalid("agent", "only a message in a chat is for an agent: on a task, mention it")
		}
		return nil
	}
	if c.actor.Kind == core.KindAgent {
		return nil
	}
	refuse := func(reason, format string, args ...any) error {
		return &Error{Code: CodeConflict, Reason: reason, Field: "chat", Message: fmt.Sprintf(format, args...)}
	}
	ch := *w.Chat
	if ch.AgentID == "" {
		return refuse(ReasonNoAgent, "%s has no agent to answer yet: choose one first (chat.set_agent)", ch.Key())
	}
	if agent != "" {
		meant, err := c.memberRef("agent", agent)
		if err != nil {
			return err
		}
		if meant.UserID != ch.AgentID {
			return refuse(ReasonAgentChanged, "@%s does not answer in %s now: another agent was chosen", meant.Handle, ch.Key())
		}
	}
	answers, err := c.memberRef("chat", ch.AgentID)
	if err == nil {
		err = c.canChat(answers, ch)
	}
	if isRefusal(err) {
		return refuse(ReasonNoAgent, "the agent of %s cannot answer there now: choose another (chat.set_agent)", ch.Key())
	}
	return err
}

// commentReaches makes the author a follower of the task (a person; see
// watch), and those it mentions, and tells them and the ones it replies
// to. It returns the members it mentions. A run's last message mentions
// nobody: its words are the program's, said to no one in particular.
func (c *cx) commentReaches(cm core.Message, t Work) ([]core.Member, error) {
	if err := c.watch(c.actor.UserID, t.Kind(), t.ID); err != nil {
		return nil, err
	}
	mentioned, err := c.link("message", cm.ID, t.Kind(), t.ID, cm.Body)
	if err != nil {
		return nil, err
	}
	if cm.RunID != "" {
		// Nor does it leave a mention behind: a reply in its thread by one
		// it named does not answer the agent and wake it.
		mentioned = nil
		if _, err := c.tx.Delete(c.ctx, "refs", store.Eq("from_id", cm.ID), store.Eq("to_type", "member")); err != nil {
			return nil, err
		}
	}
	// In a chat only its own agent answers: another agent named there is
	// neither told nor made a follower, so nothing starts for it.
	if t.IsChat() {
		mentioned = slices.DeleteFunc(mentioned, func(m core.Member) bool { return m.Kind == core.KindAgent && m.UserID != t.AssigneeID })
	}
	for _, m := range mentioned {
		if err := c.watch(m.UserID, t.Kind(), t.ID); err != nil {
			return nil, err
		}
		if err := c.notifyTask(m.UserID, core.NoteMentioned, t, about{entity: "message", id: cm.ID, text: cm.Body}); err != nil {
			return nil, err
		}
	}
	people, err := c.threadPeople(cm, mentioned)
	if err != nil {
		return nil, err
	}
	for _, p := range people {
		if t.IsChat() && p != t.AssigneeID {
			if agent, err := c.isAgent(p); err != nil || agent {
				if err != nil {
					return nil, err
				}
				continue // in a chat only its own agent answers
			}
		}
		if err := c.notifyTask(p, core.NoteReplied, t, about{entity: "message", id: cm.ID, text: cm.Body}); err != nil {
			return nil, err
		}
	}
	return mentioned, nil
}

// notFor reports whether a comment, which mentions the members given, is
// not for a member who would be told of it only because the task is with
// them or they wrote earlier in its thread. It is always for a person. It
// is for an agent only when it is a person's comment that mentions nobody:
// a comment that mentions members is for them, and an agent's comment is
// for the agents it mentions or hands the task to, so that an agent is
// woken only for what is asked of it, and two agents do not keep answering
// each other. (A chat sending back a task it handed off asks: chatSendsBack.)
func (c *cx) notFor(userID string, mentioned []core.Member) (bool, error) {
	named := slices.ContainsFunc(mentioned, func(m core.Member) bool { return m.UserID != c.actor.UserID })
	if c.actor.Kind != core.KindAgent && !named {
		return false, nil
	}
	return c.isAgent(userID)
}

// chatSendsBack tells the agent task t is with of a comment that names nobody
// when a chat that handed t off makes it while t is open: it says what is
// still missing, and the agent goes on with that, the chat's own agent too.
func (c *cx) chatSendsBack(t core.Task, note string, what about) error {
	if c.run == nil || t.AssigneeID == "" || t.ThreadID == c.run.ThreadID {
		return nil
	}
	rows, err := c.handoffsOn(t.ID)
	if err != nil || !slices.ContainsFunc(rows, func(h core.Handoff) bool { return h.ThreadID == c.run.ThreadID }) {
		return err
	}
	// The comment itself may have changed whom the task waits on.
	if err := c.tx.Get(c.ctx, &t, store.Eq("id", t.ID)); err != nil {
		return err
	}
	if left, err := c.leftOpen(t); err != nil || !left {
		return err
	}
	if agent, err := c.isAgent(t.AssigneeID); err != nil || !agent {
		return err
	}
	self := c.selfNotify
	defer func() { c.selfNotify = self }()
	c.selfNotify = true
	return c.notifyTask(t.AssigneeID, note, TaskWork(t), what)
}

// threadPeople are those a reply, which mentions the members given,
// answers: whoever wrote in its thread before it, the first comment's
// author and each earlier reply's, once each, an agent among them only
// when the reply is for it (notFor) or it asked the reply's author there
// by mention: the one who asked hears the answer, and the answer to that
// is the asker's alone to make. A comment that starts a thread answers
// nobody.
func (c *cx) threadPeople(cm core.Message, mentioned []core.Member) ([]string, error) {
	if cm.ParentID == "" {
		return nil, nil
	}
	var earlier []core.Message
	if err := c.tx.List(c.ctx, &earlier, store.Q{Where: []store.Cond{store.Either(store.Eq("id", cm.ParentID), store.Eq("parent_id", cm.ParentID)),
		store.Ne("id", cm.ID), store.Live}, Order: "created_seq"}); err != nil {
		return nil, err
	}
	ids := make([]string, len(earlier))
	for i, e := range earlier {
		ids[i] = e.ID
	}
	var asks []core.Ref
	if err := c.tx.List(c.ctx, &asks, store.Where(store.In("from_id", ids), store.Eq("to_id", c.actor.UserID))); err != nil {
		return nil, err
	}
	var people []string
	for _, e := range earlier {
		if slices.Contains(people, e.AuthorID) {
			continue
		}
		skip, err := c.notFor(e.AuthorID, mentioned)
		if err != nil {
			return nil, err
		}
		asked := slices.ContainsFunc(asks, func(r core.Ref) bool { return r.FromID == e.ID })
		if !skip || asked {
			people = append(people, e.AuthorID)
		}
	}
	return people, nil
}

// handOn hands the task on with a comment: where the caller said, or for a
// result, back to whoever answered last.
func (c *cx) handOn(cm core.Message, t core.Task, a commentCreateArgs, note string) error {
	var err error
	handTo, handNote := "", a.WaitingOnNote
	switch {
	case a.WaitingOn.Set && isOutside(a.WaitingOn.V):
		// The next move is nobody's here: the note says what it waits for.
		if err := checkOutsideNote(a.WaitingOnNote); err != nil {
			return err
		}
		if err := c.setWaitingOutside(t, a.WaitingOnNote); err != nil {
			return err
		}
	case a.WaitingOn.Set && !a.WaitingOn.Null && a.WaitingOn.V != "":
		if handTo, err = c.personOnTask("waiting_on", a.WaitingOn.V, t); err != nil {
			return err
		}
	case a.WaitingOn.Set:
		if err := c.setWaitingOn(t, "", ""); err != nil {
			return err
		}
	case cm.Kind == core.MessageResult:
		var ds []core.Decision
		// The last who answered a question here (picked, or sent back): not
		// one who closed one as no longer needed.
		if err := c.tx.List(c.ctx, &ds, store.Q{Where: []store.Cond{store.Eq("thread_id", t.ThreadID), store.In("state", []string{core.StatePicked, core.StateSentBack}),
			store.NotNull("decided_by"), store.Live},
			Order: "-updated_seq", Limit: 1}); err != nil {
			return err
		}
		// What a goal's check found is its chat's to hear, not for who
		// answered a question of it to look at.
		check, err := c.checkedBy(t)
		if err != nil {
			return err
		}
		if check == nil && len(ds) > 0 && ds[0].DecidedBy != c.actor.UserID {
			handTo = ds[0].DecidedBy
		} else if t.CreatedBy != c.actor.UserID {
			hears, err := c.chatHearsAsCreator(t)
			if err != nil {
				return err
			}
			if !hears {
				handTo = t.CreatedBy
			}
		}
		if handNote == "" {
			handNote = "review the result"
		}
	}
	if handTo != "" {
		if err := c.notifyTask(handTo, note, TaskWork(t), about{entity: "message", id: cm.ID, text: cm.Body}); err != nil {
			return err
		}
		if err := c.setWaitingOn(t, handTo, handNote); err != nil {
			return err
		}
	}
	return nil
}

// docComment adds a comment to a doc, one of its blocks or words of it,
// with its files. A thread on words puts its marker on them in the same
// change: only commenting is asked of the author, not editing the page.
func (c *cx) docComment(cm core.Message, a commentCreateArgs) error {
	onWords := a.Quote != "" || a.Start.Set || a.Occurrence != 0
	if onWords && cm.ParentID != "" {
		return invalid("quote", "a reply is on its thread's words; start a thread of its own on other words")
	}
	if onWords && a.Block == "" {
		return invalid("block", "give the block the words are in")
	}
	var b core.Block
	if a.Block != "" {
		var err error
		if b, err = loadLive[core.Block](c, "block", "block", a.Block); err != nil {
			return err
		}
		cm.BlockID = b.ID
		if a.Doc == "" {
			a.Doc = b.DocID
		}
	}
	doc, err := c.loadDoc("doc", a.Doc)
	if err != nil {
		return err
	}
	// A block of another page is answered as one that is not there: that
	// page may be one the author cannot see.
	if a.Block != "" && b.DocID != doc.ID {
		e := notFound("block", a.Block)
		e.Field = "block"
		return e
	}
	if err := inThread(cm, doc.ThreadID); err != nil {
		return err
	}
	var marks *editor
	if onWords {
		rows, err := LoadBlocks(cxLister{c}, doc.ID)
		if err != nil {
			return err
		}
		marks = newEditor(c, doc, rows)
		parts, quote, err := c.selection(marks, a)
		if err != nil {
			return err
		}
		if err := markSelection(marks, parts, cm.ID); err != nil {
			return err
		}
		cm.Quote, cm.BlockID = quote, parts[0].block
	}
	cm.ThreadID = doc.ThreadID
	seq := c.tx.NextSeq()
	cm.CreatedSeq, cm.UpdatedSeq = seq, seq
	if err := c.tx.Insert(c.ctx, cm); err != nil {
		return alreadyInUse(err, "id", cm.ID)
	}
	// Files given with the comment are on the comment, and are seen where
	// the page is: their rows say no task, and the comment's event, which
	// carries them, goes to those who may see the page.
	atts, err := c.attachAll(cm, a.Attachments)
	if err != nil {
		return err
	}
	c.ref = cm.ID
	if err := c.emit(event{seq: seq, typ: "message.created", entity: "message", entityID: cm.ID, place: inDoc(doc), audience: doc.OwnerID, data: core.EventData{Row: cm, Attachments: atts}}); err != nil {
		return err
	}
	if marks != nil {
		if err := c.writeMarks(doc, marks); err != nil {
			return err
		}
	}
	if err := c.watch(c.actor.UserID, "doc", doc.ID); err != nil {
		return err
	}
	mentioned, err := c.link("message", cm.ID, "doc", doc.ID, cm.Body)
	if err != nil {
		return err
	}
	n := core.Notification{ThreadID: doc.ThreadID, EntityType: "message", EntityID: cm.ID, Title: doc.Title, Snippet: cm.Body, Addressed: true}
	for _, m := range mentioned {
		if err := c.notify(m.UserID, core.NoteMentioned, n); err != nil {
			return err
		}
	}
	people, err := c.threadPeople(cm, mentioned)
	if err != nil {
		return err
	}
	for _, p := range people {
		if err := c.notify(p, core.NoteReplied, n); err != nil {
			return err
		}
	}
	var ws []core.Watcher
	if err := c.tx.List(c.ctx, &ws, store.Where(store.Eq("subject_type", "doc"), store.Eq("subject_id", doc.ID))); err != nil {
		return err
	}
	// Followers last, and not addressed: one already told above keeps that.
	n.Addressed = false
	for _, w := range ws {
		if err := c.notify(w.UserID, core.NoteComment, n); err != nil {
			return err
		}
	}
	return c.index(docCommentEntry(doc, cm))
}

// indexComment puts a comment as it is now into search, under its task,
// its epic or its page; one in a chat is not searched for.
func (c *cx) indexComment(cm core.Message) error {
	o, err := c.ownerOf(cm.ThreadID)
	if err != nil {
		return err
	}
	switch o.kind {
	case core.ThreadEpic:
		return c.index(epicCommentEntry(o.epic, cm))
	case core.ThreadDoc:
		return c.index(docCommentEntry(o.doc, cm))
	case core.ThreadTask:
		return c.index(taskCommentEntry(*o.work.Task, cm))
	}
	return nil
}

// taskCommentEntry is how search knows a comment on a task: by the task's
// key and title.
func taskCommentEntry(t core.Task, cm core.Message) store.SearchDoc {
	return store.SearchDoc{Kind: "message", EntityID: cm.ID, ScopeType: "task", ScopeID: t.ID, ProjectID: t.ProjectID, Title: t.Key + " " + t.Title, Body: cm.Body}
}

// docCommentEntry is how search knows a comment on a page: by the page's
// title, and only to those who may see the page.
func docCommentEntry(doc core.Doc, cm core.Message) store.SearchDoc {
	return store.SearchDoc{Kind: "message", EntityID: cm.ID, ScopeType: "doc", ScopeID: doc.ID, ProjectID: doc.ProjectID, AudienceID: doc.OwnerID, Title: doc.Title, Body: cm.Body}
}

// epicComment adds a comment to an epic, with its files, and tells those
// it mentions, those it answers in its thread, and the epic's watchers. It
// is a plain comment: a result, a hand-off and a run's last message are
// about a task, and a thread on words or a block is on a page. Writing it
// makes no one a watcher: watching an epic is hearing of all its tasks.
func (c *cx) epicComment(cm core.Message, a commentCreateArgs) error {
	if a.Task != "" || a.Chat != "" || a.Doc != "" {
		return invalid("epic", "a comment is on one thing: give task, chat, doc or epic")
	}
	if cm.Kind != core.MessagePlain || a.WaitingOn.Set || a.Decision != "" || a.Option != "" ||
		a.Block != "" || a.Quote != "" || a.Start.Set || a.Occurrence != 0 {
		return invalid("epic", "a comment on an epic is text and files; results, hand-offs, questions and threads on words are on tasks and pages")
	}
	e, err := c.readableEpic("epic", a.Epic)
	if err != nil {
		return err
	}
	if err := inThread(cm, e.ThreadID); err != nil {
		return err
	}
	cm.ThreadID = e.ThreadID
	seq := c.tx.NextSeq()
	cm.CreatedSeq, cm.UpdatedSeq = seq, seq
	if err := c.tx.Insert(c.ctx, cm); err != nil {
		return alreadyInUse(err, "id", cm.ID)
	}
	atts, err := c.attachAll(cm, a.Attachments)
	if err != nil {
		return err
	}
	c.ref = cm.ID
	if err := c.emit(event{seq: seq, typ: "message.created", entity: "message", entityID: cm.ID, place: inEpic(e), data: core.EventData{Row: cm, Attachments: atts}}); err != nil {
		return err
	}
	mentioned, err := c.link("message", cm.ID, "epic", e.ID, cm.Body)
	if err != nil {
		return err
	}
	n := epicNote(e, "message", cm.ID, cm.Body)
	n.Addressed = true
	for _, m := range mentioned {
		if err := c.notify(m.UserID, core.NoteMentioned, n); err != nil {
			return err
		}
	}
	people, err := c.threadPeople(cm, mentioned)
	if err != nil {
		return err
	}
	for _, p := range people {
		if err := c.notify(p, core.NoteReplied, n); err != nil {
			return err
		}
	}
	// Followers last, and not addressed: one already told above keeps that.
	if err := c.notifyEpicWatchers(core.NoteComment, e, n); err != nil {
		return err
	}
	return c.index(epicCommentEntry(e, cm))
}

// epicCommentEntry is how search knows a comment on an epic: by the epic's name.
func epicCommentEntry(e core.Epic, cm core.Message) store.SearchDoc {
	return store.SearchDoc{Kind: "message", EntityID: cm.ID, ScopeType: "epic", ScopeID: e.ID, ProjectID: e.ProjectID, Title: e.Name, Body: cm.Body}
}

// commentTarget names a comment's row for a save or a trash: its events
// belong to its thread's owner, with the task's or chat's key, and on a
// page only those who may see the page see them.
func (c *cx) commentTarget(cm core.Message) (target, error) {
	row := target{table: "messages", entity: "message", id: cm.ID}
	o, err := c.ownerInReach(cm.ThreadID, "message", cm.ID)
	if err != nil {
		return row, err
	}
	row.place, row.audience, row.extra.Key = o.place(), o.audience(), o.key()
	return row, nil
}

type commentUpdateArgs struct {
	ID       string      `json:"id" quadit:"required"`
	Body     Opt[string] `json:"body"`
	Resolved Opt[bool]   `json:"resolved"`
	// Evidence, given, is a result's evidence anew, by its author.
	Evidence *core.Evidence `json:"evidence"`
}

// commentUpdate edits a comment's text, by its author (an agent's, not
// while it waits for an agent's run), or resolves its thread or opens it
// again. A thread is resolved as a whole, and its first
// comment carries that: asked through a reply, it is done to the first.
func commentUpdate(c *cx, a commentUpdateArgs) error {
	cm, err := loadLive[core.Message](c, "message", "id", a.ID)
	if err != nil {
		return err
	}
	// Out of reach is as not there, before anything is said of it.
	row, err := c.commentTarget(cm)
	if err != nil {
		return err
	}
	if a.Body.Set {
		if cm.AuthorID != c.actor.UserID {
			return forbidden("only its author can edit a comment")
		}
		// A run's reply is its program's last message, as it was said.
		if cm.RunID != "" {
			return forbidden("an agent's reply is not edited: comment again instead")
		}
		if strings.TrimSpace(a.Body.V) == "" {
			return invalid("body", "a comment needs text; delete it instead")
		}
		// What waits for an agent's run asks with its asker's standing: an
		// agent does not change it unseen, it writes again.
		if t, isWork, err := WorkOf(c.ctx, c.tx, cm.ThreadID); err != nil {
			return err
		} else if c.actor.Kind == core.KindAgent && isWork {
			queued, err := c.reads().queued(t, store.Eq("entity_id", cm.ID))
			if err != nil {
				return err
			}
			if len(queued[cm.ID]) > 0 {
				return forbidden("this comment waits for an agent's run, which reads it as it is then: an agent does not edit it; write a new comment instead")
			}
		}
	}
	if a.Evidence != nil {
		if cm.AuthorID != c.actor.UserID {
			return forbidden("only its author can change a result's evidence")
		}
		if cm.Kind != core.MessageResult {
			return invalid("evidence", "evidence is a result's, and this message is not one: post the result with its evidence")
		}
	}
	if a.Evidence != nil && !reflect.DeepEqual(a.Evidence, cm.Extras.Evidence) {
		now := cm.Extras
		now.Evidence = a.Evidence
		p := newPatch()
		p.set["extras"] = now
		p.changes["extras"] = core.FieldChange{From: cm.Extras, To: now}
		if err := c.save(p, row); err != nil {
			return err
		}
	}
	if a.Resolved.Set {
		first := cm
		if cm.ParentID != "" {
			if first, err = loadLive[core.Message](c, "message", "id", cm.ParentID); err != nil {
				return err
			}
		}
		p := newPatch()
		p.setStamp("resolved_at", a.Resolved, first.ResolvedAt, c.at)
		thread := row
		thread.id = first.ID
		if err := c.save(p, thread); err != nil {
			return err
		}
	}
	if a.Body.Set {
		p := newPatch()
		p.setText("body", a.Body, &cm.Body)
		if !p.empty() {
			p.set["edited_at"] = c.at
			p.changes["edited_at"] = core.FieldChange{From: nullIfEmpty(cm.EditedAt), To: c.at}
			if err := c.save(p, row); err != nil {
				return err
			}
			if _, err := c.link("message", cm.ID, row.place.scopeType, row.place.scopeID, cm.Body); err != nil {
				return err
			}
			if err := c.indexComment(cm); err != nil {
				return err
			}
			if err := c.warnTaken(cm); err != nil {
				return err
			}
		}
	}
	c.ref = cm.ID
	return nil
}

// warnTaken says, of a comment a person just edited, which agents' runs
// had been handed it, as it was, and are not handed it again: the edit
// does not reach them.
func (c *cx) warnTaken(cm core.Message) error {
	if c.actor.Kind == core.KindAgent {
		return nil
	}
	t, isWork, err := WorkOf(c.ctx, c.tx, cm.ThreadID)
	if err != nil || !isWork {
		return err
	}
	var items []core.Notification
	if err := c.tx.List(c.ctx, &items, store.Where(store.Eq("entity_type", "message"), store.Eq("entity_id", cm.ID), store.NotNull("asked_by"))); err != nil || len(items) == 0 {
		return err
	}
	given, err := c.givenNow(t, items)
	if err != nil {
		return err
	}
	queued, err := c.reads().queued(t, store.Eq("entity_id", cm.ID))
	if err != nil {
		return err
	}
	var runIDs []string
	for _, n := range items {
		if n.RunID != "" {
			runIDs = append(runIDs, n.RunID)
		}
	}
	runs, err := store.ListIn[core.RunHead](c.ctx, c.tx, "id", runIDs, store.NotNull("claimed_at"))
	if err != nil {
		return err
	}
	took := given
	for _, run := range runs {
		if !slices.Contains(queued[cm.ID], run.AgentID) && !slices.Contains(took, run.AgentID) {
			took = append(took, run.AgentID)
		}
	}
	if len(took) == 0 {
		return nil
	}
	agents, err := store.ListIn[core.Member](c.ctx, c.tx, "user_id", took)
	if err != nil {
		return err
	}
	handles := make([]string, len(agents))
	for i, m := range agents {
		handles[i] = "@" + m.Handle
	}
	slices.Sort(handles)
	c.warn("taken: %s had taken this comment, as it was, before this edit; the edit does not reach them: send what changed in a new comment", strings.Join(handles, ", "))
	return nil
}

// givenNow are the agents at work on t that were given one of items as they
// work and whose program has not said yet that it took it.
func (c *cx) givenNow(t Work, items []core.Notification) ([]string, error) {
	working, err := c.reads().working(t)
	if err != nil {
		return nil, err
	}
	var agents []string
	for _, run := range working {
		if slices.ContainsFunc(items, func(n core.Notification) bool {
			return n.UserID == run.AgentID && n.RunID == "" && n.GivenAt != 0 && n.GivenAt >= run.ClaimedAt
		}) {
			agents = append(agents, run.AgentID)
		}
	}
	return agents, nil
}

// commentDelete moves a comment to the trash, and takes away what it
// mentioned. The thread a first comment
// started goes on without it: its first reply heads it, resolved or not as
// the thread was, and the other replies answer that one.
func commentDelete(c *cx, a idArgs) error {
	cm, err := loadLive[core.Message](c, "message", "id", a.ID)
	if err != nil {
		return err
	}
	// Out of reach is as not there, before anything is said of it.
	row, err := c.commentTarget(cm)
	if err != nil {
		return err
	}
	if cm.AuthorID != c.actor.UserID && !c.actor.Role.AtLeast(core.RoleAdmin) {
		return forbidden("only its author, or an admin, can delete a comment")
	}
	if err := c.tx.Unindex(c.ctx, cm.ID); err != nil {
		return err
	}
	if err := c.trash(row); err != nil {
		return err
	}
	// What it mentioned is mentioned no more: linked to an empty text, it
	// keeps no reference.
	if _, err := c.link("message", cm.ID, row.place.scopeType, row.place.scopeID, ""); err != nil {
		return err
	}
	if cm.ParentID != "" {
		return nil
	}
	if _, _, err := c.promoteReplies(cm, row); err != nil {
		return err
	}
	c.ref = cm.ID
	return nil
}

// promoteReplies gives the thread that root, deleted, headed to its first
// live reply: the new head carries what the thread is on (resolved or not,
// its decision, option, block, words and whether they were taken out), the
// other replies answer it, each on that same anchor, and the thread's
// marker in the page's words is renamed to it. It says the new head, as it
// now is, and false when no reply is live. row is where the replies'
// events belong.
func (c *cx) promoteReplies(root core.Message, row target) (core.Message, bool, error) {
	var replies []core.Message
	if err := c.tx.List(c.ctx, &replies, store.Q{Where: []store.Cond{store.Eq("parent_id", root.ID), store.Live}, Order: "created_seq"}); err != nil {
		return core.Message{}, false, err
	}
	if root.Quote != "" {
		// The thread's words keep its marker under its new head's id, or
		// lose it with the thread.
		heir := ""
		if len(replies) > 0 {
			heir = replies[0].ID
		}
		if err := c.rethread(root, heir); err != nil {
			return core.Message{}, false, err
		}
	}
	if len(replies) == 0 {
		return core.Message{}, false, nil
	}
	head := replies[0]
	for i, reply := range replies {
		p := newPatch()
		if i == 0 {
			p.put("parent_id", reply.ParentID, "")
			p.put("resolved_at", reply.ResolvedAt, root.ResolvedAt)
			p.put("quote", reply.Quote, root.Quote)
			p.put("detached_at", reply.DetachedAt, root.DetachedAt)
		} else {
			p.put("parent_id", reply.ParentID, head.ID)
		}
		// Every reply, the head too, is on what the thread is on.
		p.putRef("decision_id", reply.DecisionID, root.DecisionID)
		p.putRef("option_id", reply.OptionID, root.OptionID)
		p.putRef("block_id", reply.BlockID, root.BlockID)
		moved := row
		moved.id = reply.ID
		if err := c.save(p, moved); err != nil {
			return core.Message{}, false, err
		}
	}
	head.ParentID, head.ResolvedAt, head.Quote, head.DetachedAt = "", root.ResolvedAt, root.Quote, root.DetachedAt
	head.DecisionID, head.OptionID, head.BlockID = root.DecisionID, root.OptionID, root.BlockID
	return head, true, nil
}

// chatHearsAsCreator reports whether task t's creator is an agent of a
// chat that handed t off, the one that answers there now or the one that
// made t from there, or t is a goal's check, which Quadit made for the
// chat, and the chat will hear how t turns out (chatHears):
// what goes
// to it only as the task's creator (a result handed back) is then the
// chat's to hear, as its outcome (left open, with a result: at once, or
// when the run at work on the task ends, however it ends), and is neither
// handed to it nor put in its inbox, so that the same agent does not
// review the same work twice. Otherwise it is handed back as to any
// creator.
func (c *cx) chatHearsAsCreator(t core.Task) (bool, error) {
	rows, err := c.handoffsOn(t.ID)
	if err != nil || len(rows) == 0 {
		return false, err
	}
	checks, err := c.checkedBy(t)
	if err != nil {
		return false, err
	}
	for _, h := range rows {
		var chat core.Chat
		if err := c.tx.Get(c.ctx, &chat, store.Eq("thread_id", h.ThreadID)); err != nil {
			return false, err
		}
		if checks == nil && chat.AgentID != t.CreatedBy {
			if made, err := c.directHandoff(h, t.CreatedBy); err != nil {
				return false, err
			} else if !made {
				continue
			}
		}
		if hears, err := c.chatHears(chat, h.AskedBy, t.ProjectID); err != nil || hears {
			return hears, err
		}
	}
	return false, nil
}
