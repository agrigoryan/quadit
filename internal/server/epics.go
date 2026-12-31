// An epic as one read: what an agent needs of it (GET /epics/REF, `quadit
// epic`, the MCP tool epic), the rows the epic's page keeps (raw=1), and
// its history (/epics/REF/activity). Its chart is in dashboard_charts.go.

package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// epicRoutes are the reads of one epic.
func (s *Server) epicRoutes() []route {
	const w = "/api/v1/w/{ws}"
	const named = "project: key, to tell apart epics of the same name in two projects"
	return []route{
		{"GET " + w + "/epics/{ref}", s.workspaceMember(s.handleShowEpic), "One epic, by id or name: its state, priority, lead, dates and description, its progress, milestones (the next one marked), open tasks, resources and last comments. raw=1 gives its rows instead: the epic, its comments, links and their files.",
			named + "; format: text; raw: true", "find"},
		{"GET " + w + "/epics/{ref}/goal", s.workspaceMember(s.handleShowGoal), "An epic's goal: its promises, how far each is, the tasks that keep it, and what the last check of the whole found, with its files. {goal}, null for none.",
			named, "find"},
		{"GET " + w + "/epics/{ref}/activity", s.workspaceMember(s.handleListEpicActivity), "An epic's history, newest first: the changes to it and its milestones, and the comments and links on it, as feed events. {events, more}.",
			named + "; before: feed position, to read on from the last event given; limit: default 50, at most 200", "find"},
		{"GET " + w + "/epics/{ref}/chart", s.workspaceMember(s.handleShowEpicChart), "An epic's scope against started and done, day by day, from its start (or the day it was made) to today or its target date, whichever is later.",
			named, "oversight"}, // dashboard_charts.go
	}
}

