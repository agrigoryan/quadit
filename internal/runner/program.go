// The agent programs a runner starts, behind one interface: how to start
// one for an attempt, how to read what it prints, where it keeps its
// sessions. One file per program (claude.go, codex.go).

package runner

import (
	"bytes"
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
	Folder        string // the folder it works in, which the paths of its steps are made relative to
	// Now is the clock a reset time said as a time of day is read against.
	Now func() time.Time
	// Mask takes the run token out of a text the program wrote, before
	// any cut (nil: none to take out).
	Mask func(string) string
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
	// is unreadable (evUnreadable) and is as a line lost.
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

// programEvent is one thing the program's output said.
type programEvent struct {
	Kind    eventKind
	Session string // evSession
	Step    Step   // evStep
}

// eventKind is what a programEvent says.
type eventKind int

// The kinds of event a program's output gives.
const (
	evSession    eventKind = iota // the program said its session id
	evAccepted                    // the provider took the turn
	evTool                        // tool activity began (the work may have had effects); comes with evStep
	evStep                        // a step for the record
	evUnreadable                  // a line on the protocol's output that could not be read: it may have been a tool's
)

// Step is one step of a run as the server keeps it: either a tool's name
// with, when the program gives one, a short description or a path
// relative to the folder; or, with no tool, a message the agent wrote on
// the way (agentWords). Never a command line or a tool's input.
type Step struct {
	Tool string `json:"tool,omitempty"`
	Text string `json:"text,omitempty"`
	At   int64  `json:"at"`
}

// agentWords holds the agent's last message until it shows whether it was
// said on the way or is the final answer. Both programs print a short
// sentence of the agent's before it acts ("I'll list the files under
// src."): a message the agent follows with a tool's use or with another
// message becomes a step with no tool; the last one is the final answer,
// which the run's outcome carries, and is never a step.
type agentWords struct{ held string }

// said takes a message, and gives the one held before it as a step.
func (w *agentWords) said(text string) []programEvent {
	events := w.acted()
	w.held = stepText(text)
	return events
}

// acted is the agent going on: the message held, if any, as a step.
func (w *agentWords) acted() []programEvent {
	if w.held == "" {
		return nil
	}
	s := Step{Text: w.held}
	w.held = ""
	return []programEvent{{Kind: evStep, Step: s}}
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
	return []programEvent{{Kind: evUnreadable}}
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

// maxStepText is the most of a step's text kept; the server cuts longer.
const maxStepText = 300

// stepText is a tool's name or text as a step carries it: on one line,
// no control characters, at most maxStepText characters.
func stepText(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if r := []rune(s); len(r) > maxStepText {
		s = string(r[:maxStepText-1]) + "…"
	}
	return s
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
