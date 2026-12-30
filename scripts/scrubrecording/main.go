// Command scrubrecording makes a recording of an agent program's output fit
// to be a test fixture in this public repository: it reads the program's
// standard output (JSON lines) on standard input and writes a fixture of
// internal/runner/testdata/programs: a header line, then the output with
// everything that could say whose it was replaced by neutral stand-ins of
// the same shape.
//
//	go run ./scripts/scrubrecording -folder DIR -from "Codex 0.177.1 on 2026-12-16" \
//	    -exit 1 [-stderr FILE] [-times FILE] [-says FILE] -out internal/runner/testdata/programs/codex-recorded-stop.jsonl < stop.stdout.jsonl
//
// What it replaces, by what a field holds, never by guessing at its words:
//
//   - every UUID: the session's and thread's ids by an all-same-digit
//     stand-in, one digit for each distinct id in the order they come; the
//     ids every line carries of itself (uuid, *_uuid) by the all-zero one;
//   - every other id (a tool call's, a message's, a request's) by its
//     prefix and a counter, the same id always by the same stand-in; a
//     number of six digits at most (a task's) is kept, given as a number
//     or a text alike;
//   - a task's statuses kept (statusChange), as the program's own words, and
//     what Antigravity says before a command's output and in an error;
//   - every absolute path: the recording's working folder becomes {folder}
//     (the reader test puts a folder of its own there), anything else a
//     path of nowhere;
//   - every text the model wrote or a command printed, and any field not
//     known to be harmless: each letter becomes x, each digit 0, @ x,
//     the rest kept, so its length and its lines stay;
//   - the account's and the machine's: a rate limit's fields but its
//     status (left out), every time as a number (to 0) or as a text
//     (shaped),
//     credential times, plugins and memory paths (left out), the lists of
//     tools, skills, plugins, MCP servers and commands of system/init
//     (emptied), the user's hooks (their lines left out), Codex's settings
//     (left out), the models, modes and commands Antigravity offers (left
//     out);
//   - and last, anywhere: the name of the person running it, this
//     computer's name and the home folder.
//
// What a run used (tokens, cost, turns) is kept as it was: the transcript
// shows it, and a count of tokens says nothing of whose they were. What
// Claude Code keeps of a tool's result (tool_use_result) is kept too, its
// texts shaped like any other.
//
// Standard error is kept as the program wrote it (its words are what a
// lost session is told by), with the same ids, paths and names replaced.
// When -out exists already, the expectations in its header (expect, final,
// items, …) are kept. With -times, the header's ms holds each line's time
// since the start, which fakeagent's paced lines keep to. With -says (what
// scripts/recordrun wrote beside a recording), the header's says holds what
// was said to the program while it worked and after how many lines, its ids
// as in the lines and its texts shaped. It refuses to write a fixture that
// still holds a home folder's path (Windows' too), an e-mail address, what
// looks like a computer's name, a date and time, a UUID that is not a
// stand-in, or a tool name not the programs' own, in its text or in any
// line decoded (internal/fixtureguard, which the test
// TestNoFixtureSaysWhoseItWas uses too).
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/agrigoryan/quadit/internal/fixtureguard"
)

