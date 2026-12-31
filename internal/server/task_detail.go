// One task in full: GET /tasks/KEY, as names for agents or as rows for the web app.

package server

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
)

// buildTaskDetail builds everything about one task in its named form.
// maxChars is where a long description is cut, and half of it where a long
// comment is; 0 cuts nothing.
func (who *viewer) buildTaskDetail(ctx context.Context, t core.Task, maxChars int) (taskDetail, error) {
	var d taskDetail
	names, err := who.names(ctx)
	if err != nil {
		return d, err
	}

	// The task itself, and where the feed stands.
	var ws core.Workspace
	if err := who.st.Get(ctx, &ws, store.Eq("id", who.ws.ID)); err != nil {
		return d, err
	}
	d.Seq = ws.Seq
	tv, err := who.detailedTaskViews(ctx, []core.Task{t})
	if err != nil {
		return d, err
	}
	d.Task = tv[0]
	review, err := engine.ReviewOf(ctx, who.db, t, who.now().UnixMilli())
	if err != nil {
		return d, err
	}
	d.Review = reviewText(review, names)
	if d.WorksWith, err = who.worksWithText(ctx, t, names); err != nil {
		return d, err
	}
	if d.Promises, err = who.taskPromises(ctx, t); err != nil {
		return d, err
	}
	d.Task.Description, d.Task.Truncated = truncate(d.Task.Description, maxChars)

	// Its sub-tasks, in their order.
	subs, err := who.db.Tasks(ctx, store.TaskFilter{ParentID: t.ID, Sort: "rank", Limit: 500})
	if err != nil {
		return d, err
	}
	if d.Subtasks, err = who.taskViews(ctx, subs); err != nil {
		return d, err
	}

	// Its decisions, with their files.
	var decisions []core.Decision
	if err := who.db.List(ctx, &decisions, store.Q{Where: []store.Cond{store.Eq("thread_id", t.ThreadID), store.Live}, Order: "rank"}); err != nil {
		return d, err
	}
	if d.Decisions, err = who.decisionViewsWithFiles(ctx, decisions); err != nil {
		return d, err
	}

	// Every file in the task, by what it is attached to; the task's own go
	// on the task, the comments' on their comments.
	files, _, err := who.attachments(ctx, store.Eq("thread_id", t.ThreadID))
	if err != nil {
		return d, err
	}
	d.Attachments = files[string(t.ThreadID)]

	// Its comments, each with its files, where it sits ("option 2 of
	// decision 1"), and cut at half of maxChars.
	where := map[string]string{}
	for _, dv := range d.Decisions {
		where[dv.ID] = fmt.Sprintf("decision %d", dv.N)
		for _, o := range dv.Options {
			where[o.ID] = fmt.Sprintf("option %d of decision %d", o.N, dv.N)
		}
	}
	var comments []core.Message
	if err := who.db.List(ctx, &comments, store.Q{Where: []store.Cond{store.Eq("thread_id", t.ThreadID), store.Live}, Order: "created_seq"}); err != nil {
		return d, err
	}
	for _, cm := range comments {
		v := commentView{ID: cm.ID, Seq: cm.CreatedSeq, By: names.handle(cm.AuthorID), At: formatTime(cm.CreatedAt), On: where[cmp.Or(cm.OptionID, cm.DecisionID)],
			ReplyTo: cm.ParentID, Evidence: cm.Extras.Evidence, Attachments: files[cm.ID], Edited: cm.EditedAt != 0}
		if cm.Kind != core.MessagePlain {
			v.Kind = cm.Kind
		}
		v.Body, v.Truncated = truncate(cm.Body, maxChars/2)
		d.Comments = append(d.Comments, v)
	}

	// The tasks it is related to, from either end. One of a project the
	// viewer may not read is listed as a task they cannot see: the kind of
	// relation, and nothing of the task.
	var outgoing, incoming []core.Relation
	if err := who.db.List(ctx, &outgoing, store.Where(store.Eq("task_id", t.ID))); err != nil {
		return d, err
	}
	if err := who.db.List(ctx, &incoming, store.Where(store.Eq("related_task_id", t.ID))); err != nil {
		return d, err
	}
	var otherIDs []string
	for _, r := range outgoing {
		otherIDs = append(otherIDs, r.RelatedTaskID)
	}
	for _, r := range incoming {
		otherIDs = append(otherIDs, r.TaskID)
	}
	if len(otherIDs) > 0 {
		others, err := who.db.Tasks(ctx, store.TaskFilter{IDs: otherIDs, Archived: true, Limit: 1000})
		if err != nil {
			return d, err
		}
		byID := map[string]core.Task{}
		for _, o := range others {
			byID[o.ID] = o
		}
		add := func(r core.Relation, otherID, typ string) {
			o, ok := byID[otherID]
			switch {
			case !ok: // in the trash
			case !who.canProject(o.ProjectID):
				d.Relations = append(d.Relations, relationView{Type: typ, Hidden: true})
			default:
				d.Relations = append(d.Relations, relationView{ID: r.ID, Type: typ, Task: o.Key, Title: o.Title, State: names.statuses[o.StatusID].Name})
			}
		}
		for _, r := range outgoing {
			add(r, r.RelatedTaskID, r.Type)
		}
		reverse := map[string]string{core.RelBlocks: "blocked_by", core.RelDuplicates: "duplicated_by", core.RelRelates: core.RelRelates}
		for _, r := range incoming {
			add(r, r.TaskID, reverse[r.Type])
		}
	}

	// Its links: branches, pull requests, addresses.
	var links []core.TaskLink
	if err := who.db.List(ctx, &links, store.Q{Where: []store.Cond{store.Eq("task_id", t.ID), store.Live}, Order: "created_at,id"}); err != nil {
		return d, err
	}
	for _, l := range visibleLinks(ctx, who, links) {
		view := linkView{ID: l.ID, Kind: l.Kind, Ref: l.Ref, Repo: l.Repo, Title: l.Title, URL: l.URL, State: l.State, Checks: l.Checks, Data: l.Data}
		if l.Kind == core.LinkDoc {
			// A page is shown as it is called now, at its address; one in
			// the trash is left out, as it is of the pages below.
			var page core.Doc
			there, err := store.Find(ctx, who.db, &page, store.Eq("id", l.Ref), store.Live)
			if err != nil {
				return d, err
			}
			if !there {
				continue
			}
			view.Title, view.URL = page.Title, who.pageURL(page.ID)
		}
		d.Links = append(d.Links, view)
	}
	if d.Pages, err = who.taskPages(ctx, t); err != nil {
		return d, err
	}

	// Who watches it, by handle.
	var watchers []core.Watcher
	if err := who.db.List(ctx, &watchers, store.Where(store.Eq("subject_type", core.ThreadTask), store.Eq("subject_id", t.ID))); err != nil {
		return d, err
	}
	for _, w := range watchers {
		d.Watchers = append(d.Watchers, names.handle(w.UserID))
	}
	sort.Strings(d.Watchers)
	return d, nil
}

