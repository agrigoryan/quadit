package runner

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// The task tools make the plan, one item a run: made at the first
// TaskCreate, changed as the list is, an entry a line with its mark, a
// deleted one left out, a status not known read as pending; its title
// how many are done; running until the run ends, then ok. A call that
// succeeds makes no tool item; one that fails does, failed.
func TestTheTaskToolsMakeOnePlan(t *testing.T) {
	use := func(id, tool, input string) string {
		return `{"type":"assistant","message":{"id":"msg_` + id + `","content":[{"type":"tool_use","id":"toolu_` + id + `","name":"` + tool + `","input":` + input + `}]}}`
	}
	result := func(id, kept string, failed bool) string {
		return fmt.Sprintf(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_%s","is_error":%v,"content":"r"}]},"tool_use_result":%s}`, id, failed, kept)
	}
	created := func(id, task, subject string) []string {
		return []string{use(id, "TaskCreate", `{"subject":"`+subject+`","description":"d"}`), result(id, `{"task":{"id":"`+task+`","subject":"`+subject+`"}}`, false)}
	}
	updated := func(id, input string) []string {
		return []string{use(id, "TaskUpdate", input), result(id, `{"success":true}`, false)}
	}
	var lines []string
	for _, part := range [][]string{
		{`{"type":"assistant","message":{"content":[{"type":"text","text":"A plan."}]}}`},
		created("1", "1", "Read the code"), created("2", "2", "Write the test"), created("3", "3", "Gone soon"), created("4", "4", "Ship it"),
		updated("5", `{"taskId":"1","status":"completed"}`), updated("6", `{"taskId":2,"status":"in_progress","subject":"Write the tests"}`),
		updated("7", `{"taskId":"3","status":"deleted"}`), updated("8", `{"taskId":"4","status":"blocked"}`),
		{use("9", "TaskList", `{}`), result("9", `{"tasks":[]}`, false), use("10", "TaskGet", `{"taskId":"1"}`), result("10", `{}`, false)},
		{use("11", "TaskUpdate", `{"taskId":"9","status":"completed"}`), `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_11","is_error":true,"content":"Task not found"}]}}`},
	} {
		lines = append(lines, part...)
	}
	reader := claudeCode{}.Reader(runSpec{Now: time.Now})
	tr := newPlainTranscript()
	for _, line := range lines {
		tr.said(reader.Line([]byte(line)))
	}
	items := transcriptOf(tr)
	tr.endOpen()
	ended := transcriptOf(tr)
	var said []string
	for _, it := range items {
		said = append(said, it.Kind+" "+it.State+" "+it.Tool+" "+it.Title+" | "+strings.ReplaceAll(it.Body, "\n", " / "))
	}
	want := []string{
		"text ok   | A plan.",
		"plan running  1 of 3 done | [x] Read the code / [~] Write the tests / [ ] Ship it",
		"tool failed TaskUpdate TaskUpdate 9 | Task not found",
	}
	if strings.Join(said, "\n") != strings.Join(want, "\n") {
		t.Fatalf("the transcript\n%s\nwant\n%s", strings.Join(said, "\n"), strings.Join(want, "\n"))
	}
	if len(ended) != 1 || ended[0].Kind != ItemPlan || ended[0].State != ItemOK || ended[0].Ordinal != 2 {
		t.Fatalf("at the end %+v", ended)
	}
}

// A plan past the body's bound ends in a line that says how many more
// entries it has.
func TestAPlanPastItsBoundSaysHowManyMore(t *testing.T) {
	tr := newPlainTranscript()
	entries := make([]planEntry, 2000)
	for i := range entries {
		entries[i] = planEntry{Subject: fmt.Sprintf("%04d %s", i, strings.Repeat("x", 150)), Status: planDone}
	}
	tr.said([]programEvent{planSaid{Entries: entries}})
	items := transcriptOf(tr)
	body := items[0].Body
	lines := strings.Split(body, "\n")
	last := lines[len(lines)-1]
	if len(body) > maxTextBody || items[0].Title != "2000 of 2000 done" || last != fmt.Sprintf("… and %d more", 2000-(len(lines)-1)) || len(lines) < 300 {
		t.Fatalf("%d bytes, %d lines, the last %q, titled %q", len(body), len(lines), last, items[0].Title)
	}
}