func main() {
	folder := flag.String("folder", "", "the folder the program worked in when it was recorded")
	from := flag.String("from", "", `what made it: "Claude Code 2.1.347 on 2026-12-16"`)
	exit := flag.Int("exit", 0, "the program's exit status")
	stderrFile := flag.String("stderr", "", "the file holding the program's standard error")
	timesFile := flag.String("times", "", "the recording's times: a header row, then a row a line, its first column the ms since the start")
	saysFile := flag.String("says", "", "what was said to it while it worked, as scripts/recordrun wrote it")
	out := flag.String("out", "", "the fixture to write")
	flag.Parse()
	if *folder == "" || *from == "" || *out == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*folder, *from, *exit, *stderrFile, *timesFile, *saysFile, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(folder, from string, exit int, stderrFile, timesFile, saysFile, out string) error {
	s, err := newScrubber(folder)
	if err != nil {
		return err
	}
	var times []int64
	if timesFile != "" {
		if times, err = readTimes(timesFile); err != nil {
			return err
		}
	}
	var says any
	if saysFile != "" {
		// Before the lines: an id said is told again in them.
		if says, err = readSays(s, saysFile); err != nil {
			return err
		}
	}
	var lines []string
	var ms []int64 // each kept line's time
	scan := bufio.NewScanner(os.Stdin)
	scan.Buffer(make([]byte, 0, 64<<10), 64<<20)
	for n := 0; scan.Scan(); n++ {
		line, keep, err := s.line(scan.Bytes())
		if err != nil {
			return err
		}
		if !keep {
			if says != nil {
				return errors.New("a line would be left out: what was said would come after another")
			}
			continue
		}
		lines = append(lines, line)
		if times != nil {
			if n >= len(times) {
				return fmt.Errorf("the times have %d rows, fewer than the lines", len(times))
			}
			ms = append(ms, times[n])
		}
	}
	if err := scan.Err(); err != nil {
		return err
	}
	stderr := ""
	if stderrFile != "" {
		raw, err := os.ReadFile(stderrFile)
		if err != nil {
			return err
		}
		stderr = s.text(strings.TrimSpace(string(raw)))
	}
	head := map[string]any{}
	if old, err := os.ReadFile(out); err == nil {
		first, _, _ := bytes.Cut(old, []byte("\n"))
		_ = json.Unmarshal(first, &head) // an old header not read: written anew
	}
	head["fixture"] = "recorded from " + from + ", scrubbed by scripts/scrubrecording"
	head["exit"] = exit
	head["stderr"] = stderr
	if ms != nil {
		head["ms"] = ms // fakeagent's paced lines
	}
	if says != nil {
		head["says"] = says
	}
	raw, err := json.Marshal(head)
	if err != nil {
		return err
	}
	whole := strings.Join(append([]string{string(raw)}, lines...), "\n") + "\n"
	if bad := Unfit(whole); bad != "" {
		return fmt.Errorf("the fixture would still hold %s; nothing was written", bad)
	}
	return os.WriteFile(out, []byte(whole), 0o644)
}

// readSays reads what was said to the program, scrubbed: each its id, its
// text's shape, and after how many lines it was said.
func readSays(s *scrubber, path string) (any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var says []any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&says); err != nil {
		return nil, fmt.Errorf("what was said cannot be read: %w", err)
	}
	return s.value("says", says), nil
}

// readTimes reads a recording's times: each line's ms since the start, in
// the first column of a row a line, after a header row.
func readTimes(path string) ([]int64, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	rows := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	times := make([]int64, 0, len(rows))
	for _, row := range rows[1:] {
		first, _, _ := strings.Cut(row, "\t")
		ms, err := strconv.ParseInt(first, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("a row of the times without its ms: %w", err)
		}
		times = append(times, ms)
	}
	return times, nil
}

// scrubber replaces what one recording says of whose it was, the same way
// on each of its lines.
type scrubber struct {
	// folders are the working folder as the recording may spell it: on
	// macOS /tmp is /private/tmp.
	folders []string
	// names are the computer's name and the home folder, replaced wherever
	// they are; person is the person's, replaced where it is a word (a
	// short one may be in any: "params").
	names  *strings.Replacer
	person *regexp.Regexp
	ids    map[string]string // what each id became
	uuids  int               // how many session or thread ids were given a stand-in
	other  int               // how many other ids were
}

