// The agent programs a runner starts, behind one interface: how to start
// one for an attempt, how to read what it prints, where it keeps its
// sessions. One file per program (claude.go, codex.go).

package runner

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/agrigoryan/quadit/internal/core"
)

// agentProgram is one agent program a runner starts: how to start it for a
// run, how to read what it prints, and where it keeps its sessions. A new
// program is one more value of this interface, one constant in core
// (core.Programs) and its words in the web app.
type agentProgram interface {
	// Name is its core.Programs name; Title what a person reads ("Claude Code").
	Name() string
	Title() string
	// Command is the argument list after the program's path for one attempt:
	// a fresh session (spec.Session for one the runner chose, "" for one the
	// program chooses) or a resumed one (spec.Resume, a canonical UUID). The
	// prompt is never an argument: it goes on standard input. Always an
	// argument list, never a shell's line.
	Command(spec runSpec) []string
	// Env is what a run's environment adds for the program: switches its
	// reader reads the output of.
	Env() []string
	// Logged is what the run's log keeps of a line of its output.
	Logged(line []byte) []byte
	// Reader reads one attempt's standard output, a line at a time.
	Reader(spec runSpec) streamReader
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
	// SessionFile is the file the program keeps that session in, if found.
	SessionFile(home, session, folder string) (string, bool)
}

// knownPrograms are the programs a runner starts, by their core.knownPrograms name.
var knownPrograms = map[string]agentProgram{
	core.ProgramClaude: claudeCode{},
	core.ProgramCodex:  codex{},
}

// runSpec is what one attempt is started with.
type runSpec struct {
	Session string // Claude Code: the UUID to start with
	Resume  string // the session to resume ("" for a fresh one)
	Title   string // the session's display name: the task's key only ("SVA-12")
	// Model and Effort are the agent's, "" for the program's own; each a
	// word the server checked can be read as nothing else.
	Model, Effort string
	Folder        string // the folder it works in
	// Dirs are further folders it may read and write: the project folders
	// open to a chat of no project (C18c).
	Dirs []string
	// Now is the clock a reset time said as a time of day is read against.
	Now func() time.Time
	// Mask takes the run token out of a text the program wrote, before
	// any cut (nil: none to take out).
	Mask func(string) string
	// Plan is the to-do list the resumed session kept, as its last run
	// left it.
	Plan []planTask
}

// masked is text with Mask applied.
func (s runSpec) masked(text string) string {
	if s.Mask == nil {
		return text
	}
	return s.Mask(text)
}

// streamReader turns the program's standard output into events. Lines it
// does not know are passed over, never fatal; every line on either output
// counts as output for the idle watchdog (the caller's).
type streamReader interface {
	// Line reads a line; one not in UTF-8, or not of the protocol's form,
	// is unreadable (unreadableLine) and is as a line lost.
	Line(line []byte) []programEvent
	// Lost says a line came that could not be read (too long): whatever
	// it was, it may have been the end's frame, so what an earlier frame
	// said of the end does not hold unless a later one says it again.
	Lost()
	// End is called once the program has exited and its output is drained,
	// with its exit status (-1: ended by a signal) and its standard error,
	// and gives the outcome.
	End(exit int, stderr []byte) outcome
}

// programEvent is one thing the program's output said: one of the event
// types below, each a program's own way of saying it made general. What
// happened inside a subagent names the program's id of the subagent's
// call as its Parent ("" at the top). The texts are as the program wrote
// them: the transcript masks and cuts them.
type programEvent interface{ isEvent() }

