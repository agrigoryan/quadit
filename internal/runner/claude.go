// Claude Code as a program the runner starts.
//
// What the reader takes as evidence, and nothing else:
//
//   - accepted: the first assistant line of the agent's own (no
//     parent_tool_use_id) that carries a message with content and no
//     "error", or the first letters of a text of the agent's own as it is
//     said (a stream_event's text_delta): the model answered the turn. A subagent's lines, a system line, a result
//     alone (a compaction's or a local command's, with no turn) are not.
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
//   - where a session is kept: <config>/projects/<claudeProjectName of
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

package runner

import (
	"bytes"
	"cmp"
	"encoding/json"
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
)

type claudeCode struct{}

func (claudeCode) Name() string  { return "claude" }
func (claudeCode) Title() string { return "Claude Code" }

func (claudeCode) Command(spec runSpec) []string {
	args := []string{"-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages"}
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
	return append(args, "--permission-mode", "bypassPermissions", "--disallowedTools", "AskUserQuestion")
}

// Env turns the task tools on (TaskCreate, TaskUpdate, …): the plan.
func (claudeCode) Env() []string { return []string{"CLAUDE_CODE_ENABLE_TODO_TOOLS=1"} }

func (claudeCode) Reader(spec runSpec) streamReader { return &claudeReader{spec: spec} }

func (claudeCode) SignedIn() []string { return []string{"auth", "status"} }

