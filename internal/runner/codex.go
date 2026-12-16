// Codex as a program the runner starts.
//
// What the reader takes as evidence, and nothing else:
//
//   - accepted: in a turn begun (turn.started) and not yet completed, the
//     first item (started or completed) with an id and of a kind Codex is known to make (codexItemKinds), an
//     error item excepted: the model took the turn. An item with no id,
//     of no kind or of a kind not known is not.
//   - done: the program exited 0 and the last turn frame is
//     turn.completed: a turn.failed after it, or a turn.started with no
//     end, takes it back.
//   - final answer: of the last turn, the last agent_message of phase
//     final_answer; or, from a Codex that gives no phase, the last
//     agent_message that no tool's activity followed. A phase not known is
//     not an answer.
//   - failed: anything else, told apart by the error words of standard
//     error, of turn.failed and of error lines.
//
// Checked against `codex exec --help` and `codex exec resume --help` of
// 0.170.0, and again of 0.177.1: --json,
// --dangerously-bypass-approvals-and-sandbox, --skip-git-repo-check,
// -m/--model, a prompt of "-" read from standard input; no flag of its own
// for the reasoning effort, which goes as -c model_reasoning_effort=…
// (the help names that pair); `exec resume [SESSION_ID] [PROMPT]` takes a
// UUID first and has no -C, so the folder is the working directory; `codex
// login status` exists. Codex exec refuses the program's own interactive
// question requests: nothing to pass. Its -o file is not used: the final
// answer is in the stream, and a stopped run leaves the file empty.
//
// Verified against real output of Codex 0.170.0 (2026-11-24, kept
// sanitized in testdata/programs/codex-real-*.jsonl): a fresh run and a
// resume of it print thread.started (thread_id, a version-7 UUID),
// turn.started, item.completed (agent_message) and turn.completed (with
// usage), exit 0, and the -o file holds the last message with no line
// break; a resume of a thread that does not exist prints nothing on
// standard output, exit 1, and ends its standard error with "Error:
// thread/resume: thread/resume failed: no rollout found for thread id …
// (code -32600)". A run with commands (codex-real-tools.jsonl) prints,
// before each command, an item.completed agent_message with the agent's
// own sentence of what it will do; then item.started and item.completed
// of a command_execution under one id, with the raw command line (a
// shell's -lc, heredocs and all) and its output; its last agent_message
// is the final answer.
//
// UNVERIFIED, and read so that being wrong fails safe (a line or field not
// known is passed over; an error not recognized is a plain failure, which
// is retried only before any work):
//   - a real usage limit: its words and its reset time ("try again at …",
//     a local time with an optional "(Zone/Name)") in codexWords;
//   - a real sign-in failure while running: the sign-in words are known to
//     be incomplete;
//   - the tool events of a real run other than command_execution
//     (file_change, mcp_tool_call, web_search);
//   - `codex login status` exiting 0 when signed in, and exiting 1 both
//     when signed out and when the check itself failed, told apart only by
//     its words ("not logged in");
//   - the paths of file_change items: absolute or relative to the folder,
//     both read;
//   - where a session is kept: <CODEX_HOME>/sessions/*/*/*/rollout-*-<id>.jsonl.
// testdata/programs/codex-{fresh,resume,lost,limit,signedout,error}.jsonl
// are written by hand in the documented form.
//
// Recorded from Codex 0.177.1 (2026-12-16, scrubbed in
// testdata/programs/codex-recorded-*.jsonl): an agent_message carries its
// phase, commentary for the sentences between actions and final_answer for
// the answer; a model the service refuses gives an error item before
// turn.started, then turn.failed, before anything was taken; a command's
// whole output comes in one line (109 KB seen); a stop (SIGTERM to the
// group) exits 1 with no final frame and nothing on standard error.

package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/agrigoryan/quadit/internal/id"
)

type codex struct{}

func (codex) Name() string  { return "codex" }
func (codex) Title() string { return "Codex" }

func (codex) Command(spec runSpec) []string {
	flags := []string{"--json", "--dangerously-bypass-approvals-and-sandbox", "--skip-git-repo-check"}
	if spec.Model != "" {
		flags = append(flags, "-m", spec.Model)
	}
	if spec.Effort != "" {
		// A word, so TOML does not read it and it is taken as the string it
		// is: unquoted, as a .cmd's line on Windows may hold no quote.
		flags = append(flags, "-c", "model_reasoning_effort="+spec.Effort)
	}
	if spec.Resume != "" {
		return append(append([]string{"exec", "resume"}, flags...), spec.Resume, "-")
	}
	return append(append([]string{"exec"}, flags...), "-")
}

func (codex) Reader(spec runSpec) streamReader { return &codexReader{spec: spec} }

func (codex) SignedIn() []string { return []string{"login", "status"} }

// codexSignedOut is what `codex login status` says when nobody is signed in.
var codexSignedOut = regexp.MustCompile(`(?i)not logged in`)

func (codex) ReadSignedIn(exit int, output []byte) (bool, error) {
	switch {
	case exit == 0:
		return true, nil
	case codexSignedOut.Match(output):
		return false, nil
	}
	return false, fmt.Errorf("%s could not check its sign-in", codex{}.Title())
}

