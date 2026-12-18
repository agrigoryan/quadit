package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// Lines of Claude Code's task tools, written as it writes them.
func taskUse(id, tool, input string) string {
	return `{"type":"assistant","message":{"id":"msg_` + id + `","content":[{"type":"tool_use","id":"toolu_` + id + `","name":"` + tool + `","input":` + input + `}]}}`
}

func taskResult(id, kept string, failed bool) string {
	return fmt.Sprintf(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_%s","is_error":%v,"content":"r"}]},"tool_use_result":%s}`, id, failed, kept)
}

func taskCreated(id, task, subject string) []string {
	return []string{taskUse(id, "TaskCreate", `{"subject":"`+subject+`","description":"d"}`), taskResult(id, `{"task":{"id":"`+task+`","subject":"`+subject+`"}}`, false)}
}

func taskUpdated(id, input string) []string {
	return []string{taskUse(id, "TaskUpdate", input), taskResult(id, `{"success":true}`, false)}
}

// planOf reads lines as Claude Code's output, from the list spec gives,
// and says the transcript they make: an item a line, kind, state, tool,
// title and body.
func planOf(t *testing.T, spec agent.RunSpec, parts ...[]string) ([]string, *transcript) {
	t.Helper()
	spec.Now = time.Now
	reader := agent.ClaudeCode{}.Reader(spec)
	tr := newPlainTranscript()
	for _, part := range parts {
		for _, line := range part {
			tr.said(reader.Line([]byte(line)))
		}
	}
	var said []string
	for _, it := range transcriptOf(tr) {
		said = append(said, it.Kind+" "+it.State+" "+it.Tool+" "+it.Title+" | "+strings.ReplaceAll(it.Body, "\n", " / "))
	}
	return said, tr
}

func wantSaid(t *testing.T, said, want []string) {
	t.Helper()
	if !slices.Equal(said, want) {
		t.Fatalf("the transcript\n%s\nwant\n%s", strings.Join(said, "\n"), strings.Join(want, "\n"))
	}
}

// The task tools make the plan, one item a run: made at the first
// change, changed as the list is, an entry a line with its mark, a
// deleted one left out, a status not known read as pending; its title
// how many are done; running until the run ends, then ok. A call that
// succeeds makes no tool item; one that fails does, failed, whether its
// result says so as an error or as success false.
func TestTheTaskToolsMakeOnePlan(t *testing.T) {
	t.Parallel()
	said, tr := planOf(t, agent.RunSpec{},
		[]string{`{"type":"assistant","message":{"content":[{"type":"text","text":"A plan."}]}}`},
		taskCreated("1", "1", "Read the code"), taskCreated("2", "2", "Write the test"), taskCreated("3", "3", "Gone soon"), taskCreated("4", "4", "Ship it"),
		taskUpdated("5", `{"taskId":"1","status":"completed"}`), taskUpdated("6", `{"taskId":2,"status":"in_progress","subject":"Write the tests"}`),
		taskUpdated("7", `{"taskId":"3","status":"deleted"}`), taskUpdated("8", `{"taskId":"4","status":"blocked"}`),
		// The status its result says, when its input says none.
		[]string{taskUse("9", "TaskCreate", `{"subject":"Then this"}`), taskResult("9", `{"task":{"id":"5","subject":"Then this"}}`, false),
			taskUse("10", "TaskUpdate", `{"taskId":"5"}`), taskResult("10", `{"success":true,"statusChange":{"from":"pending","to":"completed"}}`, false)},
		[]string{taskUse("11", "TaskGet", `{"taskId":"1"}`), taskResult("11", `{"task":{"id":"1","subject":"Read the code","status":"completed"}}`, false)},
		[]string{taskUse("12", "TaskUpdate", `{"taskId":"9","status":"completed"}`), `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_12","is_error":true,"content":"Task not found"}]}}`},
		// Failed by its result alone: no entry, no change, a failed row.
		[]string{taskUse("13", "TaskUpdate", `{"taskId":"4","status":"completed"}`), taskResult("13", `{"success":false}`, false),
			taskUse("14", "TaskCreate", `{"subject":"Phantom"}`), taskResult("14", `{"success":false}`, false)},
	)
	wantSaid(t, said, []string{
		"text ok   | A plan.",
		"plan running  2 of 4 done | [x] Read the code / [~] Write the tests / [ ] Ship it / [x] Then this",
		"tool failed TaskUpdate TaskUpdate 9 | Task not found",
		"tool failed TaskUpdate TaskUpdate 4 | r",
		"tool failed TaskCreate TaskCreate Phantom | r",
	})
	tr.endOpen()
	if ended := transcriptOf(tr); len(ended) != 1 || ended[0].Kind != wire.ItemPlan || ended[0].State != wire.ItemOK || ended[0].Ordinal != 2 {
		t.Fatalf("at the end %+v", ended)
	}
}

// The plan is the main thread's: a subagent's task calls are tools as any
// other, under it. A subject is masked whole before it is cut. A list
// past MaxPlan entries counts the rest.
func TestThePlanIsTheMainThreadsMaskedAndBounded(t *testing.T) {
	t.Parallel()
	sub := func(line string) string {
		return strings.Replace(line, `{"type":"assistant",`, `{"type":"assistant","parent_tool_use_id":"toolu_a",`, 1)
	}
	said, _ := planOf(t, agent.RunSpec{},
		[]string{`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_a","name":"Agent","input":{"description":"Help"}}]}}`,
			sub(taskUse("1", "TaskCreate", `{"subject":"Its own"}`)), taskResult("1", `{"task":{"id":"1","subject":"Its own"}}`, false)},
	)
	wantSaid(t, said, []string{"subagent running Agent Help | ", "tool ok TaskCreate TaskCreate Its own | r"})

	const token = "qd_0123456789abcdefghij"
	mask := func(s string) string { return strings.ReplaceAll(s, token, "[run token]") }
	long := strings.Repeat(" ", agent.MaxSubject-10) + token
	quoted, _ := json.Marshal(long)
	said, _ = planOf(t, agent.RunSpec{Mask: mask}, []string{taskUse("1", "TaskCreate", `{"subject":`+string(quoted)+`}`), taskResult("1", `{"task":{"id":"1"}}`, false)})
	if len(said) != 1 || strings.Contains(said[0], "qd_") || !strings.Contains(said[0], "[ ] [run") {
		t.Fatalf("a secret at a subject's cut: %q", said)
	}

	var many []string
	for i := range agent.MaxPlan + 5 {
		many = append(many, taskCreated(fmt.Sprint(i), fmt.Sprint(i), "x")...)
	}
	said, _ = planOf(t, agent.RunSpec{}, many)
	if len(said) != 1 || !strings.Contains(said[0], fmt.Sprintf("0 of %d done", agent.MaxPlan+5)) || !strings.HasSuffix(said[0], "… and 5 more") {
		t.Fatalf("past the bound: %.200q", said)
	}
}

// A resumed session's list goes on from what its last run left: an
// update of an earlier entry shows the list whole, at the run's first
// change; a run that only reads it shows no plan; TaskList's list takes
// its place; an update of an entry not known is passed over.
func TestAResumedSessionGoesOnWithItsList(t *testing.T) {
	t.Parallel()
	kept := []agent.PlanTask{{ID: "1", Subject: "Read", Status: agent.PlanDone}, {ID: "2", Subject: "Write", Status: agent.PlanPending}}
	said, _ := planOf(t, agent.RunSpec{Plan: kept}, taskUpdated("1", `{"taskId":"2","status":"in_progress"}`))
	wantSaid(t, said, []string{"plan running  1 of 2 done | [x] Read / [~] Write"})

	said, _ = planOf(t, agent.RunSpec{Plan: kept}, []string{taskUse("1", "TaskList", `{}`), taskResult("1", `{"tasks":[{"id":"1","subject":"Read","status":"completed"}]}`, false)},
		taskUpdated("2", `{"taskId":"7","status":"completed"}`))
	wantSaid(t, said, nil)

	said, _ = planOf(t, agent.RunSpec{Plan: kept}, []string{taskUse("1", "TaskList", `{}`), taskResult("1", `{"tasks":[{"id":"1","subject":"Read","status":"completed"}]}`, false)},
		taskCreated("2", "3", "Ship"))
	wantSaid(t, said, []string{"plan running  1 of 2 done | [x] Read / [ ] Ship"})
}

// Run 1 then run 2 of one session, as recorded: run 2 goes on from the
// list run 1 left, kept by the runner beside its session (the list run 2
// reads of the program is left out here, so only what was kept says it).
// A new session starts from nothing.
func TestTheRunsOfASessionShareTheirList(t *testing.T) {
	t.Parallel()
	second := []fakeagent.Step{}
	for _, line := range recordedLines(t, "claude-recorded-plan-resume-2") {
		if !strings.Contains(line, `"TaskList"`) && !strings.Contains(line, `"tasks":[`) {
			second = append(second, fakeagent.Step{Out: line})
		}
	}
	zero := 0
	second = append(second, fakeagent.Step{Exit: &zero})
	w := newWorld(t, "claude", fixture("claude-recorded-plan-resume-1", 0, ""), second, fixture("claude-recorded-plan-resume-2", 0, ""))
	first := w.srv.request(w.claim("SVA-12"))
	w.serve()
	if end := w.srv.waitEnd(t, first); end.State != wire.StateDone {
		t.Fatalf("run 1 ended %+v\n%s", end, w.out.String())
	}
	session := w.starts()[0].Argv[slices.Index(w.starts()[0].Argv, "--session-id")+1]
	plan := func(run string) string {
		for _, it := range w.srv.transcript(run) {
			if it.Kind == wire.ItemPlan {
				return it.State + " " + it.Title + " | " + strings.ReplaceAll(it.Body, "\n", " / ")
			}
		}
		return ""
	}
	if got := plan(first); got != "ok 1 of 2 done | [x] xxxxx / [ ] xxxx" {
		t.Fatalf("run 1's plan %q", got)
	}
	c := w.claim("SVA-12")
	c.Session.NativeSession, c.Session.Resume = session, true
	again := w.srv.request(c)
	if end := w.srv.waitEnd(t, again); end.State != wire.StateDone {
		t.Fatalf("run 2 ended %+v", end)
	}
	if got := plan(again); got != "ok 2 of 3 done | [x] xxxxx / [x] xxxx / [ ] xxxxx" {
		t.Fatalf("run 2's plan %q", got)
	}
	var kept map[string]keptPlan
	if raw, err := os.ReadFile(filepath.Join(w.dir, "plans.json")); err != nil || json.Unmarshal(raw, &kept) != nil || len(kept[session].Tasks) != 3 {
		t.Fatalf("the lists kept %+v: %v", kept, err)
	}
	// A fresh session: its run's list is its own, from nothing.
	fresh := w.srv.request(w.claim("SVA-12"))
	if end := w.srv.waitEnd(t, fresh); end.State != wire.StateDone {
		t.Fatalf("run 3 ended %+v", end)
	}
	if got := plan(fresh); got != "ok 2 of 3 done | [x] xxxxx / [x] xxxx / [ ] xxxxx" {
		t.Fatalf("run 3's plan, of what the program listed: %q", got)
	}
	if spec := w.starts()[2].Argv; slices.Contains(spec, "--resume") {
		t.Fatalf("run 3 resumed: %q", spec)
	}
}

// A plan past the body's bound ends in a line that says how many more
// entries it has.
func TestAPlanPastItsBoundSaysHowManyMore(t *testing.T) {
	t.Parallel()
	tr := newPlainTranscript()
	tasks := make([]agent.PlanTask, 2000)
	for i := range tasks {
		tasks[i] = agent.PlanTask{Subject: fmt.Sprintf("%04d %s", i, strings.Repeat("x", 150)), Status: agent.PlanDone}
	}
	tr.said([]agent.Event{agent.PlanSaid{Tasks: tasks, Changed: true}})
	items := transcriptOf(tr)
	body := items[0].Body
	lines := strings.Split(body, "\n")
	last := lines[len(lines)-1]
	if len(body) > wire.MaxTextBody || items[0].Title != "2000 of 2000 done" || last != fmt.Sprintf("… and %d more", 2000-(len(lines)-1)) || len(lines) < 300 {
		t.Fatalf("%d bytes, %d lines, the last %q, titled %q", len(body), len(lines), last, items[0].Title)
	}
}

// The lists kept beside the sessions are bounded: the newest 200, and
// maxPlansBytes of entries; the list just written always stays.
func TestTheListsKeptAreBounded(t *testing.T) {
	t.Parallel()
	plans := &sessionPlans{path: filepath.Join(t.TempDir(), "plans.json")}
	start := time.Now()
	for i := range 210 {
		plans.set(fmt.Sprintf("s%03d", i), []agent.PlanTask{{ID: "1", Subject: "x", Status: agent.PlanDone}}, start.Add(time.Duration(i)*time.Second))
	}
	if len(plans.read()) != 200 || plans.get("s009") != nil || len(plans.get("s010")) != 1 {
		t.Fatalf("%d kept", len(plans.read()))
	}
	big := make([]agent.PlanTask, agent.MaxPlan)
	for i := range big {
		big[i] = agent.PlanTask{ID: fmt.Sprint(i), Subject: strings.Repeat("y", agent.MaxSubject), Status: agent.PlanPending}
	}
	for i := range 6 {
		plans.set(fmt.Sprintf("big%d", i), big, start.Add(time.Hour+time.Duration(i)*time.Second))
	}
	if raw, _ := os.ReadFile(plans.path); len(raw) > maxPlansBytes+maxPlansBytes/4 || len(plans.get("big5")) != agent.MaxPlan || plans.get("big0") != nil {
		t.Fatalf("%d bytes kept", len(raw))
	}
}
