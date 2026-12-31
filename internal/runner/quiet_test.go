package runner

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// quiets are what the engine was told of run's quiet, in order.
func (w *world) quiets(run string) []int64 {
	var out []int64
	for _, c := range w.eng.Of("Quiet") {
		if c.Op == w.claimOf(run) && c.Err == nil {
			out = append(out, c.Since)
		}
	}
	return out
}

// settle lets the watchdog look some times at the clock as it is.
func (w *world) settle() { time.Sleep(20 * w.times.watchdogTick) }

// An agent quiet for long is asked to look, by Quadit and not as a
// person's word; one that answers and waits on is asked again only after
// twice as long, and nobody is told.
func TestAQuietAgentIsAskedToLook(t *testing.T) {
	t.Parallel()
	eachProgram(t, func(t *testing.T, program string) {
		zero := 0
		w := newWorld(t, program, script(at(program), steps(fakeagent.Step{Hear: true}), at(program), steps(fakeagent.Step{Hear: true}), at(program),
			steps(over(program), fakeagent.Step{Closed: true}, fakeagent.Step{Exit: &zero})))
		run := w.request(w.grant("SVA-12"))
		w.serve()
		w.waitFor(t, "the accept", func() bool { return w.accepted(run) != nil })
		w.settle()
		w.clock.holdAwake()
		w.clock.advance(w.times.quiet.first - time.Second)
		w.settle()
		if heard := w.heard(); len(heard) != 0 {
			t.Fatalf("asked too soon: %q", heard)
		}
		w.clock.advance(time.Second)
		w.waitFor(t, "the check", func() bool { return len(w.heard()) == 1 })
		if text := w.heard()[0]; !strings.Contains(text, "A check by Quadit, not a message from @bea") || !strings.Contains(text, "on SVA-12 for 15 minutes") {
			t.Fatalf("asked %q", text)
		}
		w.settle() // it answered
		w.clock.advance(w.times.quiet.first)
		w.settle()
		if n := len(w.heard()); n != 1 {
			t.Fatalf("asked %d times, the second too soon", n)
		}
		w.clock.advance(w.times.quiet.first)
		if end := w.waitEnd(t, run); end.State != wire.StateDone {
			t.Fatalf("the end %+v", end)
		}
		if n, told := len(w.heard()), w.quiets(run); n != 2 || len(told) != 0 {
			t.Fatalf("asked %d times, told %v", n, told)
		}
	})
}

// One that does not answer is told to its person, once, since when it is
// quiet, and is not stopped; heard from again, that is taken back.
func TestAnAgentThatDoesNotAnswerIsTold(t *testing.T) {
	t.Parallel()
	eachProgram(t, func(t *testing.T, program string) {
		zero := 0
		gate := filepath.Join(t.TempDir(), "gate")
		w := newWorld(t, program, script(at(program), steps(fakeagent.Step{WaitFor: gate}, fakeagent.Step{Hear: true}), at(program),
			steps(over(program), fakeagent.Step{Closed: true}, fakeagent.Step{Exit: &zero})))
		run := w.request(w.grant("SVA-12"))
		before := time.Now().UnixMilli()
		w.serve()
		w.waitFor(t, "the accept", func() bool { return w.accepted(run) != nil })
		w.settle()
		w.clock.holdAwake()
		w.clock.advance(w.times.quiet.first)
		w.settle()
		w.clock.advance(w.times.quiet.answer - time.Second)
		w.settle()
		if told := w.quiets(run); len(told) != 0 {
			t.Fatalf("told too soon: %v", told)
		}
		w.clock.advance(time.Second)
		w.waitFor(t, "its person told", func() bool { return len(w.quiets(run)) == 1 })
		w.settle()
		if told := w.quiets(run); len(told) != 1 || told[0] < before || told[0] > time.Now().UnixMilli() || len(w.ends(run)) != 0 {
			t.Fatalf("told %v, ended %v", told, w.ends(run))
		}
		open(t, gate)
		if end := w.waitEnd(t, run); end.State != wire.StateDone {
			t.Fatalf("the end %+v", end)
		}
		if told := w.quiets(run); len(told) != 2 || told[1] != 0 {
			t.Fatalf("told %v, want it taken back", told)
		}
	})
}

// What Antigravity said as it waited, before a check, is no part of its
// answer; what it said before a person's message is.
func TestWhatWasSaidBeforeACheckIsNoAnswer(t *testing.T) {
	t.Parallel()
	zero := 0
	w := newWorld(t, "agy", steps(fakeagent.Step{Out: agySays("step-1", "Waiting for the build.")}, fakeagent.Step{Hear: true},
		fakeagent.Step{Out: agySays("step-2", "All built.")}, over("agy"), fakeagent.Step{Closed: true}, fakeagent.Step{Exit: &zero}))
	run := w.request(w.grant("SVA-12"))
	w.serve()
	w.waitFor(t, "the accept", func() bool { return w.accepted(run) != nil })
	w.settle()
	w.clock.holdAwake()
	w.clock.advance(w.times.quiet.first)
	if end := w.waitEnd(t, run); end.Final != "All built." {
		t.Fatalf("the answer %q", end.Final)
	}
}

// Claude Code with a command left in the background says over and over that
// it is there: it is asked all the same, its turn over, and what it said
// before is no answer.
func TestClaudeCodeIsAskedOfACommandInTheBackground(t *testing.T) {
	t.Parallel()
	zero := 0
	works := func(tasks string) fakeagent.Step {
		return fakeagent.Step{Out: `{"type":"system","subtype":"background_tasks_changed","tasks":[` + tasks + `],"session_id":"{session}"}`}
	}
	says := func(words string) fakeagent.Step {
		return fakeagent.Step{Out: `{"type":"result","subtype":"success","is_error":false,"result":"` + words + `","session_id":"{session}"}`}
	}
	gate := filepath.Join(t.TempDir(), "gate")
	w := newWorld(t, "claude", script(at("claude"), steps(works(`{"task_id":"b1","task_type":"local_bash"}`), says("Waiting for the build."),
		fakeagent.Step{WaitFor: gate}, fakeagent.Step{Out: `{"type":"keep_alive"}`}, fakeagent.Step{Hear: true}), at("claude"),
		steps(works(""), says("It hung."), fakeagent.Step{Closed: true}, fakeagent.Step{Exit: &zero})))
	run := w.request(w.grant("SVA-12"))
	w.serve()
	w.waitFor(t, "the accept", func() bool { return w.accepted(run) != nil })
	w.settle()
	w.clock.holdAwake()
	w.clock.advance(w.times.quiet.first - time.Second)
	open(t, gate)
	w.settle()
	w.clock.advance(time.Second)
	if end := w.waitEnd(t, run); end.State != wire.StateDone || end.Final != "It hung." || len(w.heard()) != 1 {
		t.Fatalf("the end %+v, heard %q", end, w.heard())
	}
}
