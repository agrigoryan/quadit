package server

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
)

// tasks/ of an export: one readable Markdown file per task.

// tasks writes tasks/: one readable file each.
func (e *exporter) tasks(rows *exportRows) error {
	e.indexTasks(rows)
	for _, t := range rows.tasks {
		name := fmt.Sprintf("tasks/%s/%s %s.md", e.names.projects[t.ProjectID].Key, t.Key, fileSafe(t.Title))
		if err := e.addTextFile(name, e.taskMarkdown(t)); err != nil {
			return err
		}
	}
	return nil
}

// indexTasks sorts out what the task files point at: each task's decisions
// and comments, each decision's options, the files on each task and option,
// and every task's key.
func (e *exporter) indexTasks(rows *exportRows) {
	e.optionsOf = map[string][]core.Option{}
	for _, o := range rows.options {
		e.optionsOf[o.DecisionID] = append(e.optionsOf[o.DecisionID], o)
	}
	e.decisionsOn = map[core.ThreadID][]core.Decision{}
	for _, d := range rows.decisions {
		e.decisionsOn[d.ThreadID] = append(e.decisionsOn[d.ThreadID], d)
	}
	e.commentsOn = map[core.ThreadID][]core.Message{}
	for _, cm := range rows.comments {
		e.commentsOn[cm.ThreadID] = append(e.commentsOn[cm.ThreadID], cm)
	}
	fileOf := map[string]core.File{}
	for _, f := range rows.files {
		fileOf[f.ID] = f
	}
	e.filesOn = map[string][]string{}
	for _, a := range rows.atts {
		if f, ok := fileOf[a.FileID]; ok {
			on := cmp.Or(a.OptionID, a.DecisionID, a.MessageID, string(a.ThreadID))
			e.filesOn[on] = append(e.filesOn[on], "files/"+f.ID+"/"+fileSafe(f.Name))
		}
	}
	e.keyOf = map[string]string{}
	for _, t := range rows.tasks {
		e.keyOf[t.ID] = t.Key
	}
}

// taskMarkdown is one task as a page: its fields, description, files,
// decisions and comments.
func (e *exporter) taskMarkdown(t core.Task) string {
	names := e.names
	var b strings.Builder
	e.taskFields(&b, t)
	fmt.Fprintf(&b, "---\n\n# %s\n\n%s\n", t.Title, t.Description)
	for _, f := range e.filesOn[string(t.ThreadID)] {
		fmt.Fprintf(&b, "\n- file: ../../%s", f)
	}
	for i, d := range e.decisionsOn[t.ThreadID] {
		e.decisionMarkdown(&b, i+1, d)
	}
	for i, cm := range e.commentsOn[t.ThreadID] {
		if i == 0 {
			b.WriteString("\n\n## Comments\n")
		}
		fmt.Fprintf(&b, "\n**%s**, %s", names.handle(cm.AuthorID), formatTime(cm.CreatedAt))
		if cm.Kind == core.MessageResult {
			b.WriteString(" (result)")
		}
		b.WriteString("\n\n" + cm.Body + "\n")
		if ev := cm.Extras.Evidence; ev != nil {
			fmt.Fprintf(&b, "\n- checked: %s\n- measured: %s\n- not verified: %s\n", ev.Checked, ev.Measured, ev.NotVerified)
		}
	}
	return b.String()
}

// taskFields writes the head of a task's page: its fields, one a line.
func (e *exporter) taskFields(b *strings.Builder, t core.Task) {
	names := e.names
	status := names.statuses[t.StatusID]
	fmt.Fprintf(b, "---\nkey: %s\ntitle: %q\nstatus: %q\n", t.Key, t.Title, status.Name)
	if t.AssigneeID != "" {
		fmt.Fprintf(b, "assignee: %q\n", names.handle(t.AssigneeID))
	}
	if t.WaitingOnID != "" {
		fmt.Fprintf(b, "waiting_on: %q\n", names.handle(t.WaitingOnID))
	}
	if t.Priority > 0 {
		fmt.Fprintf(b, "priority: %s\n", priorityNames[t.Priority])
	}
	if ls := names.labelNames(t.LabelIDs); len(ls) > 0 {
		fmt.Fprintf(b, "labels: [%s]\n", strings.Join(ls, ", "))
	}
	if ep, ok := names.epics[t.EpicID]; ok {
		fmt.Fprintf(b, "epic: %q\n", ep.Name)
	}
	if t.ParentID != "" {
		fmt.Fprintf(b, "parent: %s\n", e.keyOf[t.ParentID])
	}
	if t.DueOn != "" {
		fmt.Fprintf(b, "due: %s\n", t.DueOn)
	}
	fmt.Fprintf(b, "created: %s\ncreated_by: %q\n", time.UnixMilli(t.CreatedAt).UTC().Format(time.RFC3339), names.handle(t.CreatedBy))
	if t.CompletedAt != 0 {
		fmt.Fprintf(b, "completed: %s\n", time.UnixMilli(t.CompletedAt).UTC().Format(time.RFC3339))
	}
}

// decisionMarkdown writes one decision of a task, the n-th: the question,
// its options, who asked and what was answered.
func (e *exporter) decisionMarkdown(b *strings.Builder, n int, d core.Decision) {
	names := e.names
	fmt.Fprintf(b, "\n\n## Decision %d: %s\n\n", n, d.Question)
	if d.Details != "" {
		b.WriteString(d.Details + "\n\n")
	}
	for i, o := range e.optionsOf[d.ID] {
		mark := ""
		switch o.ID {
		case d.PickedOptionID:
			mark = " **(picked)**"
		case d.RecommendedOptionID:
			mark = " (recommended)"
		}
		fmt.Fprintf(b, "%d. %s%s", i+1, o.Label, mark)
		if o.Description != "" {
			b.WriteString(": " + o.Description)
		}
		for _, f := range e.filesOn[o.ID] {
			fmt.Fprintf(b, " [file](../../%s)", f)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(b, "\nAsked by %s", names.handle(d.CreatedBy))
	if d.AskedID != "" {
		b.WriteString(" of " + names.handle(d.AskedID))
	}
	switch {
	case d.State == core.StateNotNeeded:
		b.WriteString(". No longer needed")
		if d.DecidedBy != "" {
			b.WriteString(", closed by " + names.handle(d.DecidedBy))
		}
		b.WriteString(" on " + formatTime(d.DecidedAt))
		if d.OutcomeNote != "" {
			b.WriteString(": " + d.OutcomeNote)
		}
	case d.Outcome != "":
		fmt.Fprintf(b, ". Answer: %s by %s on %s", strings.ReplaceAll(d.Outcome, "_", " "), names.handle(d.DecidedBy), formatTime(d.DecidedAt))
		if d.OutcomeNote != "" {
			b.WriteString(": " + d.OutcomeNote)
		}
	}
	b.WriteString("\n")
}
