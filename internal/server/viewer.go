// The viewer: who is reading, and what they may see.

package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/plainjson"
	"github.com/agrigoryan/quadit/internal/store"
)

// viewer is who a read is made for: a member of one workspace, limited to
// some of its projects or not. Every read of the workspace's data is a
// method of it that takes a ctx, so the same code answers a request (where
// the viewer is part of the request context c), the dispatcher and a
// webhook's delivery (viewerFor), and none of them needs a request to exist.
//
// What a viewer may see is asked of it: canProject for a project and what
// belongs to one, canSeeDoc, canSeeView and canSeeFile for the things with
// a rule of their own, readable, taskFilter, feed and search for reads of
// many, and for rows given as they are stored the rule of each kind
// (rowkinds.go). A read does not compare project ids itself.
type viewer struct {
	ws     core.Workspace
	member core.Member
	// projects, when not nil, are the only projects the viewer may read: the
	// membership's scope, narrowed by a token's when one is used. nil lets
	// in every project; engine.NoProjects() lets in none.
	projects []string
	// readOnly is a viewer whose credential may only read: it is offered
	// nothing to do (a run to ask again).
	readOnly     bool
	installAdmin bool
	noRoots      bool
	// runThread is, for a run's credential, its run's thread, and runChat
	// the id of the chat that thread is, if it is one: of chats, such a
	// viewer sees that one alone (seesChat). Both are "" for any other.
	runThread core.ThreadID
	runChat   string
	db        store.DB // bound to ws
	// st is the whole store, for what belongs to no workspace: the
	// workspace's own row, and people's accounts.
	st      store.Store
	baseURL string       // where people reach the server, for addresses in answers
	log     *slog.Logger // for a read that shows less instead of failing
	// nameCache is the workspace's names, read once (names).
	nameCache *nameLookup
	// clock is the time of the queue of runs (Server.now); nil is the
	// wall clock.
	clock func() time.Time
	// agentsDir is the agents' folder on this machine while this server
	// holds them, for a tree's path; "" otherwise.
	agentsDir func() string
}

// now is the time a read says of runs and computers by (Config.Clock).
func (who *viewer) now() time.Time {
	if who.clock == nil {
		return time.Now()
	}
	return who.clock()
}

// viewerFor returns the viewer a member of a workspace is, with the limits
// of the membership. A request narrows it further by its token
// (enterWorkspace); work the server does on its own reads as the member
// itself. With a zero member it is nobody: good for naming things (the line
// of text a webhook is sent), and not to be asked for what is one member's
// own, since the feed's filter takes no member to mean every member.
func (s *Server) viewerFor(ws core.Workspace, member core.Member) *viewer {
	who := &viewer{ws: ws, member: member, db: s.st.In(ws.ID), st: s.st, baseURL: s.cfg.BaseURL, log: s.log, clock: s.now, agentsDir: s.agentsDir}
	if member.Scope != nil {
		who.projects = member.Scope.Projects
	}
	return who
}

// canProject reports whether the viewer may read a project. What belongs to
// no project ("") is the workspace's, and open to every member.
func (who *viewer) canProject(projectID string) bool {
	return who.projects == nil || projectID == "" || slices.Contains(who.projects, projectID)
}

// seesChat says whether the viewer may see a chat and what is in it: for a
// chat of no project (C18b), only its starter and its own agent in its own
// run (engine.OwnChat); otherwise one of a project it reads, and for a
// run's credential, its run's chat alone (engine.ChatReach).
func (who *viewer) seesChat(ch core.Chat) bool {
	if ch.ProjectID == "" {
		return engine.OwnChat(who.member.UserID, who.runThread, ch)
	}
	return who.canProject(ch.ProjectID) && engine.ChatReach(who.runThread, ch.ThreadID)
}

// seesThread says whether the viewer may read what is in a thread that is
// no page's (a page's is canSeeDoc's): a projectless chat by seesChat,
// otherwise one of a project it reads, and a chat's as seesChat says.
func (who *viewer) seesThread(ctx context.Context, th core.Thread) bool {
	if th.Kind == core.ThreadChat && th.ProjectID == "" {
		var ch core.Chat
		return who.db.Get(ctx, &ch, store.Eq("thread_id", th.ID)) == nil && who.seesChat(ch)
	}
	return who.canProject(th.ProjectID) && (th.Kind != core.ThreadChat || engine.ChatReach(who.runThread, th.ID))
}