// taskPages are the pages a task and a page point at each other through,
// each once, by title: linked to the task, mentioned in its text or its
// comments, or mentioning it in their own text. Only pages the reader may
// see, and not in the trash.
func (who *viewer) taskPages(ctx context.Context, t core.Task) ([]pageView, error) {
	var refs []core.Ref
	if err := who.db.List(ctx, &refs, store.Where(store.Eq("from_scope_type", "task"), store.Eq("from_scope_id", t.ID), store.Eq("to_type", "doc"))); err != nil {
		return nil, err
	}
	var back []core.Ref
	if err := who.db.List(ctx, &back, store.Where(store.Eq("to_id", t.ID), store.Eq("from_scope_type", "doc"))); err != nil {
		return nil, err
	}
	var docIDs []string
	for _, r := range refs {
		docIDs = append(docIDs, r.ToID)
	}
	for _, r := range back {
		docIDs = append(docIDs, r.FromScopeID)
	}
	if len(docIDs) == 0 {
		return nil, nil
	}
	var docs []core.Doc
	if err := who.db.List(ctx, &docs, store.Where(store.In("id", docIDs), store.Live)); err != nil {
		return nil, err
	}
	seen := keep(docs, who.canSeeDoc)
	slices.SortFunc(seen, func(a, b core.Doc) int { return cmp.Or(cmp.Compare(a.Title, b.Title), cmp.Compare(a.ID, b.ID)) })
	pages := make([]pageView, len(seen))
	for i, doc := range seen {
		pages[i] = pageView{ID: doc.ID, Title: doc.Title, URL: who.pageURL(doc.ID)}
	}
	return pages, nil
}