func newScrubber(folder string) (*scrubber, error) {
	// A folder given with a leading / is taken as it is, on any system: a
	// recording's paths are spelled so on macOS and Linux, and Windows
	// would put its own drive before it.
	if !isAbs(folder) {
		abs, err := filepath.Abs(folder)
		if err != nil {
			return nil, err
		}
		folder = abs
	}
	pairs := []string{}
	person := regexp.MustCompile(`[^\s\S]`) // no name known: nothing is it
	if home, err := os.UserHomeDir(); err == nil {
		pairs = append(pairs, home, "/nowhere/home")
	}
	if u, err := user.Current(); err == nil && len(u.Username) > 2 {
		person = regexp.MustCompile(`\b` + regexp.QuoteMeta(u.Username) + `\b`)
	}
	if host, err := os.Hostname(); err == nil && len(host) > 2 {
		pairs = append(pairs, strings.TrimSuffix(host, ".local"), "computer")
	}
	folders := []string{folder}
	if short, ok := strings.CutPrefix(folder, "/private/"); ok {
		folders = append(folders, "/"+short)
	}
	return &scrubber{folders: folders, names: strings.NewReplacer(pairs...), person: person, ids: map[string]string{}}, nil
}

// line is one line scrubbed, and whether it is kept: a line of the user's
// hooks is not.
func (s *scrubber) line(raw []byte) (string, bool, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", false, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		return "", false, fmt.Errorf("a line that is not a JSON object: %w", err)
	}
	if sub, _ := v["subtype"].(string); v["type"] == "system" && strings.HasPrefix(sub, "hook_") {
		return "", false, nil
	}
	out, err := json.Marshal(s.value("", v))
	if err != nil {
		return "", false, err
	}
	return s.named(string(out)), true, nil
}

// Fields by what they hold.
var (
	// keptWords hold a word of the program's own vocabulary, kept.
	keptWords = set("type", "subtype", "role", "status", "phase", "kind", "name", "stop_reason", "startup_failure_reason",
		"permissionMode", "apiKeySource", "claude_code_version", "output_style", "model", "trigger", "subagent_type",
		"task_type", "last_tool_name", "tool_name", "tool", "server", "compact_result", "fast_mode_state", "view_mode",
		"method", "codexErrorInfo", "sessionUpdate", "stopReason")
	// taskStatuses are the statuses of Claude Code's task tools.
	taskStatuses = set("pending", "in_progress", "completed", "deleted")
	// digitsOnly is an id that is a number.
	digitsOnly = regexp.MustCompile(`\A[0-9]+\z`)
	// paths hold a file's path.
	paths = set("cwd", "original_cwd", "file_path", "notebook_path", "path", "Path", "output_file", "outputFile", "filePath", "persistedOutputPath")
	// ids hold an id; the uuid fields the id of the line itself.
	ids = set("id", "session_id", "thread_id", "tool_use_id", "parent_tool_use_id", "task_id", "agent_id", "message_id",
		"request_id", "run_id", "hook_id", "threadId", "turnId", "itemId", "clientId", "clientTurnId", "rootTurnId",
		"agentThreadId", "senderThreadId", "receiverThreadIds", "sessionId", "processId", "sender_thread_id", "receiver_thread_ids", "agentId", "api_message_id", "taskId",
		"messageId", "toolCallId")
	// leftOut hold the account's or the computer's, and nothing a reader needs.
	leftOut = set("plugins", "memory_paths", "messaging_socket_path", "credential_expires_at",
		"additional_directories", "usageScopes", "config", "layers", "origins", "instructionSources", "userAgent", "codexHome",
		"serverName", "installationId", "models", "modes", "availableCommands", "agentCapabilities", "agentInfo", "authMethods")
	// emptied are the lists of what is installed or connected.
	emptied = set("tools", "skills", "slash_commands", "agents", "terminal_slash_commands", "mcp_servers")
)

func set(keys ...string) map[string]bool {
	m := map[string]bool{}
	for _, k := range keys {
		m[k] = true
	}
	return m
}

