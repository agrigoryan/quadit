// Codex as a program the runner starts: its app server (`codex app-server`),
// the JSON-RPC protocol its own apps speak, one process a run over standard
// input and output. (`codex exec` takes no word once it began.)
//
// What the talk is, in order: initialize; the key of an API-key account,
// when it has one; the skills there are, read to leave out the person's
// own; thread/start, or thread/resume of the session; then
// turn/start with the prompt. What is said to the agent while it works is
// a turn/steer of the turn that goes on, or once that is over a turn/start
// of the next. The input is closed once a turn ends and nothing waits: the
// server then exits 0.
//
// What the reader takes as evidence, and nothing else:
//
//   - accepted: in a turn of the run's thread begun and not yet completed,
//     the first item with an id and of a kind the model makes
//     (codexItemKinds): not a message to it, nor an item of no kind or of a
//     kind not known.
//   - a message taken: an item of kind userMessage with the message's id as
//     its clientId.
//   - done: the program exited 0 and the last turn of the run's thread
//     completed: one that failed or was interrupted after it, or one begun
//     with no end, takes it back.
//   - final answer: of a turn, the last agentMessage of phase final_answer;
//     or, from a Codex that gives no phase, the last agentMessage that no
//     tool's activity followed. A phase not known is not an answer. A turn a
//     message began adds its answer to those before.
//   - failed: anything else, told apart by the kind of error the turn names
//     (codexErrorInfo), then by the error words of standard error, of a
//     request refused and of the turn's error.
//
// Lines of another thread are a subagent's (its thread named by the item
// that started it) or are passed over.
//
// For the transcript: every agentMessage a text, as it is said; a
// commandExecution, an MCP call, a web search a tool, begun on whichever
// edge is seen first and ended on item/completed; a fileChange a tool for
// each file it names, with its diff; a subagent with what it does; a
// reasoning item a thinking item, its words never read; the turn's plan;
// the thread's sums of tokens over its every process, its model and window.
//
// In the clean setup nothing of the person's own reaches a run: Codex works
// in a folder of Quadit's own (Folder), so ~/.codex with its settings,
// connected tools and AGENTS.md is never read, and its sign-in there is one
// made for Quadit; the person's skills, which it takes from ~/.agents, are
// switched off one by one as the thread starts; plugins, connected apps and
// hooks by flag. In the personal setup it works in the person's folder with
// all of these, and writes no setting there: that the run's folder is
// trusted, which Codex would keep in config.toml, is said with each thread
// (open; seen in Codex 0.180.0).
//
// Verified against real output of Codex 0.177.1 (2026-12-29, scrubbed in
// testdata/programs/codex-recorded-*.jsonl): a run with a command and two
// file changes, a message taken during the command and one that came once
// the turn was over (refused as "no active turn to steer", then taken by a
// turn of its own); a resume; a resume of a thread that does not exist
// ("no rollout found for thread id …"); a model refused; a subagent; a stop
// (TERM: it exits 0 and leaves nothing).
//
// UNVERIFIED, and read so that being wrong fails safe (a line or field not
// known is passed over; an error not recognized is a plain failure, which
// is retried only before any work):
//   - a real usage limit and a real sign-in failure while running: their
//     kinds (usageLimitExceeded, unauthorized) are from Codex's source, and
//     so are the words read when no kind is given;
//   - the items of a real run other than those above (mcpToolCall,
//     webSearch, dynamicToolCall, collabAgentToolCall's spawnAgent);
//   - `codex login status` exiting 0 when signed in, and exiting 1 both
//     when signed out and when the check itself failed, told apart only by
//     its words ("not logged in");
//   - where a session is kept: <CODEX_HOME>/sessions/*/*/*/rollout-*-<id>.jsonl.

package agent

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path"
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

// Codex is Codex, the program codex.
type Codex struct{}

// Name is the program's name (Program).
func (Codex) Name() string { return "codex" }

// Title is the program's name as a person reads it.
func (Codex) Title() string { return "Codex" }

// Command is the app server's, with what is not a run's off
// (codexWithheld, and codexPersonal in the clean setup): what else a run is started with goes in the talk. A further folder
// (RunSpec.Dirs) is not given: the runner starts Codex with its sandbox
// off, so it may write anywhere already; the prompt names the folders. A
// key is kept in the process alone, never in a sign-in file.
func (Codex) Command(spec RunSpec) []string {
	args := []string{"app-server"}
	withheld := codexWithheld
	if spec.Setup != core.SetupPersonal {
		withheld = append(slices.Clone(codexPersonal), withheld...)
	}
	for _, feature := range withheld {
		args = append(args, "--disable", feature)
	}
	if spec.APIKey != "" {
		args = append(args, "-c", "cli_auth_credentials_store=ephemeral")
	}
	return args
}

