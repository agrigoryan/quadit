package runner

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/fixtureguard"
	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// fixtureHeader is the first line of a fixture of a program's output: how
// it was made, and what the reader must make of the lines after it.
type fixtureHeader struct {
	Fixture  string `json:"fixture"` // synthetic, or recorded
	Exit     int    `json:"exit"`
	Stderr   string `json:"stderr"`
	Expect   string `json:"expect"`
	Final    string `json:"final"`
	ResetsAt string `json:"resets_at"`
	Session  string `json:"session"`
	// Resume is the session the run went on in, and Model the model it was
	// started with: a talk that asks for either counts one request more.
	Resume string `json:"resume"`
	Model  string `json:"model"`
	// Items are the transcript the output makes, an item a line
	// (itemLine); Usage what it says was used. Left out: not checked.
	Items []string    `json:"items"`
	Usage *wire.Usage `json:"usage"`
	// Accepted is whether the provider took the turn (left out: not
	// checked).
	Accepted *bool `json:"accepted"`
	// Says are the messages given to the program while it worked, each
	// after how many lines: every one must be read as taken.
	Says []struct {
		After int    `json:"after"`
		ID    string `json:"id"`
		Text  string `json:"text"`
	} `json:"says"`
}

// everyProgram are the programs a runner starts.
func everyProgram() []agent.Program {
	var out []agent.Program
	for _, name := range agent.KnownNames() {
		p, _ := agent.Known(name)
		out = append(out, p)
	}
	return out
}

// noInput is a program's input that nobody reads.
type noInput struct{}

func (noInput) WriteLine([]byte) {}
func (noInput) Close()           {}

// reading is p's talk of a run of spec, begun, for a test that reads what
// the program prints and not what it is told.
func reading(p agent.Program, spec agent.RunSpec) agent.Talk {
	if spec.Now == nil {
		spec.Now = time.Now
	}
	talk := p.Talk(spec, noInput{})
	talk.Begin(agent.Message{ID: "prompt", Text: "Do it."})
	return talk
}

// codexThread is the thread of codexOpening.
const codexThread = "33333333-3333-3333-3333-333333333333"

// codexOpening is what Codex's app server prints until its first turn is
// asked for.
func codexOpening() []string {
	return []string{`{"id":1,"result":{}}`, `{"id":2,"result":{"data":[]}}`,
		`{"id":3,"result":{"thread":{"id":"` + codexThread + `"},"model":"gpt-x"}}`}
}

// codexTurn is a turn's start (status inProgress) or its end.
func codexTurn(id, status string) string {
	method := "turn/completed"
	if status == "inProgress" {
		method = "turn/started"
	}
	return `{"method":"` + method + `","params":{"threadId":"` + codexThread + `","turn":{"id":"` + id + `","status":"` + status + `"}}}`
}

// codexItem is an edge (started, completed) of an item, its fields given.
func codexItem(edge, fields string) string {
	return `{"method":"item/` + edge + `","params":{"threadId":"` + codexThread + `","item":{` + fields + `}}}`
}

// begunCodex is Codex's talk with its first turn begun.
func begunCodex(spec agent.RunSpec) agent.Talk {
	talk := reading(agent.Codex{}, spec)
	for _, line := range append(codexOpening(), codexTurn("t1", "inProgress")) {
		talk.Line([]byte(line))
	}
	return talk
}

// agyOpening is what Antigravity prints until its first prompt is sent.
func agyOpening() []string {
	return []string{`{"id":1,"result":{"protocolVersion":1}}`, `{"id":2,"result":{"sessionId":"s"}}`}
}

// agyWords is a piece of the words of a step, text given as JSON.
func agyWords(step, text string) string {
	return `{"method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","messageId":"` + step + `","content":{"type":"text","text":` + text + `}}}}`
}

// agyDone is the end of its first prompt.
const agyDone = `{"id":3,"result":{"stopReason":"end_turn"}}`

// updateFixtures writes the items, the usage and the final answer a
// fixture's header expects as they are read now: each change is then read by eye in the
// diff (go test -run OutputIsRead -update-fixtures).
var updateFixtures = flag.Bool("update-fixtures", false, "write the items, usage and final answers of the fixtures' headers anew")

// itemLine is an item in a line: its ordinal (^ its parent), kind (: its
// tool), state, title, meta, and its body's length and first words.
func itemLine(it wire.RunItem) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d", it.Ordinal)
	if it.Parent != 0 {
		fmt.Fprintf(&b, "^%d", it.Parent)
	}
	b.WriteString(" " + it.Kind)
	if it.Tool != "" {
		b.WriteString(":" + it.Tool)
	}
	b.WriteString(" " + it.State)
	if it.Title != "" {
		fmt.Fprintf(&b, " %q", it.Title)
	}
	if m := it.Meta; m != nil {
		if m.Path != "" {
			b.WriteString(" path=" + m.Path)
		}
		if m.Added != nil || m.Removed != nil {
			fmt.Fprintf(&b, " +%d-%d", deref(m.Added), deref(m.Removed))
		}
		if m.Exit != nil {
			fmt.Fprintf(&b, " exit=%d", *m.Exit)
		}
		if m.MS != 0 {
			fmt.Fprintf(&b, " ms=%d", m.MS)
		}
		if m.Before != 0 || m.After != 0 {
			fmt.Fprintf(&b, " tokens=%d>%d", m.Before, m.After)
		}
		if m.Cut {
			b.WriteString(" cut")
		}
	}
	if it.Body != "" {
		fmt.Fprintf(&b, " body(%d)=%q", len(it.Body), wire.OneLine(it.Body, 24))
	}
	return b.String()
}

func deref(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}

// transcriptOf is the transcript events make, all of it: what a server
// would hold of it once everything was sent.
func transcriptOf(tr *transcript) []wire.RunItem {
	byOrdinal := map[int]wire.RunItem{}
	for {
		w, ok := tr.take()
		if !ok {
			break
		}
		for _, it := range w.Items {
			byOrdinal[it.Ordinal] = it
		}
		tr.sent(w)
	}
	var out []wire.RunItem
	for _, ordinal := range slices.Sorted(maps.Keys(byOrdinal)) {
		out = append(out, byOrdinal[ordinal])
	}
	return out
}