// value is v, the value of field key, scrubbed.
func (s *scrubber) value(key string, v any) any {
	switch {
	case leftOut[key]:
		return nil
	case emptied[key]:
		return []any{}
	case timeKey.MatchString(key):
		if _, ok := v.(json.Number); ok {
			return 0
		}
	case key == "statusChange":
		// A task's statuses, words of the program's own.
		m, _ := v.(map[string]any)
		out := map[string]any{}
		for k, child := range m {
			if word, ok := child.(string); ok && taskStatuses[word] {
				out[k] = word
			} else {
				out[k] = s.value(k, child)
			}
		}
		return out
	case key == "error":
		// Of Codex's: the program's own words, which it is told by.
		if m, ok := v.(map[string]any); ok {
			out := map[string]any{"message": m["message"], "codexErrorInfo": m["codexErrorInfo"]}
			if words, ok := m["message"].(string); ok {
				out["message"] = s.text(words)
			}
			return out
		}
	case key == "configOptions":
		// Antigravity's settings: which one, and what it is; the choices
		// there are, are the account's.
		options, _ := v.([]any)
		out := make([]any, 0, len(options))
		for _, o := range options {
			m, _ := o.(map[string]any)
			out = append(out, map[string]any{"id": m["id"], "currentValue": m["currentValue"]})
		}
		return out
	case key == "rateLimits":
		return map[string]any{}
	case key == "diff":
		// Each hunk's own line kept: it says which lines, nothing of them.
		if diff, ok := v.(string); ok {
			lines := strings.Split(diff, "\n")
			for i, line := range lines {
				if !strings.HasPrefix(line, "@@ ") {
					lines[i] = shape(line)
				}
			}
			return strings.Join(lines, "\n")
		}
	case key == "rate_limit_info":
		// Only whether the turn was refused; the plan's use and its
		// windows are the account's.
		m, _ := v.(map[string]any)
		if status, ok := m["status"].(string); ok {
			return map[string]any{"status": status}
		}
		return map[string]any{}
	}
	switch v := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, child := range v {
			if scrubbed := s.value(k, child); scrubbed != nil || child == nil {
				name := k
				if len(k) > 16 && idKey.MatchString(k) {
					name = s.id(k) // a map by id (a tool call's inputs, by the call's id)
				}
				out[name] = scrubbed
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, child := range v {
			out[i] = s.value(key, child)
		}
		return out
	case string:
		return s.str(key, v)
	case json.Number:
		if ids[key] && digitsOnly.MatchString(v.String()) {
			return json.Number(s.id(v.String())) // as the same id given as a text
		}
	}
	return v // numbers, booleans and null
}

// timeKey is a field's name that holds a time: start_time, endTime,
// created_at, resetsAt, timestamp.
var timeKey = regexp.MustCompile(`(?i)time$|_at$|[a-z]At(Ms)?$|^timestamp|^time_|_wall_ms$`)

// idKey is a field's name that is an id: a UUID, or a prefix and a long
// run of letters and digits with a digit in it (toolu_01…), which a word
// of a field's name ("input_transformations") has not.
var idKey = regexp.MustCompile(`^(?i:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|[a-z]+_[a-z0-9]*[0-9][a-z0-9]*)$`)

var uuidForm = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)

// str is a string field scrubbed by what its field holds.
func (s *scrubber) str(key, v string) string {
	switch {
	case v == "":
		return v
	case key == "uuid" || strings.HasSuffix(key, "_uuid") || strings.HasSuffix(key, "_uuids") || key == "uuids":
		if made, ok := s.ids[v]; ok {
			return made // of a message said to it, which it says again
		}
		return "00000000-0000-0000-0000-000000000000"
	case ids[key]:
		return s.id(v)
	case paths[key]:
		return s.path(v)
	case keptWords[key]:
		return s.text(v)
	case key == "text" && strings.HasPrefix(v, agyWarning):
		return s.text(v) // an error of Antigravity's own, which it is told by
	case key == "oldText" || key == "newText":
		return shaped(v, true)
	}
	said := agyExited.FindString(v)
	return said + shape(v[len(said):])
}

// agyWarning is how Antigravity begins an error of its own among the
// model's words, agyExited what it writes before a command's output.
const agyWarning = "\n⚠ "