// epicByRef finds a live epic the viewer may read by its id, or by its
// name (in any case) in the project named by projectRef when that is not
// "". A name two epics have is refused, saying how to tell them apart.
func (who *viewer) epicByRef(ctx context.Context, ref, projectRef string) (core.Epic, error) {
	var epic core.Epic
	if id.Valid(ref) {
		there, err := store.Find(ctx, who.db, &epic, store.Eq("id", ref), store.Live)
		if err != nil {
			return epic, err
		}
		if !there || !who.canProject(epic.ProjectID) {
			return epic, errNotFound("epic")
		}
		return epic, nil
	}
	conds := []store.Cond{store.Live}
	if projectRef != "" {
		// A project the viewer may not read is not there, and no key is suggested.
		project, err := who.resolver(ctx).Project(projectRef)
		var refused *engine.Error
		if errors.As(err, &refused) && refused.Code == engine.CodeNotFound || err == nil && !who.canProject(project.ID) {
			return epic, &engine.Error{Code: engine.CodeNotFound, Field: "project", Message: fmt.Sprintf("no project %q", projectRef)}
		}
		if err != nil {
			return epic, err
		}
		conds = append(conds, store.Eq("project_id", project.ID))
	}
	var all []core.Epic
	if err := who.db.List(ctx, &all, store.Q{Where: conds, Order: "rank"}); err != nil {
		return epic, err
	}
	var hits []core.Epic
	var names []string
	for _, e := range all {
		if !who.canProject(e.ProjectID) {
			continue
		}
		names = append(names, e.Name)
		if strings.EqualFold(e.Name, strings.TrimSpace(ref)) {
			hits = append(hits, e)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return epic, &engine.Error{Code: engine.CodeNotFound, Field: "epic", Message: fmt.Sprintf("no epic %q", ref), Allowed: names, Nearest: engine.Nearest(ref, names)}
	}
	return epic, &engine.Error{Code: engine.CodeInvalid, Field: "epic", Message: fmt.Sprintf("%d epics are called %q: give its id, or project=KEY", len(hits), ref)}
}

// handleShowEpic answers one epic: as an agent reads it (epicSummary), or
// with raw=1 as the rows the epic's page keeps.
func (s *Server) handleShowEpic(x *c) error {
	ctx := x.ctx()
	epic, err := x.epicByRef(ctx, x.r.PathValue("ref"), x.r.URL.Query().Get("project"))
	if err != nil {
		return err
	}
	if truthyParam(x.r.URL.Query(), "raw") {
		rows, err := x.epicRows(ctx, epic)
		if err != nil {
			return err
		}
		return x.ok(rows)
	}
	summary, err := x.epicSummary(ctx, epic)
	if err != nil {
		return err
	}
	if x.wantText() {
		return x.text(summary.text())
	}
	return x.ok(summary)
}

// epicRows are an epic's rows that the starting copy does not bring: its
// live comments, oldest first, its links the viewer may see, and the files
// on its comments.
func (who *viewer) epicRows(ctx context.Context, epic core.Epic) (map[string]any, error) {
	var comments []core.Message
	if err := who.db.List(ctx, &comments, store.Q{Where: []store.Cond{store.Eq("thread_id", epic.ThreadID), store.Live}, Order: "created_seq"}); err != nil {
		return nil, err
	}
	links, err := who.epicLinks(ctx, epic)
	if err != nil {
		return nil, err
	}
	_, atts, err := who.attachments(ctx, store.Eq("thread_id", epic.ThreadID), store.NotNull("message_id"))
	if err != nil {
		return nil, err
	}
	atts = onLive(atts, comments)
	return map[string]any{"epic": epic, "messages": comments, "links": links, "attachments": atts}, nil
}

// epicTasks selects an epic's tasks, the archived ones too (they count in
// its progress, as on the dashboard), of its own project alone: a task of
// another that was put in it once is not the epic's readers' to see.
func epicTasks(epic core.Epic) store.TaskFilter {
	return store.TaskFilter{EpicIDs: []string{epic.ID}, ProjectIDs: []string{epic.ProjectID}, Archived: true}
}

// epicLinks are an epic's live links the viewer may see, oldest first.
func (who *viewer) epicLinks(ctx context.Context, epic core.Epic) ([]core.TaskLink, error) {
	var links []core.TaskLink
	if err := who.db.List(ctx, &links, store.Q{Where: []store.Cond{store.Eq("epic_id", epic.ID), store.Live}, Order: "created_at,id"}); err != nil {
		return nil, err
	}
	return visibleLinks(ctx, who, links), nil
}

// epicSummary is an epic as an agent reads it, everything by name: its
// progress (epicProgress) and its own fields, then what is in it.
type epicSummary struct {
	epicProgress
	Priority    string `json:"priority,omitempty"`
	StartOn     string `json:"start_on,omitempty"`
	Color       string `json:"color,omitempty"`
	Icon        string `json:"icon,omitempty"`
	Description string `json:"description,omitempty"`
	// Goal is what it must deliver, nil when nobody said.
	Goal *goalView `json:"goal,omitempty"`
	// Milestones in their order, each with its tasks done of all (canceled
	// left out); Next marks the soonest dated today or later whose tasks are
	// not all done (one with none is not done), the first in order of a day.
	Milestones []milestoneSummary `json:"milestones"`
	// OpenTasks are its tasks not done nor canceled nor archived, at most
	// epicOpenTasks, in the order of the task list; Open counts them all.
	OpenTasks []openTask `json:"open_tasks"`
	Open      int        `json:"open"`
	// Resources are its links: a url, or a page by id.
	Resources []resource `json:"resources"`
	// Comments are its last epicLastComments comments, oldest first.
	Comments []threadComment `json:"messages"`
}

type milestoneSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	TargetOn    string `json:"target_on,omitempty"`
	Description string `json:"description,omitempty"`
	Total       int    `json:"total"`
	Done        int    `json:"done"`
	Next        bool   `json:"next,omitempty"`
}

type openTask struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Assignee string `json:"assignee,omitempty"`
}

// resource is one of an epic's links, as an agent reads it.
type resource struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"` // url or doc
	Title string `json:"title,omitempty"`
	URL   string `json:"url,omitempty"`
	Doc   string `json:"doc,omitempty"` // the page's id
}

// line is the resource on one line of text.
func (r resource) line() string {
	if r.Kind == core.LinkDoc {
		return fmt.Sprintf("%s  (doc %s)", oneLine(r.Title, 0), r.Doc)
	}
	return strings.TrimSpace(oneLine(r.Title, 0) + "  " + r.URL)
}

