package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
)

// fixtureHeader is the first line of a fixture of a program's output: how
// it was made, and what the reader must make of the lines after it.
type fixtureHeader struct {
	Fixture  string   `json:"fixture"` // synthetic, or recorded
	Exit     int      `json:"exit"`
	Stderr   string   `json:"stderr"`
	Expect   string   `json:"expect"`
	Final    string   `json:"final"`
	ResetsAt string   `json:"resets_at"`
	Session  string   `json:"session"`
	Steps    []string `json:"steps"` // tool, tool:text, or :text for the agent's words
	// Accepted is whether the provider took the turn (left out: not
	// checked); Last is what Codex wrote to its -o file.
	Accepted *bool  `json:"accepted"`
	Last     string `json:"last"`
}

// readFixture reads every fixture of a program through its reader.
func readFixtures(t *testing.T, p Program) {
	t.Helper()
	const folder = "/home/p/devel/game"
	now := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	files, _ := filepath.Glob(filepath.Join("testdata", "programs", p.Name()+"-*.jsonl"))
	for _, want := range []string{"fresh", "resume", "lost", "limit", "signedout", "error", "real-fresh", "real-resume", "real-lost", "real-tools"} {
		if !slices.Contains(files, filepath.Join("testdata", "programs", p.Name()+"-"+want+".jsonl")) {
			t.Fatalf("no fixture %s-%s", p.Name(), want)
		}
	}
	kinds := map[string]OutcomeKind{"ok": OutcomeOK, "usage_limit": OutcomeUsageLimit, "not_signed_in": OutcomeNotSignedIn, "lost_session": OutcomeLostSession, "failed": OutcomeFailed}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(raw), "{folder}", folder)), "\n")
			var head fixtureHeader
			if err := json.Unmarshal([]byte(lines[0]), &head); err != nil || head.Fixture == "" {
				t.Fatalf("the first line is not a fixture's header: %s", lines[0])
			}
			last := filepath.Join(t.TempDir(), "last.txt")
			if head.Last != "" {
				_ = os.WriteFile(last, []byte(head.Last), 0o600) // as Codex 0.170.0 wrote it: no line break at the end
			}
			reader := p.Reader(RunSpec{Folder: folder, Now: func() time.Time { return now }, LastMessageFile: last})
			var session string
			var steps []string
			accepted := false
			for _, line := range lines[1:] {
				if line == "" {
					continue
				}
				for _, ev := range reader.Line([]byte(line)) {
					switch ev.Kind {
					case EvUnreadable:
						t.Fatalf("a line of the program's own output read as unreadable: %s", line)
					case EvAccepted:
						accepted = true
					case EvSession:
						session = ev.Session
					case EvStep:
						s := ev.Step.Tool
						if ev.Step.Text != "" {
							s += ":" + ev.Step.Text
						}
						steps = append(steps, s)
					}
				}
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
			if head.Steps != nil && !slices.Equal(steps, head.Steps) {
				t.Fatalf("steps %q, want %q", steps, head.Steps)
			}
			if head.Accepted != nil && accepted != *head.Accepted {
				t.Fatalf("accepted %v, want %v", accepted, *head.Accepted)
			}
		})
	}
}

func TestClaudeCodeOutputIsRead(t *testing.T) { readFixtures(t, claudeCode{}) }

func TestCodexOutputIsRead(t *testing.T) { readFixtures(t, codex{}) }

func TestUnknownOutputLinesArePassedOver(t *testing.T) {
	for _, p := range []Program{claudeCode{}, codex{}} {
		t.Run(p.Name(), func(t *testing.T) {
			reader := p.Reader(RunSpec{Folder: "/f", Now: time.Now})
			for _, line := range []string{"", "not json", "{", `{"type":"something_new","x":1}`, `{"type":"assistant","message":"a string"}`, `[1,2]`, `{"type":"item.started","item":null}`, strings.Repeat("x", 100000)} {
				// Passed over: nothing comes of it but, for a line that is not
				// the protocol's, that the attempt is not safe to repeat.
				if ev := reader.Line([]byte(line)); len(ev) > 1 || (len(ev) == 1 && ev[0].Kind != EvAccepted && ev[0].Kind != EvUnreadable) {
					t.Fatalf("the line %.40q gave %+v", line, ev)
				}
			}
			if out := reader.End(0, nil); out.Kind != OutcomeFailed {
				t.Fatalf("an exit 0 without a finished turn read as %d", out.Kind)
			}
		})
	}
}