var agyExited = regexp.MustCompile(`\A(?:Duration: [^\n]*\n)?Command exited with code -?\d+\.\n\n(?:Command output:\n|No output from the command\.\z)?`)

// id is the stand-in of an id: a UUID's all-same-digit one; a number's,
// given as a number or a text, itself when it has six digits at most (a
// counter, as a task's), else digits as many; any other's its prefix and
// a counter, as long as it was.
func (s *scrubber) id(v string) string {
	if made, ok := s.ids[v]; ok {
		return made
	}
	var made string
	switch {
	case digitsOnly.MatchString(v) && len(v) <= 6:
		made = v // a counter (a task's number) says nothing of whose it was
	case digitsOnly.MatchString(v):
		s.other++
		count := fmt.Sprintf("%d", s.other)
		made = "9" + strings.Repeat("0", max(len(v)-1-len(count), 0)) + count
	case uuidForm.MatchString(v) && len(v) == 36:
		const digits = "123456789abcdef"
		d := digits[min(s.uuids, len(digits)-1)]
		s.uuids++
		made = strings.Repeat(string(d), 8) + "-" + strings.Repeat(string(d), 4) + "-" + strings.Repeat(string(d), 4) + "-" +
			strings.Repeat(string(d), 4) + "-" + strings.Repeat(string(d), 12)
	default:
		s.other++
		prefix, _, found := strings.Cut(v, "_")
		if !found || len(prefix) > 12 {
			prefix = "id"
		}
		count := fmt.Sprintf("%d", s.other)
		made = prefix + "_" + strings.Repeat("0", max(len(v)-len(prefix)-1-len(count), 0)) + count
	}
	s.ids[v] = made
	return made
}

// path is a path scrubbed: one in the working folder from {folder}, its
// name inside it kept; any other absolute path one of nowhere.
func (s *scrubber) path(v string) string {
	for _, folder := range s.folders {
		if rest, ok := strings.CutPrefix(v, folder); ok && (rest == "" || rest[0] == '/' || rest[0] == filepath.Separator) {
			return "{folder}" + s.text(rest)
		}
	}
	if !isAbs(v) {
		return s.text(v)
	}
	return "/nowhere/" + shape(filepath.Base(v))
}

// isAbs reports whether a path is absolute as macOS and Linux spell it,
// or as the system running this does.
func isAbs(p string) bool { return strings.HasPrefix(p, "/") || filepath.IsAbs(p) }

// text is a text of the program's own, kept, with its ids, the working
// folder and the names replaced.
func (s *scrubber) text(v string) string {
	for _, folder := range s.folders {
		v = strings.ReplaceAll(v, folder, "{folder}")
	}
	v = uuidForm.ReplaceAllStringFunc(v, s.id)
	return s.named(v)
}

// named is v with the names replaced.
func (s *scrubber) named(v string) string {
	return s.person.ReplaceAllString(s.names.Replace(v), "person")
}

// shape is a text with its words taken out: each letter x, each digit 0,
// @ x, everything else (spaces, line breaks, punctuation) as it was.
func shape(v string) string { return shaped(v, false) }

// shaped is shape; with cases, a capital letter becomes X, so that of a
// file's text before and after a change something still differs.
func shaped(v string, cases bool) string {
	return strings.Map(func(r rune) rune {
		switch {
		case cases && unicode.IsUpper(r):
			return 'X'
		case unicode.IsLetter(r) || r == '@':
			return 'x'
		case unicode.IsDigit(r):
			return '0'
		}
		return r
	}, v)
}

// Unfit says what in text, and in each of its lines decoded, says whose
// it was or when (internal/fixtureguard); "" for nothing.
func Unfit(text string) string {
	if bad := fixtureguard.Unfit(text); bad != "" {
		return bad
	}
	for line := range strings.SplitSeq(strings.TrimSpace(text), "\n") {
		var v any
		if json.Unmarshal([]byte(line), &v) == nil {
			if bad := fixtureguard.UnfitValue(v); bad != "" {
				return bad
			}
		}
	}
	return ""
}
