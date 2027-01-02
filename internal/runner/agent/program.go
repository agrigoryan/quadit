// The agent programs a runner starts, behind one interface: how to start
// one for an attempt, how to talk with it (talk.go), where it keeps its
// sessions. One file per program (claude.go, codex.go, antigravity.go).

package agent

import (
	"bytes"
	"encoding/json"
	"errors"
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

// Program is one agent program a runner starts: how to start it for a
// run, how to talk with it, and where it keeps its sessions. A new
// program is one more value of this interface, one constant in core
// (core.Programs) and its words in the web app.
type Program interface {
	// Name is its core.Programs name; Title what a person reads ("Claude Code").
	Name() string
	Title() string
	// Command is the argument list after the program's path for one attempt:
	// a fresh session (spec.Session for one the runner chose, "" for one the
	// program chooses) or a resumed one (spec.Resume, a canonical UUID). The
	// prompt is never an argument: it goes on standard input (Talk). What a
	// person set up for themselves on the computer (their own instructions,
	// skills, plugins and connectors) is left out in the clean setup and
	// theirs to count in the personal one (spec.Setup); what the project's
	// folder holds for the program is kept in both, and what is Quadit's to
	// say (when an agent works) is withheld in both. Always an argument
	// list, never a shell's line.
	Command(spec RunSpec) []string
	// Env is what a run's environment adds for the program in setup:
	// switches its reader reads the output of, and those that leave a
	// person's own setup out of a clean one.
	Env(setup string) []string
	// Keeps is whether the variable name (EnvName) of the server's
	// environment is of this program's own provider and reaches it
	// unasked: another provider's, or a name of its family not named
	// here, reaches it only when the pass list names it.
	Keeps(name string) bool
	// Logged is what the run's log keeps of a line of its output.
	Logged(line []byte) []byte
	// Heartbeat is whether a line of its output says only that the program
	// is there: one that hangs prints it as well.
	Heartbeat(line []byte) bool
	// Talk is the talk of one attempt with the program, writing on in.
	Talk(spec RunSpec, in Input) Talk
	// SignedIn is the argument list of its passive sign-in check, and
	// ReadSignedIn what its exit status and output say: signed in, not, or
	// an error when the check itself could not tell.
	SignedIn() []string
	ReadSignedIn(exit int, output []byte) (bool, error)
	// SignInKind is the kind of sign-in that check's output says it
	// works with (SignInSubscription, SignInAPIKey), SignInUnknown when it
	// says none or cannot be read.
	SignInKind(output []byte) string
	// KeyInEnv is the kind of sign-in the environment a run starts with
	// decides instead of the program's own check (a key the program takes
	// before its login, or a provider billed by rules not known here),
	// and whether it decides one.
	KeyInEnv(env []string) (string, bool)
	// ListModels is the argument list that starts the program to be asked
	// which models it offers, with a folder of its own to keep things in
	// (RunSpec.Keeps), and Models asks it, in its own protocol: no session
	// of a person's is touched and no model is called.
	ListModels(keeps string) []string
	Models(ask Asking) ([]core.Model, error)
	// AskPlan is the argument list that starts the program to be asked how
	// much of its person's plan is used, and whether its version can be asked
	// that without any of the plan being spent. Plan asks it, in its own way:
	// every limit of the plan, none for a sign-in of no such limits.
	AskPlan(version string) ([]string, bool)
	Plan(ask Asking) ([]core.PlanLimit, error)
	// SignIn is the command that signs a person in, in the program's own way.
	SignIn() []string
	// KeyVar is the variable its API key goes in, for an account of a key.
	KeyVar() string
	// Folder is the folder the program keeps its settings, sign-in and
	// sessions in.
	Folder() Folder
	// SessionFile is the file the program keeps that session in, if found:
	// dir is its folder (Folder), and folder the one the session works in.
	SessionFile(dir, session, folder string) (string, bool)
}

// Folder is how a program's own folder is named, and what Quadit makes of
// it.
type Folder struct {
	// Variable names the folder in the program's environment; "" for a
	// program that is told it on its command line (RunSpec.Keeps).
	Variable string
	// Name is what the folder is called in a home (".codex").
	Name string
	// Own says that in the clean setup Quadit gives the host's runs one of
	// its own, not the person's (OwnFolder).
	Own bool
	// Files are what Quadit writes in a folder it made, by their path in
	// it (Furnish).
	Files map[string]string
}

// OwnFolder says that prog works in a folder of Quadit's own under the
// host's sign-in, and is signed in there: in the clean setup, a program
// that cannot leave a person's setup out of their own folder.
func OwnFolder(prog Program, setup string) bool {
	return setup != core.SetupPersonal && prog.Folder().Own
}

// Furnish makes dir as prog's folder, with what Quadit writes in it: a
// file that a run changed is as it was again. The folder dir is in is
// Quadit's alone, while a run may have left anything in dir: no link in it
// is followed out of there, and nothing it left is read.
func Furnish(prog Program, dir string) error {
	parent, name := filepath.Split(filepath.Clean(dir))
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	in, err := os.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }() // only read through
	if err := folderIn(in, name); err != nil {
		return err
	}
	for file, text := range prog.Folder().Files {
		file = path.Join(name, file)
		if err := folderIn(in, path.Dir(file)); err != nil {
			return err
		}
		if err := writeWhole(in, file, text); err != nil {
			return err
		}
	}
	return nil
}

