// The Jira source: the CSV that Jira Cloud exports from a search of work
// items (••• → Export → Export Excel CSV, all fields or current fields).
//
// Atlassian does not describe the export's columns in one place. What this
// reads was checked on 2026-12-01 against:
//   - support.atlassian.com/jira/kb/how-to-export-issues-from-jira-cloud-in-csv-format/:
//     the file is UTF-8; each comment is a column of its own, all named
//     "Comment", in the order they were written.
//   - support.atlassian.com/jira-cloud-administration/docs/import-data-from-a-csv-file/:
//     a field of several values (labels, components) is a column repeated
//     under one name, and a comment reads "date;author's account id;text".
//   - support.atlassian.com/jira/kb/incorrect-date-time-format-in-exported-issues/
//     and .../csv-exported-issues-dont-show-am-pm-in-date-time-field/: dates
//     are written in the site's Complete Date/Time Format, by default
//     dd/MMM/yy h:mm a ("23/May/07 3:55 AM").
//   - jira.atlassian.com/browse/JRACLOUD-84872: Parent holds the parent's
//     Issue id, not its key (some exports give the key; both are read).
//   - confluence.atlassian.com/cloud/blog/2025/06/atlassian-cloud-changes-jun-2-to-jun-9-2025:
//     exports since June 2025 give the parent's key ("Parent key") beside its
//     id and summary, and no longer Epic Link.
//   - support.atlassian.com/jira/kb/keep-issue-parent-child-mapping-during-csv-import-to-jira-cloud/:
//     an older export names a story's epic in Epic Link, by key.
//   - community answers: story points come as "Custom field (Story Points)",
//     or "Custom field (Story point estimate)" in team-managed projects.

package importer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
)

// jira reads the CSV that Jira exports. An epic becomes an epic here and
// the issues under it go into it; a sub-task stays under its parent.
type jira struct{}

func (jira) Kind() string { return "jira" }

// Read reads the CSV file at path.
func (jira) Read(_ context.Context, path string, _ Options, _ Service) (Plan, error) {
	// What the rows say of each other: the parent is named by its id, and a
	// comment's author by an account id that another row may give a name.
	keys := map[string]string{}       // an issue's id, and its key, -> its key
	epics := map[string]string{}      // an epic's key -> its name
	var epicList []Epic               // the epics in the order they came
	var oddPriorities []string        // priorities that are none of Jira's own, in English
	people := map[string]string{}     // an account id -> the name beside it
	parentEpic := map[string]string{} // an issue's key -> its parent's name, when that parent, if not in the file, is an epic
	plan, err := readCSV(path, "jira", func(r csvRow) (Task, error) {
		t, err := jiraRow(r)
		if err != nil || t.Title == "" {
			return t, err
		}
		if p := r.get("priority"); p != "" && t.Priority == 0 && !slices.Contains(oddPriorities, p) {
			oddPriorities = append(oddPriorities, p)
		}
		keys[t.Ext] = t.Ext
		if id := r.get("issue id"); id != "" {
			keys[id] = t.Ext
		}
		switch kind := strings.ToLower(strings.ReplaceAll(r.get("issue type"), "-", "")); kind {
		case "epic":
			epics[t.Ext] = t.Title
			epicList = append(epicList, Epic{Name: t.Title})
		case "subtask", "": // a sub-task's parent is a task; with no type, who knows
		default:
			parentEpic[t.Ext] = r.get("parent summary")
		}
		for _, role := range []string{"assignee", "reporter", "creator"} {
			if id := r.get(role + " id"); id != "" {
				people[id] = r.get(role)
			}
		}
		return t, nil
	})
	if err != nil {
		return plan, err
	}
	tasks := plan.Tasks[:0]
	for _, t := range plan.Tasks {
		if _, ok := epics[t.Ext]; ok {
			continue
		}
		parent, inFile := keys[t.ParentExt]
		switch {
		case epics[parent] != "":
			t.Epic, t.ParentExt = epics[parent], ""
		case inFile:
			t.ParentExt = parent
		case t.ParentExt != "" && parentEpic[t.Ext] != "":
			t.Epic, t.ParentExt = parentEpic[t.Ext], ""
		}
		for i, c := range t.Comments {
			t.Comments[i].Author = orStr(people[c.Author], c.Author)
		}
		tasks = append(tasks, t)
	}
	plan.Tasks, plan.Epics = tasks, epicList
	plan.Notes = append(plan.Notes, "From Jira come the issues, their comments and their epics. Not brought over: attachments, sprints, components, "+
		"links between issues, when each issue was made and resolved, and an epic's own description, comments and status.")
	if len(oddPriorities) > 0 {
		for i, p := range oddPriorities {
			oddPriorities[i] = strconv.Quote(p)
		}
		plan.Notes = append(plan.Notes, "Priorities that are not Jira's own (Highest, High, Medium, Low, Lowest) came in as no priority: "+
			strings.Join(oddPriorities, ", ")+". Export with Jira's language set to English to keep them.")
	}
	return plan, nil
}