// codexPersonal are the features of Codex that bring in a person's own
// setup: a clean run goes without.
var codexPersonal = []string{"plugins", "apps", "hooks"}

// codexWithheld are the features of Codex that every run goes without:
// those that keep work going by themselves (goals, which start turn after
// turn; its clock's sleep, up to twelve hours in a run that holds its
// place): when work starts, and that it goes on later, is Quadit's. Codex
// has no schedules of its own but in its desktop app.
var codexWithheld = []string{"goals", "sleep_tool"}

// ListModels starts its app server.
func (Codex) ListModels(string) []string { return []string{"app-server"} }

// codexNoLevel is what Codex lists beside its reasoning levels and is none:
// it keeps the agent at work by itself, turn after turn, and when an agent
// works is Quadit's to say (codexWithheld).
const codexNoLevel = "persistent"

// Models are those of its model/list, page after page, without the ones it
// marks hidden.
//
// Recorded from Codex 0.180.0 (2026-12-31, testdata/models/codex.jsonl).
func (Codex) Models(ask Asking) ([]core.Model, error) {
	if err := codexHello(ask); err != nil {
		return nil, err
	}
	var models []core.Model
	params := map[string]any{}
	for page := 2; page < 12; page++ { // ten pages: more than it has, and an end if it never says the last
		var listed struct {
			Data []struct {
				Model   string `json:"model"`
				Name    string `json:"displayName"`
				Hidden  bool   `json:"hidden"`
				Default bool   `json:"isDefault"`
				Levels  []struct {
					Level string `json:"reasoningEffort"`
				} `json:"supportedReasoningEfforts"`
			} `json:"data"`
			Next string `json:"nextCursor"`
		}
		if err := ask.call(page, "model/list", params, &listed); err != nil {
			return nil, err
		}
		for _, m := range listed.Data {
			if m.Hidden {
				continue
			}
			model := core.Model{ID: m.Model, Name: m.Name, Default: m.Default}
			for _, l := range m.Levels {
				if l.Level != codexNoLevel {
					model.Levels = append(model.Levels, l.Level)
				}
			}
			models = append(models, model)
		}
		if listed.Next == "" {
			break
		}
		params["cursor"] = listed.Next
	}
	return models, nil
}

// codexHello opens the app server's talk, as request 1.
func codexHello(ask Asking) error {
	if err := ask.call(1, "initialize", map[string]any{"clientInfo": map[string]any{"name": "quadit", "title": "Quadit", "version": "1"}}, &struct{}{}); err != nil {
		return err
	}
	return ask.tell(map[string]any{"method": "initialized"})
}

// AskPlan starts its app server; one that does not know the question
// refuses it.
func (Codex) AskPlan(string) ([]string, bool) { return []string{"app-server"}, true }

// Plan is its account/rateLimits/read: the plan's own limits first, then
// those it meters apart, by name.
//
// Recorded from Codex 0.180.0 (2027-01-01, scrubbed in testdata/plans/codex.jsonl).
func (Codex) Plan(ask Asking) ([]core.PlanLimit, error) {
	if err := codexHello(ask); err != nil {
		return nil, err
	}
	type window struct {
		Used     float64 `json:"usedPercent"`
		Minutes  int     `json:"windowDurationMins"`
		ResetsAt int64   `json:"resetsAt"` // seconds
	}
	type metered struct {
		Name      string  `json:"limitName"`
		Primary   *window `json:"primary"`
		Secondary *window `json:"secondary"`
	}
	var said struct {
		Own metered            `json:"rateLimits"`
		All map[string]metered `json:"rateLimitsByLimitId"`
	}
	if err := ask.call(2, "account/rateLimits/read", nil, &said); err != nil {
		return nil, err
	}
	all := slices.SortedFunc(maps.Values(said.All), func(a, b metered) int { return cmp.Compare(a.Name, b.Name) })
	if len(all) == 0 {
		all = []metered{said.Own}
	}
	limits := []core.PlanLimit{}
	for _, m := range all {
		for _, w := range []*window{m.Primary, m.Secondary} {
			if w != nil {
				limits = append(limits, core.PlanLimit{Of: m.Name, Minutes: w.Minutes, Used: w.Used, ResetsAt: w.ResetsAt * 1000})
			}
		}
	}
	return limits, nil
}

// Env is nothing more: Codex is given only the runner's environment.
func (Codex) Env(string) []string { return nil }

// codexKept are the CODEX_ names Codex documents that a run keeps: its
// own key and token, and the person's folder when it is not the usual one
// (a clean run's folder is said after it, and counts).
var codexKept = []string{"CODEX_API_KEY", "CODEX_ACCESS_TOKEN", "CODEX_HOME"}

// Keeps OpenAI's own (OPENAI_) and codexKept.
func (Codex) Keeps(name string) bool {
	return strings.HasPrefix(name, "OPENAI_") || slices.Contains(codexKept, name)
}