func TestTheCommandsAreArgumentLists(t *testing.T) {
	const session = "0199ffff-0000-7000-8000-00000000c1a1"
	for _, c := range []struct {
		p    Program
		spec RunSpec
		want string
	}{
		{claudeCode{}, RunSpec{Session: session, Title: "SVA-12"}, "-p --output-format stream-json --verbose --session-id " + session + " --name SVA-12 --permission-mode bypassPermissions --disallowedTools AskUserQuestion"},
		{claudeCode{}, RunSpec{Resume: session}, "-p --output-format stream-json --verbose --resume " + session + " --permission-mode bypassPermissions --disallowedTools AskUserQuestion"},
		{codex{}, RunSpec{LastMessageFile: "/r/x-1.last.txt"}, "exec --json --dangerously-bypass-approvals-and-sandbox --skip-git-repo-check -o /r/x-1.last.txt -"},
		{codex{}, RunSpec{Resume: session, LastMessageFile: "/r/x-2.last.txt"}, "exec resume --json --dangerously-bypass-approvals-and-sandbox --skip-git-repo-check -o /r/x-2.last.txt " + session + " -"},
	} {
		if got := strings.Join(c.p.Command(c.spec), " "); got != c.want {
			t.Fatalf("%s: %s\nwant %s", c.p.Name(), got, c.want)
		}
	}
}

func TestAResetTimeIsTheNextSuchTime(t *testing.T) {
	now := time.Date(2026, 11, 24, 16, 30, 0, 0, time.UTC)
	for text, want := range map[string]string{
		"6pm":                "2026-11-24T18:00:00Z",
		"3:05 PM":            "2026-11-25T15:05:00Z",
		"18:15":              "2026-11-24T18:15:00Z",
		"Nov 25th, 9:00 a.m": "2026-11-25T09:00:00Z",
	} {
		got, ok := nextTimeOfDay(text, "", now)
		if w, _ := time.Parse(time.RFC3339, want); !ok || !got.Equal(w) {
			t.Fatalf("%q read as %s %v, want %s", text, got, ok, want)
		}
	}
	got, _ := nextTimeOfDay("6pm", "America/New_York", now)
	if got.UTC().Format(time.RFC3339) != "2026-11-24T23:00:00Z" {
		t.Fatalf("6pm in New York read as %s", got.UTC())
	}
	if _, ok := nextTimeOfDay("soon", "", now); ok {
		t.Fatal("no time read as one")
	}
}

func TestToolEvidenceIsReadOnEitherEdge(t *testing.T) {
	kinds := func(r StreamReader, lines ...string) []EventKind {
		var out []EventKind
		for _, l := range lines {
			for _, ev := range r.Line([]byte(l)) {
				out = append(out, ev.Kind)
			}
		}
		return out
	}
	spec := RunSpec{Folder: "/f", Now: time.Now}
	if got := kinds((codex{}).Reader(spec), `{"type":"item.started","item":null}`); len(got) != 0 {
		t.Fatalf("an event with no item read as %v", got)
	}
	if got := kinds((codex{}).Reader(spec), `{"type":"item.completed","item":{"id":"i1","type":"command_execution","status":"completed"}}`); !slices.Contains(got, EvTool) {
		t.Fatalf("a command seen only completed read as %v", got)
	}
	both := kinds((codex{}).Reader(spec), `{"type":"item.started","item":{"id":"i1","type":"command_execution"}}`, `{"type":"item.completed","item":{"id":"i1","type":"command_execution"}}`)
	if n := len(slices.DeleteFunc(both, func(k EventKind) bool { return k != EvStep })); n != 1 {
		t.Fatalf("one command made %d steps", n)
	}
	if got := kinds((claudeCode{}).Reader(spec), `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"x"}]}}`); !slices.Contains(got, EvTool) {
		t.Fatalf("a tool's result read as %v", got)
	}
}

func TestOnlyARejectedRateLimitIsAUsageLimit(t *testing.T) {
	// As Claude Code 2.1.331 prints it on every run, with rejected statuses
	// nested where they do not mean the turn was refused.
	warning := `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning","resetsAt":1795575600,"overageStatus":"rejected",` +
		`"unifiedWindows":{"seven_day":{"status":"rejected","resetsAt":1795575600}}}}`
	r := (claudeCode{}).Reader(RunSpec{Now: time.Now})
	for _, line := range []string{warning, `{"type":"assistant","message":{"content":[{"type":"text","text":"ok"}]}}`, `{"type":"result","subtype":"success","is_error":false,"result":"ok"}`} {
		r.Line([]byte(line))
	}
	if out := r.End(0, nil); out.Kind != OutcomeOK {
		t.Fatalf("a warning read as %d", out.Kind)
	}
	r = (claudeCode{}).Reader(RunSpec{Now: time.Now})
	r.Line([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1795575600}}`))
	if out := r.End(1, nil); out.Kind != OutcomeUsageLimit || out.ResetsAt.Unix() != 1795575600 {
		t.Fatalf("a rejected turn read as %d, resets %s", out.Kind, out.ResetsAt)
	}
}

func TestTheAgentsWordsOnTheWayAreStepsAndItsLastAreNot(t *testing.T) {
	steps := func(r StreamReader, lines ...string) []Step {
		var out []Step
		for _, l := range lines {
			for _, ev := range r.Line([]byte(l)) {
				if ev.Kind == EvStep {
					out = append(out, ev.Step)
				}
			}
		}
		return out
	}
	message := func(text string) string {
		raw, _ := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]any{"id": "m", "type": "agent_message", "text": text}})
		return string(raw)
	}
	spec := RunSpec{Folder: "/f", Now: time.Now}
	long := "First line\n\twith a tab\x07 and " + strings.Repeat("é", 400)
	got := steps((codex{}).Reader(spec), message(long), message("Then this."), message("Done."), `{"type":"turn.completed"}`)
	if len(got) != 2 || got[0].Tool != "" || got[1].Text != "Then this." {
		t.Fatalf("the steps are %+v", got)
	}
	if first := []rune(got[0].Text); len(first) != maxStepText || !strings.HasPrefix(got[0].Text, "First line with a tab and é") || first[len(first)-1] != '…' {
		t.Fatalf("a long message on several lines became %q", got[0].Text)
	}
	if got := steps((codex{}).Reader(spec), message("Done.")); len(got) != 0 {
		t.Fatalf("the final answer alone made the steps %+v", got)
	}
	text := `{"type":"assistant","message":{"content":[{"type":"text","text":"Running the tests."}]}}`
	bash := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"go test ./...","description":"Run the tests"}}]}}`
	final := `{"type":"assistant","message":{"content":[{"type":"text","text":"All pass."}]}}`
	if got := steps((claudeCode{}).Reader(spec), text, bash, final, `{"type":"result","subtype":"success","is_error":false,"result":"All pass."}`); len(got) != 2 ||
		got[0] != (Step{Text: "Running the tests."}) || got[1] != (Step{Tool: "Bash", Text: "Run the tests"}) {
		t.Fatalf("the steps are %+v", got)
	}
}

