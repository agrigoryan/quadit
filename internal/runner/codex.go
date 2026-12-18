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
// For the transcript: every agent_message a text; a command_execution, an
// MCP call, a web search a tool, begun on whichever edge is seen first and
// ended on item.completed; a file_change a tool for each file it names
// (Codex gives no diff); a collab_tool_call of spawn_agent a subagent,
// which shows nothing of its work, and any other (wait) a tool; a
// reasoning item a thinking item of no time; turn.completed's usage as
// told, the thread's sums over its every process (Codex tells no model and
// no context window).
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

// Command gives no further folder (runSpec.Dirs): the runner starts Codex
// with its sandbox off (--dangerously-bypass-approvals-and-sandbox), so it
// may write anywhere already and a further writable root (--add-dir, which
// `codex exec` has) adds nothing; `exec resume` has no such flag. The
// prompt names the folders.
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

func (codex) Env() []string { return nil }

func (codex) Logged(line []byte) []byte { return line }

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
	begun     map[string]bool // the items begun and not completed, by id: each is begun once, on either edge
	// changes are a file change's files, by its id and the file's path:
	// true while begun, false once ended (a completion told again ends
	// nothing more).
	changes map[string]bool
	// final is the last final answer (an agent_message of phase
	// final_answer, or of no phase, as a Codex before phases gave them);
	// finalSure says it had the phase, so a tool after it leaves it.
	final     string
	finalSure bool
}

// codexChanges are the file changes Codex tells that are no change of a
// file's text, as an item says them.
var codexChanges = map[string]string{"add": "added", "delete": "deleted"}

// toolKey is a tool call's id as a reader keeps and tells it: a long one
// by its hash, so no id holds more than 64 bytes.
func toolKey(id string) string {
	if len(id) <= 64 {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

// codexItemKinds are the kinds of item Codex makes, as its exec --json
// documents them and as recorded (collab_tool_call): the turn is taken at
// the first of them.
var codexItemKinds = map[string]bool{"agent_message": true, "reasoning": true, "command_execution": true, "file_change": true,
	"mcp_tool_call": true, "web_search": true, "todo_list": true, "collab_tool_call": true}

// codexItem is an item, with the fields the reader uses.
type codexItem struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Text    string `json:"text"`
	Phase   string `json:"phase"` // of an agent_message: commentary, or final_answer
	Status  string `json:"status"`
	Command string `json:"command"`
	Output  string `json:"aggregated_output"`
	Exit    *int   `json:"exit_code"`
	Server  string `json:"server"`
	Tool    string `json:"tool"`
	Query   string `json:"query"`
	Prompt  string `json:"prompt"`
	Changes []struct {
		Path string `json:"path"`
		Kind string `json:"kind"`
	} `json:"changes"`
}

// codexLine is one line of the output, with the fields the reader uses.
type codexLine struct {
	Type     string `json:"type"`
	ThreadID string `json:"thread_id"`
	Message  string `json:"message"`
	Error    *struct {
		Message string `json:"message"`
	} `json:"error"`
	Item  *codexItem `json:"item"`
	Usage *struct {
		Input      int64 `json:"input_tokens"`
		CacheRead  int64 `json:"cached_input_tokens"`
		CacheWrite int64 `json:"cache_write_input_tokens"`
		Output     int64 `json:"output_tokens"`
	} `json:"usage"`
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
			events = append(events, sessionSaid{Session: l.ThreadID})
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
			events = append(events, turnTaken{})
		}
		events = append(events, r.item(l.Type == "item.started", *l.Item)...)
	case "turn.completed":
		r.completed = true
		if l.Usage != nil {
			// The thread's sums since it began, over every process of it:
			// Codex tells no more, nor its model or window.
			events = append(events, usageSaid{Usage: Usage{InputTokens: l.Usage.Input, OutputTokens: l.Usage.Output,
				CacheReadTokens: l.Usage.CacheRead, CacheWriteTokens: l.Usage.CacheWrite}})
		}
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

// item is what an item says: a tool's call begun or ended, a subagent, a
// thought, or the agent's message.
func (r *codexReader) item(started bool, it codexItem) []programEvent {
	// An item is begun on whichever of its edges is seen first, once.
	// Only the items begun and not yet completed are kept, and at most
	// maxOpen of them (past that, one may begin twice).
	begin := func() bool {
		if it.ID == "" {
			return true
		}
		key := toolKey(it.ID)
		seen := r.begun[key]
		switch {
		case !started:
			delete(r.begun, key)
		case !seen:
			if r.begun == nil || len(r.begun) >= maxOpen {
				r.begun = map[string]bool{}
			}
			r.begun[key] = true
		}
		return !seen
	}
	failed := it.Status == "failed"
	id := toolKey(it.ID)
	// A tool's call: begun once, ended on its completion. A message of
	// no phase that a tool's call follows was said on the way: not the
	// answer.
	tool := func(c toolCall, end toolResult) []programEvent {
		if !r.finalSure {
			r.final = ""
		}
		var events []programEvent
		if begin() {
			events = append(events, toolBegun{ID: id, Call: c})
		}
		if !started {
			events = append(events, toolEnded{ID: id, Result: end})
		}
		return events
	}
	switch it.Type {
	case "command_execution":
		return tool(toolCall{Tool: "shell", Class: toolCommand, Command: it.Command},
			toolResult{Failed: failed || it.Exit != nil && *it.Exit != 0, Output: it.Output, Exit: it.Exit})
	case "mcp_tool_call":
		return tool(toolCall{Tool: it.Server + "." + it.Tool}, toolResult{Failed: failed})
	case "web_search":
		return tool(toolCall{Tool: "web_search", Class: toolSearch, Pattern: it.Query}, toolResult{Failed: failed})
	case "file_change":
		// One item of the transcript for each file, by the change's id and
		// the file's path, begun on whichever edge first names the file:
		// Codex gives no diff.
		if !r.finalSure {
			r.final = ""
		}
		var events []programEvent
		for _, change := range it.Changes {
			key := toolKey(it.ID + "#" + change.Path)
			running, seen := r.changes[key]
			if !seen {
				if r.changes == nil || len(r.changes) >= maxOpen {
					r.changes = map[string]bool{}
				}
				r.changes[key], running = true, true
				events = append(events, toolBegun{ID: key, Call: toolCall{Tool: "apply_patch", Class: toolEdit, Path: change.Path, Change: codexChanges[change.Kind]}})
			}
			if !started && running {
				r.changes[key] = false
				events = append(events, toolEnded{ID: key, Result: toolResult{Failed: failed}})
			}
		}
		return events
	case "collab_tool_call":
		// A subagent Codex spawned shows nothing of what it does: the
		// spawn is the subagent's item, any other call to it (wait) a tool.
		if it.Tool != "spawn_agent" {
			return tool(toolCall{Tool: it.Tool}, toolResult{Failed: failed})
		}
		var events []programEvent
		if begin() {
			events = append(events, subagentBegun{ID: id, Tool: it.Tool, Task: firstLine(it.Prompt)})
		}
		if !started {
			events = append(events, subagentEnded{ID: id, Failed: failed})
		}
		return events
	case "reasoning":
		if !started {
			return []programEvent{thought{}}
		}
	case "agent_message":
		switch {
		case started, !r.started || r.completed:
			return nil // a message begun, or outside a turn: not of the answer
		case it.Phase == "final_answer":
			r.final, r.finalSure = it.Text, true
		case it.Phase == "":
			r.final, r.finalSure = it.Text, false
		}
		// Commentary, or a phase not known: said on the way.
		return []programEvent{textSaid{Text: it.Text}}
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