// readFixtures reads every fixture of a program through its talk.
func readFixtures(t *testing.T, p agent.Program) {
	t.Helper()
	const folder = "/home/p/devel/game"
	now := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	files, _ := filepath.Glob(filepath.Join("testdata", "programs", p.Name()+"-*.jsonl"))
	recorded := map[string][]string{
		"claude": {"recorded-tools", "recorded-subagent", "recorded-background-subagent", "recorded-compaction", "recorded-lost", "recorded-stop",
			"recorded-partial", "recorded-partial-tools", "recorded-partial-subagent", "recorded-plan", "recorded-plan-resume-1", "recorded-plan-resume-2", "recorded-stop-int",
			"real-fresh", "real-resume", "real-lost", "real-tools", "recorded-message"},
		"codex": {"recorded-files", "recorded-commands", "recorded-resume", "recorded-subagent", "recorded-stop", "recorded-bad-model", "recorded-lost"},
		"agy": {"recorded-work", "recorded-message", "recorded-message-writing", "recorded-resume", "recorded-subagent", "recorded-background", "recorded-stop",
			"recorded-schedule", "recorded-bad-model", "recorded-lost", "recorded-signedout"},
	}
	for _, want := range append([]string{"fresh", "resume", "lost", "limit", "signedout", "error"}, recorded[p.Name()]...) {
		if !slices.Contains(files, filepath.Join("testdata", "programs", p.Name()+"-"+want+".jsonl")) {
			t.Fatalf("no fixture %s-%s", p.Name(), want)
		}
	}
	kinds := map[string]agent.OutcomeKind{"ok": agent.OutcomeOK, "usage_limit": agent.OutcomeUsageLimit, "not_signed_in": agent.OutcomeNotSignedIn, "lost_session": agent.OutcomeLostSession, "failed": agent.OutcomeFailed}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(raw), "{folder}", folder)), "\n")
			var head fixtureHeader
			if err := json.Unmarshal([]byte(lines[0]), &head); err != nil || head.Fixture == "" || head.Expect == "" {
				t.Fatalf("the first line is not a fixture's header: %s", lines[0])
			}
			clock := func() time.Time { return now }
			reader := reading(p, agent.RunSpec{Folder: folder, Resume: head.Resume, Model: head.Model, Now: clock})
			tr := newTranscript(1, func(s string) string { return s }, func(s string) string { return s }, clock)
			tr.workIn(folder, true)
			var session string
			accepted, taken := false, []string{}
			says := head.Says
			for i, line := range lines[1:] {
				for ; len(says) > 0 && says[0].After <= i; says = says[1:] {
					if !reader.Say(agent.Message{ID: says[0].ID, Text: says[0].Text}) {
						t.Fatalf("the message said after %d lines found the work over", i)
					}
				}
				events := reader.Line([]byte(line))
				for _, ev := range events {
					switch ev := ev.(type) {
					case agent.UnreadableLine:
						t.Fatalf("a line of the program's own output read as unreadable: %s", line)
					case agent.TurnTaken:
						accepted = true
					case agent.SessionSaid:
						session = ev.Session
					case agent.MessageTaken:
						taken = append(taken, ev.ID)
					}
				}
				tr.said(events)
			}
			var items []string
			for _, it := range transcriptOf(tr) {
				items = append(items, itemLine(it))
			}
			out := reader.End(head.Exit, []byte(head.Stderr))
			if *updateFixtures {
				rewriteHeader(t, file, items, tr.usageNow(), out.Final)
				return
			}
			if out.Kind != kinds[head.Expect] {
				t.Fatalf("read as %d (%s), want %s", out.Kind, out.Detail, head.Expect)
			}
			if len(taken) != len(head.Says) {
				t.Fatalf("%d messages said, taken %q", len(head.Says), taken)
			}
			if out.Final != head.Final {
				t.Fatalf("final %q, want %q", out.Final, head.Final)
			}
			if head.ResetsAt != "" {
				want, _ := time.Parse(time.RFC3339, head.ResetsAt)
				if !out.ResetsAt.Equal(want) {
					t.Fatalf("resets at %s, want %s", out.ResetsAt.UTC(), want)
				}
			}
			if head.Session != "" && session != head.Session {
				t.Fatalf("session %q, want %q", session, head.Session)
			}
			if head.Items != nil && !slices.Equal(items, head.Items) {
				t.Fatalf("items\n%s\nwant\n%s", strings.Join(items, "\n"), strings.Join(head.Items, "\n"))
			}
			if head.Usage != nil && !reflect.DeepEqual(tr.usageNow(), head.Usage) {
				t.Fatalf("usage %+v, want %+v", tr.usageNow(), head.Usage)
			}
			if head.Accepted != nil && accepted != *head.Accepted {
				t.Fatalf("accepted %v, want %v", accepted, *head.Accepted)
			}
		})
	}
}