// readableTasks answers, for one run of rows, whether the viewer may read
// a task by its id: whether it is of a project the viewer may read. The
// tasks of ids, those the rows name, are read at once, a page of ids per
// read; another is read when it is asked of. Each task is read once. A
// readableThreads answers, for each of the threads ids, whether the viewer
// may read what is in it: one of a task or an epic by its project; one of
// a chat by seesChat; one of a page while they may see the page. A thread
// not there is not. One not among ids is read when asked of.
func (who *viewer) readableThreads(ctx context.Context, ids []core.ThreadID) func(core.ThreadID) bool {
	may := map[core.ThreadID]bool{}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	for page := range slices.Chunk(ids, taskIDsPerRead) {
		threads, err := store.ListIn[core.Thread](ctx, who.db, "id", page)
		if err != nil {
			break
		}
		var ofPages []core.ThreadID
		var ofPrivateChats []core.ThreadID
		for _, th := range threads {
			switch {
			case th.Kind == core.ThreadDoc:
				ofPages = append(ofPages, th.ID)
			case th.Kind == core.ThreadChat && th.ProjectID == "":
				ofPrivateChats = append(ofPrivateChats, th.ID)
			default:
				may[th.ID] = who.canProject(th.ProjectID) && (th.Kind != core.ThreadChat || engine.ChatReach(who.runThread, th.ID))
			}
		}
		if len(ofPages) > 0 {
			docs, err := store.ListIn[core.Doc](ctx, who.db, "thread_id", ofPages)
			if err != nil {
				break
			}
			for _, d := range docs {
				may[d.ThreadID] = who.canSeeDoc(d)
			}
		}
		if len(ofPrivateChats) > 0 {
			chats, err := store.ListIn[core.Chat](ctx, who.db, "thread_id", ofPrivateChats)
			if err != nil {
				break
			}
			for _, ch := range chats {
				may[ch.ThreadID] = who.seesChat(ch)
			}
		}
	}
	return func(th core.ThreadID) bool {
		readable, asked := may[th]
		if !asked {
			var thread core.Thread
			var page core.Doc
			switch {
			case who.db.Get(ctx, &thread, store.Eq("id", th)) != nil:
			case thread.Kind != core.ThreadDoc:
				readable = who.seesThread(ctx, thread)
			default:
				readable = who.db.Get(ctx, &page, store.Eq("thread_id", th)) == nil && who.canSeeDoc(page)
			}
			may[th] = readable
		}
		return readable
	}
}

// task that cannot be read is one the viewer may not.
func (who *viewer) readableTasks(ctx context.Context, ids []string) func(taskID string) bool {
	may := map[string]bool{}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	for page := range slices.Chunk(ids, taskIDsPerRead) {
		var tasks []core.Task
		if err := who.db.List(ctx, &tasks, store.Where(store.In("id", page))); err != nil {
			break // the rest are read one by one when asked of
		}
		for _, id := range page {
			may[id] = false // not there
		}
		for _, t := range tasks {
			may[t.ID] = who.canProject(t.ProjectID)
		}
	}
	return func(taskID string) bool {
		readable, asked := may[taskID]
		if !asked {
			var t core.Task
			readable = who.db.Get(ctx, &t, store.Eq("id", taskID)) == nil && who.canProject(t.ProjectID)
			may[taskID] = readable
		}
		return readable
	}
}

// taskIDsPerRead is the most task ids readableTasks names in one read,
// well within what either database takes as the values of one statement.
const taskIDsPerRead = 1000

// limited reports whether the viewer is kept to some of the projects.
func (who *viewer) limited() bool { return who.projects != nil }

// limitTo keeps the viewer to the projects named, of those it may read
// already: what a token made for some projects does to its member's reach.
// No project named limits nothing.
func (who *viewer) limitTo(projects []string) {
	if len(projects) == 0 {
		return
	}
	if who.projects == nil {
		who.projects = projects
		return
	}
	var both []string
	for _, p := range projects {
		if slices.Contains(who.projects, p) {
			both = append(both, p)
		}
	}
	if both == nil {
		both = engine.NoProjects() // no project in both
	}
	who.projects = both
}

