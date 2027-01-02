// Google's Antigravity as a program the runner starts: `agy acp`, the
// Agent Client Protocol (JSON-RPC, protocol version 1) it speaks with the
// editors that show it, one process a run over standard input and output.
//
// What the talk is, in order: initialize; the key of an API-key account,
// when it has one; session/new, or session/resume of the session; its
// model and its thinking level, when the agent has them; then
// session/prompt. A prompt sent while another goes on steers it (the
// protocol's word): the first is answered at once, and the model's call
// that goes on is finished, its words said and its tools run, before the
// next one reads the new prompt. The input is closed once every
// prompt was answered: the program then exits 0. A prompt is not answered
// while a command the agent left in the background still runs.
//
// What the reader takes as evidence, and nothing else:
//
//   - accepted: the first thing the model makes after the prompt: a
//     thought, words, a tool's call.
//   - a message taken: once the prompt before it was answered, a call of
//     the model's that began after: words or a thought once a call ended
//     (the usage it used is told), or a tool the model waited for, since
//     that answer; a second call's end; or the end of the last prompt.
//   - done: the program exited 0, every prompt was answered, and the last
//     as an end_turn that no error of the program's own came before.
//   - final answer: of a prompt, the last words, said whole, that no tool's
//     call followed. A prompt that came once one was over adds its answer
//     to those before.
//   - failed: anything else, told apart by the words of standard error, of
//     a request refused and of the errors the program says. Those come as
//     words of the agent's, on a line of their own that begins with a
//     warning sign (agyWarning); the prompt is then answered as if it had
//     ended well.
//
// For the transcript: words as they are said; a thought by its time, its
// words never read; a tool's call from its begin to its end, a command
// with its output and exit status, a file change with its diff; the
// agent's list of steps; its use of tokens, summed over the run's prompts.
// What a subagent does is not told, nor when it ends: it is a tool's call.
//
// In the clean setup nothing of the person's own reaches a run: the program
// works in a folder of Quadit's own (--gemini-dir), so ~/.gemini with its
// settings, rules, skills, memories, plugins and connected tools is never
// read. The person's sign-in is not kept there but in the system's keychain,
// so it serves. In the personal setup it works in ~/.gemini. Its own
// scheduler, its questions to a person, its swarms and its workflows are
// refused in both by a hook of Quadit's (agyFiles), which the personal setup
// reads in a further folder, so that nothing is written in the person's:
// when an agent works is Quadit's to say.
//
// Verified against real output of Antigravity 1.6.5 (2026-12-29, scrubbed
// in testdata/programs/agy-recorded-*.jsonl): a run with its list, commands
// and file changes; a message during a command; a resume; a session that
// does not exist; a model refused; a subagent, a web search and an edit
// refused; a command left in the background; a key refused; signed out.
//
// UNVERIFIED, and read so that being wrong fails safe (a line or field not
// known is passed over; an error not recognized is a plain failure, which
// is retried only before any work):
//   - a real usage limit: its words are from the program's own texts;
//   - the sign-in where the system has no keychain: the program then keeps
//     it in a file, which a folder of Quadit's own may not see;
//   - the hook on Windows (it fails open: the tools would then answer).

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
	"unicode/utf8"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// Antigravity is Google Antigravity, the program agy.
type Antigravity struct{}

// Name is the program's name (Program).
func (Antigravity) Name() string { return core.ProgramAntigravity }

// Title is the program's name as a person reads it.
func (Antigravity) Title() string { return "Antigravity" }

// Command is the protocol's server, in the folder it keeps its things in.
// It asks nobody's leave: nobody is there to give it, and what a run may
// reach is Quadit's to say.
func (Antigravity) Command(spec RunSpec) []string {
	args := []string{"acp", "--process-per-session", "--dangerously-skip-permissions"}
	if spec.Setup == core.SetupPersonal {
		args = append(args, "--add-dir", filepath.Join(spec.Keeps, agyGuard))
	} else {
		args = append(args, "--gemini-dir", spec.Keeps)
	}
	for _, dir := range spec.Dirs {
		args = append(args, "--add-dir", dir)
	}
	return args
}

// ListModels starts the protocol's server in a folder of its own: opening
// a session, which it is asked its models in, leaves a file there.
func (Antigravity) ListModels(keeps string) []string {
	return []string{"acp", "--gemini-dir", keeps}
}

