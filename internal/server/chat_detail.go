// One chat in full: GET /chats/C-7, as names for agents or as rows for the
// web app, and its twins of a task's reads (runs by id, the run outlook).

package server

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
)

// chatByRef loads a chat the caller may read (seesChat): one of a project
// it may read, and, read with a run's token, the run's own chat alone (an
// agent is in one chat at a time). Any other is answered in the words of
// one that is not there.
func (who *viewer) chatByRef(ctx context.Context, ref string) (core.Chat, error) {
	ch, err := who.resolver(ctx).Chat(ref)
	if err != nil {
		return ch, err
	}
	if !who.seesChat(ch) {
		return ch, engine.ChatNotFound("chat", ref)
	}
	return ch, nil
}

// chatOfPath is the request's chat, named by the path's {ref}.
func (x *c) chatOfPath() (core.Chat, error) {
	return x.chatByRef(x.ctx(), x.r.PathValue("ref"))
}

// chatMessagesShown is the most of a chat's messages one read gives, the
// latest; before= reads on from the oldest of them.
const chatMessagesShown = 100

// chatMessages are the latest chatMessagesShown messages of chat ch said
// before feed position before (0: the end), oldest first, and whether there
// are older ones. A run is given none from before the context was reset.
func (who *viewer) chatMessages(ctx context.Context, ch core.Chat, before int64) ([]core.Message, bool, error) {
	conds := []store.Cond{store.Eq("thread_id", ch.ThreadID), store.Live}
	if who.runThread != "" {
		conds = append(conds, store.Gt("created_seq", ch.ContextFromSeq))
	}
	if before > 0 {
		conds = append(conds, store.Lt("created_seq", before))
	}
	var messages []core.Message
	if err := who.db.List(ctx, &messages, store.Q{Where: conds, Order: "-created_seq,id", Limit: chatMessagesShown + 1}); err != nil {
		return nil, false, err
	}
	older := len(messages) > chatMessagesShown
	if older {
		messages = messages[:chatMessagesShown]
	}
	slices.Reverse(messages)
	return messages, older, nil
}

// chatDetail is a chat in its named form: the chat as GET /chats lists it,
// what is said in it, latest page first (Older: there is more before it),
// its decisions, its agent's runs, the tasks it handed off, what is posted
// in it at set times and the files on its messages.
type chatDetail struct {
	Chat      chatView       `json:"chat"`
	Messages  []commentView  `json:"messages,omitempty"`
	Older     bool           `json:"older,omitempty"`
	Decisions []decisionView `json:"decisions,omitempty"`
	Runs      []chatRunView  `json:"runs,omitempty"`
	Handoffs  []handoffView  `json:"handoffs,omitempty"`
	Schedules []scheduleView `json:"schedules,omitempty"`
	// Seq is the workspace's position when this was read.
	Seq int64 `json:"seq"`
}