// taskByRef loads a task the caller may read.
func (who *viewer) taskByRef(ctx context.Context, ref string) (core.Task, error) {
	if _, ok := core.ChatNumber(ref); ok {
		// A chat is not a task: its page is its own read.
		key := strings.ToUpper(strings.TrimSpace(ref))
		return core.Task{}, &engine.Error{Code: engine.CodeNotFound, Reason: engine.ReasonChat,
			Message: fmt.Sprintf("%s is a chat, not a task: read it with GET /chats/%s", key, key)}
	}
	t, err := who.resolver(ctx).Task(ref)
	if err != nil {
		return t, err
	}
	if !who.canProject(t.ProjectID) {
		return t, errNotFound("task " + ref)
	}
	return t, nil
}

// maxChars is where the request wants long text cut: max_chars=N, or
// nowhere with full=1.
func (x *c) maxChars() int {
	if truthyParam(x.r.URL.Query(), "full") {
		return 0
	}
	return x.intParam("max_chars", defaultMaxChars)
}

// defaultMaxChars is where a description is cut when the request does not say.
const defaultMaxChars = 6000

// sincePage is the most events a task's since= read gives at once.
const sincePage = 500

// handleShowTask returns one task with everything in it. since=N returns only what
// happened in it after feed position N. raw=1 returns rows, for the web app.
func (s *Server) handleShowTask(x *c) error {
	t, err := x.taskByRef(x.ctx(), x.r.PathValue("ref"))
	if err != nil {
		return err
	}
	v := x.r.URL.Query()
	x.narrowedAlready()
	if since := x.intParam("since", -1); since >= 0 {
		// One more is read to know whether more remain; a page cut short
		// answers the last position it gives, to read on from, so nothing
		// past it is skipped.
		evs, err := x.readFeed(x.ctx(), store.EventFilter{After: int64(since), ScopeType: "task", ScopeID: t.ID, Viewer: x.member.UserID, Limit: sincePage + 1})
		if err != nil {
			return err
		}
		page := eventPage{events: evs, seq: t.ActivitySeq, next: "since"}
		if len(evs) > sincePage {
			page.events, page.more = evs[:sincePage], true
			page.seq = page.events[sincePage-1].Seq
		}
		return x.events(page)
	}
	if truthyParam(v, "raw") {
		rows, err := x.checkedTaskRows(x.ctx(), t, x.r.PathValue("ref"))
		if err != nil {
			return err
		}
		return x.ok(rows)
	}
	detail, err := x.buildTaskDetail(x.ctx(), t, x.maxChars())
	if err != nil {
		return err
	}
	if x.wantText() {
		text := detail.text()
		titles := detail.knownTitles()
		x.readTitles(x.ctx(), titles, text)
		return x.text(titles.named(text))
	}
	return x.ok(detail)
}

// checkedTaskRows is taskRows for task t, found by ref, read so that what it
// shows is of the project the viewer was let in by: the task's project is
// read again once the rows are, and the read is made once more, the
// viewer's access checked again, if the task moved meanwhile. A task that
// moved during that read too is answered as not there.
func (who *viewer) checkedTaskRows(ctx context.Context, t core.Task, ref string) (map[string]any, error) {
	for again := false; ; again = true {
		rows, err := who.taskRows(ctx, t)
		if err != nil {
			return nil, err
		}
		var now core.Task
		if err := who.db.Get(ctx, &now, store.Eq("id", t.ID)); err != nil {
			return nil, err
		}
		if now.ProjectID == t.ProjectID {
			return rows, nil
		}
		if again {
			return nil, errNotFound("task " + ref)
		}
		if t, err = who.taskByRef(ctx, ref); err != nil {
			return nil, err
		}
	}
}

