// The Asana source: the CSV that Asana exports.

package importer

import (
	"context"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
)

// asana reads the CSV that Asana exports.
type asana struct{}

func (asana) Kind() string { return "asana" }

// Read reads the CSV file at path.
func (asana) Read(_ context.Context, path string, _ Options, _ Service) (Plan, error) {
	return readCSV(path, "asana", asanaRow)
}

func asanaRow(r csvRow) (Task, error) {
	t := Task{Ext: r.get("task id"), Title: r.get("name"), Description: r.get("notes"), Status: r.get("section/column", "section"), Assignee: r.get("assignee email", "assignee"),
		DueOn: r.get("due date"), Epic: r.get("projects"), ParentExt: r.get("parent task id")}
	t.Category = category(t.Status)
	if r.get("completed at") != "" {
		t.Category = core.CatDone
		if t.Status == "" || category(t.Status) != core.CatDone {
			t.Status = "" // done there, whatever column it sat in
		}
	}
	if l := r.get("tags"); l != "" {
		t.Labels = strings.Split(l, ",")
	}
	return t, nil
}