// rewriteHeader writes a fixture's header anew with the items, the usage
// and the final answer given, the rest of it as it was.
func rewriteHeader(t *testing.T, file string, items []string, usage *wire.Usage, final string) {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	first, rest, _ := strings.Cut(string(raw), "\n")
	head := map[string]any{}
	if err := json.Unmarshal([]byte(first), &head); err != nil {
		t.Fatal(err)
	}
	head["items"], head["usage"] = items, usage
	if delete(head, "final"); final != "" {
		head["final"] = final
	}
	line, err := json.Marshal(head)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(string(line)+"\n"+rest), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeCodeOutputIsRead(t *testing.T) {
	t.Parallel()
	readFixtures(t, agent.ClaudeCode{})
}

// TestNoFixtureSaysWhoseItWas keeps the recordings in testdata, which this
// public repository carries, free of what could tell whose they were
// (internal/fixtureguard, which scripts/scrubrecording refuses by too): in
// the text as it is and in each line decoded, its header's standard error
// among them, with the names of the tools it holds. A recorded one keeps
// nothing of the plan's use or of when it was made either.
func TestNoFixtureSaysWhoseItWas(t *testing.T) {
	t.Parallel()
	files, _ := filepath.Glob(filepath.Join("testdata", "programs", "*.jsonl"))
	if len(files) == 0 {
		t.Fatal("no fixtures")
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		lines := strings.Split(strings.TrimSpace(text), "\n")
		recorded := strings.Contains(lines[0], `"fixture":"recorded`)
		// A fixture written by hand may hold a made-up time it expects.
		unfit := func(bad string) bool { return bad != "" && (recorded || !strings.HasPrefix(bad, "a date and time")) }
		if bad := fixtureguard.Unfit(text); unfit(bad) {
			t.Errorf("%s holds %s", file, bad)
		}
		for i, line := range lines {
			var v any
			if err := json.Unmarshal([]byte(line), &v); err != nil {
				t.Fatalf("%s:%d: %v", file, i+1, err)
			}
			if bad := fixtureguard.UnfitValue(v); unfit(bad) {
				t.Errorf("%s:%d holds %s", file, i+1, bad)
			}
			if recorded && i > 0 {
				if bad := accountsOwn("", v); bad != "" {
					t.Errorf("%s:%d holds the account's or a real time: %s", file, i+1, bad)
				}
			}
		}
	}
}

// realTime is a date and a time of day.
var realTime = regexp.MustCompile(`\d{4}-\d\d-\d\d[T ]\d\d:\d\d`)

// accountsOwn is what a recorded fixture's decoded value v, of field key,
// still says of the account or of when it was made: a field of the plan's
// use, overage, rate limits or resets (a rate limit's status alone is
// kept), a number as large as a time, or a date and time. What a run used
// (its tokens, its cost) is kept: it says nothing of whose it was.
func accountsOwn(key string, v any) string {
	lower := strings.ToLower(key)
	if strings.Contains(lower, "utiliz") || strings.Contains(lower, "overage") || strings.Contains(lower, "reset") ||
		strings.Contains(lower, "ratelimittype") || strings.Contains(lower, "unifiedwindows") || strings.Contains(lower, "threshold") {
		return key
	}
	switch v := v.(type) {
	case map[string]any:
		for k, child := range v {
			if bad := accountsOwn(k, child); bad != "" {
				return bad
			}
		}
	case []any:
		for _, child := range v {
			if bad := accountsOwn(key, child); bad != "" {
				return bad
			}
		}
	case float64:
		if v >= 1e9 {
			return key
		}
	case string:
		if realTime.MatchString(v) {
			return key + " " + v
		}
	}
	return ""
}

func TestCodexOutputIsRead(t *testing.T) {
	t.Parallel()
	readFixtures(t, agent.Codex{})
}

func TestAntigravityOutputIsRead(t *testing.T) {
	t.Parallel()
	readFixtures(t, agent.Antigravity{})
}

func TestUnknownOutputLinesArePassedOver(t *testing.T) {
	t.Parallel()
	for _, p := range everyProgram() {
		t.Run(p.Name(), func(t *testing.T) {
			reader := reading(p, agent.RunSpec{Folder: "/f"})
			for _, line := range []string{"", "not json", "{", `{"type":"something_new","x":1}`, `{"type":"assistant","message":"a string"}`, `[1,2]`, `{"method":"item/started","params":{"item":null}}`, `{"method":"x/y","params":7}`, `{"id":99,"result":{}}`, strings.Repeat("x", 100000)} {
				// Passed over: nothing comes of it but, for a line that is not
				// the protocol's, that the attempt is not safe to repeat.
				if ev := reader.Line([]byte(line)); len(ev) > 1 || (len(ev) == 1 && ev[0] != agent.Event(agent.TurnTaken{}) && ev[0] != agent.Event(agent.UnreadableLine{})) {
					t.Fatalf("the line %.40q gave %+v", line, ev)
				}
			}
			if out := reader.End(0, nil); out.Kind != agent.OutcomeFailed {
				t.Fatalf("an exit 0 without a finished turn read as %d", out.Kind)
			}
		})
	}
}

func TestTheCommandsAreArgumentLists(t *testing.T) {
	t.Parallel()
	const session = "0199ffff-0000-7000-8000-00000000c1a1"
	for _, c := range []struct {
		p    agent.Program
		spec agent.RunSpec
		want string
	}{
		{agent.ClaudeCode{}, agent.RunSpec{Session: session, Title: "SVA-12"}, "-p --input-format stream-json --output-format stream-json --verbose --include-partial-messages --replay-user-messages --setting-sources project --session-id " + session + " --name SVA-12 --permission-mode bypassPermissions --disallowedTools AskUserQuestion CronCreate CronDelete CronList ScheduleWakeup RemoteTrigger"},
		{agent.ClaudeCode{}, agent.RunSpec{Resume: session}, "-p --input-format stream-json --output-format stream-json --verbose --include-partial-messages --replay-user-messages --setting-sources project --resume " + session + " --permission-mode bypassPermissions --disallowedTools AskUserQuestion CronCreate CronDelete CronList ScheduleWakeup RemoteTrigger"},
		{agent.ClaudeCode{}, agent.RunSpec{Resume: session, Model: "opus", Effort: "high"}, "-p --input-format stream-json --output-format stream-json --verbose --include-partial-messages --replay-user-messages --setting-sources project --resume " + session +
			" --model opus --effort high --permission-mode bypassPermissions --disallowedTools AskUserQuestion CronCreate CronDelete CronList ScheduleWakeup RemoteTrigger"},
		{agent.Codex{}, agent.RunSpec{Resume: session, Model: "gpt-x", Effort: "low"}, "app-server --disable plugins --disable apps --disable hooks --disable goals --disable sleep_tool"},
		{agent.Codex{}, agent.RunSpec{APIKey: "sk-x"}, "app-server --disable plugins --disable apps --disable hooks --disable goals --disable sleep_tool -c cli_auth_credentials_store=ephemeral"},
		// In the personal setup the person's own count, and when an agent works stays Quadit's to say.
		{agent.ClaudeCode{}, agent.RunSpec{Setup: core.SetupPersonal, Resume: session}, "-p --input-format stream-json --output-format stream-json --verbose --include-partial-messages --replay-user-messages --resume " + session + " --permission-mode bypassPermissions --disallowedTools AskUserQuestion CronCreate CronDelete CronList ScheduleWakeup RemoteTrigger"},
		{agent.Codex{}, agent.RunSpec{Setup: core.SetupPersonal}, "app-server --disable goals --disable sleep_tool"},
		{agent.Antigravity{}, agent.RunSpec{Setup: core.SetupClean, Keeps: "/q/agy"}, "acp --process-per-session --dangerously-skip-permissions --gemini-dir /q/agy"},
		{agent.Antigravity{}, agent.RunSpec{Setup: core.SetupPersonal, Keeps: "/q/agy"}, "acp --process-per-session --dangerously-skip-permissions --add-dir " + filepath.FromSlash("/q/agy/guard")},
	} {
		if got := strings.Join(c.p.Command(c.spec), " "); got != c.want {
			t.Fatalf("%s: %s\nwant %s", c.p.Name(), got, c.want)
		}
	}
}

func TestAResetTimeIsTheNextSuchTime(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 24, 16, 30, 0, 0, time.UTC)
	for text, want := range map[string]string{
		"6pm":                "2026-11-24T18:00:00Z",
		"3:05 PM":            "2026-11-25T15:05:00Z",
		"18:15":              "2026-11-24T18:15:00Z",
		"Nov 25th, 9:00 a.m": "2026-11-25T09:00:00Z",
	} {
		got, ok := agent.NextTimeOfDay(text, "", now)
		if w, _ := time.Parse(time.RFC3339, want); !ok || !got.Equal(w) {
			t.Fatalf("%q read as %s %v, want %s", text, got, ok, want)
		}
	}
	got, _ := agent.NextTimeOfDay("6pm", "America/New_York", now)
	if got.UTC().Format(time.RFC3339) != "2026-11-24T23:00:00Z" {
		t.Fatalf("6pm in New York read as %s", got.UTC())
	}
	if _, ok := agent.NextTimeOfDay("soon", "", now); ok {
		t.Fatal("no time read as one")
	}
}