// canSeeDoc reports whether the viewer may see a page: it is not someone
// else's private page, and it is the workspace's or of a project the viewer
// may read.
func (who *viewer) canSeeDoc(doc core.Doc) bool {
	return engine.CanSeeDoc(doc, who.member.UserID) && who.canProject(doc.ProjectID)
}

// canSeeView reports whether the viewer may see a saved view: it is shared
// or the viewer's own, and it is the workspace's or of a project the viewer
// may read.
func (who *viewer) canSeeView(view core.View) bool {
	return (view.Shared || view.OwnerID == who.member.UserID) && who.canProject(view.ProjectID)
}

// readable is a task filter kept to the projects the viewer may read. Every
// read of tasks that is not of one task by name starts from it, or from
// taskFilter when it is a query.
func (who *viewer) readable(f store.TaskFilter) store.TaskFilter {
	f.ProjectIDs = who.projects
	return f
}

// feed is the filter of the events the viewer may read: those of its
// projects and of no project, and none that is addressed to someone else.
func (who *viewer) feed() store.EventFilter {
	return store.EventFilter{Viewer: who.member.UserID, ProjectIDs: who.projects, AllowNoProject: true,
		OneChat: who.runThread != "", Chat: who.runChat,
		NoPrivateChats: who.member.Kind == core.KindAgent && who.runThread == ""}
}

// readFeed reads the events a filter selects, each as the viewer may see it
// (seenEvents + asSeen). The filter says which events are the viewer's to read
// (feed, or one made for a task or a page the viewer was let into).
func (who *viewer) readFeed(ctx context.Context, f store.EventFilter) ([]core.Event, error) {
	evs, err := who.db.Events(ctx, f)
	if err != nil {
		return nil, err
	}
	return who.asSeen(ctx, who.dropLostDocNotes(ctx, evs)), nil
}

// dropLostDocNotes hides notification events on private pages the viewer no
// longer has access to (A2): eventWhere matches notification.created by
// audience_id, so revoking access to a private page must also hide its old
// inbox events from the feed.
func (who *viewer) dropLostDocNotes(ctx context.Context, evs []core.Event) []core.Event {
	var docs map[string]bool
	return keep(evs, func(ev core.Event) bool {
		if ev.EntityType != "notification" || ev.ScopeType != core.ThreadDoc || ev.ScopeID == "" {
			return true
		}
		if docs == nil {
			docs = map[string]bool{}
		}
		ok, seen := docs[ev.ScopeID]
		if !seen {
			var doc core.Doc
			there, err := store.Find(ctx, who.db, &doc, store.Eq("id", ev.ScopeID))
			ok = err == nil && (!there || who.canSeeDoc(doc))
			docs[ev.ScopeID] = ok
		}
		return ok
	})
}

// seenEvents keeps only the events the viewer is allowed to see (R1 / N7 / A2),
// applying the same project, run-chat, private-chat, audience, and lost-page
// rules as the feed query, directly over in-memory events (including dry runs).
func (who *viewer) seenEvents(ctx context.Context, evs []core.Event) []core.Event {
	me := who.member.UserID
	var docs map[string]bool
	seesDoc := func(id string) bool {
		if docs == nil {
			docs = map[string]bool{}
		}
		ok, seen := docs[id]
		if !seen {
			var doc core.Doc
			there, err := store.Find(ctx, who.db, &doc, store.Eq("id", id))
			ok = err == nil && there && who.canSeeDoc(doc)
			docs[id] = ok
		}
		return ok
	}
	return keep(evs, func(ev core.Event) bool {
		if ev.ProjectID != "" && !who.canProject(ev.ProjectID) {
			return false
		}
		if ev.ScopeType == core.ThreadChat {
			if who.runThread != "" && ev.ScopeID != who.runChat {
				return false
			}
			if who.member.Kind == core.KindAgent && who.runThread == "" && ev.ProjectID == "" {
				return false
			}
		}
		if ev.EntityType == "notification" && ev.ScopeType == core.ThreadDoc && ev.ScopeID != "" {
			if !seesDoc(ev.ScopeID) {
				return false
			}
		}
		if ev.AudienceID == "" || ev.AudienceID == me {
			return true
		}
		if who.runChat != "" && ev.ScopeType == core.ThreadChat && ev.ScopeID == who.runChat && ev.EntityType != "notification" {
			return true
		}
		if ev.ScopeType == core.ThreadDoc && ev.ScopeID != "" && seesDoc(ev.ScopeID) {
			return true
		}
		return false
	})
}