// Heartbeat is never: Codex prints none.
func (Codex) Heartbeat([]byte) bool { return false }

// Logged keeps, of a piece of a text or an output (a delta) and of an
// answer to a request, what it is and its size: a secret said in two
// pieces is not whole in two lines of the log (the whole item's line,
// masked, follows), and the settings read hold the person's own. Every
// other line, a refusal among them, is kept as it is.
func (Codex) Logged(line []byte) []byte {
	var l codexLine
	if json.Unmarshal(line, &l) != nil {
		return line
	}
	switch {
	case len(l.Result) > 0:
		return fmt.Appendf(nil, `{"id":%s,"result":{"bytes":%d}}`, cmp.Or(string(l.ID), "null"), len(l.Result))
	case strings.HasSuffix(l.Method, "elta") || l.Method == "turn/diff/updated":
		method, _ := json.Marshal(wire.OneLine(l.Method, wire.MaxTitle)) // a string always encodes
		return fmt.Appendf(nil, `{"method":%s,"bytes":%d}`, method, len(l.Params))
	}
	return line
}

// Talk is the talk of a run of spec.
func (Codex) Talk(spec RunSpec, in Input) Talk {
	return &codexTalk{spec: spec, in: in, asked: map[string]func(codexLine) []Event{}, said: map[string]bool{}, steering: map[string]bool{}, begun: map[string]bool{}, changes: map[string]bool{},
		subagents: map[string]*codexSubagent{}, usage: wire.Usage{}}
}

// SignedIn is the command that says whether someone is signed in.
func (Codex) SignedIn() []string { return []string{"login", "status"} }

// SignIn is Codex's own sign-in, in the browser.
func (Codex) SignIn() []string { return []string{"login"} }

// Folder is Codex's home, one of Quadit's own in the clean setup: Codex's app
// server has no switch that leaves a person's settings, connected tools and
// AGENTS.md out of a run, and keeps its sign-in in the same folder, so there
// is one to sign in to.
func (Codex) Folder() Folder { return Folder{Variable: "CODEX_HOME", Name: ".codex", Own: true} }

// KeyVar is the variable Codex documents for an API key. The app server
// reads none: the talk gives it the key (RunSpec.APIKey).
func (Codex) KeyVar() string { return "CODEX_API_KEY" }

// codexSignedOut is what `codex login status` says when nobody is signed in.
var codexSignedOut = regexp.MustCompile(`(?i)not logged in`)