func TestAToolIsBegunOnceAndEndedOnEitherEdge(t *testing.T) {
	t.Parallel()
	events := func(r agent.Talk, lines ...string) []agent.Event {
		var out []agent.Event
		for _, l := range lines {
			out = append(out, r.Line([]byte(l))...)
		}
		return out
	}
	spec := agent.RunSpec{Folder: "/f", Now: time.Now}
	if got := events(begunCodex(spec), `{"method":"item/started","params":{"threadId":"`+codexThread+`","item":null}}`); len(got) != 0 {
		t.Fatalf("an event with no item read as %v", got)
	}
	got := events(begunCodex(spec), codexItem("completed", `"id":"i1","type":"commandExecution","command":"ls","status":"completed","exitCode":0`))[1:]
	if len(got) != 2 || got[0].(agent.ToolBegun).Call.Command != "ls" || got[1].(agent.ToolEnded).ID != "i1" {
		t.Fatalf("a command seen only completed read as %#v", got)
	}
	both := events(begunCodex(spec), codexItem("started", `"id":"i1","type":"commandExecution"`), codexItem("completed", `"id":"i1","type":"commandExecution","exitCode":2,"status":"failed"`))[1:]
	if len(both) != 2 || !both[1].(agent.ToolEnded).Result.Failed || *both[1].(agent.ToolEnded).Result.Exit != 2 {
		t.Fatalf("one command read as %#v", both)
	}
	if got := events(reading(agent.ClaudeCode{}, spec), `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"x"}]}}`); len(got) != 1 ||
		got[0].(agent.ToolEnded).ID != "t" {
		t.Fatalf("a tool's result read as %#v", got)
	}
	// A file change's files: by the change's id and each path, one begun
	// at completion only begun then, a completion told twice ended once,
	// what it does to the file said when it adds or deletes it.
	const changed = `"id":"p","type":"fileChange","status":"completed","changes":[{"path":"/f/a","kind":{"type":"update"}},{"path":"/f/b","kind":{"type":"add"}}]`
	changes := events(begunCodex(spec), codexItem("started", `"id":"p","type":"fileChange","changes":[{"path":"/f/a","kind":{"type":"update"}}]`),
		codexItem("completed", changed), codexItem("completed", changed))
	var said []string
	for _, ev := range changes {
		switch ev := ev.(type) {
		case agent.ToolBegun:
			said = append(said, "begun "+ev.Call.Path+" "+ev.Call.Change)
		case agent.ToolEnded:
			said = append(said, "ended")
		}
	}
	if !slices.Equal(said, []string{"begun /f/a ", "ended", "begun /f/b added", "ended"}) {
		t.Fatalf("a file change read as %q", said)
	}
}