// codexKey is the whole of what `codex login status` says of a key it
// keeps: "Logged in using an API key - sk-…", or (Codex 0.177.1) "API
// key configured - sk-…" and "Authentication is checked when you send a
// request.".
var codexKey = regexp.MustCompile(`\A(Logged in using an API key - [^\n]*|API key configured - [^\n]*(\nAuthentication is checked when you send a request\.)?)\z`)

// SignInKind says a subscription only on Codex's whole line for one,
// "Logged in using ChatGPT", and an API key on its whole lines for one;
// anything else, a warning beside them among it, cannot be told. Codex's
// check says only what it keeps: a key in its environment is KeyInEnv's.
func (codex) SignInKind(output []byte) string {
	out := strings.ReplaceAll(strings.TrimSpace(string(output)), "\r\n", "\n")
	switch {
	case out == "Logged in using ChatGPT":
		return SignInSubscription
	case codexKey.MatchString(out):
		return SignInAPIKey
	}
	return SignInUnknown
}

// KeyInEnv says what the environment a run starts with makes of Codex's
// sign-in: `codex exec` takes CODEX_API_KEY before the login it keeps
// ("Not logged in. Run `codex login` or set CODEX_API_KEY."); what it
// does with OPENAI_API_KEY or a token given so (CODEX_ACCESS_TOKEN) is
// not known here.
func (codex) KeyInEnv(env []string) (string, bool) {
	switch {
	case envSet(env, "OPENAI_API_KEY", "CODEX_ACCESS_TOKEN", "OPENAI_BASE_URL"):
		return SignInUnknown, true
	case envSet(env, "CODEX_API_KEY"):
		return SignInAPIKey, true
	}
	return "", false
}

// codexHome is where Codex keeps its settings and sessions.
func codexHome(home string) string {
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		return dir
	}
	return filepath.Join(home, ".codex")
}

// SessionFile is Codex's file of session: sessions/YYYY/MM/DD/rollout-…-
// <session>.jsonl, looked for by listing each folder, never by a pattern,
// so a home whose path holds [ or * is read as it is.
func (codex) SessionFile(home, session, _ string) (string, bool) {
	if !id.Valid(session) {
		return "", false
	}
	suffix := "-" + session + ".jsonl"
	dirs := func(path string) []string {
		entries, _ := os.ReadDir(path) // not there, or not readable: nothing in it
		var out []string
		for _, e := range entries {
			if e.IsDir() {
				out = append(out, filepath.Join(path, e.Name()))
			}
		}
		return out
	}
	for _, year := range dirs(filepath.Join(codexHome(home), "sessions")) {
		for _, month := range dirs(year) {
			for _, day := range dirs(month) {
				entries, _ := os.ReadDir(day)
				for _, e := range entries {
					if name := e.Name(); !e.IsDir() && strings.HasPrefix(name, "rollout-") && strings.HasSuffix(name, suffix) {
						return filepath.Join(day, name), true
					}
				}
			}
		}
	}
	return "", false
}

// codexWords are Codex's error words.
var codexWords = errorWords{
	usageLimit:  regexp.MustCompile(`(?i)you('|’)ve hit your usage limit|usage limit`),
	resetAt:     regexp.MustCompile(`(?i)try again at (?P<time>[^.!\n(]+)(?:\((?P<zone>[^)]+)\))?`),
	lostSession: regexp.MustCompile(`(?i)no rollout found for thread id|thread .* not found|no saved session`),
	notSignedIn: regexp.MustCompile(`(?i)not logged in|please log in|401 unauthorized`),
}

// codexReader reads `codex exec --json` output.
type codexReader struct {
	spec      runSpec
	started   bool // turn.started was seen: the turn began
	accepted  bool
	completed bool            // the last turn frame was turn.completed
	errors    tail            // the messages of turn.failed and error lines, their last keptStderr bytes
	tools     map[string]bool // the tool items seen, by id: each makes its step once, on either edge
	words     agentWords
	// final is the last final answer (an agent_message of phase
	// final_answer, or of no phase, as a Codex before phases gave them);
	// finalSure says it had the phase, so a tool after it leaves it.
	final     string
	finalSure bool
}

// maxOpenTools is the most tool items begun and not completed that the
// reader keeps.
const maxOpenTools = 1024