type (
	// sessionSaid is the program saying its session's id.
	sessionSaid struct{ Session string }
	// turnTaken is the provider taking the turn.
	turnTaken struct{}
	// unreadableLine is a line on the protocol's output that could not be
	// read: it may have been a tool's.
	unreadableLine struct{}
	// textSaid is the agent's words: a whole block of them. ID names the
	// block when its words came as they were said (textGrew): the whole
	// ends the same item.
	textSaid struct{ ID, Parent, Text string }
	// textGrew is a block's words as they are said: Text comes after what
	// came before under the same ID.
	textGrew struct{ ID, Parent, Text string }
	// planSaid is the agent's to-do list as it is now, whole, in its
	// order: what its task tools made of it, with More entries past those
	// kept. Changed: the run changed it (a read of it changes nothing
	// shown until the run changes it).
	planSaid struct {
		Tasks   []planTask
		More    int
		Changed bool
	}
	// toolBegun is a tool's call begun, ID the program's id of it: its
	// effects may follow. toolEnded is its end, by the same id. Timed:
	// the program tells its begin as it happens, so the time to its end
	// is how long it took (Codex tells both at its end).
	toolBegun struct {
		ID, Parent string
		Call       toolCall
		Timed      bool
	}
	toolEnded struct {
		ID     string
		Result toolResult
	}
	// subagentBegun is a subagent the agent started, on Task (one line);
	// subagentEnded its end, Result what it answered.
	subagentBegun struct {
		ID, Parent, Tool, Task string
		Timed                  bool
	}
	subagentEnded struct {
		ID     string
		Failed bool
		Result string
	}
	// thought is the agent having thought, for MS milliseconds when told.
	// Its words are never read: the programs withhold them.
	// ID names the block when its start was told (thoughtBegun): this
	// ends the same item.
	thought struct {
		ID, Parent string
		MS         int64
	}
	// thoughtBegun is the agent beginning to think, its block named by
	// ID: an item running until its thought.
	thoughtBegun struct{ ID, Parent string }
	// blockLeft is a block being said (a text, a thinking) whose whole
	// will not come: the program went on to another. It ends as it is.
	blockLeft struct{ ID string }
	// compacted is the conversation compacted, from Before tokens to
	// After when told.
	compacted struct{ Before, After int64 }
	// usageSaid is what the program told of its use so far, whole.
	usageSaid struct{ Usage Usage }
	// limitNear is the provider warning that the account nears its usage
	// limit, which resets at ResetsAt (zero: not said).
	limitNear struct{ ResetsAt time.Time }
	// noticed is something the program said of itself worth a line of
	// the transcript, in the runner's words.
	noticed struct{ Text string }
)

func (sessionSaid) isEvent()    {}
func (turnTaken) isEvent()      {}
func (unreadableLine) isEvent() {}
func (textSaid) isEvent()       {}
func (textGrew) isEvent()       {}
func (thoughtBegun) isEvent()   {}
func (blockLeft) isEvent()      {}
func (planSaid) isEvent()       {}
func (toolBegun) isEvent()      {}
func (toolEnded) isEvent()      {}
func (subagentBegun) isEvent()  {}
func (subagentEnded) isEvent()  {}
func (thought) isEvent()        {}
func (compacted) isEvent()      {}
func (usageSaid) isEvent()      {}
func (limitNear) isEvent()      {}
func (noticed) isEvent()        {}

// planTask is one entry of the agent's to-do list: the program's id of
// it, its subject (masked), and its status as the program says it:
// planPending, planDoing, planDone (any other read as pending). A
// session's list is kept as these (sessionPlans).
type planTask struct {
	ID      string `json:"id"`
	Subject string `json:"subject"`
	Status  string `json:"status"`
}

// maxPlan is the most entries of a list kept; maxSubject the most of an
// entry's subject (a plan's line shows less).
const (
	maxPlan    = 1000
	maxSubject = 4 * maxTitle
)

const (
	planPending = "pending"
	planDoing   = "in_progress"
	planDone    = "completed"
)

// toolCall is a tool's call as its program said it, made general: what
// kind of work it is and what it works on, for its title.
type toolCall struct {
	Tool  string    // the program's name of the tool
	Class toolClass // what kind of work it is
	// Command is a command's line; Path a file tool's file, absolute or
	// in the folder; Pattern what a search looks for; Input, for any
	// other tool, the first words of its input.
	Command, Path, Pattern, Input string
	// Change is what an edit does to its file when the program tells it
	// and it is not a change of its text: "added", "deleted".
	Change string
}

// toolClass is what kind of work a tool does: the transcript titles and
// cuts each kind its own way.
type toolClass int

const (
	toolOther   toolClass = iota
	toolCommand           // runs a command: its output's end is kept
	toolEdit              // changes a file: its diff is kept
	toolRead              // reads a file: nothing of it is kept
	toolSearch            // looks for files or words: only how many it found
)