// epicResources are an epic's links the viewer may see, as resources: a
// page untitled by the link is called by its title.
func (who *viewer) epicResources(ctx context.Context, epic core.Epic) ([]resource, error) {
	links, err := who.epicLinks(ctx, epic)
	if err != nil {
		return nil, err
	}
	out := []resource{}
	for _, l := range links {
		r := resource{ID: l.ID, Kind: l.Kind, Title: l.Title, URL: l.URL}
		if l.Kind == core.LinkDoc {
			r.URL, r.Doc = "", l.Ref
			var page core.Doc
			if r.Title == "" && who.db.Get(ctx, &page, store.Eq("id", l.Ref)) == nil {
				r.Title = page.Title
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// How much of an epic its summary shows.
const (
	epicOpenTasks    = 50
	epicLastComments = 5
)

// epicSummary reads what an agent is told of an epic.
func (who *viewer) epicSummary(ctx context.Context, epic core.Epic) (epicSummary, error) {
	names, err := who.names(ctx)
	if err != nil {
		return epicSummary{}, err
	}
	tasks, err := who.everyTask(ctx, epicTasks(epic))
	if err != nil {
		return epicSummary{}, err
	}
	slices.SortFunc(tasks, func(a, b core.Task) int { return strings.Compare(a.Rank, b.Rank) })
	now := time.Now()
	sum := epicSummary{epicProgress: progressOf(epic, tasks, names, now), StartOn: epic.StartOn, Color: epic.Color, Icon: epic.Icon, Description: epic.Description,
		Milestones: []milestoneSummary{}, OpenTasks: []openTask{}, Resources: []resource{}, Comments: []threadComment{}}
	if epic.Priority > 0 && epic.Priority < len(engine.PriorityNames) {
		sum.Priority = engine.PriorityNames[epic.Priority]
	}

	if sum.Goal, err = who.goalView(ctx, epic); err != nil {
		return epicSummary{}, err
	}

	// Milestones, each with its tasks, and the next of them (the web app marks the same one).
	var milestones []core.Milestone
	if err := who.db.List(ctx, &milestones, store.Q{Where: []store.Cond{store.Eq("epic_id", epic.ID), store.Live}, Order: "rank"}); err != nil {
		return epicSummary{}, err
	}
	today, next := now.UTC().Format(time.DateOnly), -1
	for _, m := range milestones {
		ms := milestoneSummary{ID: m.ID, Name: m.Name, TargetOn: m.TargetOn, Description: m.Description}
		for _, t := range tasks {
			category := names.statuses[t.StatusID].Category
			if t.MilestoneID != m.ID || category == core.CatCanceled {
				continue
			}
			ms.Total++
			if category == core.CatDone {
				ms.Done++
			}
		}
		if m.TargetOn >= today && (ms.Total == 0 || ms.Done < ms.Total) && (next < 0 || m.TargetOn < sum.Milestones[next].TargetOn) {
			next = len(sum.Milestones)
		}
		sum.Milestones = append(sum.Milestones, ms)
	}
	if next >= 0 {
		sum.Milestones[next].Next = true
	}

	for _, t := range tasks {
		category := names.statuses[t.StatusID].Category
		if category == core.CatDone || category == core.CatCanceled || t.ArchivedAt != 0 {
			continue
		}
		sum.Open++
		if len(sum.OpenTasks) < epicOpenTasks {
			sum.OpenTasks = append(sum.OpenTasks, openTask{Key: t.Key, Title: t.Title, Status: names.statuses[t.StatusID].Name, Assignee: names.handle(t.AssigneeID)})
		}
	}

	if sum.Resources, err = who.epicResources(ctx, epic); err != nil {
		return epicSummary{}, err
	}

	var comments []core.Message
	if err := who.db.List(ctx, &comments, store.Q{Where: []store.Cond{store.Eq("thread_id", epic.ThreadID), store.Live}, Order: "-created_seq", Limit: epicLastComments}); err != nil {
		return epicSummary{}, err
	}
	for _, cm := range slices.Backward(comments) {
		sum.Comments = append(sum.Comments, threadComment{ID: cm.ID, By: names.handle(cm.AuthorID), At: formatTime(cm.CreatedAt), Body: cm.Body, Edited: cm.EditedAt != 0})
	}
	return sum, nil
}

// text is the summary as `quadit epic` prints it.
func (sum epicSummary) text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s  (epic %s, project %s)\n%s", sum.Name, sum.ID, sum.Project, sum.State)
	for _, part := range []struct{ name, value string }{{"priority", sum.Priority}, {"lead", sum.Lead}, {"start", sum.StartOn}, {"target", sum.TargetOn}} {
		if part.value != "" {
			fmt.Fprintf(&b, ", %s %s", part.name, part.value)
		}
	}
	fmt.Fprintf(&b, "\nprogress: %d of %d done, %d started", sum.Done, sum.Total, sum.Started)
	if sum.Points != nil {
		fmt.Fprintf(&b, "; %d of %d points done", *sum.PointsOK, *sum.Points)
	}
	if sum.AtRisk != "" {
		b.WriteString("; at risk: " + sum.AtRisk)
	}
	b.WriteString("\n")
	if sum.Description != "" {
		b.WriteString("\n" + strings.TrimSpace(sum.Description) + "\n")
	}
	if sum.Goal != nil {
		b.WriteString(sum.Goal.text())
	}
	if len(sum.Milestones) > 0 {
		b.WriteString("\n--- milestones\n")
		for _, m := range sum.Milestones {
			fmt.Fprintf(&b, "%s", m.Name)
			if m.TargetOn != "" {
				fmt.Fprintf(&b, " (%s)", m.TargetOn)
			}
			fmt.Fprintf(&b, ": %d of %d done", m.Done, m.Total)
			if m.Next {
				b.WriteString("  <- next")
			}
			b.WriteString("\n")
		}
	}
	fmt.Fprintf(&b, "\n--- open tasks: %d\n", sum.Open)
	for _, t := range sum.OpenTasks {
		fmt.Fprintf(&b, "%s  [%s]  %s", t.Key, t.Status, oneLine(t.Title, 0))
		if t.Assignee != "" {
			b.WriteString("  " + t.Assignee)
		}
		b.WriteString("\n")
	}
	if sum.Open > len(sum.OpenTasks) {
		fmt.Fprintf(&b, "(and %d more: quadit tasks epic=ID open=true)\n", sum.Open-len(sum.OpenTasks))
	}
	if len(sum.Resources) > 0 {
		b.WriteString("\n--- resources\n")
		for _, r := range sum.Resources {
			b.WriteString(r.line() + "\n")
		}
	}
	if len(sum.Comments) > 0 {
		b.WriteString("\n--- last comments\n")
		for _, cm := range sum.Comments {
			fmt.Fprintf(&b, "%s %s (comment %s): %s\n", cm.By, cm.At, cm.ID, oneLine(cm.Body, 500))
		}
	}
	return b.String()
}

// The activity read gives defaultActivityPage events unless limit= says
// otherwise, and never more than maxActivityPage.
const (
	defaultActivityPage = 50
	maxActivityPage     = 200
)

// epicActivity are the types of event an epic's history holds: of the
// epic, its milestones, and the comments, files and links on it. A watcher's
// inbox item about the epic is in its timeline too, and is not history.
var epicActivity = func() []string {
	var types []string
	for _, entity := range []string{"epic", "milestone", "message", "attachment", "link"} {
		for _, did := range []string{"created", "updated", "deleted", "restored"} {
			types = append(types, entity+"."+did)
		}
	}
	return types
}()

// handleListEpicActivity answers an epic's history, newest first, a page at a
// time: the events of its timeline (the epic's, its milestones', and those
// of the comments and links on it) as the viewer may see them.
func (s *Server) handleListEpicActivity(x *c) error {
	epic, err := x.epicByRef(x.ctx(), x.r.PathValue("ref"), x.r.URL.Query().Get("project"))
	if err != nil {
		return err
	}
	f := x.feed()
	f.ScopeType, f.ScopeID, f.Desc, f.Types = "epic", epic.ID, true, epicActivity
	f.Before, f.Limit = int64(x.intParam("before", 0)), min(max(x.intParam("limit", defaultActivityPage), 1), maxActivityPage)
	evs, err := x.readFeed(x.ctx(), f)
	if err != nil {
		return err
	}
	if evs == nil {
		evs = []core.Event{}
	}
	return x.ok(map[string]any{"events": evs, "more": len(evs) == f.Limit})
}
