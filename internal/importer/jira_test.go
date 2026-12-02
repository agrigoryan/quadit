package importer

import (
	"reflect"
	"strings"
	"testing"
)

func TestJiraRead(t *testing.T) {
	plan, err := jira{}.Read(t.Context(), "testdata/jira.csv", nil, Service{})
	if err != nil {
		t.Fatal(err)
	}
	want := []Task{
		{Number: 2, Ext: "PAY-2", Title: "Pay with saved card", Status: "In Review", Category: "started", Priority: 2, Assignee: "Ann Lee",
			Labels: []string{"frontend", "payments"}, DueOn: "2026-12-15", Estimate: new(5), Epic: "Checkout redesign",
			Description: "## Goal\nLet a **returning** customer pay in *one* click.\n- card on file\n  - last four digits\n```js\nconst card = saved[*0*];\n```\nSee [the spec](https://example.com/spec).",
			Comments: []Comment{
				{Author: "Ann Lee", At: "2026-12-01 11:00", Body: "Started on the **form**.\nTwo fields so far."},
				{Author: "Bob Stone", At: "2026-12-02 15:05", Body: "Looks good"},
			}},
		{Number: 3, Ext: "PAY-3", Title: "Write the card form", Status: "Done", Category: "done", Priority: 3, Assignee: "Bob Stone",
			DueOn: "2026-12-10", Estimate: new(2), ParentExt: "PAY-2"},
		{Number: 4, Ext: "PAY-4", Title: "Total shows twice", Status: "Won't Do", Category: "canceled", Priority: 4,
			Labels: []string{"bug", "checkout", "ui"}, Description: `The total "€ 12" shows twice, in *some* browsers.`,
			Comments: []Comment{
				{Author: "Ann Lee", At: "2026-11-07 08:15", Body: "Can't reproduce; closing."},
				{Body: "random note without a date"},
			}},
		{Number: 5, Ext: "PAY-5", Title: "Update the docs", Status: "To Do", Category: "unstarted", Priority: 1, Assignee: "Dee Park", Estimate: new(3)},
	}
	if !reflect.DeepEqual(plan.Tasks, want) {
		t.Fatalf("got\n%+v\nwant\n%+v", plan.Tasks, want)
	}
	if want := []Epic{{Name: "Checkout redesign"}}; !reflect.DeepEqual(plan.Epics, want) {
		t.Fatalf("epics %+v", plan.Epics)
	}
	if plan.Source != "jira" || len(plan.Notes) != 1 || !strings.Contains(plan.Notes[0], "sprints") {
		t.Fatalf("source %q, notes %q", plan.Source, plan.Notes)
	}
}

// An export with fewer columns, as "current fields" gives, or an older one:
// no status category, no ids, the parent by its key, the epic by Epic Link.
func TestJiraReadFewColumns(t *testing.T) {
	text := "Issue key,Issue Type,Summary,Status,Resolved,Parent,Epic Link,Priority\n" +
		"OPS-1,Epic,Security,Open,,,,\n" +
		"OPS-7,Story,Rotate keys,Closed,,,OPS-1,\n" +
		"OPS-8,Sub-task,Check the backups,Open,2/Jan/26 9:00 AM,OPS-7,,Hoch\n" +
		"OPS-9,Task,Renew,Open,,,,Hoch\n"
	plan, err := jira{}.Read(t.Context(), writeFile(t, "jira.csv", text), nil, Service{})
	if err != nil {
		t.Fatal(err)
	}
	want := []Task{
		{Number: 7, Ext: "OPS-7", Title: "Rotate keys", Status: "Closed", Category: "done", Epic: "Security"},
		{Number: 8, Ext: "OPS-8", Title: "Check the backups", Status: "Open", Category: "done", ParentExt: "OPS-7"},
		{Number: 9, Ext: "OPS-9", Title: "Renew", Status: "Open", Category: "unstarted"},
	}
	if !reflect.DeepEqual(plan.Tasks, want) {
		t.Fatalf("got\n%+v\nwant\n%+v", plan.Tasks, want)
	}
	// A priority in another language comes in as none, and the import says so.
	if len(plan.Notes) != 2 || !strings.HasSuffix(plan.Notes[1], `as no priority: "Hoch". Export with Jira's language set to English to keep them.`) {
		t.Fatalf("notes %q", plan.Notes)
	}
}

// A search that leaves the epics out still names them: a story's parent
// that is not in the file is its epic, by Parent summary; a sub-task's is
// a task. Parent key names the parent where there is no Issue id to look
// Parent up by.
func TestJiraReadParentsNotInTheFile(t *testing.T) {
	text := "Issue key,Issue Type,Summary,Parent,Parent key,Parent summary\n" +
		"WEB-1,Story,Sign in,20001,WEB-9,Accounts\n" +
		"WEB-2,Sub-task,Button,20002,WEB-8,Sign up\n" +
		"WEB-3,Task,Form,20003,WEB-1,Sign in\n" +
		"WEB-4,Bug,Typo,,,\n"
	plan, err := jira{}.Read(t.Context(), writeFile(t, "jira.csv", text), nil, Service{})
	if err != nil {
		t.Fatal(err)
	}
	want := []Task{
		{Number: 1, Ext: "WEB-1", Title: "Sign in", Category: "unstarted", Epic: "Accounts"},
		{Number: 2, Ext: "WEB-2", Title: "Button", Category: "unstarted", ParentExt: "WEB-8"},
		{Number: 3, Ext: "WEB-3", Title: "Form", Category: "unstarted", ParentExt: "WEB-1"},
		{Number: 4, Ext: "WEB-4", Title: "Typo", Category: "unstarted"},
	}
	if !reflect.DeepEqual(plan.Tasks, want) {
		t.Fatalf("got\n%+v\nwant\n%+v", plan.Tasks, want)
	}
}

func TestJiraReadFailures(t *testing.T) {
	cases := []struct{ name, text, want string }{
		{"a due date in another language", "Issue key,Summary,Due date\nPAY-1,One,1/déc./26\n", `line 2: PAY-1: the due date "1/déc./26" is in a format this import does not read`},
		{"a comment's date that is not one", "Issue key,Summary,Comment\nPAY-1,One,yesterday;557058:ann;hi\n", `PAY-1: a comment's date "yesterday" is in a format`},
		{"an issue with no key", "Summary,Status\nOne,Done\n", `"One" has no Issue key or Issue id`},
		{"no Summary column", "Issue key,Status\nPAY-1,Done\n", `there is no Summary column`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := jira{}.Read(t.Context(), writeFile(t, "jira.csv", tc.text), nil, Service{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}
