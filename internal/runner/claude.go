// Claude Code as a program the runner starts.
//
// What the reader takes as evidence, and nothing else:
//
//   - accepted: the first assistant line of the agent's own (no
//     parent_tool_use_id) that carries a message with content and no
//     "error": the
//     model answered the turn. A subagent's lines, a system line, a result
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

package runner

import (
	"bytes"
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
	args := []string{"-p", "--output-format", "stream-json", "--verbose"}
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
	words    agentWords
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
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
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

// claudeLine is one line of the output, with the fields the reader uses.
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
	switch l.Type {
	case "system":
		if l.Subagent == "" && l.Subtype == "init" && l.SessionID != "" && !r.session {
			r.session = true
			return []programEvent{{Kind: evSession, Session: l.SessionID}}
		}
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
			events = append(events, programEvent{Kind: evAccepted})
		}
		for _, block := range l.Message.Content {
			switch block.Type {
			case "text":
				// A subagent's words are its answer to the agent, which
				// the agent's own words tell of: not steps.
				if l.Subagent == "" {
					events = append(events, r.words.said(r.spec.masked(block.Text))...)
				}
			case "tool_use":
				events = append(events, r.words.acted()...)
				events = append(events, programEvent{Kind: evTool}, programEvent{Kind: evStep, Step: r.step(block.Name, block.Input)})
			}
		}
		return events
	case "user":
		// A tool's result: the tool ran, whether or not its call was read.
		if l.Message != nil && slices.ContainsFunc(l.Message.Content, func(b claudeBlock) bool { return b.Type == "tool_result" }) {
			return []programEvent{{Kind: evTool}}
		}
	case "rate_limit_event":
		if l.Subagent == "" && l.RateLimit != nil && l.RateLimit.Status == "rejected" {
			r.limited = true
			if l.RateLimit.ResetsAt > 0 {
				r.resetsAt = time.Unix(int64(l.RateLimit.ResetsAt), 0)
			}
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
			events = append(events, programEvent{Kind: evStep, Step: Step{Tool: "Refused", Text: stepText(r.spec.masked(denial.ToolName))}})
		}
		return events
	}
	return nil
}

// step is a tool call as a step: Bash with the program's own description
// of the command, a file tool with its path in the folder, any other tool
// by its name.
func (r *claudeReader) step(tool string, input json.RawMessage) Step {
	var in struct {
		Description  string `json:"description"`
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
	}
	_ = json.Unmarshal(input, &in) // an input of another form: the name alone
	s := Step{Tool: stepText(r.spec.masked(tool))}
	switch tool {
	case "Bash", "Agent", "Task":
		s.Text = stepText(r.spec.masked(in.Description))
	case "Edit", "Write", "Read", "MultiEdit", "NotebookEdit":
		path := in.FilePath
		if tool == "NotebookEdit" && path == "" {
			path = in.NotebookPath
		}
		if rel, ok := relativeIn(r.spec.Folder, path); ok {
			s.Text = stepText(r.spec.masked(rel))
		}
	}
	return s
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
