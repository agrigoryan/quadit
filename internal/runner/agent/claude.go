// Claude Code as a program the runner starts.
//
// What the reader takes as evidence, and nothing else:
//
//   - accepted: the first assistant line of the agent's own (no
//     parent_tool_use_id) that carries a message with content and no
//     "error", or the first letters of a text of the agent's own as it is
//     said (a stream_event's text_delta): the model answered the turn. A subagent's lines, a system line, a result
//     alone (a compaction's or a local command's, with no turn) are not.
//   - a message taken: the line the program prints again of its input
//     (isReplay), under the message's id. One said during a command is
//     taken as the command ends; one said as the turn ended begins another
//     turn, with a result of its own (seen in Claude Code 2.1.348).
//   - done: the program exited 0, and its last result line of the agent's
//     own is well formed with subtype "success" and is_error false, both
//     given. A result lacking is_error, of another form, or followed by a
//     result that cannot be read, is not; nor a subagent's result.
//   - failed: anything else, told apart (lost session, usage limit, not
//     signed in, a plain failure) by structured fields first, then by the
//     program's error words; an "error" of an assistant line, and a
//     rejected rate_limit_event, count only when they are the agent's own.
//
// A run whose program ends done without having accepted (a turn that only
// compacted) is not done: run.go ends it failed, program_error.
//
// For the transcript: each text and thinking block (its time, never its
// words); each tool_use begun and its tool_result ended, by id, with what
// Claude Code keeps of the result (tool_use_result: a command's outputs,
// an edit's structuredPatch); an Agent or Task call a subagent, whose lines
// (parent_tool_use_id) are its children, ended by its result or, put in
// the background (system/task_started), by its task_notification; a
// compact_boundary's tokens; each message's usage counted once (a message
// is a line per block), replaced at a result by its modelUsage, the
// process's sums; an allowed_warning rate limit; permission denials.
// With --include-partial-messages, a text block's words as they are said
// (stream_event: content_block_start of a text, then its text_delta),
// ended by the block's whole assistant line; a message's usage at its
// start (message_start, counted once with its blocks) and at its end
// (message_delta: what it adds). The task tools (TaskCreate, TaskUpdate,
// TaskGet, TaskList, behind CLAUDE_CODE_ENABLE_TODO_TOOLS=1) make the
// plan, not tool items, unless they fail.
//
// Checked against `claude --help` of 2.1.331, and again of 2.1.347: -p,
// --output-format stream-json, --verbose, --session-id (a valid UUID),
// --resume, -n/--name, --model, --effort (low, medium, high, xhigh, max),
// --permission-mode bypassPermissions, --disallowedTools; `claude auth
// status` exists. The prompt goes on standard input (`claude -p` with no
// prompt argument reads it). --disallowedTools takes every word after it,
// so it is always the last argument.
//
// Verified against real output of Claude Code 2.1.331 (2026-11-24, kept
// sanitized in testdata/programs/claude-real-*.jsonl): a fresh run with
// --session-id and a resume of it print system/session_title_changed,
// system/init (the session id chosen), assistant, rate_limit_event and a
// result (success, is_error false, the final text), exit 0; every run
// carries a rate_limit_event, here with status "allowed_warning", resetsAt
// in seconds, and "rejected" in other fields (overageStatus, the nested
// windows), so only rate_limit_info.status "rejected" is a usage limit
// (the fixtures keep the status alone, as the account's use is its own;
// claude-fresh.jsonl, written by hand, keeps "rejected" elsewhere); a
// resume of a session that does not exist prints one result
// (error_during_execution, is_error true, num_turns 0, errors ["No
// conversation found with session ID: …"]) and the same words on standard
// error, exit 1. A run with tools (claude-real-tools.jsonl) prints each
// block of a message as an assistant line of its own under the message's
// id: a thinking block (empty, signed), a text with the agent's own
// sentence of what it will do, then a tool_use (Bash with input.command
// and input.description; Write with an absolute input.file_path); the
// tool's result as a user line with a tool_result; system/thinking_tokens
// lines between; and last a message of text alone, the result's text.
//
// UNVERIFIED, and read so that being wrong fails safe (a line or field not
// known is passed over; an error not recognized is a plain failure, which
// is retried only before any work):
//   - a real usage limit: a rejected rate_limit_event, and the kinds an
//     assistant message's "error" field takes (rate_limit, billing_error,
//     authentication_failed, …), from the Agent SDK's message types;
//   - a real sign-in failure, and the usage-limit and sign-in words of
//     claudeWords with the reset time in them;
//   - the tool_use of tools other than Bash and Write (Edit, Read,
//     MultiEdit, NotebookEdit and the rest), and permission denials;
//   - `claude auth status` exiting 0 when signed in and 1 when not;
//   - where a session is kept: <config>/projects/<ClaudeProjectName of
//     the folder>/<id>.jsonl, read in the Agent SDK's code, not in Claude
//     Code's own (a compiled program), nor seen on Windows.
// testdata/programs/claude-{fresh,resume,lost,limit,signedout,error}.jsonl
// are written by hand in the documented form.
//
// Recorded from Claude Code 2.1.347 (2026-12-16, scrubbed in
// testdata/programs/claude-recorded-*.jsonl): a resume of a session that
// is not there says so in a field of its result too
// (startup_failure_reason "resume_target_not_found"), which is read before
// the words; after a compaction a user line's content is a plain string,
// not a list of blocks; a subagent the model put in the background keeps
// the process going past the first result, with a second system/init and
// a second result: the session is the first init's, the final message the
// last result's, and the run ends when the process does. A stop (SIGTERM
// to the group) exits 143 with no result line.
//
// Recorded from Claude Code 2.1.348 (2026-12-16, claude-recorded-partial*,
// -plan, -stop-int): with --include-partial-messages each block's whole
// assistant line still comes, after its deltas and before its
// content_block_stop; message_start carries the usage the assistant
// lines carry again, message_delta the message's whole output tokens; a
// subagent's lines come whole, never as stream_events. TaskCreate's
// result keeps {task: {id, subject}}, TaskUpdate's {success, statusChange:
// {from, to}} and its input {taskId, status}; statuses seen: pending,
// completed. A SIGINT while a command runs ends the turn with a result
// error_during_execution, exit 0.

package agent

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// ClaudeCode is Claude Code, the program claude.
type ClaudeCode struct{}

// Name is the program's name (Program).
func (ClaudeCode) Name() string { return "claude" }

// Title is the program's name as a person reads it.
func (ClaudeCode) Title() string { return "Claude Code" }

// Command is the program's arguments for the run of spec, in print mode
// with a stream of JSON both ways: the prompt and what is said to it while
// it works are lines of its input, each printed again as it takes it
// (--replay-user-messages). In the clean setup only the project's settings
// are read: the person's own CLAUDE.md, skills, plugins and connectors are
// not the run's.
func (ClaudeCode) Command(spec RunSpec) []string {
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--include-partial-messages",
		"--replay-user-messages"}
	if spec.Setup != core.SetupPersonal {
		args = append(args, "--setting-sources", "project")
	}
	if spec.Resume != "" {
		args = append(args, "--resume", spec.Resume)
	} else {
		args = append(args, "--session-id", spec.Session, "--name", spec.Title)
	}
	if spec.Model != "" {
		args = append(args, "--model", spec.Model)
	}
	if spec.Effort != "" {
		args = append(args, "--effort", spec.Effort)
	}
	// Each further folder its file tools may reach, on every start, fresh
	// or resumed: the flag holds for the process it is given to.
	for _, dir := range spec.Dirs {
		args = append(args, "--add-dir", dir)
	}
	args = append(args, "--permission-mode", "bypassPermissions", "--disallowedTools")
	return append(args, claudeWithheld...)
}