// taskRunsShown is how many of a task's ended runs its read shows, the
// newest; its open runs are all shown. Older ones are read by id as a page
// of the task's history read back names them (handleTaskRuns).
const taskRunsShown = 50

// taskRows is a task with the rows that hang on it, as stored: what the web
// app reads. Where the task is mentioned is kept to what the viewer may see.
func (who *viewer) taskRows(ctx context.Context, t core.Task) (map[string]any, error) {
	var comments []core.Message
	var links []core.TaskLink
	var watchers []core.Watcher
	var runs []core.Run
	if err := who.db.List(ctx, &comments, store.Q{Where: []store.Cond{store.Eq("thread_id", t.ThreadID), store.Live}, Order: "created_seq"}); err != nil {
		return nil, err
	}
	if err := who.db.List(ctx, &links, store.Q{Where: []store.Cond{store.Eq("task_id", t.ID), store.Live}, Order: "created_at,id"}); err != nil {
		return nil, err
	}
	if err := who.db.List(ctx, &watchers, store.Where(store.Eq("subject_type", core.ThreadTask), store.Eq("subject_id", t.ID))); err != nil {
		return nil, err
	}
	// Its open runs, however many and old (each with its Stop), and the
	// newest taskRunsShown of those that ended.
	if err := who.db.List(ctx, &runs, store.Q{Where: []store.Cond{store.Eq("thread_id", t.ThreadID), store.In("state", core.OpenRunStates)}, Order: "-requested_at,id"}); err != nil {
		return nil, err
	}
	var ended []core.Run
	if err := who.db.List(ctx, &ended, store.Q{Where: []store.Cond{store.Eq("thread_id", t.ThreadID), store.NotIn("state", core.OpenRunStates)}, Order: "-requested_at,id",
		Limit: taskRunsShown}); err != nil {
		return nil, err
	}
	runs = mergeRuns(runs, ended)
	// Why each queued run waits, worked out now.
	waits, err := who.eng.RunsWaitFor(ctx, who.db, runs, who.now().UnixMilli())
	if err != nil {
		return nil, err
	}
	waits = who.seenWaits(waits)
	// Which of them the viewer may ask again (run.retry): the page asks
	// rather than guesses. A credential that may only read asks nothing.
	retry := map[string]bool{}
	if !who.readOnly {
		if retry, err = engine.RunsToRetry(ctx, who.db, who.member, runs, who.now().UnixMilli()); err != nil {
			return nil, err
		}
	}
	retryable := append([]string{}, slices.Sorted(maps.Keys(retry))...)
	rows, err := who.askingMessages(ctx, engine.TaskWork(t), comments)
	if err != nil {
		return nil, err
	}
	_, atts, err := who.attachments(ctx, store.Eq("thread_id", t.ThreadID))
	if err != nil {
		return nil, err
	}
	// Where this task, and each of its decisions, is mentioned: in pages,
	// in other tasks, in comments. Each says what it is called.
	targets := []string{t.ID}
	var decisions []core.Decision
	if err := who.db.List(ctx, &decisions, store.Where(store.Eq("thread_id", t.ThreadID), store.Live)); err != nil {
		return nil, err
	}
	for _, decision := range decisions {
		targets = append(targets, decision.ID)
	}
	var refs []core.Ref
	if err := who.db.List(ctx, &refs, store.Q{Where: []store.Cond{store.In("to_id", targets)}, Order: "from_id,to_id"}); err != nil {
		return nil, err
	}
	mentioned, err := who.namedRefs(ctx, refs)
	if err != nil {
		return nil, err
	}
	// What the task mentions, or is linked to, of what the viewer may see.
	var mentions []core.Ref
	if err := who.db.List(ctx, &mentions, store.Q{Where: []store.Cond{store.Eq("from_scope_type", "task"), store.Eq("from_scope_id", t.ID)}, Order: "from_id,to_id"}); err != nil {
		return nil, err
	}
	var outgoing, incoming []core.Relation
	if err := who.db.List(ctx, &outgoing, store.Where(store.Eq("task_id", t.ID))); err != nil {
		return nil, err
	}
	if err := who.db.List(ctx, &incoming, store.Where(store.Eq("related_task_id", t.ID))); err != nil {
		return nil, err
	}
	review, err := engine.ReviewOf(ctx, who.db, t, who.now().UnixMilli())
	if err != nil {
		return nil, err
	}
	return map[string]any{"task": t, "review": review, "messages": rows, "links": visibleLinks(ctx, who, links), "watchers": watchers, "attachments": atts, "runs": runs, "waits_for": waits,
		"retryable":    retryable,
		"mentioned_in": mentioned, "mentions": who.seenMentioned(ctx, mentions), "relations": visibleRelations(ctx, who, append(outgoing, incoming...))}, nil
}

