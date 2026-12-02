// The Linear source: the CSV that Linear exports.

package importer

import (
	"context"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
)

// linear reads the CSV that Linear exports.
type linear struct{}

func (linear) Kind() string { return "linear" }

// Read reads the CSV file at path.
func (linear) Read(_ context.Context, path string, _ Options, _ Service) (Plan, error) {
	return readCSV(path, "linear", linearRow)
}

// linearRow makes a task of one row of Linear's CSV.
func linearRow(r csvRow) (Task, error) {
	t := Task{Ext: r.get("id"), Title: r.get("title"), Description: r.get("description"), Status: r.get("status"), Assignee: r.get("assignee"),
		DueOn: r.get("due date"), Epic: r.get("project"), ParentExt: r.get("parent issue"), Priority: priorityNames[strings.ToLower(r.get("priority"))]}
	t.Category = category(t.Status)
	switch {
	case r.get("canceled") != "":
		t.Category = core.CatCanceled
	case r.get("completed") != "":
		t.Category = core.CatDone
	case r.get("started") != "" && t.Category == core.CatUnstarted:
		t.Category = core.CatStarted
	}
	t.Estimate = estimateOf(r.get("estimate"))
	if l := r.get("labels"); l != "" {
		t.Labels = strings.Split(l, ",")
	}
	return t, nil
}