// asSeen is events the viewer was let read, each without what it says of
// a task the viewer may not read: the far end of a relation, its id and its
// key; and without what a link to a page the viewer may not see says. The
// events are changed in place.
func (who *viewer) asSeen(ctx context.Context, evs []core.Event) []core.Event {
	var wa *core.WorkspaceAgents
	for i, ev := range evs {
		if ev.EntityType == "link" && !who.seesLink(ctx, ev.EntityID) {
			evs[i].Data = json.RawMessage(`{}`)
		}
		if ev.EntityType == "workspace_agents" {
			var data map[string]json.RawMessage
			var row engine.WorkspaceAgentsView
			if json.Unmarshal(ev.Data, &data) == nil && json.Unmarshal(data["row"], &row) == nil {
				if who.canSeeRoots() {
					if wa == nil {
						var stored core.WorkspaceAgents
						if there, err := store.Find(ctx, who.db, &stored, store.Eq("workspace_id", who.ws.ID)); err == nil && there {
							wa = &stored
						}
					}
					if wa != nil {
						roots := make([]string, len(wa.Roots))
						copy(roots, wa.Roots)
						row.Roots = &roots
					}
				} else {
					row.Roots = nil
				}
				data["row"] = plainjson.Marshal(row)
				evs[i].Data = plainjson.Marshal(data)
			}
		}
	}
	if !who.limited() {
		return evs
	}
	mayRead := who.readableTasks(ctx, nil) // few events are of a relation
	for i, ev := range evs {
		if ev.EntityType == "handoff" {
			// A hand-off is seen by readers of both its chat and its task
			// (visibleHandoffs): its event is in the chat, and says nothing
			// to one who may not read the task.
			payload, _ := ev.Payload()
			var h core.Handoff
			payload.ReadRow(&h)
			if h.TaskID == "" || !mayRead(h.TaskID) {
				evs[i].Data = json.RawMessage(`{}`)
			}
			continue
		}
		if ev.Type != "relation.created" && ev.Type != "task.related" {
			continue
		}
		// The data is changed key by key, so that what is not taken out
		// goes on as it was written. Data that does not read is not given.
		payload, err := ev.Payload()
		var data map[string]json.RawMessage
		if err != nil || json.Unmarshal(ev.Data, &data) != nil {
			evs[i].Data = json.RawMessage(`{}`)
			continue
		}
		if ev.Type == "relation.created" {
			// The relation's own event carries its row; key and other_key
			// are the keys of the tasks at its two ends.
			var r core.Relation
			payload.ReadRow(&r)
			r = withoutHiddenEnds(r, mayRead)
			data["row"] = plainjson.Marshal(r)
			if r.TaskID == "" {
				delete(data, "key")
			}
			if r.RelatedTaskID == "" {
				delete(data, "other_key")
			}
		} else if other, err := who.resolver(ctx).Task(payload.OtherKey); err != nil || !who.canProject(other.ProjectID) {
			// What the task at one end is told of the relation names the
			// task at the other end by other_id and other_key alone.
			delete(data, "other_id")
			delete(data, "other_key")
		}
		evs[i].Data = plainjson.Marshal(data)
	}
	return evs
}

// search finds what the viewer may read by its words: what is of its
// projects or of none, and of no private page that is not the viewer's or
// shared with it; exactly what canProject and canSeeDoc let it open. kinds narrows it to some kinds of
// thing; none means all.
func (who *viewer) search(ctx context.Context, text string, kinds []string, limit int) ([]store.SearchHit, error) {
	return who.db.Search(ctx, store.SearchQuery{Text: text, Kinds: kinds, ProjectIDs: who.projects, Viewer: who.member.UserID, Limit: limit})
}

// admin refuses a viewer whose role in the workspace is below admin.
func (who *viewer) admin() error {
	if !who.member.Role.AtLeast(core.RoleAdmin) {
		return errForbidden("this needs the admin role; you are a %s", who.member.Role)
	}
	return nil
}