func TestEveryProgramIsKnownByItsName(t *testing.T) {
	for _, name := range core.Programs {
		if p, ok := Programs[name]; !ok || p.Name() != name {
			t.Fatalf("%s: %v", name, p)
		}
	}
}

func TestAVersionIsReadFromWhatEachProgramPrints(t *testing.T) {
	for out, want := range map[string]string{
		"2.1.331 (Claude Code)\n":   "2.1.331",
		"codex-cli 0.170.0\n":       "0.170.0",
		"codex-cli 0.171.0-alpha.2": "0.171.0-alpha.2",
		"no version here":           "",
	} {
		if got := ProgramVersion([]byte(out)); got != want {
			t.Fatalf("%q read as %q, want %q", out, got, want)
		}
	}
}

func TestTheSignInCheckSaysSignedInSignedOutOrNotKnown(t *testing.T) {
	for _, c := range []struct {
		p      Program
		exit   int
		output string
		signed bool
		known  bool
	}{
		{claudeCode{}, 0, "", true, true},
		{claudeCode{}, 1, "", false, true},
		{claudeCode{}, 2, "", false, false},
		{codex{}, 0, "Logged in using ChatGPT", true, true},
		{codex{}, 1, "Not logged in", false, true},
		{codex{}, 1, "Error: could not read auth.json", false, false},
	} {
		signed, err := c.p.ReadSignedIn(c.exit, []byte(c.output))
		if signed != c.signed || (err == nil) != c.known {
			t.Fatalf("%s exit %d %q: %v %v", c.p.Name(), c.exit, c.output, signed, err)
		}
	}
}

func TestASessionFileIsFoundWhereEachProgramKeepsIt(t *testing.T) {
	const session = "0199ffff-0000-7000-8000-00000000c1a1"
	home := t.TempDir()
	folder := filepath.Join(home, "devel", "game")
	claude := filepath.Join(home, ".claude", "projects", claudeProjectName(folder), session+".jsonl")
	codexFile := filepath.Join(home, ".codex", "sessions", "2026", "11", "24", "rollout-2026-11-24T10-00-00-"+session+".jsonl")
	for _, path := range []string{claude, codexFile} {
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
		_ = os.WriteFile(path, []byte("{}\n"), 0o600)
	}
	if got, ok := (claudeCode{}).SessionFile(home, session, folder); !ok || got != claude {
		t.Fatalf("Claude Code's session: %q %v", got, ok)
	}
	if _, ok := (claudeCode{}).SessionFile(home, session, filepath.Join(home, "devel", "site")); ok {
		t.Fatal("Claude Code's session was found under another folder")
	}
	if got, ok := (codex{}).SessionFile(home, session, folder); !ok || got != codexFile {
		t.Fatalf("Codex's session: %q %v", got, ok)
	}
	if _, ok := (codex{}).SessionFile(home, "0199ffff-0000-7000-8000-00000000dead", folder); ok {
		t.Fatal("a session that is not there was found")
	}
}

func TestClaudeCodesProjectNameIsItsFolderSpelledOut(t *testing.T) {
	if got := claudeProjectName(`C:\Users\ann\game`); got != "C--Users-ann-game" {
		t.Fatalf("got %q", got)
	}
	if got := claudeProjectName("/home/ann/dévél"); got != "-home-ann-d-v-l" {
		t.Fatalf("got %q", got)
	}
	long := "/" + strings.Repeat("a", 250)
	if got := claudeProjectName(long); len(got) <= 201 || got[:201] != "-"+strings.Repeat("a", 199)+"-" {
		t.Fatalf("a long folder's name is %q", got)
	}
}