// folderIn makes name a folder in in, in place of whatever else is there.
func folderIn(in *os.Root, name string) error {
	if at, err := in.Lstat(name); err == nil && !at.IsDir() {
		if err := in.Remove(name); err != nil {
			return err
		}
	}
	return in.MkdirAll(name, 0o700)
}

// writeWhole writes the file name in in at once: a program starting
// meanwhile reads it as it was or as it is.
func writeWhole(in *os.Root, name, text string) error {
	made := path.Join(path.Dir(name), ".quadit-"+id.New())
	f, err := in.OpenFile(made, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	if err = errors.Join(err, f.Close()); err == nil {
		err = in.Rename(made, name)
	}
	if err != nil {
		_ = in.Remove(made) // what failed is told
	}
	return err
}

// knownPrograms are the programs a runner starts, by their
// core.KnownPrograms name: fixed, read by Known and KnownNames alone.
var knownPrograms = map[string]Program{
	core.ProgramClaude:      ClaudeCode{},
	core.ProgramCodex:       Codex{},
	core.ProgramAntigravity: Antigravity{},
}

// Known is the program a runner starts by name.
func Known(name string) (Program, bool) {
	p, ok := knownPrograms[name]
	return p, ok
}

// KnownNames are the names of the programs a runner starts, sorted.
func KnownNames() []string { return slices.Sorted(maps.Keys(knownPrograms)) }

// RunSpec is what one attempt is started with.
type RunSpec struct {
	Session string // Claude Code: the UUID to start with
	Resume  string // the session to resume ("" for a fresh one)
	Title   string // the session's display name: the task's key only ("SVA-12")
	// Model and Effort are the agent's, "" for the program's own; each a
	// word the server checked can be read as nothing else.
	Model, Effort string
	// APIKey is the key it works with, "" for the program's own sign-in:
	// for a program that is told it rather than reading it (KeyVar).
	APIKey string
	// Setup is whose settings it works with (core.Setups).
	Setup string
	// Keeps is the folder Quadit made for the program, with Folder's Files
	// in it: where it keeps its things in the clean setup, for one told it
	// on its command line; in the personal one the Files alone are of use.
	Keeps  string
	Folder string // the folder it works in
	// Dirs are further folders it may read and write: the project folders
	// open to a workspace chat.
	Dirs []string
	// Now is the clock a reset time said as a time of day is read against.
	Now func() time.Time
	// Mask takes the run token out of a text the program wrote, before
	// any cut (nil: none to take out).
	Mask func(string) string
	// Plan is the to-do list the resumed session kept, as its last run
	// left it.
	Plan []PlanTask
}

// masked is text with Mask applied.
func (s RunSpec) masked(text string) string {
	if s.Mask == nil {
		return text
	}
	return s.Mask(text)
}

// final is a run's last message of its turns' answers, in their order,
// masked and then cut.
func (s RunSpec) final(answers []string) string {
	answers = slices.DeleteFunc(slices.Clone(answers), func(a string) bool { return a == "" })
	return CutText(s.masked(strings.Join(answers, "\n\n")), MaxFinal)
}

// Event is one thing the program's output said: one of the event
// types below, each a program's own way of saying it made general. What
// happened inside a subagent names the program's id of the subagent's
// call as its Parent ("" at the top). The texts are as the program wrote
// them: the transcript masks and cuts them.
type Event interface{ isEvent() }

type (
	// SessionSaid is the program saying its session's id.
	SessionSaid struct{ Session string }
	// TurnTaken is the provider taking the turn.
	TurnTaken struct{}
	// UnreadableLine is a line on the protocol's output that could not be
	// read: it may have been a tool's.
	UnreadableLine struct{}
	// TextSaid is the agent's words: a whole block of them. ID names the
	// block when its words came as they were said (TextGrew): the whole
	// ends the same item.
	TextSaid struct{ ID, Parent, Text string }
	// TextGrew is a block's words as they are said: Text comes after what
	// came before under the same ID.
	TextGrew struct{ ID, Parent, Text string }
	// PlanSaid is the agent's to-do list as it is now, whole, in its
	// order: what its task tools made of it, with More entries past those
	// kept. Changed: the run changed it (a read of it changes nothing
	// shown until the run changes it).
	PlanSaid struct {
		Tasks   []PlanTask
		More    int
		Changed bool
	}
	// ToolBegun is a tool's call begun, ID the program's id of it: its
	// effects may follow. Timed: the program tells its begin as it
	// happens, so the time to its end is how long it took (Codex tells
	// both at its end).
	ToolBegun struct {
		ID, Parent string
		Call       ToolCall
		Timed      bool
	}
	// ToolEnded is a tool's call ended, by the id of its begin.
	ToolEnded struct {
		ID     string
		Result ToolResult
	}
	// SubagentBegun is a subagent the agent started, on Task (one line).
	SubagentBegun struct {
		ID, Parent, Tool, Task string
		Timed                  bool
	}
	// SubagentEnded is a subagent's end, Result what it answered.
	SubagentEnded struct {
		ID     string
		Failed bool
		Result string
	}
	// Thought is the agent having thought, for MS milliseconds when told.
	// Its words are never read: the programs withhold them.
	// ID names the block when its start was told (ThoughtBegun): this
	// ends the same item.
	Thought struct {
		ID, Parent string
		MS         int64
	}
	// ThoughtBegun is the agent beginning to think, its block named by
	// ID: an item running until its thought.
	ThoughtBegun struct{ ID, Parent string }
	// BlockLeft is a block being said (a text, a thinking) whose whole
	// will not come: the program went on to another. It ends as it is.
	BlockLeft struct{ ID string }
	// Compacted is the conversation compacted, from Before tokens to
	// After when told.
	Compacted struct{ Before, After int64 }
	// Background is how many commands and subagents work on beside the
	// agent's turns now, as the program says.
	Background struct{ Working int }
	// UsageSaid is what the program told of its use so far, whole.
	UsageSaid struct{ Usage wire.Usage }
	// LimitNear is the provider warning that the account nears its usage
	// limit, which resets at ResetsAt (zero: not said).
	LimitNear struct{ ResetsAt time.Time }
	// Noticed is something the program said of itself worth a line of
	// the transcript, in the runner's words.
	Noticed struct{ Text string }
	// MessageTaken is the program saying that it took a message given while
	// it works (Talk.Say): the agent reads it in this run.
	MessageTaken struct{ ID string }
)

func (SessionSaid) isEvent()    {}
func (TurnTaken) isEvent()      {}
func (UnreadableLine) isEvent() {}
func (TextSaid) isEvent()       {}
func (TextGrew) isEvent()       {}
func (ThoughtBegun) isEvent()   {}
func (BlockLeft) isEvent()      {}
func (PlanSaid) isEvent()       {}
func (ToolBegun) isEvent()      {}
func (ToolEnded) isEvent()      {}
func (SubagentBegun) isEvent()  {}
func (SubagentEnded) isEvent()  {}
func (Thought) isEvent()        {}
func (Compacted) isEvent()      {}
func (Background) isEvent()     {}
func (UsageSaid) isEvent()      {}
func (LimitNear) isEvent()      {}
func (Noticed) isEvent()        {}
func (MessageTaken) isEvent()   {}

// PlanTask is one entry of the agent's to-do list: the program's id of
// it, its subject (masked), and its status as the program says it:
// PlanPending, PlanDoing, PlanDone (any other read as pending). A
// session's list is kept as these on its row (wire.SessionPlan).
type PlanTask = wire.PlanTask

// MaxPlan is the most entries of a list kept; MaxSubject the most of an
// entry's subject (a plan's line shows less).
const (
	MaxPlan    = 1000
	MaxSubject = 4 * wire.MaxTitle
)

// The states of an entry of a to-do list.
const (
	PlanPending = "pending"
	PlanDoing   = "in_progress"
	PlanDone    = "completed"
)

// ToolCall is a tool's call as its program said it, made general: what
// kind of work it is and what it works on, for its title.
type ToolCall struct {
	Tool  string    // the program's name of the tool
	Class ToolClass // what kind of work it is
	// Command is a command's line; Path a file tool's file, absolute or
	// in the folder; Pattern what a search looks for; Input, for any
	// other tool, the first words of its input.
	Command, Path, Pattern, Input string
	// Change is what an edit does to its file when the program tells it
	// and it is not a change of its text: "added", "deleted".
	Change string
}

// ToolClass is what kind of work a tool does: the transcript titles and
// cuts each kind its own way.
type ToolClass int

// The kinds of work a tool does.
const (
	toolOther   ToolClass = iota
	ToolCommand           // runs a command: its output's end is kept
	ToolEdit              // changes a file: its diff is kept
	ToolRead              // reads a file: nothing of it is kept
	ToolSearch            // looks for files or words: only how many it found
)

// ToolResult is how a tool's call ended.
type ToolResult struct {
	Failed bool
	// Output is what it printed, whole (a command's two outputs, or any
	// other tool's text).
	Output string
	Exit   *int // a command's exit status, when told
	// Diff is an edit's change as a unified diff's hunks ("@@ … @@" and
	// the lines after), without file headers: its start, DiffCut when
	// there was more. Added and Removed count its lines, all of them.
	Diff           string
	DiffCut        bool
	Added, Removed int
	Found          int // a search's results, when told
}

// Outcome is how an attempt ended, decided once the program exited: from
// structured error fields first, then from the program's own error output
// (its standard error, and the error text of its structured error events),
// never from the model's text.
type Outcome struct {
	Kind     OutcomeKind
	ResetsAt time.Time // OutcomeUsageLimit, when said
	// Final is the final message: Claude Code's last result text, Codex's
	// last final answer; after those of the turns before that a message
	// followed.
	Final  string
	Detail string // for the log
}

// OutcomeKind is how an attempt ended.
type OutcomeKind int

// The ways an attempt ends.
const (
	OutcomeFailed OutcomeKind = iota
	OutcomeOK
	OutcomeUsageLimit
	OutcomeNotSignedIn
	OutcomeLostSession
)

// unreadable is what a line of the protocol's output that could not be
// read says: nothing for a blank line, else that it may have been a
// tool's (the attempt is not repeated).
func unreadable(line []byte) []Event {
	if len(bytes.TrimSpace(line)) == 0 {
		return nil
	}
	return []Event{UnreadableLine{}}
}

// MaxFinal is the most of a program's last message read.
const MaxFinal = 64 << 10

// CutText is s cut to at most most bytes, between two characters.
func CutText(s string, most int) string {
	if len(s) <= most {
		return s
	}
	cut := most
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// firstWords are the first words of a tool's input, for its title: the
// first text in it, as it is written. An input of no text gives none.
func firstWords(input json.RawMessage) string {
	dec := json.NewDecoder(bytes.NewReader(input))
	key := false     // the next string of an object is a field's name
	var depth []bool // for each level: an object
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		switch v := tok.(type) {
		case json.Delim:
			switch v {
			case '{', '[':
				depth = append(depth, v == '{')
				key = v == '{'
			default:
				depth = depth[:len(depth)-1]
				key = len(depth) > 0 && depth[len(depth)-1]
			}
			continue
		case string:
			if key {
				key = false
				continue
			}
			if strings.TrimSpace(v) != "" {
				return v
			}
		}
		key = len(depth) > 0 && depth[len(depth)-1]
	}
}

// RelativeIn is path relative to folder, written with / on every system,
// when it is inside it; a path outside the folder (or one that climbs out
// of it) is not given.
func RelativeIn(folder, path string) (string, bool) {
	switch {
	case path == "":
		return "", false
	case filepath.IsAbs(path):
	case os.IsPathSeparator(path[0]):
		path = filepath.VolumeName(folder) + path // on Windows, \x is at the top of the folder's drive
	default:
		path = filepath.Join(folder, path)
	}
	rel, err := filepath.Rel(folder, filepath.Clean(path))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// errorWords are the program's own error words the runner reads after an
// attempt, when no structured field said what happened.
type errorWords struct {
	lostSession, usageLimit, notSignedIn *regexp.Regexp
	// resetAt finds the time a usage limit resets in its words: its
	// submatch "time" is a time of day, "zone" an optional zone name.
	resetAt *regexp.Regexp
}

// classify reads text (the program's standard error and the text of its
// error events, never the model's), masked already, for what ended an
// attempt that did not end well; its detail is the text's last 500 bytes.
func (w errorWords) classify(text string, now time.Time) Outcome {
	detail := strings.TrimSpace(text)
	if len(detail) > 500 {
		detail = detail[len(detail)-500:]
	}
	switch {
	case w.lostSession.MatchString(text):
		return Outcome{Kind: OutcomeLostSession, Detail: detail}
	case w.usageLimit.MatchString(text):
		out := Outcome{Kind: OutcomeUsageLimit, Detail: detail}
		if m := w.resetAt.FindStringSubmatch(text); m != nil {
			out.ResetsAt, _ = NextTimeOfDay(m[w.resetAt.SubexpIndex("time")], m[w.resetAt.SubexpIndex("zone")], now) // a time not read: the back-off decides
		}
		return out
	case w.notSignedIn.MatchString(text):
		return Outcome{Kind: OutcomeNotSignedIn, Detail: detail}
	}
	return Outcome{Kind: OutcomeFailed, Detail: detail}
}

// timeOfDay is a time of day as programs say it: 6pm, 6:30 pm, 18:00, 6:30 PM.
var timeOfDay = regexp.MustCompile(`(?i)(\d{1,2})(?::(\d{2}))?\s*([ap])\.?\s*m\b|(\d{1,2}):(\d{2})`)

// NextTimeOfDay is the next moment after now at the time of day the last
// such time in text says, in the zone named (an IANA name), else in now's.
func NextTimeOfDay(text, zone string, now time.Time) (time.Time, bool) {
	loc := now.Location()
	if zone != "" {
		if l, err := time.LoadLocation(strings.TrimSpace(zone)); err == nil {
			loc = l
		}
	}
	all := timeOfDay.FindAllStringSubmatch(text, -1)
	if len(all) == 0 {
		return time.Time{}, false
	}
	m := all[len(all)-1]
	var hour, minute int
	if m[1] != "" {
		hour, _ = strconv.Atoi(m[1])
		minute, _ = strconv.Atoi(m[2]) // empty: on the hour
		if hour < 1 || hour > 12 {
			return time.Time{}, false
		}
		hour %= 12
		if strings.EqualFold(m[3], "p") {
			hour += 12
		}
	} else {
		hour, _ = strconv.Atoi(m[4])
		minute, _ = strconv.Atoi(m[5])
	}
	if hour > 23 || minute > 59 {
		return time.Time{}, false
	}
	at := now.In(loc)
	next := time.Date(at.Year(), at.Month(), at.Day(), hour, minute, 0, 0, loc)
	if !next.After(at) {
		next = next.AddDate(0, 0, 1)
	}
	return next, true
}

// atLeast says whether version, as ProgramVersion gives it, is major.minor.patch
// or later; no for one that cannot be read.
func atLeast(version string, major, minor, patch int) bool {
	var is [3]int
	if _, err := fmt.Sscanf(version, "%d.%d.%d", &is[0], &is[1], &is[2]); err != nil {
		return false
	}
	return slices.Compare(is[:], []int{major, minor, patch}) >= 0
}

// versionForm finds a program's version in what --version prints
// ("2.1.331 (Claude Code)", "codex-cli 0.170.0").
var versionForm = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?(?:[-+.][0-9A-Za-z.+-]*)?`)

// ProgramVersion is the version in what a program's --version printed, in
// the form a server takes (at most 32 characters), or "" for none.
func ProgramVersion(out []byte) string {
	v := versionForm.FindString(string(out))
	if len(v) > 32 {
		v = v[:32]
	}
	return v
}