func TestOnlyARejectedRateLimitIsAUsageLimit(t *testing.T) {
	t.Parallel()
	// As Claude Code 2.1.331 prints it on every run, with rejected statuses
	// nested where they do not mean the turn was refused.
	warning := `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning","resetsAt":1795575600,"overageStatus":"rejected",` +
		`"unifiedWindows":{"seven_day":{"status":"rejected","resetsAt":1795575600}}}}`
	r := reading(agent.ClaudeCode{}, agent.RunSpec{})
	for _, line := range []string{warning, `{"type":"assistant","message":{"content":[{"type":"text","text":"ok"}]}}`, `{"type":"result","subtype":"success","is_error":false,"result":"ok"}`} {
		r.Line([]byte(line))
	}
	if out := r.End(0, nil); out.Kind != agent.OutcomeOK {
		t.Fatalf("a warning read as %d", out.Kind)
	}
	r = reading(agent.ClaudeCode{}, agent.RunSpec{})
	r.Line([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1795575600}}`))
	if out := r.End(1, nil); out.Kind != agent.OutcomeUsageLimit || out.ResetsAt.Unix() != 1795575600 {
		t.Fatalf("a rejected turn read as %d, resets %s", out.Kind, out.ResetsAt)
	}
}

func TestEveryProgramIsKnownByItsName(t *testing.T) {
	t.Parallel()
	for _, name := range core.Programs {
		if p, ok := agent.Known(name); !ok || p.Name() != name {
			t.Fatalf("%s: %v", name, p)
		}
	}
}

func TestAVersionIsReadFromWhatEachProgramPrints(t *testing.T) {
	t.Parallel()
	for out, want := range map[string]string{
		"2.1.331 (Claude Code)\n":   "2.1.331",
		"codex-cli 0.170.0\n":       "0.170.0",
		"codex-cli 0.171.0-alpha.2": "0.171.0-alpha.2",
		"no version here":           "",
	} {
		if got := agent.ProgramVersion([]byte(out)); got != want {
			t.Fatalf("%q read as %q, want %q", out, got, want)
		}
	}
}

func TestTheSignInCheckSaysSignedInSignedOutOrNotKnown(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		p      agent.Program
		exit   int
		output string
		signed bool
		known  bool
	}{
		{agent.ClaudeCode{}, 0, "", true, true},
		{agent.ClaudeCode{}, 1, "", false, true},
		{agent.ClaudeCode{}, 2, "", false, false},
		{agent.Codex{}, 0, "Logged in using ChatGPT", true, true},
		{agent.Codex{}, 1, "Not logged in", false, true},
		{agent.Codex{}, 1, "Error: could not read auth.json", false, false},
	} {
		signed, err := c.p.ReadSignedIn(c.exit, []byte(c.output))
		if signed != c.signed || (err == nil) != c.known {
			t.Fatalf("%s exit %d %q: %v %v", c.p.Name(), c.exit, c.output, signed, err)
		}
	}
}

// The kind of sign-in, from what the passive check printed: a
// subscription only on the whole form each program prints for one, with
// nothing against it (Claude Code 2.1.348's JSON, Codex 0.177.1's
// lines; values neutral); anything else unknown.
func TestTheSignInCheckSaysASubscriptionOnlyOnItsWholeForm(t *testing.T) {
	t.Parallel()
	plan := `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"someone@example.com","subscriptionType":"max"}`
	for _, c := range []struct {
		p      agent.Program
		output string
		kind   string
	}{
		{agent.ClaudeCode{}, plan, agent.SignInSubscription},
		{agent.ClaudeCode{}, plan + "\n", agent.SignInSubscription},
		{agent.ClaudeCode{}, `{"loggedIn":true,"authMethod":"oauth_token","apiProvider":"firstParty"}`, agent.SignInSubscription},
		{agent.ClaudeCode{}, `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","apiKeySource":"none"}`, agent.SignInSubscription},
		{agent.ClaudeCode{}, `{"loggedIn":true,"authMethod":"api_key","apiProvider":"firstParty","apiKeySource":"ANTHROPIC_API_KEY"}`, agent.SignInAPIKey},
		{agent.ClaudeCode{}, `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","apiKeySource":"ANTHROPIC_API_KEY"}`, agent.SignInAPIKey},
		{agent.ClaudeCode{}, `{"loggedIn":true,"authMethod":"api_key","apiProvider":"firstParty","apiKeySource":"apiKeyHelper"}`, agent.SignInAPIKey},
		// Against it, or not whole: not known.
		{agent.ClaudeCode{}, `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","apiKeySource":"some new source"}`, agent.SignInUnknown},
		{agent.ClaudeCode{}, `{"loggedIn":true,"authMethod":"api_key","apiProvider":"firstParty"}`, agent.SignInUnknown},
		{agent.ClaudeCode{}, `{"loggedIn":true,"authMethod":"some new method","apiProvider":"firstParty"}`, agent.SignInUnknown},
		{agent.ClaudeCode{}, `{"loggedIn":false,"authMethod":"claude.ai","apiProvider":"firstParty"}`, agent.SignInUnknown},
		{agent.ClaudeCode{}, `{"authMethod":"claude.ai","apiProvider":"firstParty"}`, agent.SignInUnknown},
		{agent.ClaudeCode{}, `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"bedrock"}`, agent.SignInUnknown},
		{agent.ClaudeCode{}, `{"loggedIn":true,"authMethod":"claude.ai"}`, agent.SignInUnknown},
		{agent.ClaudeCode{}, "a warning first\n" + plan, agent.SignInUnknown},
		{agent.ClaudeCode{}, plan + "\n" + `{"loggedIn":false}`, agent.SignInUnknown},
		{agent.ClaudeCode{}, plan[:40], agent.SignInUnknown},
		{agent.ClaudeCode{}, "Logged in", agent.SignInUnknown},
		{agent.Codex{}, "Logged in using ChatGPT", agent.SignInSubscription},
		{agent.Codex{}, "Logged in using ChatGPT\n", agent.SignInSubscription},
		{agent.Codex{}, "API key configured - sk-…\nAuthentication is checked when you send a request.", agent.SignInAPIKey},
		{agent.Codex{}, "API key configured - sk-…", agent.SignInAPIKey},
		{agent.Codex{}, "Logged in using an API key - sk-…", agent.SignInAPIKey},
		{agent.Codex{}, "Not logged in using ChatGPT", agent.SignInUnknown},
		{agent.Codex{}, "Logged in using ChatGPT\nAPI key configured - sk-…", agent.SignInUnknown},
		{agent.Codex{}, "warning: config.toml has an unknown field\nLogged in using ChatGPT", agent.SignInUnknown},
		{agent.Codex{}, "Logged in using ChatG", agent.SignInUnknown},
		{agent.Codex{}, "logged in using chatgpt", agent.SignInUnknown},
		{agent.Codex{}, "Not logged in", agent.SignInUnknown},
	} {
		if got := c.p.SignInKind([]byte(c.output)); got != c.kind {
			t.Errorf("%s %q: %q, want %q", c.p.Name(), c.output, got, c.kind)
		}
	}
}

