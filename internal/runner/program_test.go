package runner

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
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
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/agent"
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
	// Items are the transcript the output makes, an item a line
	// (itemLine); Usage what it says was used. Left out: not checked.
	Items []string    `json:"items"`
	Usage *wire.Usage `json:"usage"`
	// Accepted is whether the provider took the turn (left out: not
	// checked).
	Accepted *bool `json:"accepted"`
}

// updateFixtures writes the items and the usage a fixture's header
// expects as they are read now: each change is then read by eye in the
// diff (go test -run OutputIsRead -update-fixtures).
var updateFixtures = flag.Bool("update-fixtures", false, "write the items and usage of the fixtures' headers anew")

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

// readFixture reads every fixture of a program through its reader.
func readFixtures(t *testing.T, p agent.Program) {
	t.Helper()
	const folder = "/home/p/devel/game"
	now := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	files, _ := filepath.Glob(filepath.Join("testdata", "programs", p.Name()+"-*.jsonl"))
	recorded := map[string][]string{
		"claude": {"recorded-tools", "recorded-subagent", "recorded-background-subagent", "recorded-compaction", "recorded-lost", "recorded-stop",
			"recorded-partial", "recorded-partial-tools", "recorded-partial-subagent", "recorded-plan", "recorded-plan-resume-1", "recorded-plan-resume-2", "recorded-stop-int"},
		"codex": {"recorded-text", "recorded-commands", "recorded-files", "recorded-subagent", "recorded-stop", "recorded-bad-model", "recorded-lost"},
	}
	for _, want := range append([]string{"fresh", "resume", "lost", "limit", "signedout", "error", "real-fresh", "real-resume", "real-lost", "real-tools"}, recorded[p.Name()]...) {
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
			reader := p.Reader(agent.RunSpec{Folder: folder, Now: clock})
			tr := newTranscript(1, func(s string) string { return s }, func(s string) string { return s }, clock)
			tr.workIn(folder, true)
			var session string
			accepted := false
			for _, line := range lines[1:] {
				if line == "" {
					continue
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
					}
				}
				tr.said(events)
			}
			var items []string
			for _, it := range transcriptOf(tr) {
				items = append(items, itemLine(it))
			}
			if *updateFixtures {
				rewriteHeader(t, file, items, tr.usageNow())
				return
			}
			out := reader.End(head.Exit, []byte(head.Stderr))
			if out.Kind != kinds[head.Expect] {
				t.Fatalf("read as %d (%s), want %s", out.Kind, out.Detail, head.Expect)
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

// rewriteHeader writes a fixture's header anew with the items and the
// usage given, the rest of it as it was.
func rewriteHeader(t *testing.T, file string, items []string, usage *wire.Usage) {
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

func TestUnknownOutputLinesArePassedOver(t *testing.T) {
	t.Parallel()
	for _, p := range []agent.Program{agent.ClaudeCode{}, agent.Codex{}} {
		t.Run(p.Name(), func(t *testing.T) {
			reader := p.Reader(agent.RunSpec{Folder: "/f", Now: time.Now})
			for _, line := range []string{"", "not json", "{", `{"type":"something_new","x":1}`, `{"type":"assistant","message":"a string"}`, `[1,2]`, `{"type":"item.started","item":null}`, strings.Repeat("x", 100000)} {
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
		{agent.ClaudeCode{}, agent.RunSpec{Session: session, Title: "SVA-12"}, "-p --output-format stream-json --verbose --include-partial-messages --session-id " + session + " --name SVA-12 --permission-mode bypassPermissions --disallowedTools AskUserQuestion"},
		{agent.ClaudeCode{}, agent.RunSpec{Resume: session}, "-p --output-format stream-json --verbose --include-partial-messages --resume " + session + " --permission-mode bypassPermissions --disallowedTools AskUserQuestion"},
		{agent.ClaudeCode{}, agent.RunSpec{Resume: session, Model: "opus", Effort: "high"}, "-p --output-format stream-json --verbose --include-partial-messages --resume " + session +
			" --model opus --effort high --permission-mode bypassPermissions --disallowedTools AskUserQuestion"},
		{agent.Codex{}, agent.RunSpec{}, "exec --json --dangerously-bypass-approvals-and-sandbox --skip-git-repo-check -"},
		{agent.Codex{}, agent.RunSpec{Resume: session}, "exec resume --json --dangerously-bypass-approvals-and-sandbox --skip-git-repo-check " + session + " -"},
		{agent.Codex{}, agent.RunSpec{Model: "gpt-x", Effort: "low"}, "exec --json --dangerously-bypass-approvals-and-sandbox --skip-git-repo-check -m gpt-x -c model_reasoning_effort=low -"},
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
	events := func(r agent.StreamReader, lines ...string) []agent.Event {
		var out []agent.Event
		for _, l := range lines {
			out = append(out, r.Line([]byte(l))...)
		}
		return out
	}
	spec := agent.RunSpec{Folder: "/f", Now: time.Now}
	if got := events((agent.Codex{}).Reader(spec), `{"type":"item.started","item":null}`); len(got) != 0 {
		t.Fatalf("an event with no item read as %v", got)
	}
	got := events((agent.Codex{}).Reader(spec), `{"type":"item.completed","item":{"id":"i1","type":"command_execution","command":"ls","status":"completed","exit_code":0}}`)
	if len(got) != 2 || got[0].(agent.ToolBegun).Call.Command != "ls" || got[1].(agent.ToolEnded).ID != "i1" {
		t.Fatalf("a command seen only completed read as %#v", got)
	}
	both := events((agent.Codex{}).Reader(spec), `{"type":"item.started","item":{"id":"i1","type":"command_execution"}}`,
		`{"type":"item.completed","item":{"id":"i1","type":"command_execution","exit_code":2,"status":"failed"}}`)
	if len(both) != 2 || !both[1].(agent.ToolEnded).Result.Failed || *both[1].(agent.ToolEnded).Result.Exit != 2 {
		t.Fatalf("one command read as %#v", both)
	}
	if got := events((agent.ClaudeCode{}).Reader(spec), `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"x"}]}}`); len(got) != 1 ||
		got[0].(agent.ToolEnded).ID != "t" {
		t.Fatalf("a tool's result read as %#v", got)
	}
	// A file change's files: by the change's id and each path, one begun
	// at completion only begun then, a completion told twice ended once,
	// what it does to the file said when it adds or deletes it.
	changes := events((agent.Codex{}).Reader(spec), `{"type":"item.started","item":{"id":"p","type":"file_change","changes":[{"path":"/f/a","kind":"update"}]}}`,
		`{"type":"item.completed","item":{"id":"p","type":"file_change","status":"completed","changes":[{"path":"/f/a","kind":"update"},{"path":"/f/b","kind":"add"}]}}`,
		`{"type":"item.completed","item":{"id":"p","type":"file_change","status":"completed","changes":[{"path":"/f/a","kind":"update"},{"path":"/f/b","kind":"add"}]}}`)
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
	r := (agent.ClaudeCode{}).Reader(agent.RunSpec{Now: time.Now})
	for _, line := range []string{warning, `{"type":"assistant","message":{"content":[{"type":"text","text":"ok"}]}}`, `{"type":"result","subtype":"success","is_error":false,"result":"ok"}`} {
		r.Line([]byte(line))
	}
	if out := r.End(0, nil); out.Kind != agent.OutcomeOK {
		t.Fatalf("a warning read as %d", out.Kind)
	}
	r = (agent.ClaudeCode{}).Reader(agent.RunSpec{Now: time.Now})
	r.Line([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1795575600}}`))
	if out := r.End(1, nil); out.Kind != agent.OutcomeUsageLimit || out.ResetsAt.Unix() != 1795575600 {
		t.Fatalf("a rejected turn read as %d, resets %s", out.Kind, out.ResetsAt)
	}
}

func TestEveryProgramIsKnownByItsName(t *testing.T) {
	t.Parallel()
	for _, name := range core.Programs {
		if p, ok := agent.KnownPrograms[name]; !ok || p.Name() != name {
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
	env := agent.ProgramEnv([]string{"PATH=/usr/bin", "CLAUDE_CODE_USE_BEDROCK=1", "CLAUDE_CODE_SKIP_BEDROCK_AUTH=1", "CLAUDE_CODE_OAUTH_TOKEN=t", "CLAUDE_CODE_ENTRYPOINT=cli", "CLAUDE_CODE_SSE_PORT=1", "CLAUDECODE=1"}, nil, "", nil)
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
	cfg := w.config()
	kind := func(cfg Config) string {
		found := FindPrograms(t.Context(), cfg)
		if len(found) != 1 || !found[0].SignedIn {
			t.Fatalf("found %+v", found)
		}
		return found[0].SignIn
	}
	if got := kind(cfg); got != agent.SignInSubscription {
		t.Fatalf("with no key: %q", got)
	}
	keyed := cfg
	keyed.Env = append(slices.Clone(cfg.Env), "ANTHROPIC_API_KEY=sk-ant-not-a-real-key")
	if got := kind(keyed); got != agent.SignInAPIKey {
		t.Fatalf("with a key in its environment: %q", got)
	}
	bedrock := cfg
	bedrock.Env = append(slices.Clone(cfg.Env), "CLAUDE_CODE_USE_BEDROCK=1")
	if got := kind(bedrock); got != agent.SignInUnknown {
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
	if got, ok := (agent.ClaudeCode{}).SessionFile(home, session, folder); !ok || got != claude {
		t.Fatalf("Claude Code's session: %q %v", got, ok)
	}
	if _, ok := (agent.ClaudeCode{}).SessionFile(home, session, filepath.Join(home, "devel", "site")); ok {
		t.Fatal("Claude Code's session was found under another folder")
	}
	if got, ok := (agent.Codex{}).SessionFile(home, session, folder); !ok || got != codexFile {
		t.Fatalf("Codex's session: %q %v", got, ok)
	}
	if _, ok := (agent.Codex{}).SessionFile(home, "0199ffff-0000-7000-8000-00000000dead", folder); ok {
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

func TestAPromptIsGivenWithinItsTimeOrSaidNotGiven(t *testing.T) {
	big := strings.Repeat("x", 4<<20) // more than any pipe holds
	for _, tc := range []struct {
		name   string
		reader func(p *programPipes)
		want   string
	}{
		{"read all", func(p *programPipes) { go func() { _, _ = io.Copy(io.Discard, p.inRead) }() }, ""},
		{"never read", func(*programPipes) {}, "not all given"},
		{"its reader gone", func(p *programPipes) { p.inRead.Close() }, "not all given"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := newProgramPipes()
			if err != nil {
				t.Fatal(err)
			}
			defer p.close()
			tc.reader(p)
			began := time.Now()
			go p.give(big, 200*time.Millisecond)
			err = <-p.given
			if took := time.Since(began); took > 5*time.Second {
				t.Fatalf("took %s", took)
			}
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("given: %v", err)
			}
		})
	}
}

// An error's text is masked before it is cut: no cut leaves a part of the
// token in the detail.
func TestAnErrorIsMaskedBeforeItIsCut(t *testing.T) {
	t.Parallel()
	const token = "qd_0123456789abcdef0123456789abcdef"
	mask := strings.NewReplacer(token, "[run token]")
	for _, p := range []agent.Program{agent.ClaudeCode{}, agent.Codex{}} {
		reader := p.Reader(agent.RunSpec{Now: time.Now, Mask: mask.Replace})
		// The cut keeps the last 500 bytes: it falls inside the token.
		text := token + strings.Repeat("x", 500-10)
		out := reader.End(1, []byte(text))
		if strings.Contains(out.Detail, token[len(token)-10:]) {
			t.Errorf("%s: %q", p.Name(), out.Detail)
		}
	}
}

// A home whose path holds pattern characters is read as it is: the
// session marks of a file holding null, the stuck records and Codex's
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
	if got, ok := (agent.Codex{}).SessionFile(base, session, ""); !ok || got != codexFile {
		t.Fatalf("Codex's session under %s: %q %v", base, got, ok)
	}
	st := stuckRun{Machine: "m", Host: hostName(), Folder: "f1", Run: id.New(), PID: 12345, Started: "x"}
	if err := os.MkdirAll(filepath.Join(base, "locks"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeStuck(base, st); err != nil {
		t.Fatal(err)
	}
	if all, err := stuckRuns(base); err != nil || len(all) != 1 || all[0].Run != st.Run {
		t.Fatalf("the stuck records under %s: %+v, %v", base, all, err)
	}
	marks := &sessionMarks{path: filepath.Join(base, "sessions.json")}
	if err := os.WriteFile(marks.path, []byte("null"), 0o600); err != nil {
		t.Fatal(err)
	}
	marks.set(session, codexFile) // no panic on a file holding null
	if _, ok := marks.get(session); !ok {
		t.Fatal("the mark was not kept")
	}
}

// Nothing said takes no task on: a message of "", null or empty blocks;
// nor anything after a Codex turn that failed, until another starts.
func TestNothingSaidTakesNoTaskOn(t *testing.T) {
	t.Parallel()
	accepts := func(r agent.StreamReader, lines ...string) bool {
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
		if accepts((agent.ClaudeCode{}).Reader(agent.RunSpec{Now: time.Now}), l) {
			t.Errorf("Claude Code: %s took the task on", l)
		}
	}
	if !accepts((agent.ClaudeCode{}).Reader(agent.RunSpec{Now: time.Now}), `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":""}]}}`) {
		t.Error("Claude Code: its thinking did not take the task on")
	}
	failed := []string{`{"type":"turn.started"}`, `{"type":"turn.failed","error":{"message":"model refused"}}`,
		`{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"late"}}`}
	if accepts((agent.Codex{}).Reader(agent.RunSpec{Now: time.Now}), failed...) {
		t.Error("Codex: an item after a failed turn took the task on")
	}
	if !accepts((agent.Codex{}).Reader(agent.RunSpec{Now: time.Now}), append(failed, `{"type":"turn.started"}`, failed[2])...) {
		t.Error("Codex: an item of a new turn did not take the task on")
	}
}