// chatRunView is one of a chat's runs, named.
type chatRunView struct {
	ID     string `json:"id"`
	Agent  string `json:"agent"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	At     string `json:"at"`
}

// handoffView is a task a chat handed off: its key and title, how (made,
// or handed), how it turned out once it did, and the run that handed it.
type handoffView struct {
	Task    string `json:"task"`
	Title   string `json:"title"`
	How     string `json:"how"`
	Outcome string `json:"outcome,omitempty"`
	Run     string `json:"run,omitempty"`
}

// buildChatDetail builds one chat in its named form, with the page of its
// messages before feed position before (chatMessages); maxChars is where a long message is cut, as half of it is a task's
// comment's.
func (who *viewer) buildChatDetail(ctx context.Context, ch core.Chat, before int64, maxChars int) (chatDetail, error) {
	var d chatDetail
	names, err := who.names(ctx)
	if err != nil {
		return d, err
	}
	var ws core.Workspace
	if err := who.st.Get(ctx, &ws, store.Eq("id", who.ws.ID)); err != nil {
		return d, err
	}
	d.Seq = ws.Seq
	views, err := who.chatViews(ctx, []core.Chat{ch})
	if err != nil {
		return d, err
	}
	d.Chat = views[0]

	var decisions []core.Decision
	if err := who.db.List(ctx, &decisions, store.Q{Where: []store.Cond{store.Eq("thread_id", ch.ThreadID), store.Live}, Order: "rank"}); err != nil {
		return d, err
	}
	if d.Decisions, err = who.decisionViewsWithFiles(ctx, decisions); err != nil {
		return d, err
	}
	files, _, err := who.attachments(ctx, store.Eq("thread_id", ch.ThreadID))
	if err != nil {
		return d, err
	}
	where := map[string]string{}
	for _, dv := range d.Decisions {
		where[dv.ID] = fmt.Sprintf("decision %d", dv.N)
		for _, o := range dv.Options {
			where[o.ID] = fmt.Sprintf("option %d of decision %d", o.N, dv.N)
		}
	}
	messages, older, err := who.chatMessages(ctx, ch, before)
	if err != nil {
		return d, err
	}
	d.Older = older
	for _, m := range messages {
		v := commentView{ID: m.ID, Seq: m.CreatedSeq, By: names.handle(m.AuthorID), At: formatTime(m.CreatedAt), On: where[cmp.Or(m.OptionID, m.DecisionID)],
			ReplyTo: m.ParentID, Evidence: m.Extras.Evidence, Attachments: files[m.ID], Edited: m.EditedAt != 0}
		if m.Kind != core.MessagePlain {
			v.Kind = m.Kind
		}
		v.Body, v.Truncated = truncate(m.Body, maxChars/2)
		d.Messages = append(d.Messages, v)
	}

	runs, err := who.threadRuns(ctx, ch.ThreadID)
	if err != nil {
		return d, err
	}
	for _, r := range runs {
		d.Runs = append(d.Runs, chatRunView{ID: r.ID, Agent: names.handle(r.AgentID), State: r.State, Reason: r.Reason, At: formatTime(r.RequestedAt)})
	}
	if d.Handoffs, err = who.handoffViews(ctx, ch); err != nil {
		return d, err
	}
	var schedules []core.Schedule
	if err := who.db.List(ctx, &schedules, store.Q{Where: []store.Cond{store.Eq("chat_id", ch.ID), store.Live}, Order: "created_at,id"}); err != nil {
		return d, err
	}
	if d.Schedules, err = who.scheduleViews(ctx, schedules); err != nil {
		return d, err
	}
	return d, nil
}

// handoffViews are the tasks chat ch handed off that the viewer may read,
// in the order it did.
func (who *viewer) handoffViews(ctx context.Context, ch core.Chat) ([]handoffView, error) {
	var handoffs []core.Handoff
	if err := who.db.List(ctx, &handoffs, store.Q{Where: []store.Cond{store.Eq("thread_id", ch.ThreadID)}, Order: "created_at,id"}); err != nil {
		return nil, err
	}
	ids := make([]string, len(handoffs))
	for i, h := range handoffs {
		ids[i] = h.TaskID
	}
	tasks, err := store.ListIn[core.Task](ctx, who.db, "id", ids, store.Live)
	if err != nil {
		return nil, err
	}
	byID := map[string]core.Task{}
	for _, t := range tasks {
		if who.canProject(t.ProjectID) {
			byID[t.ID] = t
		}
	}
	var out []handoffView
	for _, h := range handoffs {
		if t, ok := byID[h.TaskID]; ok {
			out = append(out, handoffView{Task: t.Key, Title: t.Title, How: h.How, Outcome: h.Outcome, Run: h.RunID})
		}
	}
	return out, nil
}

// threadRuns are a thread's open runs, however many and old, and the
// newest taskRunsShown of those that ended, with those that wait stopped in
// circles, newest first.
func (who *viewer) threadRuns(ctx context.Context, th core.ThreadID) ([]core.Run, error) {
	var open, ended []core.Run
	if err := who.db.List(ctx, &open, store.Q{Where: []store.Cond{store.Eq("thread_id", th), store.In("state", core.OpenRunStates)}, Order: "-requested_at,id"}); err != nil {
		return nil, err
	}
	if err := who.db.List(ctx, &ended, store.Q{Where: []store.Cond{store.Eq("thread_id", th), store.NotIn("state", core.OpenRunStates)}, Order: "-requested_at,id",
		Limit: taskRunsShown}); err != nil {
		return nil, err
	}
	// What stopped in circles and waits for its person's Continue, however
	// old.
	var stopped []core.Run
	if err := who.db.List(ctx, &stopped, store.Q{Where: []store.Cond{store.Eq("thread_id", th), store.Eq("reason", core.RunCircles), store.Eq("moved", false)},
		Order: "-requested_at,id"}); err != nil {
		return nil, err
	}
	return mergeRuns(open, slices.Concat(ended, stopped)), nil
}

// chatRows is a chat with the rows that hang on it, as stored: what the
// web app reads, a task's rows' twin (taskRows), its messages a page at a
// time (chatMessages).
func (who *viewer) chatRows(ctx context.Context, ch core.Chat, before int64) (map[string]any, error) {
	messages, older, err := who.chatMessages(ctx, ch, before)
	if err != nil {
		return nil, err
	}
	runs, err := who.threadRuns(ctx, ch.ThreadID)
	if err != nil {
		return nil, err
	}
	waits, err := who.eng.RunsWaitFor(ctx, who.db, runs, who.now().UnixMilli())
	if err != nil {
		return nil, err
	}
	waits = who.seenWaits(waits)
	retry := map[string]bool{}
	if !who.readOnly {
		if retry, err = engine.RunsToRetry(ctx, who.db, who.member, runs, who.now().UnixMilli()); err != nil {
			return nil, err
		}
	}
	rows, err := who.askingMessages(ctx, engine.ChatWork(ch), messages)
	if err != nil {
		return nil, err
	}
	_, atts, err := who.attachments(ctx, store.Eq("thread_id", ch.ThreadID))
	if err != nil {
		return nil, err
	}
	var decisions []core.Decision
	if err := who.db.List(ctx, &decisions, store.Q{Where: []store.Cond{store.Eq("thread_id", ch.ThreadID), store.Live}, Order: "rank"}); err != nil {
		return nil, err
	}
	var handoffs []core.Handoff
	if err := who.db.List(ctx, &handoffs, store.Q{Where: []store.Cond{store.Eq("thread_id", ch.ThreadID)}, Order: "created_at,id"}); err != nil {
		return nil, err
	}
	return map[string]any{"chat": ch, "messages": rows, "older": older, "decisions": decisions, "attachments": atts, "runs": runs, "waits_for": waits,
		"retryable": slices.Sorted(maps.Keys(retry)), "handoffs": visibleHandoffs(ctx, who, handoffs)}, nil
}

// handleShowChat returns one chat with the latest of what was said in it,
// or with before=N the latest before feed position N. since=N returns
// only what happened in it after feed position N; raw=1 returns rows, for
// the web app.
func (s *Server) handleShowChat(x *c) error {
	ch, err := x.chatOfPath()
	if err != nil {
		return err
	}
	x.narrowedAlready()
	if since := x.intParam("since", -1); since >= 0 {
		if x.runThread != "" {
			since = max(since, int(ch.ContextFromSeq)) // as chatMessages
		}
		f := x.feed()
		f.After, f.ScopeType, f.ScopeID, f.Limit = int64(since), core.ThreadChat, string(ch.ID), sincePage+1
		evs, err := x.readFeed(x.ctx(), f)
		if err != nil {
			return err
		}
		page := eventPage{events: evs, seq: ch.ActivitySeq, next: "since"}
		if len(evs) > sincePage {
			page.events, page.more = evs[:sincePage], true
			page.seq = page.events[sincePage-1].Seq
		}
		return x.events(page)
	}
	if truthyParam(x.r.URL.Query(), "raw") {
		rows, err := x.chatRows(x.ctx(), ch, int64(x.intParam("before", 0)))
		if err != nil {
			return err
		}
		return x.ok(rows)
	}
	detail, err := x.buildChatDetail(x.ctx(), ch, int64(x.intParam("before", 0)), x.maxChars())
	if err != nil {
		return err
	}
	if x.wantText() {
		return x.text(detail.text())
	}
	return x.ok(detail)
}

// text is the chat in full as text: its line as a list gives it, the
// tasks it handed off, its schedules, its decisions and what is said in it.
func (d chatDetail) text() string {
	var b strings.Builder
	v := d.Chat
	fmt.Fprintf(&b, "%s  %s\n%s   seq: %d\n", v.Key, v.about(), v.answers(), d.Seq)
	for _, h := range d.Handoffs {
		fmt.Fprintf(&b, "handed off %s %s (%s", h.Task, h.Title, h.How)
		if h.Outcome != "" {
			fmt.Fprintf(&b, ", %s", h.Outcome)
		}
		b.WriteString(")\n")
	}
	for _, v := range d.Schedules {
		b.WriteString("schedule " + scheduleLine(v) + "\n")
	}
	for _, dv := range d.Decisions {
		b.WriteString(dv.text())
	}
	if len(d.Messages) > 0 {
		b.WriteString("--- messages\n")
		if d.Older {
			fmt.Fprintf(&b, "(older ones: before=%d)\n", d.Messages[0].Seq)
		}
		for _, m := range d.Messages {
			b.WriteString(m.text() + "\n")
		}
	}
	return b.String()
}

// handleChatRuns answers the runs of a chat named by ids=, a task's runs'
// twin (handleTaskRuns).
func (s *Server) handleChatRuns(x *c) error {
	ch, err := x.chatOfPath()
	if err != nil {
		return err
	}
	ids := splitList(x.r.URL.Query().Get("ids"))
	if len(ids) > taskRunsByID {
		return &engine.Error{Code: engine.CodeInvalid, Field: "ids", Message: fmt.Sprintf("at most %d runs at once; ask again for the rest", taskRunsByID)}
	}
	runs := []core.Run{}
	if len(ids) > 0 {
		if err := x.db.List(x.ctx(), &runs, store.Q{Where: []store.Cond{store.Eq("thread_id", ch.ThreadID), store.In("id", ids)}, Order: "-requested_at,id"}); err != nil {
			return err
		}
	}
	return x.ok(map[string]any{"runs": runs})
}

// handleChatRunOutlook answers what a message in the chat would start for
// agent= (defaulting to the chat's own agent), a task's outlook's twin
// (handleRunOutlook).
func (s *Server) handleChatRunOutlook(x *c) error {
	ch, err := x.chatOfPath()
	if err != nil {
		return err
	}
	agentRef := x.r.URL.Query().Get("agent")
	if agentRef == "" {
		agentRef = ch.AgentID
	}
	if agentRef == "" {
		return &engine.Error{Code: engine.CodeInvalid, Field: "agent", Reason: engine.ReasonNoAgent, Message: "no agent answers in " + ch.Key() + " yet: choose one, or name one with agent="}
	}
	return x.outlookOfAgent(ch.ProjectID, engine.ChatWork(ch), agentRef)
}