// Models are those of a new session's settings. A session tells the levels
// of the model it works with alone, so it is set to each in turn; nothing
// is asked of any.
//
// Recorded from Antigravity 1.6.7 (2026-12-31, testdata/models/agy.jsonl).
func (Antigravity) Models(ask Asking) ([]core.Model, error) {
	if err := ask.call(1, "initialize", map[string]any{"protocolVersion": 1, "clientInfo": map[string]any{"name": "quadit", "title": "Quadit", "version": "1"},
		"clientCapabilities": map[string]any{}}, &struct{}{}); err != nil {
		return nil, err
	}
	var session struct {
		ID      string      `json:"sessionId"`
		Options []agyOption `json:"configOptions"`
	}
	if err := ask.call(2, "session/new", map[string]any{"cwd": ask.folder, "mcpServers": []any{}}, &session); err != nil {
		return nil, err
	}
	offered, byDefault := agyChoices(session.Options, "model")
	var models []core.Model
	for i, m := range offered {
		var set struct {
			Options []agyOption `json:"configOptions"`
		}
		if err := ask.call(3+i, "session/set_config_option", map[string]any{"sessionId": session.ID, "configId": "model", "value": m.Value}, &set); err != nil {
			return nil, err
		}
		model := core.Model{ID: m.Value, Name: m.Name, Default: m.Value == byDefault}
		levels, _ := agyChoices(set.Options, "thought_level")
		for _, l := range levels {
			model.Levels = append(model.Levels, l.Value)
		}
		models = append(models, model)
	}
	return models, nil
}

// AskPlan is its usage command, there from 1.5.22 on: an earlier version
// would take the word for a prompt.
func (Antigravity) AskPlan(version string) ([]string, bool) {
	return []string{"usage", "--output-format", "json"}, atLeast(version, 1, 5, 22)
}