// ReadSignedIn reads what SignedIn's command said: by its exit and its
// words.
func (Codex) ReadSignedIn(exit int, output []byte) (bool, error) {
	switch {
	case exit == 0:
		return true, nil
	case codexSignedOut.Match(output):
		return false, nil
	}
	return false, fmt.Errorf("%s could not check its sign-in", Codex{}.Title())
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
func (Codex) SignInKind(output []byte) string {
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
// sign-in: CODEX_API_KEY is taken before the login it keeps (the app
// server reads no such variable: the talk gives it the key); what it does
// with OPENAI_API_KEY or a token given so (CODEX_ACCESS_TOKEN) is
// not known here.
func (Codex) KeyInEnv(env []string) (string, bool) {
	switch {
	case envSet(env, "OPENAI_API_KEY", "CODEX_ACCESS_TOKEN", "OPENAI_BASE_URL"):
		return SignInUnknown, true
	case envSet(env, "CODEX_API_KEY"):
		return SignInAPIKey, true
	}
	return "", false
}

// SessionFile is Codex's file of session: sessions/YYYY/MM/DD/rollout-…-
// <session>.jsonl, looked for by listing each folder, never by a pattern,
// so a folder whose path holds [ or * is read as it is.
func (Codex) SessionFile(dir, session, _ string) (string, bool) {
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
	for _, year := range dirs(filepath.Join(dir, "sessions")) {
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

// codexTalk is the talk with Codex's app server.
type codexTalk struct {
	spec   RunSpec
	in     Input
	prompt Message
	// asked are the requests sent and not yet answered, by id: what each
	// answer does. requests counts them all.
	asked    map[string]func(codexLine) []Event
	requests int
	thread   string // the run's own; "" until it is open
	turn     string // the turn that goes on, once its id is known
	// turning: a turn goes on, or was asked for. over: the input was let
	// go of.
	turning, over bool
	// said are the messages given and not yet taken, by id; waiting, those
	// of them not on their way: no turn takes one now. steering are those
	// on their way into the turn that goes on, not answered yet;
	// unsteerable is a turn that takes none.
	said        map[string]bool
	waiting     []Message
	steering    map[string]bool
	unsteerable string

	accepted  bool
	completed bool            // the last turn completed
	fault     string          // the kind of error the last turn failed with
	errors    Tail            // the words of errors, their last keptStderr bytes
	limits    []codexWindow   // the account's windows, as last told
	begun     map[string]bool // the items begun and not completed, by id: each is begun once, on either edge
	// changes are a file change's files, by its id and the file's path:
	// true while begun, false once ended (a completion told again ends
	// nothing more).
	changes   map[string]bool
	subagents map[string]*codexSubagent // by their thread
	usage     wire.Usage
	// final is the turn's last final answer (an agentMessage of phase
	// final_answer, or of no phase, as a Codex before phases gave them);
	// finalSure says it had the phase, so a tool after it leaves it.
	// answers are those of the turns before that a message followed.
	final     string
	finalSure bool
	answers   []string
}

// codexSubagent is a subagent at work: its item's id, and the last thing
// it said.
type codexSubagent struct{ id, said string }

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

// codexItemKinds are the kinds of item the model makes, as Codex's app
// server documents them: the turn is taken at the first of them.
var codexItemKinds = map[string]bool{"agentMessage": true, "reasoning": true, "commandExecution": true, "fileChange": true, "mcpToolCall": true,
	"dynamicToolCall": true, "webSearch": true, "plan": true, "collabAgentToolCall": true, "subAgentActivity": true, "imageView": true,
	"imageGeneration": true}

// codexLine is one line of the output: an answer to a request (an id, and
// a result or an error), a request of the server's own (an id and a
// method), or a notification (a method).
type codexLine struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// codexParams are a notification's, with the fields the talk uses.
type codexParams struct {
	ThreadID string     `json:"threadId"`
	Turn     *codexTurn `json:"turn"`
	Item     *codexItem `json:"item"`
	ItemID   string     `json:"itemId"`
	Delta    string     `json:"delta"`
	Plan     []struct {
		Step   string `json:"step"`
		Status string `json:"status"`
	} `json:"plan"`
	Tokens *struct {
		Total  codexTokens `json:"total"`
		Last   codexTokens `json:"last"`
		Window int64       `json:"modelContextWindow"`
	} `json:"tokenUsage"`
	Limits *struct {
		Primary   *codexWindow `json:"primary"`
		Secondary *codexWindow `json:"secondary"`
	} `json:"rateLimits"`
}

type codexTurn struct {
	ID     string `json:"id"`
	Status string `json:"status"` // completed, interrupted, failed
	Error  *struct {
		Message string          `json:"message"`
		Info    json.RawMessage `json:"codexErrorInfo"` // a word, or an object of one with more
	} `json:"error"`
}

type codexTokens struct {
	Input      int64 `json:"inputTokens"`
	CacheRead  int64 `json:"cachedInputTokens"`
	CacheWrite int64 `json:"cacheWriteInputTokens"`
	Output     int64 `json:"outputTokens"`
}

// codexWindow is a window of the account's usage limit.
type codexWindow struct {
	Used     float64 `json:"usedPercent"`
	ResetsAt int64   `json:"resetsAt"` // in seconds
}

// codexItem is an item, with the fields the talk uses.
type codexItem struct {
	ID        string   `json:"id"`
	Type      string   `json:"type"`
	ClientID  string   `json:"clientId"` // of a userMessage: the id it was given with
	Text      string   `json:"text"`
	Phase     string   `json:"phase"` // of an agentMessage: commentary, or final_answer
	Status    string   `json:"status"`
	Command   string   `json:"command"`
	Output    string   `json:"aggregatedOutput"`
	Exit      *int     `json:"exitCode"`
	Server    string   `json:"server"`
	Tool      string   `json:"tool"`
	Query     string   `json:"query"`
	Prompt    string   `json:"prompt"`
	Path      string   `json:"path"`
	Kind      string   `json:"kind"` // of a subAgentActivity: started
	Thread    string   `json:"agentThreadId"`
	AgentPath string   `json:"agentPath"`
	Threads   []string `json:"receiverThreadIds"`
	Started   int64    `json:"startedAtMs"`
	Completed int64    `json:"completedAtMs"`
	Changes   []struct {
		Path string `json:"path"`
		Kind struct {
			Type string `json:"type"`
		} `json:"kind"`
		Diff string `json:"diff"` // an update's hunks; the whole text of a file added or deleted
	} `json:"changes"`
}

// ask sends a request; answered reads its answer, a refusal too.
func (r *codexTalk) ask(method string, params any, answered func(codexLine) []Event) {
	r.requests++
	r.asked[strconv.Itoa(r.requests)] = answered
	writeJSON(r.in, map[string]any{"id": r.requests, "method": method, "params": params})
}

// need is an answer the run cannot go on without: refused, it failed.
func (r *codexTalk) need(answered func(result json.RawMessage) []Event) func(codexLine) []Event {
	return func(l codexLine) []Event {
		if l.Error != nil {
			r.fail(l.Error.Message)
			return nil
		}
		return answered(l.Result)
	}
}

// Begin says who asks, signs in with the key when there is one, and reads
// the skills there are when the person's are to be left out; the prompt
// follows once the thread is open.
func (r *codexTalk) Begin(prompt Message) {
	r.prompt, r.turning = prompt, true
	r.ask("initialize", map[string]any{"clientInfo": map[string]any{"name": "quadit", "title": "Quadit", "version": "1"}}, r.need(func(json.RawMessage) []Event { return nil }))
	writeJSON(r.in, map[string]any{"method": "initialized"})
	next := r.readSkills
	if r.spec.Setup == core.SetupPersonal {
		next = func() { r.open(nil) }
	}
	if r.spec.APIKey == "" {
		next()
		return
	}
	r.ask("account/login/start", map[string]any{"type": "apiKey", "apiKey": r.spec.APIKey}, r.need(func(json.RawMessage) []Event {
		next()
		return nil
	}))
}

// readSkills asks for the skills Codex finds for the run's folder: it
// takes a person's from their home (~/.agents) whatever its own folder is.
func (r *codexTalk) readSkills() {
	r.ask("skills/list", map[string]any{"cwds": []string{r.spec.Folder}}, r.need(func(result json.RawMessage) []Event {
		theirs, err := codexPersonalSkills(result)
		if err != nil {
			r.fail("Codex's skills could not be read: " + err.Error())
			return nil
		}
		r.open(theirs)
		return nil
	}))
}

// open opens the run's thread, new or resumed, with skillsOff off. The
// approvals and the sandbox are off too: nobody is there to approve, and
// what a run may reach is Quadit's to say. The folder is said to be trusted,
// so the project's settings (.codex) count: told the folder alone, Codex
// takes it as trusted too, and writes that down among its settings.
func (r *codexTalk) open(skillsOff []any) {
	config := map[string]any{"projects": map[string]any{r.spec.Folder: map[string]any{"trust_level": "trusted"}}}
	if len(skillsOff) > 0 {
		config["skills"] = map[string]any{"config": skillsOff}
	}
	if r.spec.Effort != "" {
		config["model_reasoning_effort"] = r.spec.Effort
	}
	params := map[string]any{"cwd": r.spec.Folder, "approvalPolicy": "never", "sandbox": "danger-full-access", "config": config}
	if r.spec.Model != "" {
		params["model"] = r.spec.Model
	}
	if r.spec.Resume != "" {
		params["threadId"], params["excludeTurns"] = r.spec.Resume, true
		r.ask("thread/resume", params, r.need(r.opened))
		return
	}
	r.ask("thread/start", params, r.need(r.opened))
}

// opened begins the run's first turn in its thread.
func (r *codexTalk) opened(result json.RawMessage) []Event {
	var opened struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
		Model string `json:"model"`
	}
	if json.Unmarshal(result, &opened) != nil || opened.Thread.ID == "" {
		r.fail("Codex opened a thread and did not say which")
		return nil
	}
	r.thread, r.usage.Model = opened.Thread.ID, opened.Model
	r.begin(r.prompt)
	return []Event{SessionSaid{Session: r.thread}, UsageSaid{Usage: r.usage}}
}

// codexPersonalSkills are the person's own of the skills listed (not the
// project's, nor Codex's), each switched off, as a thread's settings say it.
func codexPersonalSkills(result json.RawMessage) ([]any, error) {
	var listed struct {
		Data []struct {
			Skills []struct {
				Path  string `json:"path"`
				Scope string `json:"scope"`
			} `json:"skills"`
		} `json:"data"`
	}
	if err := json.Unmarshal(result, &listed); err != nil {
		return nil, err
	}
	off := []any{}
	for _, folder := range listed.Data {
		for _, skill := range folder.Skills {
			if skill.Scope == "user" {
				off = append(off, map[string]any{"path": skill.Path, "enabled": false})
			}
		}
	}
	return off, nil
}

// begin asks for a turn with m.
func (r *codexTalk) begin(m Message) {
	r.turning, r.turn = true, ""
	r.ask("turn/start", map[string]any{"threadId": r.thread, "clientUserMessageId": m.ID, "input": codexText(m.Text)}, r.need(func(result json.RawMessage) []Event {
		var begun struct {
			Turn codexTurn `json:"turn"`
		}
		_ = json.Unmarshal(result, &begun) // of another form: turn/started says it too
		r.turn = cmp.Or(r.turn, begun.Turn.ID)
		return nil
	}))
}

func codexText(text string) []any { return []any{map[string]any{"type": "text", "text": text}} }

// Say gives the agent a message: it reads it at its next step, the
// command it runs going on, or, its turn over, in a turn of its own.
func (r *codexTalk) Say(m Message) bool {
	if r.over {
		return false
	}
	r.said[m.ID] = true
	r.waiting = append(r.waiting, m)
	r.pass()
	return true
}

// pass sends on what waits: into the turn that goes on once its id is
// known, or, none going on, the first of it as a turn of its own.
func (r *codexTalk) pass() {
	switch {
	case r.over || len(r.waiting) == 0:
	case !r.turning:
		first := r.waiting[0]
		r.waiting = r.waiting[1:]
		if r.final != "" && !first.Check { // what was said before a check is no answer
			r.answers = append(r.answers, r.final)
		}
		r.final, r.finalSure, r.completed = "", false, false
		r.begin(first)
	case r.turn != "" && r.turn != r.unsteerable:
		for _, m := range r.waiting {
			r.steer(m)
		}
		r.waiting = nil
	}
}

// steer sends m into the turn that goes on. Refused (the turn was over, or
// it takes no word as it compacts), it waits for the next.
func (r *codexTalk) steer(m Message) {
	turn := r.turn
	r.steering[m.ID] = true
	r.ask("turn/steer", map[string]any{"threadId": r.thread, "expectedTurnId": turn, "clientUserMessageId": m.ID, "input": codexText(m.Text)},
		func(l codexLine) []Event {
			delete(r.steering, m.ID)
			if l.Error != nil && r.said[m.ID] {
				r.waiting, r.unsteerable = append([]Message{m}, r.waiting...), turn
			}
			return nil
		})
}

// letGo closes the input once the run's work is over: the turn ended, and
// no message is on its way.
func (r *codexTalk) letGo() {
	if !r.over && !r.turning && len(r.said) == 0 {
		r.close()
	}
}

func (r *codexTalk) close() {
	if !r.over {
		r.over = true
		r.in.Close()
	}
}

// fail ends the talk for an error the program did not go on from.
func (r *codexTalk) fail(words string) {
	r.errors.Add([]byte(r.spec.masked(words)))
	r.turning, r.completed = false, false
	r.close()
}

// Lost is a line lost: a turn's end may have been in it. With no end to
// wait for, the input is let go of: a turn that goes on still ends.
func (r *codexTalk) Lost() {
	r.completed = false
	r.close()
}

// Line reads one line of the stream.
func (r *codexTalk) Line(line []byte) []Event {
	var l codexLine
	if !utf8.Valid(line) || json.Unmarshal(line, &l) != nil {
		if events := unreadable(line); events != nil {
			r.Lost()
			return events
		}
		return nil
	}
	var events []Event
	switch {
	case l.Method != "" && len(l.ID) > 0:
		// The server asks something of a person's app (an approval, an
		// input): nobody is there to answer.
		writeJSON(r.in, map[string]any{"id": l.ID, "error": map[string]any{"code": -32601, "message": "Quadit answers no requests"}})
	case l.Method != "":
		var p codexParams
		_ = json.Unmarshal(l.Params, &p) // of another form: nothing of it is known
		events = r.told(l.Method, p)
	case len(l.ID) > 0:
		if answered := r.asked[string(l.ID)]; answered != nil {
			delete(r.asked, string(l.ID))
			events = answered(l)
		}
	}
	r.pass()
	r.letGo()
	return events
}

// told reads a notification: of the run's thread, or of a subagent's.
func (r *codexTalk) told(method string, p codexParams) []Event {
	if method == "account/rateLimits/updated" && p.Limits != nil {
		r.limits = r.limits[:0]
		for _, w := range []*codexWindow{p.Limits.Primary, p.Limits.Secondary} {
			if w != nil {
				r.limits = append(r.limits, *w)
			}
		}
		return nil
	}
	if r.thread == "" || p.ThreadID == "" {
		return nil
	}
	parent := ""
	sub := r.subagents[p.ThreadID]
	if p.ThreadID != r.thread {
		if sub == nil {
			return nil
		}
		parent = sub.id
	}
	switch method {
	case "item/started", "item/completed":
		if p.Item == nil {
			return nil
		}
		return r.item(method == "item/started", parent, sub, *p.Item)
	case "item/agentMessage/delta":
		return []Event{TextGrew{ID: toolKey(p.ItemID), Parent: parent, Text: p.Delta}}
	case "turn/completed":
		if p.Turn == nil {
			return nil
		}
		if sub != nil {
			delete(r.subagents, p.ThreadID)
			return []Event{SubagentEnded{ID: sub.id, Failed: p.Turn.Status != "completed", Result: sub.said}}
		}
		r.ended(*p.Turn)
	}
	if sub != nil {
		return nil // its plan and its use are its own
	}
	switch method {
	case "turn/started":
		r.turning, r.completed, r.fault = true, false, ""
		r.final, r.finalSure = "", false // a turn of its own: what one before answered is not this one's
		if p.Turn != nil {
			r.turn = p.Turn.ID
		}
	case "turn/plan/updated":
		return r.planned(p)
	case "thread/tokenUsage/updated":
		if t := p.Tokens; t != nil {
			// The thread's sums since it began, over every process of it.
			r.usage.InputTokens, r.usage.OutputTokens = t.Total.Input, t.Total.Output
			r.usage.CacheReadTokens, r.usage.CacheWriteTokens = t.Total.CacheRead, t.Total.CacheWrite
			r.usage.ContextTokens, r.usage.ContextWindow = t.Last.Input, t.Window
			return []Event{UsageSaid{Usage: r.usage}}
		}
	}
	return nil
}

// ended reads the end of a turn of the run's thread. What was steered into
// it and it did not take by now it never will, and may have been lost: it
// is not waited for (it stays unconfirmed). After a turn that did not
// complete, nothing more is begun.
func (r *codexTalk) ended(t codexTurn) {
	r.turning, r.completed = false, t.Status == "completed"
	if t.Error != nil {
		r.errors.Add([]byte(r.spec.masked(t.Error.Message)))
		_ = json.Unmarshal(t.Error.Info, &r.fault) // an object: a kind not told apart here
	}
	if !r.completed {
		r.close()
		return
	}
	for id := range r.said {
		// One still being steered: its answer says whether the turn had it.
		if !r.steering[id] && !slices.ContainsFunc(r.waiting, func(m Message) bool { return m.ID == id }) {
			delete(r.said, id)
		}
	}
}

// planned is the turn's plan as it is now, whole.
func (r *codexTalk) planned(p codexParams) []Event {
	states := map[string]string{"inProgress": PlanDoing, "completed": PlanDone}
	plan := PlanSaid{More: max(len(p.Plan)-MaxPlan, 0), Changed: true}
	for i, step := range p.Plan[:min(len(p.Plan), MaxPlan)] {
		plan.Tasks = append(plan.Tasks, PlanTask{ID: strconv.Itoa(i + 1), Subject: strings.Clone(CutText(r.spec.masked(step.Step), MaxSubject)),
			Status: cmp.Or(states[step.Status], PlanPending)})
	}
	return []Event{plan}
}

// first says whether an item is seen for the first time, on either of its
// edges, and forgets it on its last. Only the items begun and not yet
// completed are kept, and at most MaxOpen of them (past that, one may
// begin twice).
func (r *codexTalk) first(started bool, id string) bool {
	if id == "" {
		return true
	}
	seen := r.begun[id]
	switch {
	case !started:
		delete(r.begun, id)
	case !seen:
		if len(r.begun) >= wire.MaxOpen {
			clear(r.begun)
		}
		r.begun[id] = true
	}
	return !seen
}

// item is what an item says, of the agent's (parent "") or of the subagent
// sub's: a message taken, a tool's call begun or ended, a subagent, a
// thought, or words.
func (r *codexTalk) item(started bool, parent string, sub *codexSubagent, it codexItem) []Event {
	own := sub == nil
	if it.Type == "userMessage" {
		if !r.said[it.ClientID] || !own {
			return nil
		}
		delete(r.said, it.ClientID)
		return []Event{MessageTaken{ID: it.ClientID}}
	}
	var events []Event
	if own && !r.accepted && r.turning && it.ID != "" && codexItemKinds[it.Type] {
		r.accepted = true
		events = append(events, TurnTaken{})
	}
	failed := it.Status == "failed" || it.Status == "declined"
	id := toolKey(it.ID)
	// A message of no phase that a tool's call follows was said on the
	// way: not the answer.
	worked := func() {
		if own && !r.finalSure {
			r.final = ""
		}
	}
	tool := func(c ToolCall, end ToolResult) []Event {
		worked()
		if r.first(started, id) {
			events = append(events, ToolBegun{ID: id, Parent: parent, Call: c, Timed: started})
		}
		if !started {
			events = append(events, ToolEnded{ID: id, Result: end})
		}
		return events
	}
	switch it.Type {
	case "commandExecution":
		return tool(ToolCall{Tool: "shell", Class: ToolCommand, Command: it.Command},
			ToolResult{Failed: failed || it.Exit != nil && *it.Exit != 0, Output: it.Output, Exit: it.Exit})
	case "mcpToolCall":
		return tool(ToolCall{Tool: it.Server + "." + it.Tool}, ToolResult{Failed: failed})
	case "dynamicToolCall":
		return tool(ToolCall{Tool: it.Tool}, ToolResult{Failed: failed})
	case "webSearch":
		return tool(ToolCall{Tool: "web_search", Class: ToolSearch, Pattern: it.Query}, ToolResult{Failed: failed})
	case "imageView":
		return tool(ToolCall{Tool: "view_image", Class: ToolRead, Path: it.Path}, ToolResult{Failed: failed})
	case "imageGeneration":
		return tool(ToolCall{Tool: "image_generation"}, ToolResult{Failed: failed})
	case "fileChange":
		worked()
		return append(events, r.changed(started, parent, failed, it)...)
	case "subAgentActivity":
		// One started works in a thread of its own, whose turn's end is its.
		if it.Kind == "started" && it.Thread != "" && r.subagents[it.Thread] == nil {
			worked()
			r.follow(it.Thread, id)
			events = append(events, SubagentBegun{ID: id, Parent: parent, Tool: "spawn_agent", Task: wire.FirstLine(path.Base(it.AgentPath)), Timed: true})
		}
		return events
	case "collabAgentToolCall":
		if it.Tool != "spawnAgent" {
			return tool(ToolCall{Tool: it.Tool}, ToolResult{Failed: failed})
		}
		worked()
		if r.first(started, id) {
			events = append(events, SubagentBegun{ID: id, Parent: parent, Tool: "spawn_agent", Task: wire.FirstLine(it.Prompt), Timed: true})
		}
		switch {
		case started:
		case len(it.Threads) > 0 && !failed:
			r.follow(it.Threads[0], id)
		default:
			events = append(events, SubagentEnded{ID: id, Failed: failed})
		}
		return events
	case "reasoning":
		if started {
			return append(events, ThoughtBegun{ID: id, Parent: parent})
		}
		return append(events, Thought{ID: id, Parent: parent, MS: max(it.Completed-it.Started, 0)})
	case "contextCompaction":
		if !started && own {
			events = append(events, Compacted{})
		}
	case "agentMessage":
		if started || own && !r.turning {
			return events // a message begun, or outside a turn: not of the answer
		}
		switch {
		case !own:
			sub.said = it.Text
		case it.Phase == "final_answer":
			r.final, r.finalSure = it.Text, true
		case it.Phase == "":
			r.final, r.finalSure = it.Text, false
		}
		// Commentary, or a phase not known: said on the way.
		return append(events, TextSaid{ID: id, Parent: parent, Text: it.Text})
	}
	return events
}

// follow keeps a subagent's thread, whose lines are the item id's.
func (r *codexTalk) follow(thread, id string) {
	if len(r.subagents) >= wire.MaxOpen {
		clear(r.subagents) // what they do next is passed over
	}
	r.subagents[thread] = &codexSubagent{id: id}
}

// changed is a file change: one item of the transcript for each file, by
// the change's id and the file's path, begun on whichever edge first names
// the file.
func (r *codexTalk) changed(started bool, parent string, failed bool, it codexItem) []Event {
	var events []Event
	for _, change := range it.Changes {
		key := toolKey(it.ID + "#" + change.Path)
		running, seen := r.changes[key]
		if !seen {
			if len(r.changes) >= wire.MaxOpen {
				clear(r.changes)
			}
			r.changes[key], running = true, true
			events = append(events, ToolBegun{ID: key, Parent: parent, Call: ToolCall{Tool: "apply_patch", Class: ToolEdit, Path: change.Path, Change: codexChanges[change.Kind.Type]}})
		}
		if started || !running {
			continue
		}
		r.changes[key] = false
		diff := &DiffWriter{}
		switch change.Kind.Type {
		case "add":
			diff = addedHunk(change.Diff)
		case "delete":
			diff = deletedHunk(change.Diff)
		default:
			for line := range strings.SplitSeq(strings.TrimSuffix(change.Diff, "\n"), "\n") {
				if line != "" {
					diff.Line(line)
				}
			}
		}
		res := ToolResult{Failed: failed}
		diff.Told(&res)
		events = append(events, ToolEnded{ID: key, Result: res})
	}
	return events
}

// End is the run's outcome once the program ended with exit.
func (r *codexTalk) End(exit int, stderr []byte) Outcome {
	if r.completed && !r.turning && exit == 0 {
		return Outcome{Kind: OutcomeOK, Final: r.spec.final(append(r.answers, r.final))}
	}
	// Masked before classify cuts it: a cut could leave part of the token.
	out := codexWords.classify(r.spec.masked(string(bytes.TrimSpace(stderr))+"\n"+string(r.errors.Bytes())), r.spec.Now())
	switch r.fault {
	case "usageLimitExceeded":
		out.Kind = OutcomeUsageLimit
	case "unauthorized":
		out.Kind = OutcomeNotSignedIn
	}
	if out.Kind == OutcomeUsageLimit && out.ResetsAt.IsZero() {
		for _, w := range r.limits { // a window used up holds the account until it resets
			if at := time.Unix(w.ResetsAt, 0); w.Used >= 100 && w.ResetsAt > 0 && at.After(out.ResetsAt) {
				out.ResetsAt = at
			}
		}
	}
	return out
}