// The environment a run starts with decides before the program's own
// check where the program's rule is known (a key it takes first), and
// says not known where it is not: never a subscription.
func TestAKeyOrAProviderInTheRunsEnvironmentIsNeverASubscription(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		p       agent.Program
		env     []string
		kind    string
		decided bool
	}{
		{agent.ClaudeCode{}, nil, "", false},
		{agent.ClaudeCode{}, []string{"ANTHROPIC_API_KEY="}, "", false},
		{agent.ClaudeCode{}, []string{"ANTHROPIC_API_KEY=sk-ant-x"}, agent.SignInAPIKey, true},
		{agent.ClaudeCode{}, []string{"ANTHROPIC_AUTH_TOKEN=x"}, agent.SignInUnknown, true},
		{agent.ClaudeCode{}, []string{"ANTHROPIC_BASE_URL=https://gateway.example"}, agent.SignInUnknown, true},
		{agent.ClaudeCode{}, []string{"ANTHROPIC_API_KEY=sk-ant-x", "CLAUDE_CODE_USE_BEDROCK=1"}, agent.SignInUnknown, true},
		{agent.ClaudeCode{}, []string{"CLAUDE_CODE_USE_VERTEX=1"}, agent.SignInUnknown, true},
		{agent.ClaudeCode{}, []string{"CLAUDE_CODE_USE_FOUNDRY=1"}, agent.SignInUnknown, true},
		{agent.ClaudeCode{}, []string{"CODEX_API_KEY=x", "OPENAI_API_KEY=x"}, "", false},
		{agent.Codex{}, nil, "", false},
		{agent.Codex{}, []string{"CODEX_API_KEY=sk-x"}, agent.SignInAPIKey, true},
		{agent.Codex{}, []string{"OPENAI_API_KEY=sk-x"}, agent.SignInUnknown, true},
		{agent.Codex{}, []string{"CODEX_API_KEY=sk-x", "OPENAI_API_KEY=sk-x"}, agent.SignInUnknown, true},
		{agent.Codex{}, []string{"CODEX_ACCESS_TOKEN=x"}, agent.SignInUnknown, true},
		{agent.Codex{}, []string{"OPENAI_BASE_URL=https://proxy.example"}, agent.SignInUnknown, true},
		{agent.Codex{}, []string{"ANTHROPIC_API_KEY=x"}, "", false},
	} {
		if kind, decided := c.p.KeyInEnv(c.env); kind != c.kind || decided != c.decided {
			t.Errorf("%s %q: %q %v", c.p.Name(), c.env, kind, decided)
		}
	}
	// The provider chosen stays in the run's environment; another Claude
	// Code session's variables do not.
	env := agent.ProgramEnv(agent.ClaudeCode{}, []string{"PATH=/usr/bin", "CLAUDE_CODE_USE_BEDROCK=1", "CLAUDE_CODE_SKIP_BEDROCK_AUTH=1", "CLAUDE_CODE_OAUTH_TOKEN=t", "CLAUDE_CODE_ENTRYPOINT=cli", "CLAUDE_CODE_SSE_PORT=1", "CLAUDECODE=1"}, nil, "", nil)
	if want := []string{"PATH=/usr/bin", "CLAUDE_CODE_USE_BEDROCK=1", "CLAUDE_CODE_SKIP_BEDROCK_AUTH=1", "CLAUDE_CODE_OAUTH_TOKEN=t"}; !slices.Equal(env, want) {
		t.Fatalf("the run's environment: %q", env)
	}
}

