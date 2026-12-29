package server

import (
	"encoding/json"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// data/ of an export: every row of the workspace as JSON, one file per kind.

// exportRows are every row the export holds: the tables of data/ in the
// order data/ holds them, and by name the ones the other parts are written
// from as well.
type exportRows struct {
	tables    []exportTable
	decisions []core.Decision
	options   []core.Option
	comments  []core.Message
	atts      []core.Attachment
	files     []core.File
	docs      []core.Doc
	blocks    []core.Block
	tasks     []core.Task
}

// exportTable is one kind of row in data/: the name of its file, and the
// list of its rows.
type exportTable struct {
	name string
	rows any
}

// load reads every row of the workspace the export holds: each kind that
// data/ has (rowKinds), as stored, then the tasks and the events, which are
// read page by page and go last.
func (e *exporter) load() (*exportRows, error) {
	r := &exportRows{}
	byName := map[string]any{}
	for _, kind := range rowKinds {
		if kind.exportQuery == nil {
			continue
		}
		rows, err := kind.all(e.ctx, e.who.db, *kind.exportQuery)
		if err != nil {
			return nil, err
		}
		r.tables = append(r.tables, exportTable{kind.name, rows})
		byName[kind.name] = rows
	}
	r.decisions, r.options, r.comments = byName["decisions"].([]core.Decision), byName["decision_options"].([]core.Option), byName["messages"].([]core.Message)
	r.atts, r.files = byName["attachments"].([]core.Attachment), byName["files"].([]core.File)
	r.docs, r.blocks = byName["docs"].([]core.Doc), byName["blocks"].([]core.Block)
	var err error
	if r.tasks, err = e.everyTaskByKey(store.TaskFilter{}); err != nil {
		return nil, err
	}
	evs, err := e.everyEvent()
	if err != nil {
		return nil, err
	}
	if err := e.omitPrivateChats(r, byName, &evs); err != nil {
		return nil, err
	}
	r.tables = append(r.tables, exportTable{"tasks", r.tasks}, exportTable{"events", evs})
	return r, nil
}

// omitPrivateChats leaves other people's own chats and everything on their
// threads out of a workspace export, options of trashed decisions and the
// events of a chat no longer there included.
func (e *exporter) omitPrivateChats(r *exportRows, byName map[string]any, evs *[]core.Event) error {
	me := e.who.member.UserID
	chats, _ := byName["chats"].([]core.Chat)
	hiddenChats := map[string]bool{}
	hiddenThreads := map[core.ThreadID]bool{}
	keptChats := make([]core.Chat, 0, len(chats))
	for _, ch := range chats {
		if !e.who.seesChat(ch) {
			hiddenChats[string(ch.ID)] = true
			hiddenThreads[ch.ThreadID] = true
			continue
		}
		keptChats = append(keptChats, ch)
	}
	// By the chats kept: one made since they were read is of a chat this export does not know.
	if schedules, ok := byName["schedules"].([]core.Schedule); ok {
		byName["schedules"] = keep(schedules, func(s core.Schedule) bool {
			return slices.ContainsFunc(keptChats, func(ch core.Chat) bool { return ch.ID == s.ChatID })
		})
	}
	if len(hiddenThreads) > 0 {
		byName["chats"] = keptChats
		if threads, ok := byName["threads"].([]core.Thread); ok {
			byName["threads"] = keep(threads, func(th core.Thread) bool { return !hiddenThreads[th.ID] })
		}
		r.comments = keep(r.comments, func(m core.Message) bool { return !hiddenThreads[m.ThreadID] })
		byName["messages"] = r.comments
		hiddenDecisions := map[string]bool{}
		keptDecisions := make([]core.Decision, 0, len(r.decisions))
		for _, d := range r.decisions {
			if hiddenThreads[d.ThreadID] {
				hiddenDecisions[d.ID] = true
				continue
			}
			keptDecisions = append(keptDecisions, d)
		}
		// decision_options are not trashed when their decision is deleted, so
		// also collect trashed decisions on hidden private chat threads.
		hiddenThreadList := make([]core.ThreadID, 0, len(hiddenThreads))
		for tid := range hiddenThreads {
			hiddenThreadList = append(hiddenThreadList, tid)
		}
		var allHiddenDecisions []core.Decision
		if err := e.who.db.List(e.ctx, &allHiddenDecisions, store.Where(store.In("thread_id", hiddenThreadList))); err != nil {
			return err
		}
		for _, d := range allHiddenDecisions {
			hiddenDecisions[d.ID] = true
		}
		r.decisions = keptDecisions
		byName["decisions"] = r.decisions
		r.options = keep(r.options, func(o core.Option) bool { return !hiddenDecisions[o.DecisionID] })
		byName["decision_options"] = r.options
		if handoffs, ok := byName["handoffs"].([]core.Handoff); ok {
			byName["handoffs"] = keep(handoffs, func(h core.Handoff) bool { return !hiddenThreads[h.ThreadID] })
		}
		hiddenFiles := map[string]bool{}
		visibleFiles := map[string]bool{}
		keptAtts := make([]core.Attachment, 0, len(r.atts))
		for _, a := range r.atts {
			if hiddenThreads[a.ThreadID] {
				hiddenFiles[a.FileID] = true
				continue
			}
			visibleFiles[a.FileID] = true
			keptAtts = append(keptAtts, a)
		}
		r.atts = keptAtts
		byName["attachments"] = r.atts
		r.files = keep(r.files, func(f core.File) bool { return !hiddenFiles[f.ID] || visibleFiles[f.ID] })
		byName["files"] = r.files
		for i := range r.tables {
			if updated, ok := byName[r.tables[i].name]; ok {
				r.tables[i].rows = updated
			}
		}
	}
	// Always filter private chat events (including purged ones whose rows are
	// gone), while preserving unrelated audience-addressed events (private
	// pages, task notifications).
	*evs = keep(*evs, func(ev core.Event) bool {
		if ev.ScopeType != core.ThreadChat {
			return true
		}
		if hiddenChats[ev.ScopeID] {
			return false
		}
		return ev.ProjectID != "" || ev.AudienceID == "" || ev.AudienceID == me
	})
	return nil
}

// data writes data/: every workspace table as JSON.
func (e *exporter) data(r *exportRows) error {
	for _, t := range r.tables {
		if err := e.dump(t.name, t.rows); err != nil {
			return err
		}
	}
	return nil
}

// dump writes one file of data/.
func (e *exporter) dump(name string, rows any) error {
	w, err := e.zw.Create("data/" + name + ".json")
	if err != nil {
		return err
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", " ")
	return enc.Encode(rows)
}

// everyTaskByKey reads all the tasks, archived ones too, project by project
// in the order of their numbers: the order the archive holds them in. That
// is why it does not read them with everyTask, which gives them in the
// order they were made.
func (e *exporter) everyTaskByKey(f store.TaskFilter) ([]core.Task, error) {
	who, ctx := e.who, e.ctx
	f.Archived, f.Limit, f.Sort = true, 5000, "key"
	tasks, err := who.db.Tasks(ctx, f)
	for more := tasks; err == nil && len(more) == 5000; {
		f.Offset = len(tasks)
		more, err = who.db.Tasks(ctx, f)
		tasks = append(tasks, more...)
	}
	return tasks, err
}

// everyEvent reads the whole feed, oldest first.
func (e *exporter) everyEvent() ([]core.Event, error) {
	who, ctx := e.who, e.ctx
	evs, err := who.db.Events(ctx, store.EventFilter{Limit: 2000})
	for page := evs; err == nil && len(page) == 2000; {
		page, err = who.db.Events(ctx, store.EventFilter{After: evs[len(evs)-1].Seq, Limit: 2000})
		evs = append(evs, page...)
	}
	return evs, err
}