// jiraRow makes a task of one row of Jira's CSV. Its parent is left as the
// row names it, and a comment's author as an account id, for Read to
// resolve once every row is read.
func jiraRow(r csvRow) (Task, error) {
	if !r.has("summary") {
		return Task{}, errors.New("there is no Summary column: is this the CSV that Jira exports? Export it again from a search, with all fields")
	}
	key := r.get("issue key", "issue id")
	t := Task{Ext: key, Title: r.get("summary"), Description: jiraMarkdown(r.get("description")), Status: r.get("status"),
		Assignee: r.get("assignee"), Labels: r.all("labels"), ParentExt: r.get("parent key", "parent", "parent id", "epic link"),
		Priority: priorityNames[strings.ToLower(r.get("priority"))],
		Estimate: estimateOf(r.get("custom field (story points)", "custom field (story point estimate)", "story points", "story point estimate"))}
	if key == "" && t.Title != "" {
		return t, fmt.Errorf("%q has no Issue key or Issue id: export from Jira again, with all fields", t.Title)
	}
	if _, n, ok := strings.Cut(key, "-"); ok {
		t.Number, _ = strconv.Atoi(n) // a key that is not PROJ-12 keeps no number
	}
	switch cat := jiraCategories[strings.ToLower(r.get("status category"))]; {
	case cat == "":
		t.Category = category(t.Status)
		if r.get("resolved") != "" && t.Category != core.CatCanceled {
			t.Category = core.CatDone
		}
	case cat == core.CatDone && category(t.Status) == core.CatCanceled: // Won't do
		t.Category = core.CatCanceled
	default:
		t.Category = cat
	}
	if due := r.get("due date"); due != "" {
		at, err := jiraTime(due)
		if err != nil {
			return t, fmt.Errorf("%s: the due date %w", key, err)
		}
		t.DueOn = at.Format(time.DateOnly)
	}
	for _, cell := range r.all("comment") {
		c, err := jiraComment(cell)
		if err != nil {
			return t, fmt.Errorf("%s: a comment's date %w", key, err)
		}
		t.Comments = append(t.Comments, c)
	}
	return t, nil
}

// jiraCategories gives our category for each of Jira's status categories.
var jiraCategories = map[string]string{"to do": core.CatUnstarted, "in progress": core.CatStarted, "done": core.CatDone}

// jiraComment reads a comment cell, "date;author;text". A cell without that
// shape is all text.
func jiraComment(cell string) (Comment, error) {
	at, rest, ok := strings.Cut(cell, ";")
	author, body, ok2 := strings.Cut(rest, ";")
	if !ok || !ok2 {
		return Comment{Body: jiraMarkdown(cell)}, nil
	}
	when, err := jiraTime(at)
	if err != nil {
		return Comment{}, err
	}
	return Comment{At: when.Format("2006-01-02 15:04"), Author: strings.TrimSpace(author), Body: jiraMarkdown(body)}, nil
}

// jiraLayouts are the date formats Jira writes that are read: its default,
// with and without the time, in 12 and 24 hours, and the ISO form a site
// may be set to. Others (another language's month names) are refused.
var jiraLayouts = []string{"2/Jan/06 3:04 PM", "2/Jan/06 15:04", "2/Jan/06", "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"}

// jiraTime reads a date as Jira writes it. Its error completes a sentence
// that names the field.
func jiraTime(cell string) (time.Time, error) {
	for _, layout := range jiraLayouts {
		if at, err := time.Parse(layout, strings.TrimSpace(cell)); err == nil {
			return at, nil
		}
	}
	return time.Time{}, fmt.Errorf("%q is in a format this import does not read: set Jira's date format (Settings → System → Look and feel) to dd/MMM/yy h:mm a or yyyy-MM-dd HH:mm and export again", cell)
}