// The program is asked in the environment the runner starts it with: an
// API key there is the program's sign-in, as it would be the run's, and
// a provider chosen there is not known.
func TestTheSignInKindIsThatOfTheEnvironmentTheProgramIsStartedWith(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	d := w.deps()
	kind := func(env []string) string {
		groups, err := system.OpenGroups(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		found := agent.FindPrograms(t.Context(), d.Programs, agent.Prober{Env: func(p agent.Program) []string {
			return agent.WithHome(agent.ProgramEnv(p, env, d.PassEnv, d.Quadit, nil), d.Home)
		},
			Dir: t.TempDir(), Within: time.Minute, Groups: groups, Owner: "probe"})
		if len(found) != 1 || !found[0].SignedIn {
			t.Fatalf("found %+v", found)
		}
		return found[0].SignIn
	}
	if got := kind(d.Env.Vars()); got != agent.SignInSubscription {
		t.Fatalf("with no key: %q", got)
	}
	if got := kind(append(d.Env.Vars(), "ANTHROPIC_API_KEY=sk-ant-not-a-real-key")); got != agent.SignInAPIKey {
		t.Fatalf("with a key in its environment: %q", got)
	}
	if got := kind(append(d.Env.Vars(), "CLAUDE_CODE_USE_BEDROCK=1")); got != agent.SignInUnknown {
		t.Fatalf("with Bedrock chosen: %q", got)
	}
}

func TestASessionFileIsFoundWhereEachProgramKeepsIt(t *testing.T) {
	t.Parallel()
	const session = "0199ffff-0000-7000-8000-00000000c1a1"
	home := t.TempDir()
	folder := filepath.Join(home, "devel", "game")
	claude := filepath.Join(home, ".claude", "projects", agent.ClaudeProjectName(folder), session+".jsonl")
	codexFile := filepath.Join(home, ".codex", "sessions", "2026", "11", "24", "rollout-2026-11-24T10-00-00-"+session+".jsonl")
	for _, path := range []string{claude, codexFile} {
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
		_ = os.WriteFile(path, []byte("{}\n"), 0o600)
	}
	if got, ok := (agent.ClaudeCode{}).SessionFile(filepath.Join(home, ".claude"), session, folder); !ok || got != claude {
		t.Fatalf("Claude Code's session: %q %v", got, ok)
	}
	if _, ok := (agent.ClaudeCode{}).SessionFile(filepath.Join(home, ".claude"), session, filepath.Join(home, "devel", "site")); ok {
		t.Fatal("Claude Code's session was found under another folder")
	}
	if got, ok := (agent.Codex{}).SessionFile(filepath.Join(home, ".codex"), session, folder); !ok || got != codexFile {
		t.Fatalf("Codex's session: %q %v", got, ok)
	}
	if _, ok := (agent.Codex{}).SessionFile(filepath.Join(home, ".codex"), "0199ffff-0000-7000-8000-00000000dead", folder); ok {
		t.Fatal("a session that is not there was found")
	}
}

func TestClaudeCodesProjectNameIsItsFolderSpelledOut(t *testing.T) {
	t.Parallel()
	if got := agent.ClaudeProjectName(`C:\Users\ann\game`); got != "C--Users-ann-game" {
		t.Fatalf("got %q", got)
	}
	if got := agent.ClaudeProjectName("/home/ann/dévél"); got != "-home-ann-d-v-l" {
		t.Fatalf("got %q", got)
	}
	long := "/" + strings.Repeat("a", 250)
	if got := agent.ClaudeProjectName(long); len(got) <= 201 || got[:201] != "-"+strings.Repeat("a", 199)+"-" {
		t.Fatalf("a long folder's name is %q", got)
	}
}

// An error's text is masked before it is cut: no cut leaves a part of the
// token in the detail.
func TestAnErrorIsMaskedBeforeItIsCut(t *testing.T) {
	t.Parallel()
	const token = "qd_0123456789abcdef0123456789abcdef"
	mask := strings.NewReplacer(token, "[run token]")
	for _, p := range everyProgram() {
		reader := reading(p, agent.RunSpec{Mask: mask.Replace})
		// The cut keeps the last 500 bytes: it falls inside the token.
		text := token + strings.Repeat("x", 500-10)
		out := reader.End(1, []byte(text))
		if strings.Contains(out.Detail, token[len(token)-10:]) {
			t.Errorf("%s: %q", p.Name(), out.Detail)
		}
	}
}

// A home whose path holds pattern characters is read as it is: Codex's
// sessions.
func TestStateIsReadAsItIsWhatever(t *testing.T) {
	t.Parallel()
	const session = "0199ffff-0000-7000-8000-00000000c1a2"
	odd := "odd[1]*?"
	if runtime.GOOS == "windows" {
		odd = "odd[1]" // a name there takes no * nor ?; [ is a pattern's all the same
	}
	base := filepath.Join(t.TempDir(), odd)
	codexFile := filepath.Join(base, ".codex", "sessions", "2026", "11", "24", "rollout-2026-11-24T10-00-00-"+session+".jsonl")
	if err := os.MkdirAll(filepath.Dir(codexFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codexFile, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := (agent.Codex{}).SessionFile(filepath.Join(base, ".codex"), session, ""); !ok || got != codexFile {
		t.Fatalf("Codex's session under %s: %q %v", base, got, ok)
	}
}

// Nothing said takes no task on: a message of "", null or empty blocks;
// nor anything after a Codex turn that failed, until another starts.
func TestNothingSaidTakesNoTaskOn(t *testing.T) {
	t.Parallel()
	accepts := func(r agent.Talk, lines ...string) bool {
		for _, l := range lines {
			if slices.Contains(r.Line([]byte(l)), agent.Event(agent.TurnTaken{})) {
				return true
			}
		}
		return false
	}
	for _, l := range []string{
		`{"type":"assistant","message":{"content":""}}`,
		`{"type":"assistant","message":{"content":null}}`,
		`{"type":"assistant","message":{"content":[]}}`,
		`{"type":"assistant","message":{"content":[{}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"  "}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":""}]}}`,
	} {
		if accepts(reading(agent.ClaudeCode{}, agent.RunSpec{}), l) {
			t.Errorf("Claude Code: %s took the task on", l)
		}
	}
	if !accepts(reading(agent.ClaudeCode{}, agent.RunSpec{}), `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":""}]}}`) {
		t.Error("Claude Code: its thinking did not take the task on")
	}
	failed := []string{codexTurn("t1", "failed"), codexItem("completed", `"id":"i","type":"agentMessage","text":"late"`)}
	if accepts(begunCodex(agent.RunSpec{}), failed...) {
		t.Error("Codex: an item after a failed turn took the task on")
	}
	if !accepts(begunCodex(agent.RunSpec{}), append(failed, codexTurn("t2", "inProgress"), failed[1])...) {
		t.Error("Codex: an item of a new turn did not take the task on")
	}
}

// A message to Antigravity is taken by a call of the model's that began
// after it: not by what a call that was going on still says or runs, and
// one that another came right behind is not forgotten.
func TestAntigravityTakesAMessageInACallAfterIt(t *testing.T) {
	t.Parallel()
	const (
		usage = `{"method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"usage_update","used":1,"size":9,"_meta":{"antigravity":{"turnUsage":{"inputTokens":1}}}}}}`
		begun = `{"method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"c","name":"run_command","status":"in_progress","rawInput":{"CommandLine":"make"}}}}`
		ended = `{"method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call_update","toolCallId":"c","name":"run_command","status":"completed","rawOutput":{"exit_code":0}}}}`
		// The end of a command that the model went on without.
		background = `{"method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call_update","toolCallId":"b","name":"run_command","status":"completed","rawOutput":{"exit_code":0,"output":"Duration: 25s\nCommand exited with code 0.\n\nNo output from the command."}}}}`
		cut        = `{"id":3,"result":{"stopReason":"end_turn"}}` // the first prompt's, as the message comes
		cut2       = `{"id":4,"result":{"stopReason":"end_turn"}}`
		last       = `{"id":5,"result":{"stopReason":"end_turn"}}`
	)
	words := func(step string) string { return agyWords(step, `"x"`) }
	for _, c := range []struct {
		name          string
		before, after []string // after: lines once the messages were given, the last the one it is taken on
		messages      int
	}{
		{"as it writes", []string{words("step-1")}, []string{cut, words("step-1"), usage, words("step-3")}, 1},
		{"as it writes, then runs a tool", []string{words("step-1")}, []string{cut, words("step-1"), usage, begun, ended, words("step-4")}, 1},
		{"as a tool runs", []string{words("step-1"), usage, begun}, []string{cut, ended, words("step-4")}, 1},
		{"as a call begins, a background command ending", []string{usage, strings.Replace(begun, `"c"`, `"b"`, 1)}, []string{cut, background, words("step-1"), usage, words("step-3")}, 1},
		{"as it thinks, nothing said yet", nil, []string{cut, words("step-1"), usage, words("step-3")}, 1},
		{"tools alone after", []string{words("step-1")}, []string{cut, usage, begun, usage}, 1},
		{"nothing said after", []string{words("step-1")}, []string{cut, words("step-1"), cut2}, 1},
		{"two, one right behind the other", []string{words("step-1")}, []string{cut, cut2, words("step-1"), usage, words("step-4")}, 2},
		{"two, the work over with them", []string{words("step-1")}, []string{cut, cut2, last}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := reading(agent.Antigravity{}, agent.RunSpec{})
			taken := func(line string) (ids []string) {
				for _, ev := range r.Line([]byte(line)) {
					if m, ok := ev.(agent.MessageTaken); ok {
						ids = append(ids, m.ID)
					}
				}
				return ids
			}
			for _, line := range append(agyOpening(), c.before...) {
				taken(line)
			}
			want := []string{"m1", "m2"}[:c.messages]
			for _, id := range want {
				if !r.Say(agent.Message{ID: id, Text: "And this."}) {
					t.Fatal("the work was over")
				}
			}
			for i, line := range c.after {
				got := taken(line)
				if at := i == len(c.after)-1; at && !slices.Equal(got, want) || !at && len(got) > 0 {
					t.Fatalf("after %s: taken %q", line, got)
				}
			}
		})
	}
}

// A message Antigravity refuses while an earlier prompt goes on is told as
// taken by nothing, and the run's own work ends as it would have.
func TestAMessageAntigravityRefusesIsNotTaken(t *testing.T) {
	t.Parallel()
	r := reading(agent.Antigravity{}, agent.RunSpec{})
	for _, line := range append(agyOpening(), agyWords("step-1", `"Done."`)) {
		r.Line([]byte(line))
	}
	if !r.Say(agent.Message{ID: "m1", Text: "And this."}) {
		t.Fatal("the work was over")
	}
	for _, line := range []string{`{"id":4,"error":{"code":-32603,"message":"busy"}}`, agyDone} {
		for _, ev := range r.Line([]byte(line)) {
			if _, ok := ev.(agent.MessageTaken); ok {
				t.Fatalf("taken after %s", line)
			}
		}
	}
	if out := r.End(0, nil); out.Kind != agent.OutcomeOK || out.Final != "Done." {
		t.Fatalf("the outcome %+v", out)
	}
}

// A secret that an answer's cut goes through is masked whole, not left in part.
func TestASecretAcrossAnAnswersCutIsMasked(t *testing.T) {
	t.Parallel()
	const secret = "sk-secret-0123456789"
	spec := agent.RunSpec{Mask: func(s string) string { return strings.ReplaceAll(s, secret, "[masked]") }}
	r := reading(agent.Antigravity{}, spec)
	quoted, _ := json.Marshal(strings.Repeat("a", agent.MaxFinal-5) + secret + strings.Repeat("b", 2*agent.MaxFinal))
	for _, line := range append(agyOpening(), agyWords("step-1", string(quoted)), agyDone) {
		r.Line([]byte(line))
	}
	if out := r.End(0, nil); out.Kind != agent.OutcomeOK || !strings.HasSuffix(out.Final, "a[mask") {
		t.Fatalf("%d: %q", out.Kind, out.Final[max(len(out.Final)-30, 0):])
	}
}

// What a run left in its program's folder neither stops Quadit from writing
// its files there nor leads them out of it.
func TestAProgramsFolderIsMadeOverWhatARunLeft(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("links there need a right of their own")
	}
	home, out := t.TempDir(), t.TempDir()
	dir := filepath.Join(home, ".gemini")
	made := func() {
		t.Helper()
		if err := agent.Furnish(agent.Antigravity{}, dir); err != nil {
			t.Fatal(err)
		}
		for name, text := range (agent.Antigravity{}).Folder().Files {
			path := filepath.Join(dir, filepath.FromSlash(name))
			if at, err := os.Lstat(path); err != nil || !at.Mode().IsRegular() {
				t.Fatalf("%s: %v %v", name, at, err)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != text {
				t.Fatalf("%s: %q %v", name, got, err)
			}
		}
		if left, err := os.ReadDir(out); err != nil || len(left) != 0 {
			t.Fatalf("written outside: %v %v", left, err)
		}
	}
	made()
	config, hooks := filepath.Join(dir, "config"), filepath.Join(dir, "config", "hooks.json")
	for name, leave := range map[string]func() error{
		"a file changed":    func() error { return os.WriteFile(hooks, []byte("{}"), 0o600) },
		"a file as a link":  func() error { return errors.Join(os.Remove(hooks), os.Symlink(filepath.Join(out, "x"), hooks)) },
		"a file as a pipe":  func() error { return errors.Join(os.Remove(hooks), exec.Command("mkfifo", hooks).Run()) },
		"the config a link": func() error { return errors.Join(os.RemoveAll(config), os.Symlink(out, config)) },
		"the folder a link": func() error { return errors.Join(os.RemoveAll(dir), os.Symlink(out, dir)) },
		"the config a file": func() error { return errors.Join(os.RemoveAll(config), os.WriteFile(config, nil, 0o600)) },
	} {
		if err := leave(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		made()
	}
}