// commentRow is a comment as the task's rows give it: with how far it got
// with each agent it asks (engine.AsksOf), worked out as it is read. The
// page learns that this changed from the feed: a claim, and a program that
// took a message (heard_at), are a run.updated on the task, which it reads
// the task again for.
type commentRow struct {
	core.Message
	Asks []askRow `json:"asks,omitempty"`
}

// askRow is an engine.Ask with its agent by handle.
type askRow struct {
	Agent string `json:"agent"`
	State string `json:"state"`
}

// askingMessages is the messages of a task or a chat as its rows give them.
func (who *viewer) askingMessages(ctx context.Context, work engine.Work, comments []core.Message) ([]commentRow, error) {
	asks, err := engine.AsksOf(ctx, who.db, work, who.now().UnixMilli())
	if err != nil {
		return nil, err
	}
	var agentIDs []string
	for _, of := range asks {
		for _, a := range of {
			agentIDs = append(agentIDs, a.Agent)
		}
	}
	agents, err := store.ListIn[core.Member](ctx, who.db, "user_id", agentIDs)
	if err != nil {
		return nil, err
	}
	handleOf := map[string]string{}
	for _, m := range agents {
		handleOf[m.UserID] = "@" + m.Handle
	}
	rows := make([]commentRow, len(comments))
	for i, cm := range comments {
		rows[i].Message = cm
		for _, a := range asks[cm.ID] {
			rows[i].Asks = append(rows[i].Asks, askRow{handleOf[a.Agent], a.State})
		}
	}
	return rows, nil
}

// mergeRuns is the runs of two reads, newest first, each run once: one that
// ended between the reads is in both, and is kept as it was read last (the
// greater updated_seq).
func mergeRuns(a, b []core.Run) []core.Run {
	byID := map[string]core.Run{}
	for _, r := range slices.Concat(a, b) {
		if had, ok := byID[r.ID]; !ok || r.UpdatedSeq > had.UpdatedSeq {
			byID[r.ID] = r
		}
	}
	out := slices.Collect(maps.Values(byID))
	slices.SortFunc(out, func(a, b core.Run) int {
		return cmp.Or(cmp.Compare(b.RequestedAt, a.RequestedAt), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// taskRunsByID is the most runs one read of a task's runs by id gives.
const taskRunsByID = 100

// handleTaskRuns answers the runs of a task named by ids=, as its read
// gives them: the older ones a page of its history read back names, which
// the read (taskRunsShown) left out. An id of no run of the task is left
// out of the answer.
func (s *Server) handleTaskRuns(x *c) error {
	t, err := x.taskByRef(x.ctx(), x.r.PathValue("ref"))
	if err != nil {
		return err
	}
	ids := splitList(x.r.URL.Query().Get("ids"))
	if len(ids) > taskRunsByID {
		return &engine.Error{Code: engine.CodeInvalid, Field: "ids", Message: fmt.Sprintf("at most %d runs at once; ask again for the rest", taskRunsByID)}
	}
	runs := []core.Run{}
	if len(ids) > 0 {
		if err := x.db.List(x.ctx(), &runs, store.Q{Where: []store.Cond{store.Eq("thread_id", t.ThreadID), store.In("id", ids)}, Order: "-requested_at,id"}); err != nil {
			return err
		}
	}
	return x.ok(map[string]any{"runs": runs})
}