func (claudeCode) ReadSignedIn(exit int, _ []byte) (bool, error) {
	switch exit {
	case 0:
		return true, nil
	case 1:
		return false, nil
	}
	return false, fmt.Errorf("%s could not check its sign-in", claudeCode{}.Title())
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
func (claudeCode) SignInKind(output []byte) string {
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
func (claudeCode) KeyInEnv(env []string) (string, bool) {
	switch {
	case envSet(env, "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL"):
		return SignInUnknown, true
	case envSet(env, "ANTHROPIC_API_KEY"):
		return SignInAPIKey, true
	}
	return "", false
}

// claudeHome is where Claude Code keeps its settings and sessions.
func claudeHome(home string) string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(home, ".claude")
}

// claudeProjectName is the name Claude Code gives the folder it keeps a
// project's sessions in, from the project folder's path: every UTF-16 unit
// that is not an ASCII letter or digit made "-" (C:\Users\ann\game is
// C--Users-ann-game), and a name longer than 200 cut there, followed by
// "-" and a hash of the whole path in base 36 (a Java string hash, made
// positive). As the Agent SDK's published code does it (0.3.332).
func claudeProjectName(folder string) string {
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

func (claudeCode) SessionFile(home, session, folder string) (string, bool) {
	path := filepath.Join(claudeHome(home), "projects", claudeProjectName(folder), session+".jsonl")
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

// claudeReader reads Claude Code's stream-json output.
type claudeReader struct {
	spec     runSpec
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
	// plan is the agent's to-do list as its task tools made it.
	plan []claudeTask
}

// claudeStream is a message being said: its id, and the text block whose
// words come (its index; -1 none).
type claudeStream struct {
	message string
	text    int
}

// key names the text block being said, as its whole names it again.
func (s claudeStream) key() string { return toolKey(s.message + "#" + strconv.Itoa(s.text)) }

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

// claudeTask is an entry of the to-do list: its id, its subject and its
// status, as the task tools tell them.
type claudeTask struct{ id, subject, status string }

// maxSubject is the most of a task's subject kept: a plan's line shows
// less.
const maxSubject = 4 * maxTitle

// claudeCall is a tool call begun: what kind of work it is, and, of an
// edit, its input (its diff, when Claude Code gives none of its own).
type claudeCall struct {
	name     string
	class    toolClass
	subagent bool
	// background is a subagent put in the background: its call's result
	// comes at once, and its end with its task's notification.
	background bool
	// inputDiff is an edit's change as its input says it, made when it
	// began: the input itself is not held.
	inputDiff *diffWriter
	// task is a task tool's call: an item only when it fails.
	task *claudeTaskCall
}

// claudeTaskCall is a task tool's call: its input, and its item if it
// fails.
type claudeTaskCall struct {
	parent  string
	call    toolCall
	id      string  // the entry it changes (taskId)
	subject *string // the subject it gives, if it gives one
	status  string
}

// claudeUsage is what Claude Code told of its use so far: the sums of the
// last result (its modelUsage, the process's own sums since it began),
// and the messages told since.
type claudeUsage struct {
	model   string // the agent's: of its last message, else of its init
	results Usage  // the sums at the last result
	since   Usage  // the messages' since then
	// lastMessage is the id of the last message counted, by the subagent
	// it is of ("" the agent's): each of a message's blocks is a line of
	// its own, carrying the message's usage again.
	lastMessage map[string]string
	lastTokens  map[string]claudeTokens // the last message's usage as counted, by subagent
	window      map[string]int64        // each model's context window, as a result says it
	context     int64                   // the tokens of the agent's last message
}

// now is the usage as told so far.
func (u *claudeUsage) now() Usage {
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
	Model      string `json:"model"`                // system/init's
	ThinkingMS int64  `json:"thinking_duration_ms"` // an assistant line's, of its thinking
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

func (r *claudeReader) Lost() { r.result = nil }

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

func (r *claudeReader) Line(line []byte) []programEvent {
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
		if len(l.Error) > 0 && string(l.Error) != "null" {
			if l.Subagent == "" { // a subagent's error is its own, which the agent goes on from
				r.apiError = errorKind(l.Error)
			}
			return nil
		}
		if l.Message == nil || !slices.ContainsFunc(l.Message.Content, saysSomething) {
			return nil // nothing said (no content, "", null, empty blocks): not an answer
		}
		var events []programEvent
		if !r.accepted && l.Subagent == "" {
			r.accepted = true
			events = append(events, turnTaken{})
		}
		for _, block := range l.Message.Content {
			switch block.Type {
			case "text":
				// The whole of the text being said, which it ends.
				id := ""
				if s := r.streaming[l.Subagent]; s.text >= 0 && s.message != "" && d.Message != nil && s.message == d.Message.ID {
					id = s.key()
					s.text = -1
					r.streaming[l.Subagent] = s
				}
				events = append(events, textSaid{ID: id, Parent: l.Subagent, Text: block.Text})
			case "thinking", "redacted_thinking":
				events = append(events, thought{Parent: l.Subagent, MS: max(d.ThinkingMS, 0)})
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
		// A tool's result: the tool ran, whether or not its call was read.
		if l.Message == nil {
			return nil
		}
		var events []programEvent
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
			return []programEvent{limitNear{ResetsAt: resets}}
		}
	case "result":
		if l.Subagent != "" {
			return nil
		}
		// The last result decides: one that cannot be read takes back what
		// an earlier one said.
		var res claudeResult
		r.result = nil
		if json.Unmarshal(line, &res) == nil {
			r.result = &res
		}
		var events []programEvent
		for _, denial := range l.PermissionDenials {
			events = append(events, noticed{Text: "Not allowed: " + denial.ToolName})
		}
		if d.ModelUsage != nil || d.Turns > 0 || d.Cost > 0 {
			events = append(events, r.resulted(d))
		}
		return events
	}
	return nil
}

// streamed reads a stream_event: a text's words as they are said, a
// message's usage at its start and at its end. Its other events (a tool's
// input, thinking, a signature) make nothing: their blocks' whole lines
// do.
func (r *claudeReader) streamed(parent string, d claudeDetail) []programEvent {
	e := d.Event
	if e == nil {
		return nil
	}
	s, ok := r.streaming[parent]
	switch e.Type {
	case "message_start":
		if e.Message == nil {
			return nil
		}
		if len(r.streaming) >= maxOpen {
			clear(r.streaming)
		}
		s = claudeStream{message: cmp.Or(d.APIMessage, e.Message.ID), text: -1}
		r.streaming[parent] = s
		if e.Message.Usage != nil {
			return []programEvent{r.counted(parent, s.message, e.Message.Model, *e.Message.Usage)}
		}
	case "content_block_start":
		if ok {
			s.text = -1
			if e.ContentBlock != nil && e.ContentBlock.Type == "text" {
				s.text = e.Index
			}
			r.streaming[parent] = s
		}
	case "content_block_delta":
		if !ok || s.text < 0 || s.text != e.Index || e.Delta == nil || e.Delta.Type != "text_delta" || e.Delta.Text == "" {
			return nil
		}
		var events []programEvent
		if !r.accepted && parent == "" && strings.TrimSpace(e.Delta.Text) != "" {
			r.accepted = true
			events = append(events, turnTaken{})
		}
		return append(events, textGrew{ID: s.key(), Parent: parent, Text: e.Delta.Text})
	case "message_delta":
		if ok && e.Usage != nil {
			return r.recounted(parent, s.message, *e.Usage)
		}
	}
	return nil
}

// system reads a system line: the session, the model, a compaction, a
// subagent's task.
func (r *claudeReader) system(l claudeLine, d claudeDetail) []programEvent {
	if l.Subagent != "" {
		return nil
	}
	var events []programEvent
	switch l.Subtype {
	case "init":
		if l.SessionID != "" && !r.session {
			r.session = true
			events = append(events, sessionSaid{Session: l.SessionID})
		}
		if d.Model != "" && r.usage.model == "" {
			r.usage.model = d.Model
			events = append(events, usageSaid{Usage: r.usage.now()})
		}
	case "compact_boundary":
		var c compacted
		if d.Compact != nil {
			c = compacted{Before: d.Compact.Pre, After: d.Compact.Post}
		}
		events = append(events, c)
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
			events = append(events, subagentEnded{ID: id, Failed: d.Status != "completed", Result: d.Summary})
		}
	}
	return events
}

// call is a tool's call begun: a subagent (Agent, Task) or a tool, as the
// kind of work each of Claude Code's tools does; nil for a task tool's.
func (r *claudeReader) call(parent string, block claudeBlock) programEvent {
	var in struct {
		Command      string `json:"command"`
		Description  string `json:"description"`
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
		Pattern      string `json:"pattern"`
		Query        string `json:"query"`
	}
	_ = json.Unmarshal(block.Input, &in) // an input of another form: the tool's name alone
	c := toolCall{Tool: block.Name}
	id := toolKey(block.ID)
	switch block.Name {
	case "Agent", "Task":
		r.keep(id, claudeCall{name: block.Name, subagent: true})
		return subagentBegun{ID: id, Parent: parent, Tool: block.Name, Task: in.Description, Timed: true}
	case "TaskCreate", "TaskUpdate", "TaskGet", "TaskList":
		// The plan: an item only if it fails, made at its end.
		var task struct {
			TaskID  claudeID `json:"taskId"`
			Subject *string  `json:"subject"`
			Status  string   `json:"status"`
		}
		_ = json.Unmarshal(block.Input, &task) // of another form: changes nothing
		c.Input = firstWords(block.Input)
		r.keep(id, claudeCall{name: block.Name, task: &claudeTaskCall{parent: parent, call: c, id: string(task.TaskID), subject: task.Subject, status: task.Status}})
		return nil
	case "Bash":
		c.Class, c.Command = toolCommand, in.Command
	case "Edit", "MultiEdit", "Write":
		c.Class, c.Path = toolEdit, in.FilePath
	case "NotebookEdit":
		c.Class, c.Path = toolEdit, in.NotebookPath
	case "Read":
		c.Class, c.Path = toolRead, in.FilePath
	case "Grep", "Glob":
		c.Class, c.Pattern = toolSearch, in.Pattern
	case "ToolSearch", "WebSearch":
		c.Class, c.Pattern = toolSearch, in.Query
	default:
		c.Input = firstWords(block.Input)
	}
	call := claudeCall{name: block.Name, class: c.Class}
	if c.Class == toolEdit {
		call.inputDiff = inputDiff(block.Name, block.Input)
	}
	r.keep(id, call)
	return toolBegun{ID: id, Parent: parent, Call: c, Timed: true}
}

// keep keeps a call begun, by its id, until it ends.
func (r *claudeReader) keep(id string, call claudeCall) {
	if id == "" {
		return
	}
	if len(r.calls) >= maxOpen {
		clear(r.calls) // their ends are read as of no call known
	}
	r.calls[id] = call
}

// ended is a tool's result: the end of its call, or of a subagent's in
// the foreground; a subagent in the background goes on (its notification
// ends it). A result of a call not known still says a tool ran.
func (r *claudeReader) ended(block claudeBlock, kept json.RawMessage) []programEvent {
	id := toolKey(block.ToolUseID)
	call := r.calls[id]
	if call.background {
		return nil
	}
	delete(r.calls, id)
	text := resultText(block.Content)
	if call.task != nil {
		if block.IsError {
			return []programEvent{toolBegun{ID: id, Parent: call.task.parent, Call: call.task.call}, toolEnded{ID: id, Result: toolResult{Failed: true, Output: text}}}
		}
		return r.planned(call.name, *call.task, kept)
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
		return []programEvent{subagentEnded{ID: id, Failed: block.IsError, Result: text}}
	}
	res := toolResult{Failed: block.IsError, Output: text}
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
	case toolCommand:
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
	case toolEdit:
		diff := &diffWriter{}
		for _, h := range structured.Patch {
			diff.line(fmt.Sprintf("@@ -%d,%d +%d,%d @@", h.OldStart, h.OldLines, h.NewStart, h.NewLines))
			for _, line := range h.Lines {
				diff.line(line)
			}
		}
		if diff.empty() && structured.Type == "create" {
			diff = addedHunk(structured.Content)
		}
		if diff.empty() && !block.IsError && call.inputDiff != nil {
			diff = call.inputDiff
		}
		diff.told(&res)
	case toolSearch:
		res.Found = max(structured.NumFiles, len(structured.Filenames), len(structured.Matches))
	}
	return []programEvent{toolEnded{ID: id, Result: res}}
}

// planned is the plan as a task tool's call that succeeded changed it:
// TaskCreate adds an entry, pending; TaskUpdate changes one's status or
// subject, or deletes it. TaskGet and TaskList change nothing.
func (r *claudeReader) planned(tool string, call claudeTaskCall, kept json.RawMessage) []programEvent {
	var res struct {
		Task *struct {
			ID      claudeID `json:"id"`
			Subject string   `json:"subject"`
		} `json:"task"`
		Success      *bool `json:"success"`
		StatusChange *struct {
			To string `json:"to"`
		} `json:"statusChange"`
	}
	_ = json.Unmarshal(kept, &res) // of another form: what the input says
	switch tool {
	case "TaskCreate":
		task := claudeTask{status: planPending}
		if call.subject != nil {
			task.subject = *call.subject
		}
		if res.Task != nil {
			task.id, task.subject = string(res.Task.ID), cmp.Or(res.Task.Subject, task.subject)
		}
		task.subject = cutText(task.subject, maxSubject)
		r.plan = append(r.plan, task)
	case "TaskUpdate":
		i := slices.IndexFunc(r.plan, func(t claudeTask) bool { return t.id != "" && t.id == call.id })
		if i < 0 || (res.Success != nil && !*res.Success) {
			return nil
		}
		status := call.status
		if res.StatusChange != nil {
			status = cmp.Or(status, res.StatusChange.To)
		}
		if status == "deleted" {
			r.plan = slices.Delete(r.plan, i, i+1)
			break
		}
		if status != "" {
			r.plan[i].status = status
		}
		if call.subject != nil && *call.subject != "" {
			r.plan[i].subject = cutText(*call.subject, maxSubject)
		}
	default:
		return nil
	}
	entries := make([]planEntry, len(r.plan))
	for i, t := range r.plan {
		entries[i] = planEntry{Subject: t.subject, Status: t.status}
	}
	return []programEvent{planSaid{Entries: entries}}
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

// inputDiff is an edit's change as its call's input says it, the lines
// removed and added without where: what Claude Code's own patch would
// say, when it gives none (a subagent's edits).
func inputDiff(tool string, input json.RawMessage) *diffWriter {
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
	d := &diffWriter{}
	for _, e := range edits {
		for _, pair := range []struct{ mark, text string }{{"-", e.OldString}, {"+", e.NewString}} {
			if pair.text == "" {
				continue
			}
			for line := range strings.SplitSeq(strings.TrimSuffix(pair.text, "\n"), "\n") {
				d.line(pair.mark + line)
			}
		}
	}
	return d
}

// addedHunk is a new file's text as a diff's hunk: every line added.
func addedHunk(text string) *diffWriter {
	d := &diffWriter{}
	if text == "" {
		return d
	}
	text = strings.TrimSuffix(text, "\n")
	d.line(fmt.Sprintf("@@ -0,0 +1,%d @@", strings.Count(text, "\n")+1))
	for line := range strings.SplitSeq(text, "\n") {
		d.line("+" + line)
	}
	return d
}

// diffWriter makes an edit's diff line by line, counting the lines it
// adds and removes, and keeping at most twice what an item carries of it
// (the rest counted, not kept): the transcript masks it, then cuts it.
type diffWriter struct {
	b              strings.Builder
	added, removed int
	cut            bool
}

func (d *diffWriter) line(s string) {
	switch {
	case strings.HasPrefix(s, "+"):
		d.added++
	case strings.HasPrefix(s, "-"):
		d.removed++
	}
	if d.cut || d.b.Len()+len(s)+1 > 2*maxDiffBody {
		d.cut = true
		return
	}
	if d.b.Len() > 0 {
		d.b.WriteByte('\n')
	}
	d.b.WriteString(s)
}

func (d *diffWriter) empty() bool { return d.b.Len() == 0 && !d.cut }

// told puts the diff in a tool's result.
func (d *diffWriter) told(res *toolResult) {
	res.Diff, res.Added, res.Removed, res.DiffCut = d.b.String(), d.added, d.removed, d.cut
}

// counted counts a message's usage once (its blocks each carry it again),
// and gives the usage as told now.
func (r *claudeReader) counted(subagent, message, model string, t claudeTokens) programEvent {
	u := &r.usage
	if u.lastMessage == nil {
		u.lastMessage = map[string]string{}
	}
	if message == "" || u.lastMessage[subagent] != message {
		if len(u.lastMessage) >= maxOpen {
			clear(u.lastMessage)
			clear(u.lastTokens)
		}
		if u.lastTokens == nil {
			u.lastTokens = map[string]claudeTokens{}
		}
		u.lastMessage[subagent], u.lastTokens[subagent] = message, t
		u.since.InputTokens += t.Input
		u.since.OutputTokens += t.Output
		u.since.CacheReadTokens += t.CacheRead
		u.since.CacheWriteTokens += t.CacheWrite
	}
	if subagent == "" {
		u.context = t.Input + t.CacheRead + t.CacheWrite
		if model != "" {
			u.model = model
		}
	}
	return usageSaid{Usage: u.now()}
}

// recounted takes a message's usage as its end tells it (message_delta):
// what it adds to what was counted of it, a count never taken back. A
// message not the last counted (a result took its place) adds nothing.
func (r *claudeReader) recounted(subagent, message string, t claudeTokens) []programEvent {
	u := &r.usage
	if message == "" || u.lastMessage[subagent] != message {
		return nil
	}
	was := u.lastTokens[subagent]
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
	u.lastTokens[subagent] = was
	if subagent == "" {
		u.context = was.Input + was.CacheRead + was.CacheWrite
	}
	return []programEvent{usageSaid{Usage: u.now()}}
}

// resulted takes what a result tells: its turns (this turn's), the
// process's cost so far, and its sums by model since it began, which take
// the place of the messages counted.
func (r *claudeReader) resulted(d claudeDetail) programEvent {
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
		u.since = Usage{}
		clear(u.lastMessage)
		clear(u.lastTokens)
	}
	return usageSaid{Usage: u.now()}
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

func (r *claudeReader) End(exit int, stderr []byte) outcome {
	switch {
	case r.result != nil && r.result.StartupFailure == "resume_target_not_found":
		return outcome{Kind: outcomeLostSession, Detail: "the session to resume is not on this computer"}
	case r.limited || r.apiError == "rate_limit" || r.apiError == "billing_error":
		return outcome{Kind: outcomeUsageLimit, ResetsAt: r.resetsAt, Detail: "the provider refused the turn: " + r.apiError}
	case r.apiError == "authentication_failed":
		return outcome{Kind: outcomeNotSignedIn, Detail: "the provider refused the sign-in"}
	case r.result != nil && r.result.Subtype == "success" && r.result.IsError != nil && !*r.result.IsError && exit == 0:
		return outcome{Kind: outcomeOK, Final: cutText(r.spec.masked(r.result.Result), maxFinal)}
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