// Plan is what that command prints, which starts no conversation: the
// limits of each group of models. One whose number it does not know is left
// out.
//
// Recorded from Antigravity 1.6.7 (2027-01-01, testdata/plans/agy.jsonl).
func (Antigravity) Plan(ask Asking) ([]core.PlanLimit, error) {
	limits := []core.PlanLimit{}
	err := ask.answer(func(line []byte) (bool, error) {
		var l struct {
			Status  string `json:"status"`
			Error   string `json:"error"`
			Command struct {
				Data *struct {
					Groups []struct {
						Name    string `json:"name"`
						Buckets []struct {
							Window   string    `json:"window"`
							Left     *float64  `json:"remaining_fraction"`
							ResetsAt time.Time `json:"reset_time"`
						} `json:"buckets"`
					} `json:"groups"`
				} `json:"data"`
			} `json:"command"`
		}
		if json.Unmarshal(line, &l) != nil || l.Status == "" {
			return false, nil //nolint:nilerr // a line of another form
		}
		if l.Command.Data == nil {
			return true, errors.New(cmp.Or(l.Error, "its answer has no limits: "+l.Status))
		}
		for _, g := range l.Command.Data.Groups {
			for _, b := range g.Buckets {
				if b.Left == nil {
					continue
				}
				limit := core.PlanLimit{Of: g.Name, Used: 100 * (1 - *b.Left)}
				if length, err := time.ParseDuration(b.Window); err == nil {
					limit.Minutes = int(length.Minutes())
				} else if b.Window == "weekly" {
					limit.Minutes = 7 * 24 * 60
				}
				if !b.ResetsAt.IsZero() {
					limit.ResetsAt = b.ResetsAt.UnixMilli()
				}
				limits = append(limits, limit)
			}
		}
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	return limits, nil
}

// agyChoices are what a setting of the session may be, and what it is.
func agyChoices(options []agyOption, id string) ([]agyChoice, string) {
	for _, o := range options {
		if o.ID == id {
			now, _ := o.Value.(string)
			return o.Choices, now
		}
	}
	return nil, ""
}

// Env is nothing more: it is given only the runner's environment.
func (Antigravity) Env(string) []string { return nil }

// Keeps nothing unasked: a GEMINI_API_KEY in a person's shell is there for
// other programs (this one passes it over, by its documentation), and a run
// is not to be billed to it unless the pass list says so.
func (Antigravity) Keeps(string) bool { return false }

// Heartbeat is never: Antigravity prints none.
func (Antigravity) Heartbeat([]byte) bool { return false }

// Logged keeps, of a piece of the agent's words or thoughts and of an
// answer to a request, what it is and its size: a secret said in two
// pieces is not whole in two lines of the log. Every other line, a refusal
// among them, is kept as it is.
func (Antigravity) Logged(line []byte) []byte {
	var l agyLine
	if json.Unmarshal(line, &l) != nil {
		return line
	}
	switch kind := l.Params.Update.Kind; {
	case len(l.Result) > 0:
		return fmt.Appendf(nil, `{"id":%s,"result":{"bytes":%d}}`, cmp.Or(string(l.ID), "null"), len(l.Result))
	case strings.HasSuffix(kind, "_chunk"):
		said, _ := json.Marshal(wire.OneLine(kind, wire.MaxTitle)) // a string always encodes
		return fmt.Appendf(nil, `{"sessionUpdate":%s,"bytes":%d}`, said, len(l.Params.Update.Content))
	}
	return line
}

// Talk is the talk of a run of spec.
func (Antigravity) Talk(spec RunSpec, in Input) Talk {
	return &agyTalk{spec: spec, in: in, asked: map[string]func(agyLine) []Event{}, checks: map[string]bool{}, begun: map[string]int{}}
}

// SignedIn is the command that says whether someone is signed in.
func (Antigravity) SignedIn() []string { return []string{"login", "--status"} }

// SignIn is Antigravity's own sign-in, in the browser.
func (Antigravity) SignIn() []string { return []string{"login"} }

// KeyVar is the variable Antigravity reads an API key from, once told to
// work with one (authenticate).
func (Antigravity) KeyVar() string { return "GEMINI_API_KEY" }

// Folder is Antigravity's, one of Quadit's own in the clean setup, named on
// its command line: it reads no variable for it.
func (Antigravity) Folder() Folder { return Folder{Name: ".gemini", Own: true, Files: agyFiles} }

// agyGuard is the folder in Quadit's that the personal setup gives a run
// beside its own, for the hook in it.
const agyGuard = "guard"

// agyHook refuses the tools a run is not given. The refusal is a file,
// printed by whichever of a POSIX shell's and Windows' commands is there, so
// nothing of it is quoted for a shell.
const (
	agyHook = `{"quadit":{"PreToolUse":[{"matcher":"schedule|ask_question|swarm|run_workflow",` +
		`"hooks":[{"type":"command","command":"cat quadit-refusal.json || type quadit-refusal.json","timeout":10}]}]}}` + "\n"
	agyRefusal = `{"decision":"deny","reason":"Not in a Quadit run."}` + "\n"
)

// agyFiles are what Quadit writes in Antigravity's folder: the hook, where
// it is read as the folder's own, and where it is read as a further folder's
// (agyGuard).
var agyFiles = map[string]string{
	"config/hooks.json":                       agyHook,
	"config/quadit-refusal.json":              agyRefusal,
	agyGuard + "/.agents/hooks.json":          agyHook,
	agyGuard + "/.agents/quadit-refusal.json": agyRefusal,
}

// agySignedOut is what `agy login --status` says when nobody is signed in.
var agySignedOut = regexp.MustCompile(`(?i)not signed in`)

// ReadSignedIn reads what SignedIn's command said: by its exit and its
// words (which name the person's account when signed in: never repeated).
func (Antigravity) ReadSignedIn(exit int, output []byte) (bool, error) {
	switch {
	case exit == 0:
		return true, nil
	case agySignedOut.Match(output):
		return false, nil
	}
	return false, fmt.Errorf("%s could not check its sign-in", Antigravity{}.Title())
}

// agyPlan is the whole of what `agy login --status` says of a Google
// account.
var agyPlan = regexp.MustCompile(`\ASigned in as \S+ \(Google OAuth\)\.\z`)

// SignInKind says a subscription only on Antigravity's whole line for a
// Google account; anything else cannot be told.
func (Antigravity) SignInKind(output []byte) string {
	if agyPlan.Match(bytes.TrimSpace(output)) {
		return SignInSubscription
	}
	return SignInUnknown
}

// KeyInEnv says that a run works with GEMINI_API_KEY when its environment
// holds it (the talk then says so to the program).
func (Antigravity) KeyInEnv(env []string) (string, bool) {
	if envSet(env, "GEMINI_API_KEY") {
		return SignInAPIKey, true
	}
	return "", false
}

// SessionFile is Antigravity's file of session.
func (Antigravity) SessionFile(dir, session, _ string) (string, bool) {
	if !id.Valid(session) {
		return "", false
	}
	path := filepath.Join(dir, "antigravity-cli", "conversations", session+".db")
	if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
		return path, true
	}
	return "", false
}

// agyWords are Antigravity's error words.
var agyWords = errorWords{
	lostSession: regexp.MustCompile(`(?i)session not found|failed to read session`),
	usageLimit:  regexp.MustCompile(`(?i)usage limit reached|quota (limit )?reached|exhausted your (quota|capacity)|RESOURCE_EXHAUSTED`),
	resetAt:     regexp.MustCompile(`(?i)resets? (?:at )?(?P<time>[0-9:apm ]+)(?: \((?P<zone>[^)]+)\))?`),
	notSignedIn: regexp.MustCompile(`(?i)authentication required|not signed in|api key not valid|GEMINI_API_KEY is not set`),
}

// agyWarning is how an error of the program's own begins, said as words of
// the agent's: on a line of its own, after one line's end (the model's
// words after a tool begin after two).
const agyWarning = "\n⚠ "

// agyTalk is the talk with Antigravity's protocol server.
type agyTalk struct {
	spec   RunSpec
	in     Input
	prompt Message
	// asked are the requests sent and not yet answered, by id: what each
	// answer does. requests counts them all.
	asked    map[string]func(agyLine) []Event
	requests int
	session  string // "" until it is open
	// waiting are the messages given before the first prompt went out.
	waiting []Message
	// prompts are the ids of the prompts sent and not yet answered, in
	// order. unread are the messages whose turn it is and that no call of
	// the model's is known to have read; calls, how many calls ended since
	// the last answer (the first of them may have begun before it), of all
	// there were.
	prompts      []string
	checks       map[string]bool // the prompts that are checks (Message.Check)
	unread       []string
	calls, ended int
	over         bool // the input was let go of

	accepted  bool
	completed bool           // the last prompt answered ended well
	fault     bool           // an error of the program's own, and nothing of the model's since
	errors    Tail           // the words of errors, their last keptStderr bytes
	begun     map[string]int // the tool calls begun and not ended, by id, each with the model's calls ended by then: each is begun once
	// step is the words being said, thinking the thought being thought, by
	// their item's id; "" for none. said is the words so far, and long that
	// they are more than is kept: twice what an answer holds, so that what
	// the cut leaves of a secret is past what masking then cuts (final).
	step, thinking string
	said           strings.Builder
	long           bool
	// final is the prompt's last words that no tool's call followed;
	// answers, those of the prompts before that a message followed.
	final   string
	answers []string
	// usage is what the prompts answered used, and the model and the
	// window as last told; now, what the one that goes on used so far.
	usage wire.Usage
	now   agyTokens
}

// agyLine is one line of the output: an answer to a request (an id, and a
// result or an error), a request of the program's own (an id and a
// method), or a notification (a method).
type agyLine struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		SessionID string    `json:"sessionId"`
		Update    agyUpdate `json:"update"`
	} `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// agyUpdate is a session/update, with the fields the talk uses.
type agyUpdate struct {
	Kind      string          `json:"sessionUpdate"`
	MessageID string          `json:"messageId"`
	Content   json.RawMessage `json:"content"` // a chunk's text; a tool call's list
	// Of a tool's call.
	ToolCallID string          `json:"toolCallId"`
	Name       string          `json:"name"`
	Status     string          `json:"status"` // pending, in_progress, completed, failed
	RawInput   json.RawMessage `json:"rawInput"`
	RawOutput  json.RawMessage `json:"rawOutput"`
	// Of a usage_update.
	Used int64 `json:"used"`
	Size int64 `json:"size"`
	Meta struct {
		Antigravity struct {
			Turn *agyTokens `json:"turnUsage"`
		} `json:"antigravity"`
	} `json:"_meta"`
	Options []agyOption `json:"configOptions"`
}

// agyTokens is what a prompt used: its input without what the cache gave,
// its output with the thoughts.
type agyTokens struct {
	Input      int64 `json:"inputTokens"`
	Output     int64 `json:"outputTokens"`
	CacheRead  int64 `json:"cachedReadTokens"`
	CacheWrite int64 `json:"cachedWriteTokens"`
}

// agyOption is a setting of the session.
type agyOption struct {
	ID      string      `json:"id"`
	Value   any         `json:"currentValue"`
	Choices []agyChoice `json:"options"`
}

// agyChoice is a value a setting may have.
type agyChoice struct {
	Value string `json:"value"`
	Name  string `json:"name"`
}

// agyInput is a tool's input, with the fields the talk uses.
type agyInput struct {
	CommandLine string `json:"CommandLine"`
	Path        string `json:"Path"`
	Query       string `json:"query"`
	Steps       []struct {
		Title  string `json:"title"`
		Status string `json:"status"` // pending, in_progress, done
	} `json:"steps"`
}

// ask sends a request; answered reads its answer, a refusal too.
func (r *agyTalk) ask(method string, params any, answered func(agyLine) []Event) {
	r.requests++
	r.asked[strconv.Itoa(r.requests)] = answered
	writeJSON(r.in, map[string]any{"jsonrpc": "2.0", "id": r.requests, "method": method, "params": params})
}

// need asks for what the run cannot go on without: refused, it failed.
func (r *agyTalk) need(method string, params any, answered func(result json.RawMessage) []Event) {
	r.ask(method, params, func(l agyLine) []Event {
		if l.Error != nil {
			r.fail(l.Error.Message)
			return nil
		}
		return answered(l.Result)
	})
}

// Begin says who asks, and has the key taken when there is one; the prompt
// follows once the session is open and set.
func (r *agyTalk) Begin(prompt Message) {
	r.prompt = prompt
	r.need("initialize", map[string]any{"protocolVersion": 1, "clientInfo": map[string]any{"name": "quadit", "title": "Quadit", "version": "1"},
		"clientCapabilities": map[string]any{}}, func(json.RawMessage) []Event {
		if r.spec.APIKey == "" {
			r.open()
			return nil
		}
		// The key itself is in its environment (KeyVar).
		r.need("authenticate", map[string]any{"methodId": "gemini-api-key"}, func(json.RawMessage) []Event {
			r.open()
			return nil
		})
		return nil
	})
}

// open opens the run's session, new or resumed.
func (r *agyTalk) open() {
	params := map[string]any{"cwd": r.spec.Folder, "mcpServers": []any{}}
	method := "session/new"
	if r.spec.Resume != "" {
		method, params["sessionId"] = "session/resume", r.spec.Resume
	}
	r.need(method, params, func(result json.RawMessage) []Event {
		var opened struct {
			SessionID string      `json:"sessionId"`
			Options   []agyOption `json:"configOptions"`
		}
		_ = json.Unmarshal(result, &opened) // of another form: no session is said
		r.session = cmp.Or(opened.SessionID, r.spec.Resume)
		if r.session == "" {
			r.fail("Antigravity opened a session and did not say which")
			return nil
		}
		r.options(opened.Options)
		r.set("model", r.spec.Model, func() {
			r.set("thought_level", r.spec.Effort, r.start)
		})
		return []Event{SessionSaid{Session: r.session}, UsageSaid{Usage: r.used()}}
	})
}

// set gives the session's setting option its value, "" for the program's
// own, then goes on.
func (r *agyTalk) set(option, value string, then func()) {
	if value == "" {
		then()
		return
	}
	r.need("session/set_config_option", map[string]any{"sessionId": r.session, "configId": option, "value": value}, func(result json.RawMessage) []Event {
		var now agyUpdate
		_ = json.Unmarshal(result, &now) // of another form: the settings are as last told
		r.options(now.Options)
		then()
		return []Event{UsageSaid{Usage: r.used()}}
	})
}

// options reads the session's settings: the model it works with.
func (r *agyTalk) options(options []agyOption) {
	for _, o := range options {
		if model, ok := o.Value.(string); ok && o.ID == "model" {
			r.usage.Model = model
		}
	}
}

// start sends the prompt, and what was given meanwhile after it.
func (r *agyTalk) start() {
	r.say(r.prompt)
	for _, m := range r.waiting {
		r.say(m)
	}
	r.waiting = nil
}

// Say gives the agent a message: it reads it at its next step, what it
// runs going on, or, nothing going on, at once.
func (r *agyTalk) Say(m Message) bool {
	switch {
	case r.over:
		return false
	case r.requests == 0 || !r.started():
		r.waiting = append(r.waiting, m)
	default:
		r.say(m)
	}
	return true
}

// started is whether the prompt was sent: the input is let go of once it,
// and every one after it, was answered.
func (r *agyTalk) started() bool { return len(r.prompts) > 0 }

// say sends a prompt.
func (r *agyTalk) say(m Message) {
	r.prompts = append(r.prompts, m.ID)
	r.checks[m.ID] = m.Check
	r.ask("session/prompt", map[string]any{"sessionId": r.session, "prompt": []any{map[string]any{"type": "text", "text": m.Text}}}, func(l agyLine) []Event { return r.answered(m.ID, l) })
}

// answered reads the end of a prompt. Of the first: of its work, or,
// another waiting, of nothing but its turn (what the model says goes on).
// One answered before its turn was refused: nothing tells that its message
// was taken.
func (r *agyTalk) answered(prompt string, l agyLine) []Event {
	if r.prompts[0] != prompt {
		r.prompts = slices.DeleteFunc(r.prompts, func(id string) bool { return id == prompt })
		return nil
	}
	r.prompts = r.prompts[1:]
	var end struct {
		Reason string     `json:"stopReason"`
		Usage  *agyTokens `json:"usage"`
	}
	switch {
	case l.Error != nil:
		r.errors.Add([]byte(r.spec.masked(l.Error.Message)))
	case json.Unmarshal(l.Result, &end) != nil || end.Reason != "end_turn":
		r.errors.Add([]byte("the prompt ended: " + r.spec.masked(cmp.Or(end.Reason, "no reason was said"))))
	}
	r.completed = end.Reason == "end_turn" && !r.fault
	r.fault = false
	if end.Usage != nil {
		r.now = *end.Usage
	}
	r.usage, r.now = r.used(), agyTokens{}
	var events []Event
	if len(r.prompts) == 0 {
		events = r.settled()
		if r.completed {
			events = append(events, r.heard()...)
		}
		r.close()
	} else {
		if r.final != "" && !r.checks[r.prompts[0]] { // said whole, and nothing after it: its answer
			r.answers = append(r.answers, r.final)
		}
		r.final = ""
		r.unread, r.calls = append(r.unread, r.prompts[0]), 0
	}
	return append(events, UsageSaid{Usage: r.usage})
}

// heard is the model having read every message whose turn it is.
func (r *agyTalk) heard() []Event {
	var events []Event
	for _, id := range r.unread {
		events = append(events, MessageTaken{ID: id})
	}
	r.unread = nil
	return events
}

// used is what the run used so far.
func (r *agyTalk) used() wire.Usage {
	u := r.usage
	u.InputTokens += r.now.Input
	u.OutputTokens += r.now.Output
	u.CacheReadTokens += r.now.CacheRead
	u.CacheWriteTokens += r.now.CacheWrite
	return u
}

func (r *agyTalk) close() {
	if !r.over {
		r.over = true
		r.in.Close()
	}
}

// fail ends the talk for an error the program did not go on from.
func (r *agyTalk) fail(words string) {
	r.errors.Add([]byte(r.spec.masked(words)))
	r.completed = false
	r.close()
}

// Lost is a line lost: a prompt's answer may have been in it. With no end
// to wait for, the input is let go of: a prompt that goes on still ends.
func (r *agyTalk) Lost() {
	r.completed = false
	r.close()
}

// Line reads one line of the stream.
func (r *agyTalk) Line(line []byte) []Event {
	var l agyLine
	if !utf8.Valid(line) || json.Unmarshal(line, &l) != nil {
		if events := unreadable(line); events != nil {
			r.Lost()
			return events
		}
		return nil
	}
	switch {
	case l.Method != "" && len(l.ID) > 0:
		// The program asks something of an editor (a permission, a file):
		// nobody is there to answer.
		writeJSON(r.in, map[string]any{"jsonrpc": "2.0", "id": l.ID, "error": map[string]any{"code": -32601, "message": "Quadit answers no requests"}})
	case l.Method == "session/update":
		if r.session != "" && l.Params.SessionID == r.session {
			return r.told(l.Params.Update)
		}
	case l.Method == "" && len(l.ID) > 0:
		if answered := r.asked[string(l.ID)]; answered != nil {
			delete(r.asked, string(l.ID))
			return answered(l)
		}
	}
	return nil
}

// told reads an update of the run's session.
func (r *agyTalk) told(u agyUpdate) []Event {
	switch u.Kind {
	case "usage_update":
		var events []Event
		if t := u.Meta.Antigravity.Turn; t != nil { // a call of the model's ended
			r.now = *t
			events = r.settled()
			r.ended++
			if r.calls++; r.calls > 1 {
				events = append(events, r.heard()...)
			}
		}
		r.usage.ContextTokens, r.usage.ContextWindow = u.Used, u.Size
		return append(events, UsageSaid{Usage: r.used()})
	case "config_option_update":
		r.options(u.Options)
		return []Event{UsageSaid{Usage: r.used()}}
	case "agent_thought_chunk":
		events := r.saying()
		if item := toolKey("thought " + u.MessageID); item != r.thinking {
			events = append(append(events, r.settled()...), ThoughtBegun{ID: item})
			r.thinking = item
		}
		return events
	case "agent_message_chunk":
		var c struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(u.Content, &c) // of another form, as an image: no words
		return r.words(toolKey(u.MessageID), c.Text)
	case "tool_call", "tool_call_update":
		return r.tool(u)
	}
	return nil
}

// made is the model having made something: the run's prompt was taken.
func (r *agyTalk) made() []Event {
	r.fault = false
	if r.accepted {
		return nil
	}
	r.accepted = true
	return []Event{TurnTaken{}}
}

// saying is the model saying or thinking something: a call goes on, and
// one that began after the last answer once another ended since.
func (r *agyTalk) saying() []Event {
	events := r.made()
	if r.calls > 0 {
		events = append(events, r.heard()...)
	}
	return events
}

// words reads a piece of the agent's words in the step item, or an error
// of the program's own, which comes as one.
func (r *agyTalk) words(item, text string) []Event {
	if problem, ok := strings.CutPrefix(text, agyWarning); ok && item != r.step {
		events := r.settled()
		problem = r.spec.masked(strings.TrimSpace(problem))
		r.errors.Add([]byte(problem))
		r.fault, r.final = true, ""
		return append(events, Noticed{Text: wire.FirstLine(problem)})
	}
	if item != r.step {
		if text = strings.TrimLeft(text, "\r\n"); text == "" {
			return nil // a step's words begin after empty lines
		}
	}
	events := r.saying()
	if item != r.step {
		events = append(events, r.settled()...)
		r.step = item
	}
	if !r.long {
		kept := CutText(text, 2*MaxFinal-r.said.Len())
		r.said.WriteString(kept)
		r.long = len(kept) < len(text)
	}
	return append(events, TextGrew{ID: item, Text: text})
}

// settled ends the words being said and the thought being thought: the
// model went on to something else.
func (r *agyTalk) settled() []Event {
	var events []Event
	if r.thinking != "" {
		events = append(events, Thought{ID: r.thinking})
		r.thinking = ""
	}
	if r.step != "" {
		r.final = r.said.String()
		if r.long { // the whole is not kept: it ends as it was said
			events = append(events, BlockLeft{ID: r.step})
		} else {
			events = append(events, TextSaid{ID: r.step, Text: r.final})
		}
		r.step, r.long = "", false
		r.said.Reset()
	}
	return events
}

// agyClasses are the tools whose calls are titled and cut their own way.
var agyClasses = map[string]ToolClass{"run_command": ToolCommand, "edit_file": ToolEdit, "write_file": ToolEdit, "read_file": ToolRead, "search_web": ToolSearch}

// tool reads a tool's call as it is now: begun on whichever line tells it
// first, and ended on the one that says so. The end of one left in the
// background comes whenever it ends, after words too: they stay the
// answer.
func (r *agyTalk) tool(u agyUpdate) []Event {
	key, ended := toolKey(u.ToolCallID), u.Status == "completed" || u.Status == "failed"
	var in agyInput
	_ = json.Unmarshal(u.RawInput, &in) // of another form: titled by its first words
	var events []Event
	if _, begun := r.begun[key]; !begun {
		events = append(r.made(), r.settled()...)
		r.final = ""
		if len(r.begun) >= wire.MaxOpen {
			clear(r.begun) // past that, one may begin twice
		}
		r.begun[key] = r.ended
		if u.Name != "update_steps" {
			call := ToolCall{Tool: u.Name, Class: agyClasses[u.Name], Command: in.CommandLine, Path: in.Path, Pattern: in.Query}
			if call.Class == toolOther {
				call.Input = firstWords(u.RawInput)
			}
			events = append(events, ToolBegun{ID: key, Call: call, Timed: !ended})
		}
	}
	if !ended {
		return events
	}
	result, waited := agyResult(u)
	if waited && r.begun[key] == r.ended && r.step == "" && r.thinking == "" {
		r.calls = max(r.calls, 1) // the model's next call begins now
	}
	delete(r.begun, key)
	if u.Name == "update_steps" {
		if u.Status == "completed" {
			events = append(events, r.planned(in))
		}
		return events
	}
	return append(events, ToolEnded{ID: key, Result: result})
}

// planned is the agent's list as it is now, whole.
func (r *agyTalk) planned(in agyInput) Event {
	states := map[string]string{"in_progress": PlanDoing, "done": PlanDone}
	plan := PlanSaid{More: max(len(in.Steps)-MaxPlan, 0), Changed: true}
	for i, step := range in.Steps[:min(len(in.Steps), MaxPlan)] {
		plan.Tasks = append(plan.Tasks, PlanTask{ID: strconv.Itoa(i + 1), Subject: strings.Clone(CutText(r.spec.masked(step.Title), MaxSubject)),
			Status: cmp.Or(states[step.Status], PlanPending)})
	}
	return plan
}

// agyExited is what Antigravity writes before a command's output: how long
// it took, for one that was left in the background, its status, and that
// the output follows or that there is none.
var agyExited = regexp.MustCompile(`\A(Duration: [^\n]*\n)?Command exited with code -?\d+\.\n\n(?:Command output:\n|No output from the command\.\z)`)

// agyResult is how a tool's call ended, and whether the model waited for
// it: not for a command left in the background.
func agyResult(u agyUpdate) (res ToolResult, waited bool) {
	res, waited = ToolResult{Failed: u.Status == "failed"}, true
	var ran struct {
		Output string `json:"output"`
		Exit   *int   `json:"exit_code"`
	}
	var problem string
	switch {
	case json.Unmarshal(u.RawOutput, &problem) == nil: // a failure is told as its words
		res.Output = problem
	case json.Unmarshal(u.RawOutput, &ran) == nil:
		res.Output, res.Exit = strings.ReplaceAll(ran.Output, "\r\n", "\n"), ran.Exit // a terminal's line ends
		if said := agyExited.FindStringSubmatch(res.Output); said != nil {
			res.Output, waited = res.Output[len(said[0]):], said[1] == ""
		}
		res.Failed = res.Failed || ran.Exit != nil && *ran.Exit != 0
	}
	var content []struct {
		Type string `json:"type"` // content, diff
		Old  string `json:"oldText"`
		New  string `json:"newText"`
	}
	_ = json.Unmarshal(u.Content, &content) // of another form: no diff
	diff := &DiffWriter{}
	for _, c := range content {
		if c.Type == "diff" {
			diff.Change(c.Old, c.New)
		}
	}
	diff.Told(&res)
	return res, waited
}

// End is the run's outcome once the program ended with exit.
func (r *agyTalk) End(exit int, stderr []byte) Outcome {
	if r.completed && len(r.prompts) == 0 && exit == 0 {
		return Outcome{Kind: OutcomeOK, Final: r.spec.final(append(r.answers, r.final))}
	}
	// Masked before classify cuts it: a cut could leave part of the token.
	return agyWords.classify(r.spec.masked(string(bytes.TrimSpace(stderr))+"\n"+string(r.errors.Bytes())), r.spec.Now())
}