// ListModels starts it as a run is, on the project's settings alone, with
// no session named: nothing is said to it but the question.
func (ClaudeCode) ListModels(string) []string {
	return []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--setting-sources", "project"}
}

// Models are those of its answer to initialize, the Agent SDK's
// supportedModels. The entry named default says which of the others the
// program works with when given none.
//
// Recorded from Claude Code 2.1.358 (2026-12-31, scrubbed in
// testdata/models/claude.jsonl). Its overflow is in no documentation: the
// program's own menu keeps those models under "more".
func (ClaudeCode) Models(ask Asking) ([]core.Model, error) {
	const request = "models"
	if err := ask.tell(map[string]any{"type": "control_request", "request_id": request, "request": map[string]any{"subtype": "initialize"}}); err != nil {
		return nil, err
	}
	var listed []struct {
		Value    string   `json:"value"`
		Resolved string   `json:"resolvedModel"`
		Name     string   `json:"displayName"`
		Levels   []string `json:"supportedEffortLevels"`
		Overflow bool     `json:"overflow"`
	}
	err := ask.answer(func(line []byte) (bool, error) {
		var l struct {
			Type     string `json:"type"`
			Response struct {
				ID       string `json:"request_id"`
				Error    string `json:"error"`
				Response struct {
					Models json.RawMessage `json:"models"`
				} `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal(line, &l) != nil || l.Type != "control_response" || l.Response.ID != request {
			return false, nil //nolint:nilerr // a line of another form
		}
		if l.Response.Error != "" {
			return true, errors.New(l.Response.Error)
		}
		return true, json.Unmarshal(l.Response.Response.Models, &listed)
	})
	if err != nil {
		return nil, err
	}
	const byDefault = "default"
	var models []core.Model
	for _, m := range listed {
		same := m.Resolved
		if same == m.Value {
			same = ""
		}
		models = append(models, core.Model{ID: m.Value, Name: m.Name, Same: same, Older: m.Overflow, Levels: m.Levels})
	}
	at := slices.IndexFunc(models, func(m core.Model) bool { return m.ID == byDefault })
	if at < 0 {
		return models, nil
	}
	standsFor := models[at].Same
	models[at].Default = true
	if one := slices.IndexFunc(models, func(m core.Model) bool {
		return m.ID != byDefault && standsFor != "" && (m.ID == standsFor || m.Same == standsFor)
	}); one >= 0 { // listed by its own name too: that one is shown
		models[one].Default = true
		models = slices.Delete(models, at, at+1)
	}
	return models, nil
}

// claudeWithheld are Claude Code's own tools a run is not given: the one
// that asks the person in its terminal, which a run has none of, and
// those that start work later or elsewhere (its own schedules, wakeups and
// cloud triggers): when an agent works is Quadit's to say.
var claudeWithheld = []string{"AskUserQuestion", "CronCreate", "CronDelete", "CronList", "ScheduleWakeup", "RemoteTrigger"}

// claudeHeartbeat is what Claude Code prints every half minute while it
// waits: for a command in the background, or one in the foreground.
var claudeHeartbeat = regexp.MustCompile(`\A\s*\{"type":"(keep_alive|tool_progress)"`)

// Heartbeat is one of claudeHeartbeat.
func (ClaudeCode) Heartbeat(line []byte) bool { return claudeHeartbeat.Match(line) }

// Logged keeps a stream_event's delta as its kind, its block and its size,
// not its text: a secret said in two pieces is not whole in two lines of
// the log (the whole block's line, masked, follows); every other line as
// it is.
func (ClaudeCode) Logged(line []byte) []byte {
	if !bytes.Contains(line, []byte(`"content_block_delta"`)) {
		return line
	}
	var l struct {
		Type  string `json:"type"`
		Event struct {
			Type  string         `json:"type"`
			Index int            `json:"index"`
			Delta map[string]any `json:"delta"`
		} `json:"event"`
	}
	if json.Unmarshal(line, &l) != nil || l.Type != "stream_event" || l.Event.Type != "content_block_delta" {
		return line
	}
	size := 0
	for key, v := range l.Event.Delta {
		if text, ok := v.(string); ok && key != "type" {
			size += len(text)
		}
	}
	kind, _ := l.Event.Delta["type"].(string)
	quoted, _ := json.Marshal(wire.OneLine(kind, wire.MaxTitle))
	return fmt.Appendf(nil, `{"type":"stream_event","event":{"type":"content_block_delta","index":%d,"delta":{"type":%s,"bytes":%d}}}`, l.Event.Index, quoted, size)
}

// AskPlan starts it as to list its models, with no session kept. From
// 2.1.273 on, its answer to /usage has the numbers as fields.
func (c ClaudeCode) AskPlan(version string) ([]string, bool) {
	return append(c.ListModels(""), "--no-session-persistence"), atLeast(version, 2, 1, 273)
}

// Plan is the usage_report of its own /usage, which the program answers
// itself: no turn is taken and nothing is billed.
//
// The form is the Agent SDK's SDKUsageReport, called experimental there.
// Recorded from Claude Code 2.1.358 (2027-01-01, scrubbed in
// testdata/plans/claude.jsonl).
func (ClaudeCode) Plan(ask Asking) ([]core.PlanLimit, error) {
	if err := ask.tell(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "/usage"}}); err != nil {
		return nil, err
	}
	type named struct {
		Name string `json:"display_name"`
	}
	var listed *[]struct {
		Group    string    `json:"group"`
		Used     float64   `json:"percent"`
		ResetsAt time.Time `json:"resets_at"`
		Scope    struct {
			Model   named `json:"model"`
			Surface named `json:"surface"`
		} `json:"scope"`
	}
	err := ask.answer(func(line []byte) (bool, error) {
		var l struct {
			Type   string          `json:"type"`
			Report json.RawMessage `json:"usage_report"`
		}
		if json.Unmarshal(line, &l) != nil || l.Type != "result" && len(l.Report) == 0 {
			return false, nil //nolint:nilerr // a line of another form
		}
		if len(l.Report) == 0 {
			return true, errors.New("its answer has no usage report")
		}
		var report struct {
			Plan struct {
				Limits json.RawMessage `json:"limits"`
			} `json:"rate_limits"`
		}
		if err := json.Unmarshal(l.Report, &report); err != nil {
			return true, err
		}
		if len(report.Plan.Limits) == 0 {
			return true, errors.New("it could not get its plan's limits")
		}
		return true, json.Unmarshal(report.Plan.Limits, &listed)
	})
	if err != nil {
		return nil, err
	}
	if listed == nil {
		return nil, errors.New("it could not get its plan's limits")
	}
	windows := map[string]int{"session": 5 * 60, "weekly": 7 * 24 * 60} // one of another name: its length is not known
	limits := []core.PlanLimit{}
	for _, l := range *listed {
		limit := core.PlanLimit{Of: cmp.Or(l.Scope.Model.Name, l.Scope.Surface.Name), Minutes: windows[l.Group], Used: l.Used}
		if !l.ResetsAt.IsZero() {
			limit.ResetsAt = l.ResetsAt.UnixMilli()
		}
		limits = append(limits, limit)
	}
	return limits, nil
}

// Env turns the task tools on (TaskCreate, TaskUpdate, …): the plan. Set
// by the runner on purpose: its reader makes the run's to-do list of
// them. In the clean setup its own memory of a folder is off: it is kept in
// the person's home, for their sessions. So are the connectors of the
// person's account, which are no setting: without this they join a run once
// they have connected, seen from its second turn on (Claude Code 2.1.348).
func (ClaudeCode) Env(setup string) []string {
	env := []string{"CLAUDE_CODE_ENABLE_TODO_TOOLS=1"}
	if setup != core.SetupPersonal {
		env = append(env, "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1", "ENABLE_CLAUDEAI_MCP_SERVERS=false")
	}
	return env
}

// Keeps Anthropic's own (ANTHROPIC_), CLAUDE_CONFIG_DIR as the server has
// it, and the person's choice of provider and sign-in (claudeKept). Any
// other CLAUDE_ name (CLAUDE_EFFORT, CLAUDE_PID, CLAUDE_AGENT_SDK_…) is of
// the Claude Code session the server may have been started from.
func (ClaudeCode) Keeps(name string) bool {
	return strings.HasPrefix(name, "ANTHROPIC_") || name == "CLAUDE_CONFIG_DIR" || slices.Contains(claudeKept, name)
}

// Talk is the talk of a run of spec, its to-do list going on from the one
// the session left.
func (ClaudeCode) Talk(spec RunSpec, in Input) Talk {
	return &claudeTalk{spec: spec, in: in, plan: slices.Clone(spec.Plan[:min(len(spec.Plan), MaxPlan)])}
}

// SignedIn is the command that says whether someone is signed in.
func (ClaudeCode) SignedIn() []string { return []string{"auth", "status"} }

// SignIn is Claude Code's own sign-in, in the browser.
func (ClaudeCode) SignIn() []string { return []string{"auth", "login"} }

// Folder is Claude Code's settings folder, the person's own in both setups:
// its flags and variables (Command, Env) leave their setup out of a clean
// run, so their sign-in serves.
func (ClaudeCode) Folder() Folder { return Folder{Variable: "CLAUDE_CONFIG_DIR", Name: ".claude"} }

// KeyVar is the variable Claude Code reads an API key from.
func (ClaudeCode) KeyVar() string { return "ANTHROPIC_API_KEY" }

// ReadSignedIn reads what SignedIn's command said: by its exit.
func (ClaudeCode) ReadSignedIn(exit int, _ []byte) (bool, error) {
	switch exit {
	case 0:
		return true, nil
	case 1:
		return false, nil
	}
	return false, fmt.Errorf("%s could not check its sign-in", ClaudeCode{}.Title())
}

// claudeAuth is what `claude auth status` prints (JSON, its default):
// the fields that say the kind of sign-in. apiKeySource names a key Claude
// Code uses instead of the plan it is signed in to (ANTHROPIC_API_KEY in
// its environment, or an apiKeyHelper in its settings); under a plan it
// is not there (Claude Code 2.1.348), or "none" (as a run's system/init
// line says it in the recordings).
type claudeAuth struct {
	LoggedIn     *bool   `json:"loggedIn"`
	AuthMethod   string  `json:"authMethod"`   // claude.ai, oauth_token (a plan's token), api_key, none
	APIProvider  string  `json:"apiProvider"`  // firstParty; another is a cloud's (Bedrock, Vertex), billed there
	APIKeySource *string `json:"apiKeySource"` // the key used, when one is
}

// SignInKind says a subscription only on the whole form Claude Code
// prints for one, with nothing against it: signed in, to Anthropic
// itself, by a plan's method, with no key. A key it names is an API key;
// anything else, or anything not read whole, cannot be told.
func (ClaudeCode) SignInKind(output []byte) string {
	var a claudeAuth
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(output)))
	if dec.Decode(&a) != nil || dec.More() || a.LoggedIn == nil || !*a.LoggedIn || a.APIProvider != "firstParty" {
		return SignInUnknown
	}
	key := "none"
	if a.APIKeySource != nil {
		key = *a.APIKeySource
	}
	switch {
	case key == "ANTHROPIC_API_KEY" || key == "apiKeyHelper":
		if a.AuthMethod == "api_key" || a.AuthMethod == "claude.ai" || a.AuthMethod == "oauth_token" {
			return SignInAPIKey
		}
	case key == "none" && (a.AuthMethod == "claude.ai" || a.AuthMethod == "oauth_token"):
		return SignInSubscription
	}
	return SignInUnknown
}

// KeyInEnv says what the environment a run starts with makes of Claude
// Code's sign-in: ANTHROPIC_API_KEY is used instead of a plan by `claude
// -p` (its help: "Anthropic auth is strictly ANTHROPIC_API_KEY or
// apiKeyHelper"); another provider chosen (Bedrock, Vertex, Foundry), a
// token of a gateway (ANTHROPIC_AUTH_TOKEN) or another address
// (ANTHROPIC_BASE_URL) is billed by rules not known here.
func (ClaudeCode) KeyInEnv(env []string) (string, bool) {
	switch {
	case envSet(env, "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL"):
		return SignInUnknown, true
	case envSet(env, "ANTHROPIC_API_KEY"):
		return SignInAPIKey, true
	}
	return "", false
}

// ClaudeProjectName is the name Claude Code gives the folder it keeps a
// project's sessions in, from the project folder's path: every UTF-16 unit
// that is not an ASCII letter or digit made "-" (C:\Users\ann\game is
// C--Users-ann-game), and a name longer than 200 cut there, followed by
// "-" and a hash of the whole path in base 36 (a Java string hash, made
// positive). As the Agent SDK's published code does it (0.3.332).
func ClaudeProjectName(folder string) string {
	units := utf16.Encode([]rune(folder))
	name := make([]byte, len(units))
	var hash int32
	for i, u := range units {
		name[i] = '-'
		if u < 0x80 && (unicode.IsLetter(rune(u)) || unicode.IsDigit(rune(u))) {
			name[i] = byte(u)
		}
		hash = hash*31 + int32(u)
	}
	const most = 200
	if len(name) <= most {
		return string(name)
	}
	positive := int64(hash)
	if positive < 0 {
		positive = -positive
	}
	return string(name[:most]) + "-" + strconv.FormatInt(positive, 36)
}

// SessionFile is the file Claude Code keeps session in, for the folder
// the run works in: under the project's folder of dir.
func (ClaudeCode) SessionFile(dir, session, folder string) (string, bool) {
	path := filepath.Join(dir, "projects", ClaudeProjectName(folder), session+".jsonl")
	if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
		return path, true
	}
	return "", false
}

// claudeWords are Claude Code's error words.
var claudeWords = errorWords{
	lostSession: regexp.MustCompile(`(?i)no conversation found with session id|--resume requires a valid session`),
	usageLimit:  regexp.MustCompile(`(?i)hit your (\w+ )?limit|usage limit reached|(5-hour|weekly) limit reached|out of extra usage`),
	resetAt:     regexp.MustCompile(`(?i)resets? (?:at )?(?P<time>[0-9:apm ]+)(?: \((?P<zone>[^)]+)\))?`),
	notSignedIn: regexp.MustCompile(`(?i)not logged in|please run /login|invalid api key|oauth token (has )?expired`),
}

// claudeTalk is the talk with Claude Code in its stream-json form.
type claudeTalk struct {
	spec RunSpec
	in   Input
	// turning: a turn of the agent's goes on. said are the messages given
	// and not yet taken; aside, the commands and subagents at work in the background.
	turning bool
	// said's value is whether it is a check (Message.Check).
	said  map[string]bool
	aside int
	over  bool // the input was let go of: the program ends once its work is done
	// answers are the last messages of the turns that ended before a
	// message began another.
	answers  []string
	accepted bool
	session  bool // the session was said: by the first init, the one a later init repeats
	// apiError is the kind the last assistant message with an error gave.
	apiError string
	// limited is a rejected rate-limit event, with its reset when given.
	limited  bool
	resetsAt time.Time
	result   *claudeResult
	// calls are the tool calls begun and not yet ended, by their id.
	calls map[string]claudeCall
	usage claudeUsage
	// streaming is the message each subagent ("" the agent) is saying,
	// as its stream_events tell it.
	streaming map[string]claudeStream
	// plan is the agent's to-do list (the main thread's) as its task
	// tools told it, from the list its session kept when resumed; more
	// counts its entries past MaxPlan, not kept.
	plan []PlanTask
	more int
}

// claudeStream is a message being said: whose (its parent), its id, and
// its block being said, a text or a thinking (its index; -1 none).
type claudeStream struct {
	parent, message string
	block           int
	kind            string
}

// key names the block being said, as its whole names it again.
func (s claudeStream) key() string {
	return toolKey(s.parent + "\x00" + s.message + "#" + strconv.Itoa(s.block))
}

// whole is the id of the block being said, when a whole block of kind of
// that message is it: it ends it.
func (r *claudeTalk) whole(parent, message, kind string) string {
	s, ok := r.streaming[parent]
	if !ok || s.block < 0 || s.kind != kind || message == "" || s.message != message {
		return ""
	}
	id := s.key()
	s.block = -1
	r.streaming[parent] = s
	return id
}

// claudeID is a task's id, a text or a number as it is given.
type claudeID string

func (c *claudeID) UnmarshalJSON(raw []byte) error {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		*c = claudeID(text)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err != nil {
		return err
	}
	*c = claudeID(n)
	return nil
}

// claudeCall is a tool call begun: what kind of work it is, and, of an
// edit, its input (its diff, when Claude Code gives none of its own).
type claudeCall struct {
	name     string
	class    ToolClass
	subagent bool
	// background is a subagent put in the background: its call's result
	// comes at once, and its end with its task's notification.
	background bool
	// InputDiff is an edit's change as its input says it, made when it
	// began: the input itself is not held.
	inputDiff *DiffWriter
	// task is a task tool's call: an item only when it fails.
	task *claudeTaskCall
}

// claudeTaskCall is a task tool's call: its input, and its item if it
// fails.
type claudeTaskCall struct {
	parent  string
	call    ToolCall
	id      string  // the entry it changes (taskId)
	subject *string // the subject it gives, if it gives one, masked and cut
	status  string
}

// claudeUsage is what Claude Code told of its use so far: the sums of the
// last result (its modelUsage, the process's own sums since it began),
// and the messages told since.
type claudeUsage struct {
	model   string     // the agent's: of its last message, else of its init
	results wire.Usage // the sums at the last result
	since   wire.Usage // the messages' since then
	// counted is each message's usage as counted so far, by the subagent
	// it is of and its id: its lines (one a block, its start, its end)
	// each tell it again, as far as it got.
	counted map[claudeMessage]claudeTokens
	latest  string           // the id of the agent's newest message, whose context is the run's
	window  map[string]int64 // each model's context window, as a result says it
	context int64            // the tokens of the agent's last message
}

// claudeMessage names a message: the subagent it is of ("" the agent's),
// and its id.
type claudeMessage struct{ parent, id string }

// now is the usage as told so far.
func (u *claudeUsage) now() wire.Usage {
	total := u.results
	total.Model = u.model
	total.InputTokens += u.since.InputTokens
	total.OutputTokens += u.since.OutputTokens
	total.CacheReadTokens += u.since.CacheReadTokens
	total.CacheWriteTokens += u.since.CacheWriteTokens
	total.ContextTokens, total.ContextWindow = u.context, u.window[u.model]
	return total
}

// claudeResult is the result line, the last of a turn.
type claudeResult struct {
	Subtype string            `json:"subtype"`
	IsError *bool             `json:"is_error"` // given, or the result says nothing of how the turn went
	Result  string            `json:"result"`
	Errors  []json.RawMessage `json:"errors"`
	// StartupFailure says why it did not start, in a word: a resumed
	// session that is not there is "resume_target_not_found".
	StartupFailure string `json:"startup_failure_reason"`
}

// claudeBlock is one block of a message's content.
type claudeBlock struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	ID    string          `json:"id"` // a tool_use's
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
	// A tool_result's: the call it ends, and what the model was given of
	// it (a text, or a list of text blocks).
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

// claudeContent is a message's content: a list of blocks, or, as a user
// line after a compaction gives it, a plain string (read as one text block).
type claudeContent []claudeBlock

func (c *claudeContent) UnmarshalJSON(raw []byte) error {
	if string(bytes.TrimSpace(raw)) == "null" {
		*c = nil // no content
		return nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		*c = claudeContent{{Type: "text", Text: text}}
		return nil
	}
	return json.Unmarshal(raw, (*[]claudeBlock)(c))
}

// claudeLine is one line of the output, with the fields the reader takes
// its evidence from: a line they cannot be read from is unreadable.
type claudeLine struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	SessionID string `json:"session_id"`
	// Subagent is the tool call a subagent's line comes under: "" for the
	// agent's own lines.
	Subagent string          `json:"parent_tool_use_id"`
	Error    json.RawMessage `json:"error"`
	Message  *struct {
		Content claudeContent `json:"content"`
	} `json:"message"`
	RateLimit *struct {
		Status   string  `json:"status"`
		ResetsAt float64 `json:"resetsAt"`
	} `json:"rate_limit_info"`
	PermissionDenials []struct {
		ToolName string `json:"tool_name"`
	} `json:"permission_denials"`
}

// claudeDetail is what else a line tells, for the transcript: read apart,
// so that a field of another form than these loses only its own line's
// detail, never the evidence.
type claudeDetail struct {
	// A line of the input printed again (--replay-user-messages), under
	// the id it was written with.
	IsReplay bool   `json:"isReplay"`
	UUID     string `json:"uuid"`
	// Tasks are what works in the background now (background_tasks_changed).
	Tasks      []json.RawMessage `json:"tasks"`
	Model      string            `json:"model"`                // system/init's
	ThinkingMS int64             `json:"thinking_duration_ms"` // an assistant line's, of its thinking
	Message    *struct {
		ID    string        `json:"id"`
		Model string        `json:"model"`
		Usage *claudeTokens `json:"usage"`
	} `json:"message"`
	// ToolUseResult is what Claude Code keeps of a tool's result, beside
	// what the model was given: a command's outputs, an edit's patch.
	ToolUseResult json.RawMessage `json:"tool_use_result"`
	// A task's (system/task_*): the call it is of, whether it was put in
	// the background, how it ended and what it answered.
	ToolUseID      string `json:"tool_use_id"`
	IsBackgrounded bool   `json:"is_backgrounded"`
	Status         string `json:"status"`
	Summary        string `json:"summary"`
	Compact        *struct {
		Pre  int64 `json:"pre_tokens"`
		Post int64 `json:"post_tokens"`
	} `json:"compact_metadata"`
	// A result's: the process's sums by model, its cost and its turns.
	ModelUsage map[string]struct {
		Input         int64 `json:"inputTokens"`
		Output        int64 `json:"outputTokens"`
		CacheRead     int64 `json:"cacheReadInputTokens"`
		CacheWrite    int64 `json:"cacheCreationInputTokens"`
		ContextWindow int64 `json:"contextWindow"`
	} `json:"modelUsage"`
	Cost  float64 `json:"total_cost_usd"`
	Turns int     `json:"num_turns"`
	// A stream_event's: the API's own event, and the message it is of.
	Event      *claudeEvent `json:"event"`
	APIMessage string       `json:"api_message_id"`
}

// claudeEvent is one of the API's events of a message being said, as a
// stream_event carries it (--include-partial-messages).
type claudeEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message *struct {
		ID    string        `json:"id"`
		Model string        `json:"model"`
		Usage *claudeTokens `json:"usage"`
	} `json:"message"` // message_start's
	ContentBlock *struct {
		Type string `json:"type"`
	} `json:"content_block"` // content_block_start's
	Delta *struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"delta"` // content_block_delta's
	Usage *claudeTokens `json:"usage"` // message_delta's
}

// claudeTokens is a message's usage.
type claudeTokens struct {
	Input      int64 `json:"input_tokens"`
	Output     int64 `json:"output_tokens"`
	CacheRead  int64 `json:"cache_read_input_tokens"`
	CacheWrite int64 `json:"cache_creation_input_tokens"`
}

// Begin writes the prompt.
func (r *claudeTalk) Begin(prompt Message) {
	r.turning = true
	r.write(prompt)
}

// Say gives the agent a message: it reads it once what it does now (a
// command) ends, or, its turn over, in a turn of its own.
func (r *claudeTalk) Say(m Message) bool {
	if r.over {
		return false
	}
	if r.said == nil {
		r.said = map[string]bool{}
	}
	r.said[m.ID] = m.Check
	r.write(m)
	return true
}

func (r *claudeTalk) write(m Message) {
	writeJSON(r.in, map[string]any{"type": "user", "uuid": m.ID, "message": map[string]any{"role": "user", "content": m.Text}})
}

// taken reads a line of its input that the program printed again as it took
// it. One taken between two turns begins a turn of its own, and the answer
// before it stays the run's too.
func (r *claudeTalk) taken(id string) []Event {
	check, ok := r.said[id]
	if !ok {
		return nil // the prompt
	}
	delete(r.said, id)
	if !r.turning {
		if r.result != nil && r.result.Result != "" && !check { // what was said before a check is no answer
			r.answers = append(r.answers, r.result.Result)
		}
		r.turning, r.result = true, nil
	}
	return []Event{MessageTaken{ID: id}}
}

// letGo closes the input once nothing more is to come of it: the turn over,
// no message on its way, and nothing at work in the background, whose end
// begins another turn. A command left there may never end, and with its
// input closed Claude Code (2.1.358) waited 30 minutes for one, out of
// reach: open, the agent can be asked to look at it before.
func (r *claudeTalk) letGo() {
	if !r.over && !r.turning && len(r.said) == 0 && r.aside == 0 {
		r.over = true
		r.in.Close()
	}
}

func (r *claudeTalk) Lost() { r.result = nil }

// saysSomething is whether a block of a message is the model's answer: a
// text with words in it, a tool's call by its name, or its thinking
// (whose words a recording may withhold).
func saysSomething(b claudeBlock) bool {
	switch b.Type {
	case "text":
		return strings.TrimSpace(b.Text) != ""
	case "tool_use":
		return b.Name != ""
	case "thinking", "redacted_thinking":
		return true
	}
	return false
}

func (r *claudeTalk) Line(line []byte) []Event {
	events := r.read(line)
	r.letGo()
	return events
}

func (r *claudeTalk) read(line []byte) []Event {
	var l claudeLine
	if !utf8.Valid(line) || json.Unmarshal(line, &l) != nil {
		if events := unreadable(line); events != nil {
			r.Lost()
			return events
		}
		return nil
	}
	var d claudeDetail
	_ = json.Unmarshal(line, &d)     // of another form: no detail, the evidence read all the same
	l.Subagent = toolKey(l.Subagent) // as its call's id is kept
	if r.calls == nil {
		r.calls, r.streaming = map[string]claudeCall{}, map[string]claudeStream{}
	}
	switch l.Type {
	case "system":
		return r.system(l, d)
	case "stream_event":
		return r.streamed(l.Subagent, d)
	case "assistant":
		if l.Subagent == "" {
			r.turning = true
		}
		if len(l.Error) > 0 && string(l.Error) != "null" {
			if l.Subagent == "" { // a subagent's error is its own, which the agent goes on from
				r.apiError = errorKind(l.Error)
			}
			return nil
		}
		if l.Message == nil || !slices.ContainsFunc(l.Message.Content, saysSomething) {
			return nil // nothing said (no content, "", null, empty blocks): not an answer
		}
		var events []Event
		if !r.accepted && l.Subagent == "" {
			r.accepted = true
			events = append(events, TurnTaken{})
		}
		messageID := ""
		if d.Message != nil {
			messageID = d.Message.ID
		}
		for _, block := range l.Message.Content {
			switch block.Type {
			case "text":
				events = append(events, TextSaid{ID: r.whole(l.Subagent, messageID, "text"), Parent: l.Subagent, Text: block.Text})
			case "thinking", "redacted_thinking":
				events = append(events, Thought{ID: r.whole(l.Subagent, messageID, "thinking"), Parent: l.Subagent, MS: max(d.ThinkingMS, 0)})
			case "tool_use":
				if ev := r.call(l.Subagent, block); ev != nil {
					events = append(events, ev)
				}
			}
		}
		if d.Message != nil && d.Message.Usage != nil {
			events = append(events, r.counted(l.Subagent, d.Message.ID, d.Message.Model, *d.Message.Usage))
		}
		return events
	case "user":
		if d.IsReplay {
			return r.taken(d.UUID)
		}
		// A tool's result: the tool ran, whether or not its call was read.
		if l.Message == nil {
			return nil
		}
		var events []Event
		for _, block := range l.Message.Content {
			if block.Type == "tool_result" {
				events = append(events, r.ended(block, d.ToolUseResult)...)
			}
		}
		return events
	case "rate_limit_event":
		if l.Subagent != "" || l.RateLimit == nil {
			return nil
		}
		var resets time.Time
		if l.RateLimit.ResetsAt > 0 {
			resets = time.Unix(int64(l.RateLimit.ResetsAt), 0)
		}
		switch l.RateLimit.Status {
		case "rejected":
			r.limited, r.resetsAt = true, resets
		case "allowed_warning":
			return []Event{LimitNear{ResetsAt: resets}}
		}
	case "result":
		if l.Subagent != "" {
			return nil
		}
		// The last result decides: one that cannot be read takes back what
		// an earlier one said.
		var res claudeResult
		r.turning, r.result = false, nil
		if json.Unmarshal(line, &res) == nil {
			r.result = &res
		}
		var events []Event
		for _, denial := range l.PermissionDenials {
			events = append(events, Noticed{Text: "Not allowed: " + denial.ToolName})
		}
		if d.ModelUsage != nil || d.Turns > 0 || d.Cost > 0 {
			events = append(events, r.resulted(d))
		}
		return events
	}
	return nil
}

// streamed reads a stream_event: a text's words as they are said, a
// thinking from its start, a message's usage at its start and at its end.
// Its other events (a tool's input, thinking's words, a signature) make
// nothing: their blocks' whole lines do. A message with no id is not
// followed (its whole lines alone are read); an event of another message
// than the one its parent says now is late, and passed over; a block a
// new block or message leaves before its whole came is ended as it is.
func (r *claudeTalk) streamed(parent string, d claudeDetail) []Event {
	e := d.Event
	if e == nil {
		return nil
	}
	s, ok := r.streaming[parent]
	var events []Event
	if e.Type == "message_start" {
		if e.Message == nil {
			return nil
		}
		if ok && s.block >= 0 {
			events = append(events, BlockLeft{ID: s.key()})
		}
		if parent == "" {
			r.turning = true
		}
		id := cmp.Or(d.APIMessage, e.Message.ID)
		if id == "" {
			delete(r.streaming, parent)
			return events
		}
		if !ok && len(r.streaming) >= wire.MaxOpen {
			clear(r.streaming)
		}
		r.streaming[parent] = claudeStream{parent: parent, message: id, block: -1}
		if e.Message.Usage != nil {
			events = append(events, r.counted(parent, id, e.Message.Model, *e.Message.Usage))
		}
		return events
	}
	if e.Type == "message_delta" {
		// Its own message's, by the id it carries, even past another's start.
		if message := cmp.Or(d.APIMessage, s.message); e.Usage != nil && (ok || d.APIMessage != "") {
			return []Event{r.counted(parent, message, "", *e.Usage)}
		}
		return nil
	}
	if !ok || d.APIMessage != "" && d.APIMessage != s.message {
		return nil // a late word of a message no longer said
	}
	switch e.Type {
	case "content_block_start":
		if s.block >= 0 {
			events = append(events, BlockLeft{ID: s.key()})
		}
		s.block, s.kind = -1, ""
		if b := e.ContentBlock; b != nil && slices.Contains([]string{"text", "thinking", "redacted_thinking"}, b.Type) {
			s.block, s.kind = e.Index, strings.TrimPrefix(b.Type, "redacted_")
		}
		r.streaming[parent] = s
		if s.kind == "thinking" {
			events = append(events, ThoughtBegun{ID: s.key(), Parent: parent})
		}
	case "content_block_delta":
		if s.kind != "text" || s.block != e.Index || e.Delta == nil || e.Delta.Type != "text_delta" || e.Delta.Text == "" {
			return nil
		}
		if !r.accepted && parent == "" && strings.TrimSpace(e.Delta.Text) != "" {
			r.accepted = true
			events = append(events, TurnTaken{})
		}
		events = append(events, TextGrew{ID: s.key(), Parent: parent, Text: e.Delta.Text})
	}
	return events
}

// system reads a system line: the session, the model, a compaction, a
// subagent's task.
func (r *claudeTalk) system(l claudeLine, d claudeDetail) []Event {
	if l.Subagent != "" {
		return nil
	}
	var events []Event
	switch l.Subtype {
	case "init":
		if l.SessionID != "" && !r.session {
			r.session = true
			events = append(events, SessionSaid{Session: l.SessionID})
		}
		if d.Model != "" && r.usage.model == "" {
			r.usage.model = d.Model
			events = append(events, UsageSaid{Usage: r.usage.now()})
		}
	case "compact_boundary":
		var c Compacted
		if d.Compact != nil {
			c = Compacted{Before: d.Compact.Pre, After: d.Compact.Post}
		}
		events = append(events, c)
	case "background_tasks_changed":
		r.aside = len(d.Tasks)
		events = append(events, Background{Working: r.aside})
	case "task_started":
		if id := toolKey(d.ToolUseID); r.calls[id].subagent && d.IsBackgrounded {
			call := r.calls[id]
			call.background = true
			r.calls[id] = call
		}
	case "task_notification":
		// A subagent in the background ends with its task's notification;
		// one in the foreground, with its call's result after it.
		if id := toolKey(d.ToolUseID); r.calls[id].background {
			delete(r.calls, id)
			events = append(events, SubagentEnded{ID: id, Failed: d.Status != "completed", Result: d.Summary})
		}
	}
	return events
}

// call is a tool's call begun: a subagent (Agent, Task) or a tool, as the
// kind of work each of Claude Code's tools does; nil for a task tool's.
func (r *claudeTalk) call(parent string, block claudeBlock) Event {
	var in struct {
		Command      string `json:"command"`
		Description  string `json:"description"`
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
		Pattern      string `json:"pattern"`
		Query        string `json:"query"`
	}
	_ = json.Unmarshal(block.Input, &in) // an input of another form: the tool's name alone
	c := ToolCall{Tool: block.Name}
	id := toolKey(block.ID)
	switch block.Name {
	case "Agent", "Task":
		r.keep(id, claudeCall{name: block.Name, subagent: true})
		return SubagentBegun{ID: id, Parent: parent, Tool: block.Name, Task: in.Description, Timed: true}
	case "TaskCreate", "TaskUpdate", "TaskGet", "TaskList":
		if parent != "" {
			c.Input = firstWords(block.Input) // a subagent's list is its own: its calls are tools as any other
			break
		}
		// The plan: an item only if it fails, made at its end.
		var task struct {
			TaskID  claudeID `json:"taskId"`
			Subject *string  `json:"subject"`
			Status  string   `json:"status"`
		}
		_ = json.Unmarshal(block.Input, &task) // of another form: changes nothing
		c.Input = firstWords(block.Input)
		call := &claudeTaskCall{parent: parent, call: c, id: string(task.TaskID), status: CutText(task.Status, wire.MaxTitle)}
		if task.Subject != nil {
			subject := r.subject(*task.Subject)
			call.subject = &subject
		}
		r.keep(id, claudeCall{name: block.Name, task: call})
		return nil
	case "Bash":
		c.Class, c.Command = ToolCommand, in.Command
	case "Edit", "MultiEdit", "Write":
		c.Class, c.Path = ToolEdit, in.FilePath
	case "NotebookEdit":
		c.Class, c.Path = ToolEdit, in.NotebookPath
	case "Read":
		c.Class, c.Path = ToolRead, in.FilePath
	case "Grep", "Glob":
		c.Class, c.Pattern = ToolSearch, in.Pattern
	case "ToolSearch", "WebSearch":
		c.Class, c.Pattern = ToolSearch, in.Query
	default:
		c.Input = firstWords(block.Input)
	}
	call := claudeCall{name: block.Name, class: c.Class}
	if c.Class == ToolEdit {
		call.inputDiff = InputDiff(block.Name, block.Input)
	}
	r.keep(id, call)
	return ToolBegun{ID: id, Parent: parent, Call: c, Timed: true}
}

// keep keeps a call begun, by its id, until it ends.
func (r *claudeTalk) keep(id string, call claudeCall) {
	if id == "" {
		return
	}
	if len(r.calls) >= wire.MaxOpen {
		clear(r.calls) // their ends are read as of no call known
	}
	r.calls[id] = call
}

// ended is a tool's result: the end of its call, or of a subagent's in
// the foreground; a subagent in the background goes on (its notification
// ends it). A result of a call not known still says a tool ran.
func (r *claudeTalk) ended(block claudeBlock, kept json.RawMessage) []Event {
	id := toolKey(block.ToolUseID)
	call := r.calls[id]
	if call.background {
		return nil
	}
	delete(r.calls, id)
	text := resultText(block.Content)
	if call.task != nil {
		var res claudeTaskResult
		_ = json.Unmarshal(kept, &res) // of another form: what the input says
		if block.IsError || res.Success != nil && !*res.Success {
			return []Event{ToolBegun{ID: id, Parent: call.task.parent, Call: call.task.call}, ToolEnded{ID: id, Result: ToolResult{Failed: true, Output: text}}}
		}
		return r.planned(call.name, *call.task, res)
	}
	if call.subagent {
		// Its answer as Claude Code keeps it; what the model was given
		// wraps it in Claude Code's own words.
		var answer struct {
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(kept, &answer) == nil && len(answer.Content) > 0 {
			text = cmp.Or(resultText(answer.Content), text)
		}
		return []Event{SubagentEnded{ID: id, Failed: block.IsError, Result: text}}
	}
	res := ToolResult{Failed: block.IsError, Output: text}
	var structured struct {
		Stdout  *string `json:"stdout"`
		Stderr  string  `json:"stderr"`
		Type    string  `json:"type"`
		Content string  `json:"content"`
		Patch   []struct {
			OldStart int      `json:"oldStart"`
			OldLines int      `json:"oldLines"`
			NewStart int      `json:"newStart"`
			NewLines int      `json:"newLines"`
			Lines    []string `json:"lines"`
		} `json:"structuredPatch"`
		NumFiles  int               `json:"numFiles"`
		Filenames []json.RawMessage `json:"filenames"`
		Matches   []json.RawMessage `json:"matches"`
	}
	_ = json.Unmarshal(kept, &structured) // none, or of another form: what the model was given
	switch call.class {
	case ToolCommand:
		if structured.Stdout != nil {
			res.Output = strings.TrimRight(*structured.Stdout+"\n"+structured.Stderr, "\n")
		}
		// A failed command's result begins with its status, as Claude Code
		// gives it to the model.
		if m := claudeExit.FindStringSubmatch(text); block.IsError && m != nil {
			if exit, err := strconv.Atoi(m[1]); err == nil {
				res.Exit = &exit
			}
		}
	case ToolEdit:
		diff := &DiffWriter{}
		for _, h := range structured.Patch {
			diff.Line(fmt.Sprintf("@@ -%d,%d +%d,%d @@", h.OldStart, h.OldLines, h.NewStart, h.NewLines))
			for _, line := range h.Lines {
				diff.Line(line)
			}
		}
		if diff.empty() && structured.Type == "create" {
			diff = addedHunk(structured.Content)
		}
		if diff.empty() && !block.IsError && call.inputDiff != nil {
			diff = call.inputDiff
		}
		diff.Told(&res)
	case ToolSearch:
		res.Found = max(structured.NumFiles, len(structured.Filenames), len(structured.Matches))
	}
	return []Event{ToolEnded{ID: id, Result: res}}
}

// claudeTaskResult is what Claude Code keeps of a task tool's result: a
// task (TaskCreate's, TaskGet's), the list (TaskList's), whether an
// update was made and its status's change.
type claudeTaskResult struct {
	Task         *claudeTaskKept  `json:"task"`
	Tasks        []claudeTaskKept `json:"tasks"`
	Success      *bool            `json:"success"`
	StatusChange *struct {
		To string `json:"to"`
	} `json:"statusChange"`
}

type claudeTaskKept struct {
	ID      claudeID `json:"id"`
	Subject string   `json:"subject"`
	Status  string   `json:"status"`
}

// subject is a task's subject as it is kept: masked whole, then cut.
func (r *claudeTalk) subject(s string) string {
	return strings.Clone(CutText(r.spec.masked(s), MaxSubject))
}

// task is a task as a result keeps it.
func (r *claudeTalk) task(t claudeTaskKept) PlanTask {
	return PlanTask{ID: CutText(string(t.ID), wire.MaxTitle), Subject: r.subject(t.Subject), Status: cmp.Or(CutText(t.Status, wire.MaxTitle), PlanPending)}
}

// planned is the plan as a task tool's call that succeeded told it:
// TaskCreate adds an entry, pending; TaskUpdate changes one's status or
// subject, or deletes it (an entry not known is passed over); TaskList's
// list takes the place of the plan, and TaskGet's task fills its entry:
// they change nothing the run did (Changed false).
func (r *claudeTalk) planned(tool string, call claudeTaskCall, res claudeTaskResult) []Event {
	changed := true
	switch tool {
	case "TaskCreate":
		task := PlanTask{Status: PlanPending}
		if call.subject != nil {
			task.Subject = *call.subject
		}
		if res.Task != nil {
			kept := r.task(*res.Task)
			task.ID, task.Subject = kept.ID, cmp.Or(kept.Subject, task.Subject)
		}
		if len(r.plan) >= MaxPlan {
			r.more++
			break
		}
		r.plan = append(r.plan, task)
	case "TaskUpdate":
		i := slices.IndexFunc(r.plan, func(t PlanTask) bool { return t.ID != "" && t.ID == call.id })
		if i < 0 {
			return nil
		}
		status := call.status
		if res.StatusChange != nil {
			status = cmp.Or(status, CutText(res.StatusChange.To, wire.MaxTitle))
		}
		if status == "deleted" {
			r.plan = slices.Delete(r.plan, i, i+1)
			break
		}
		if status != "" {
			r.plan[i].Status = status
		}
		if call.subject != nil && *call.subject != "" {
			r.plan[i].Subject = *call.subject
		}
	case "TaskList":
		if res.Tasks == nil {
			return nil
		}
		changed, r.plan, r.more = false, r.plan[:0], max(len(res.Tasks)-MaxPlan, 0)
		for _, t := range res.Tasks[:min(len(res.Tasks), MaxPlan)] {
			r.plan = append(r.plan, r.task(t))
		}
	case "TaskGet":
		if res.Task == nil || res.Task.ID == "" {
			return nil
		}
		changed = false
		task := r.task(*res.Task)
		switch i := slices.IndexFunc(r.plan, func(t PlanTask) bool { return t.ID == task.ID }); {
		case i >= 0:
			r.plan[i] = task
		case len(r.plan) < MaxPlan:
			r.plan = append(r.plan, task)
		default:
			r.more++
		}
	default:
		return nil
	}
	return []Event{PlanSaid{Tasks: slices.Clone(r.plan), More: r.more, Changed: changed}}
}

// claudeExit is how a failed command's result begins: "Exit code 2".
var claudeExit = regexp.MustCompile(`\AExit code (\d+)`)

// resultText is the text of a tool's result as the model was given it:
// a text, or the texts of a list of blocks.
func resultText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []claudeBlock
	_ = json.Unmarshal(raw, &blocks) // of another form: no text
	var texts []string
	for _, b := range blocks {
		if b.Type == "text" {
			texts = append(texts, b.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// InputDiff is an edit's change as its call's input says it, the lines
// removed and added without where: what Claude Code's own patch would
// say, when it gives none (a subagent's edits).
func InputDiff(tool string, input json.RawMessage) *DiffWriter {
	var in struct {
		OldString string `json:"old_string"`
		NewString string `json:"new_string"`
		Content   string `json:"content"`
		NewSource string `json:"new_source"`
		Edits     []struct {
			OldString string `json:"old_string"`
			NewString string `json:"new_string"`
		} `json:"edits"`
	}
	_ = json.Unmarshal(input, &in) // of another form: no diff
	switch tool {
	case "Write":
		return addedHunk(in.Content)
	case "NotebookEdit":
		return addedHunk(in.NewSource)
	}
	edits := append([]struct {
		OldString string `json:"old_string"`
		NewString string `json:"new_string"`
	}{{in.OldString, in.NewString}}, in.Edits...)
	d := &DiffWriter{}
	for _, e := range edits {
		for _, pair := range []struct{ mark, text string }{{"-", e.OldString}, {"+", e.NewString}} {
			if pair.text == "" {
				continue
			}
			for line := range strings.SplitSeq(strings.TrimSuffix(pair.text, "\n"), "\n") {
				d.Line(pair.mark + line)
			}
		}
	}
	return d
}

// counted counts what a line tells of a message's usage: what it adds to
// what was counted of that message (its lines each tell it again, a later
// one more), never taking a count back; a message with no id is counted
// as each line tells it. It gives the usage as told now.
func (r *claudeTalk) counted(subagent, message, model string, t claudeTokens) Event {
	u := &r.usage
	was, newest := claudeTokens{}, subagent == ""
	if message != "" {
		if u.counted == nil {
			u.counted = map[claudeMessage]claudeTokens{}
		}
		key := claudeMessage{subagent, message}
		counted, seen := u.counted[key]
		if !seen && len(u.counted) >= wire.MaxOpen {
			clear(u.counted) // a message counted before and told again is counted again
		}
		was = counted
		if subagent == "" && !seen {
			u.latest = message
		}
		newest = subagent == "" && message == u.latest
	}
	more := func(sum *int64, now int64, then *int64) {
		if now > *then {
			*sum += now - *then
			*then = now
		}
	}
	more(&u.since.InputTokens, t.Input, &was.Input)
	more(&u.since.OutputTokens, t.Output, &was.Output)
	more(&u.since.CacheReadTokens, t.CacheRead, &was.CacheRead)
	more(&u.since.CacheWriteTokens, t.CacheWrite, &was.CacheWrite)
	if message != "" {
		u.counted[claudeMessage{subagent, message}] = was
	}
	if newest {
		u.context = was.Input + was.CacheRead + was.CacheWrite
		if message == "" {
			u.context = t.Input + t.CacheRead + t.CacheWrite
		}
		if model != "" {
			u.model = model
		}
	}
	return UsageSaid{Usage: u.now()}
}

// resulted takes what a result tells: its turns (this turn's), the
// process's cost so far, and its sums by model since it began, which take
// the place of the messages counted.
func (r *claudeTalk) resulted(d claudeDetail) Event {
	u := &r.usage
	u.results.Turns += d.Turns
	if d.Cost > 0 {
		u.results.CostUSD = d.Cost
	}
	if d.ModelUsage != nil {
		if u.window == nil {
			u.window = map[string]int64{}
		}
		u.results.InputTokens, u.results.OutputTokens, u.results.CacheReadTokens, u.results.CacheWriteTokens = 0, 0, 0, 0
		for model, m := range d.ModelUsage {
			u.results.InputTokens += m.Input
			u.results.OutputTokens += m.Output
			u.results.CacheReadTokens += m.CacheRead
			u.results.CacheWriteTokens += m.CacheWrite
			if m.ContextWindow > 0 {
				u.window[model] = m.ContextWindow
			}
		}
		u.since = wire.Usage{}
		clear(u.counted)
	}
	return UsageSaid{Usage: u.now()}
}

// errorKind is the kind an "error" field names: the string itself, or an
// object's type.
func errorKind(raw json.RawMessage) string {
	var kind string
	if json.Unmarshal(raw, &kind) == nil {
		return kind
	}
	var obj struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Type != "" {
		return obj.Type
	}
	return "unknown"
}

func (r *claudeTalk) End(exit int, stderr []byte) Outcome {
	switch {
	case r.result != nil && r.result.StartupFailure == "resume_target_not_found":
		return Outcome{Kind: OutcomeLostSession, Detail: "the session to resume is not on this computer"}
	case r.limited || r.apiError == "rate_limit" || r.apiError == "billing_error":
		return Outcome{Kind: OutcomeUsageLimit, ResetsAt: r.resetsAt, Detail: "the provider refused the turn: " + r.apiError}
	case r.apiError == "authentication_failed":
		return Outcome{Kind: OutcomeNotSignedIn, Detail: "the provider refused the sign-in"}
	case r.result != nil && r.result.Subtype == "success" && r.result.IsError != nil && !*r.result.IsError && exit == 0:
		return Outcome{Kind: OutcomeOK, Final: r.spec.final(append(r.answers, r.result.Result))}
	}
	text := []string{string(stderr)}
	if r.result != nil && (r.result.IsError == nil || *r.result.IsError) {
		text = append(text, r.result.Result)
		for _, e := range r.result.Errors {
			var s string
			if json.Unmarshal(e, &s) != nil {
				s = string(e)
			}
			text = append(text, s)
		}
	}
	// Masked before classify cuts it: a cut could leave part of the token.
	return claudeWords.classify(r.spec.masked(strings.Join(text, "\n")), r.spec.Now())
}
