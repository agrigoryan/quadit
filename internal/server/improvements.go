// Improvements as they are read: how far each is, what is measured and how,
// and every try of it.

package server

import (
	"context"
	"fmt"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/improve"
	"github.com/agrigoryan/quadit/internal/store"
)

// improvementView is an improvement with what its task says of it, and how
// far it got.
type improvementView struct {
	core.Improvement
	Key     string `json:"key"`
	Title   string `json:"title"`
	Project string `json:"project"`
	Agent   string `json:"agent,omitempty"`
	Person  string `json:"person"`
	// From is what the start measures and Best what the best version does,
	// nil before the start was measured: once it ended, both as they were
	// measured side by side at the end.
	From  *float64 `json:"from,omitempty"`
	Best  *float64 `json:"best,omitempty"`
	Tried int      `json:"tried"` // how many tries were begun
	Kept  int      `json:"kept"`
}

// handleListImprovements lists the improvements of the projects the caller
// reads, the latest first.
func (s *Server) handleListImprovements(x *c) error {
	ctx := x.ctx()
	projectID := ""
	if ref := x.r.URL.Query().Get("project"); ref != "" {
		project, err := x.resolver(ctx).Project(ref)
		if err != nil {
			return err
		}
		if !x.canProject(project.ID) {
			return errNotFound("project " + ref)
		}
		projectID = project.ID
	}
	var rows []core.Improvement
	if err := x.db.List(ctx, &rows, store.Q{Order: "-created_at,-id"}); err != nil {
		return err
	}
	views, err := x.improvementViews(ctx, rows, projectID)
	if err != nil {
		return err
	}
	if x.wantText() {
		return x.text(lines(views, improvementLine, "no improvements"))
	}
	return x.ok(map[string]any{"improvements": views})
}

// handleShowImprovement answers the improvement a task is, with its tries.
func (s *Server) handleShowImprovement(x *c) error {
	ctx := x.ctx()
	t, err := x.taskByRef(ctx, x.r.PathValue("ref"))
	if err != nil {
		return err
	}
	var imp core.Improvement
	if there, err := store.Find(ctx, x.db, &imp, store.Eq("task_id", t.ID)); err != nil || !there {
		return cmpErr(err, errNotFound("improvement"))
	}
	views, err := x.improvementViews(ctx, []core.Improvement{imp}, "")
	if err != nil || len(views) == 0 {
		return cmpErr(err, errNotFound("improvement"))
	}
	tries := []core.Try{}
	if err := x.db.List(ctx, &tries, store.Q{Where: []store.Cond{store.Eq("improvement_id", imp.ID)}, Order: "n"}); err != nil {
		return err
	}
	if x.wantText() {
		return x.text(improvementText(views[0], tries))
	}
	return x.ok(map[string]any{"improvement": views[0], "tries": tries})
}

// improvementViews names rows whose task the viewer reads, those of project
// projectID where it is given. One whose task is in the trash is left out.
func (who *viewer) improvementViews(ctx context.Context, rows []core.Improvement, projectID string) ([]improvementView, error) {
	ids, taskIDs := make([]string, len(rows)), make([]string, len(rows))
	for i, r := range rows {
		ids[i], taskIDs[i] = r.ID, r.TaskID
	}
	tasks, err := store.ListIn[core.Task](ctx, who.db, "id", taskIDs)
	if err != nil {
		return nil, err
	}
	taskOf := map[string]core.Task{}
	for _, t := range tasks {
		if t.DeletedAt == 0 && who.canProject(t.ProjectID) && (projectID == "" || t.ProjectID == projectID) {
			taskOf[t.ID] = t
		}
	}
	tries, err := store.ListIn[core.Try](ctx, who.db, "improvement_id", ids)
	if err != nil {
		return nil, err
	}
	names, err := who.names(ctx)
	if err != nil {
		return nil, err
	}
	views := []improvementView{}
	for _, r := range rows {
		t, there := taskOf[r.TaskID]
		if !there {
			continue
		}
		v := improvementView{Improvement: r, Key: t.Key, Title: t.Title, Project: names.projects[t.ProjectID].Key, Agent: names.handle(t.AssigneeID), Person: names.handle(r.PersonID)}
		var mine []core.Try
		for _, try := range tries {
			if try.ImprovementID != r.ID {
				continue
			}
			mine = append(mine, try)
			if try.State == core.TryKept {
				v.Kept++
			}
		}
		v.Tried = len(mine)
		start := r.Start
		_, best := r.Best(mine)
		if len(r.End) > 0 && len(r.StartAgain) > 0 {
			start, best = r.StartAgain, r.End
		}
		if len(start) > 0 && len(best) > 0 {
			from, to := improve.Middle(start), improve.Middle(best)
			v.From, v.Best = &from, &to
		}
		views = append(views, v)
	}
	return views, nil
}