// toolKey is a tool item's id as the reader keeps it: a long one by its
// hash, so no id holds more than 64 bytes.
func toolKey(id string) string {
	if len(id) <= 64 {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

// codexItemKinds are the kinds of item Codex makes, as its exec --json
// documents them: the turn is taken at the first of them.
var codexItemKinds = map[string]bool{"agent_message": true, "reasoning": true, "command_execution": true, "file_change": true,
	"mcp_tool_call": true, "web_search": true, "todo_list": true}

// codexLine is one line of the output, with the fields the reader uses.
type codexLine struct {
	Type     string `json:"type"`
	ThreadID string `json:"thread_id"`
	Message  string `json:"message"`
	Error    *struct {
		Message string `json:"message"`
	} `json:"error"`
	Item *struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Text    string `json:"text"`
		Phase   string `json:"phase"` // of an agent_message: commentary, or final_answer
		Server  string `json:"server"`
		Tool    string `json:"tool"`
		Changes []struct {
			Path string `json:"path"`
			Kind string `json:"kind"`
		} `json:"changes"`
	} `json:"item"`
}

func (r *codexReader) Lost() { r.completed = false }

func (r *codexReader) Line(line []byte) []programEvent {
	var l codexLine
	if !utf8.Valid(line) || json.Unmarshal(line, &l) != nil {
		if events := unreadable(line); events != nil {
			r.Lost()
			return events
		}
		return nil
	}
	var events []programEvent
	switch l.Type {
	case "thread.started":
		if l.ThreadID != "" {
			events = append(events, programEvent{Kind: evSession, Session: l.ThreadID})
		}
	case "turn.started":
		// A turn of its own: what an earlier one answered is not this one's.
		r.started, r.completed, r.final, r.finalSure = true, false, "", false
	case "item.started", "item.completed":
		if l.Item == nil {
			break // no item: nothing was taken
		}
		// The turn was taken at its first item that is not an error: a
		// model the service refuses gives an error item (a warning) before
		// the turn starts, then fails it.
		if !r.accepted && r.started && !r.completed && l.Item.ID != "" && codexItemKinds[l.Item.Type] {
			r.accepted = true
			events = append(events, programEvent{Kind: evAccepted})
		}
		events = append(events, r.item(l.Type == "item.started", l.Item.Type, l)...)
	case "turn.completed":
		r.completed = true
	case "turn.failed":
		// The turn is over, failed: nothing after it takes the task on
		// until another turn starts.
		r.started, r.completed = false, false
		if l.Error != nil {
			r.errors.add([]byte(r.spec.masked(l.Error.Message)))
		}
	case "error":
		r.errors.add([]byte(r.spec.masked(l.Message)))
	}
	return events
}

// item is what an item says: a tool's activity with its step, after the
// agent's message held before it (agentWords); or the agent's message.
func (r *codexReader) item(started bool, kind string, l codexLine) []programEvent {
	// A tool's activity counts on whichever edge of its item is seen
	// first; its step is made once. Only the items begun and not yet
	// completed are kept, and at most maxOpenTools of them (past that, a
	// step may come twice).
	first := func() bool {
		if l.Item.ID == "" {
			return true
		}
		key := toolKey(l.Item.ID)
		seen := r.tools[key]
		switch {
		case !started:
			delete(r.tools, key)
		case !seen:
			if r.tools == nil || len(r.tools) >= maxOpenTools {
				r.tools = map[string]bool{}
			}
			r.tools[key] = true
		}
		return !seen
	}
	// A message of no phase that a tool's activity follows was said on
	// the way: not the answer.
	working := func() {
		if !r.finalSure {
			r.final = ""
		}
	}
	tool := func(s Step) []programEvent {
		working()
		events := append(r.words.acted(), programEvent{Kind: evTool})
		if !first() {
			return events
		}
		return append(events, programEvent{Kind: evStep, Step: s})
	}
	switch kind {
	case "command_execution":
		return tool(Step{Tool: "shell"})
	case "mcp_tool_call":
		return tool(Step{Tool: stepText(r.spec.masked(l.Item.Server + "." + l.Item.Tool))})
	case "web_search":
		return tool(Step{Tool: "web search"})
	case "file_change":
		working()
		events := append(r.words.acted(), programEvent{Kind: evTool})
		if !first() {
			return events
		}
		for _, change := range l.Item.Changes {
			s := Step{Tool: "edit"}
			if rel, ok := relativeIn(r.spec.Folder, change.Path); ok {
				s.Text = stepText(r.spec.masked(change.Kind + " " + rel))
			}
			events = append(events, programEvent{Kind: evStep, Step: s})
		}
		return events
	case "agent_message":
		switch {
		case started, !r.started || r.completed:
			return nil // a message begun, or outside a turn: not of the answer
		case l.Item.Phase == "commentary":
			// Said on the way, as Codex marks it: a step at once.
			return append(r.words.acted(), programEvent{Kind: evStep, Step: Step{Text: stepText(r.spec.masked(l.Item.Text))}})
		case l.Item.Phase == "final_answer":
			r.final, r.finalSure = l.Item.Text, true
			return r.words.acted()
		case l.Item.Phase != "":
			// A phase not known: said on the way, not the answer.
			return append(r.words.acted(), programEvent{Kind: evStep, Step: Step{Text: stepText(r.spec.masked(l.Item.Text))}})
		}
		r.final, r.finalSure = l.Item.Text, false
		return r.words.said(r.spec.masked(l.Item.Text))
	}
	return nil
}

func (r *codexReader) End(exit int, stderr []byte) outcome {
	if r.completed && exit == 0 {
		return outcome{Kind: outcomeOK, Final: cutText(r.spec.masked(r.final), maxFinal)}
	}
	// Masked before classify cuts it: a cut could leave part of the token.
	return codexWords.classify(r.spec.masked(string(stderr)+"\n"+string(r.errors.bytes())), r.spec.Now())
}