// toolResult is how a tool's call ended.
type toolResult struct {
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

// outcome is how an attempt ended, decided once the program exited: from
// structured error fields first, then from the program's own error output
// (its standard error, and the error text of its structured error events),
// never from the model's text.
type outcome struct {
	Kind     outcomeKind
	ResetsAt time.Time // outcomeUsageLimit, when said
	Final    string    // the final message: Claude Code's last result text, Codex's last final answer
	Detail   string    // for the log
}

// outcomeKind is how an attempt ended.
type outcomeKind int

// The ways an attempt ends.
const (
	outcomeFailed outcomeKind = iota
	outcomeOK
	outcomeUsageLimit
	outcomeNotSignedIn
	outcomeLostSession
)

// unreadable is what a line of the protocol's output that could not be
// read says: nothing for a blank line, else that it may have been a
// tool's (the attempt is not repeated).
func unreadable(line []byte) []programEvent {
	if len(bytes.TrimSpace(line)) == 0 {
		return nil
	}
	return []programEvent{unreadableLine{}}
}

// maxFinal is the most of a program's last message read.
const maxFinal = 64 << 10

// cutText is s cut to at most most bytes, between two characters.
func cutText(s string, most int) string {
	if len(s) <= most {
		return s
	}
	cut := most
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// lineOf is words written by someone else as one line: each run of
// spaces, line breaks and controls one space, the characters that do not
// show (unseen) left out, no space at either end. Every one-line value a
// member or a program wrote is put so before it is quoted or cut.
func lineOf(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r) || unicode.IsControl(r):
			return ' '
		case unseen(r):
			return -1
		}
		return r
	}, s)), " ")
}

// unseen is a character words lose when they are shown: a format
// character (bidi controls, zero-width marks), but the joiners an emoji or
// a script needs.
func unseen(r rune) bool {
	return unicode.Is(unicode.Cf, r) && r != '\u200c' && r != '\u200d'
}

// oneLine is s on one line, without control characters, at most most
// characters: a title as a transcript carries it.
func oneLine(s string, most int) string {
	s = lineOf(s)
	if r := []rune(s); len(r) > most {
		s = string(r[:most-1]) + "…"
	}
	return s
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

// relativeIn is path relative to folder, written with / on every system,
// when it is inside it; a path outside the folder (or one that climbs out
// of it) is not given.
func relativeIn(folder, path string) (string, bool) {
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
func (w errorWords) classify(text string, now time.Time) outcome {
	detail := strings.TrimSpace(text)
	if len(detail) > 500 {
		detail = detail[len(detail)-500:]
	}
	switch {
	case w.lostSession.MatchString(text):
		return outcome{Kind: outcomeLostSession, Detail: detail}
	case w.usageLimit.MatchString(text):
		out := outcome{Kind: outcomeUsageLimit, Detail: detail}
		if m := w.resetAt.FindStringSubmatch(text); m != nil {
			out.ResetsAt, _ = nextTimeOfDay(m[w.resetAt.SubexpIndex("time")], m[w.resetAt.SubexpIndex("zone")], now) // a time not read: the back-off decides
		}
		return out
	case w.notSignedIn.MatchString(text):
		return outcome{Kind: outcomeNotSignedIn, Detail: detail}
	}
	return outcome{Kind: outcomeFailed, Detail: detail}
}

// timeOfDay is a time of day as programs say it: 6pm, 6:30 pm, 18:00, 6:30 PM.
var timeOfDay = regexp.MustCompile(`(?i)(\d{1,2})(?::(\d{2}))?\s*([ap])\.?\s*m\b|(\d{1,2}):(\d{2})`)

// nextTimeOfDay is the next moment after now at the time of day the last
// such time in text says, in the zone named (an IANA name), else in now's.
func nextTimeOfDay(text, zone string, now time.Time) (time.Time, bool) {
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

// versionForm finds a program's version in what --version prints
// ("2.1.331 (Claude Code)", "codex-cli 0.170.0").
var versionForm = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?(?:[-+.][0-9A-Za-z.+-]*)?`)

// programVersion is the version in what a program's --version printed, in
// the form a server takes (at most 32 characters), or "" for none.
func programVersion(out []byte) string {
	v := versionForm.FindString(string(out))
	if len(v) > 32 {
		v = v[:32]
	}
	return v
}