// improvementStates say where an improvement stands.
var improvementStates = map[string]string{
	core.ImprovePreparing: "working out how to measure", core.ImproveAsked: "waits for approval", core.ImproveRunning: "running",
	core.ImproveFinishing: "stopping", core.ImproveEnded: "ended",
}

// improvementLine is an improvement on a line of a list.
func improvementLine(v improvementView) string {
	line := fmt.Sprintf("%s  %s  [%s]", v.Key, oneLine(v.Title, 100), improvementStates[v.State])
	if v.Measure != nil && v.Best != nil {
		line += fmt.Sprintf("  %s -> %s", improve.Amount(*v.From, v.Measure.Unit), improve.Amount(*v.Best, v.Measure.Unit))
	}
	if v.Tried > 0 {
		line += fmt.Sprintf("  %d tries, %d kept", v.Tried, v.Kept)
	}
	return line + "  " + v.Agent
}

// improvementText is an improvement as `quadit improve KEY` prints it.
func improvementText(v improvementView, tries []core.Try) string {
	var b strings.Builder
	b.WriteString(improvementLine(v) + "\nfor " + v.Person + "\n")
	m, limits := v.Measure, v.Limits
	if v.Asked != nil {
		m, limits = &v.Asked.Measure, v.Asked.Limits
		b.WriteString("\n--- proposed, not approved yet")
		if v.Asked.Broken != "" {
			b.WriteString("; it could not measure the start:\n" + v.Asked.Broken)
		}
		b.WriteString("\n")
	}
	if m == nil {
		return b.String()
	}
	fmt.Fprintf(&b, "measures: %s (%s is better)\nends: %s\n", m.What, m.Better, limitsText(limits, m.Unit))
	for _, a := range m.Always {
		b.WriteString("stays true: " + a + "\n")
	}
	if len(tries) > 0 {
		b.WriteString("\n--- tries\n")
	}
	for _, t := range tries {
		fmt.Fprintf(&b, "%d  %s", t.N, strings.ReplaceAll(t.State, "_", " "))
		if len(t.Values) > 0 {
			b.WriteString("  " + improve.Amount(improve.Middle(t.Values), m.Unit))
			if len(t.BestValues) > 0 {
				b.WriteString(" (the best before it: " + improve.Amount(improve.Middle(t.BestValues), m.Unit) + ")")
			}
		}
		if t.Head != "" {
			b.WriteString("  " + t.Head[:min(len(t.Head), 12)])
		}
		b.WriteString("  " + oneLine(t.Idea, 500) + "\n")
		if t.Note != "" {
			b.WriteString("    broke: " + oneLine(t.Note, 300) + "\n")
		}
		if t.Lesson != "" {
			b.WriteString("    learned: " + oneLine(t.Lesson, 500) + "\n")
		}
	}
	b.WriteString("\n--- the script that measures\n" + strings.TrimRight(m.Script, "\n") + "\n")
	return b.String()
}

// limitsText says when an improvement ends.
func limitsText(l core.ImproveLimits, unit string) string {
	if l.Endless {
		return "when its person stops it"
	}
	text := fmt.Sprintf("after %d tries or %d minutes of work", l.Tries, l.Minutes)
	if l.Target != nil {
		text = "at " + improve.Amount(*l.Target, unit) + ", or " + text
	}
	return text
}
