package runner

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// at is the program saying it began its work (its turn accepted), and
// over saying that its turn ended well, each in its own protocol.
func at(program string) []fakeagent.Step {
	switch program {
	case "agy":
		return []fakeagent.Step{{Out: agySays("step-1", "Working.")}}
	case "codex":
		return []fakeagent.Step{{Out: `{"method":"item/completed","params":{"threadId":"{session}","item":{"id":"m1","type":"agentMessage","text":"Working."}}}`}}
	}
	return working[:2]
}

func over(program string) fakeagent.Step {
	switch program {
	case "agy":
		return fakeagent.Step{Out: `{"id":{prompt},"result":{"stopReason":"end_turn"}}`}
	case "codex":
		return fakeagent.Step{Out: `{"method":"turn/completed","params":{"threadId":"{session}","turn":{"id":"turn-1","status":"completed"}}}`}
	}
	return fakeagent.Step{Out: `{"type":"result","subtype":"success","is_error":false,"result":"Done.","session_id":"{session}"}`}
}

// agySays is Antigravity saying words in a step.
func agySays(step, words string) string {
	return `{"method":"session/update","params":{"sessionId":"{session}","update":{"sessionUpdate":"agent_message_chunk","messageId":"` + step + `","content":{"type":"text","text":"` + words + `"}}}}`
}

func script(parts ...[]fakeagent.Step) []fakeagent.Step { return slices.Concat(parts...) }

func steps(s ...fakeagent.Step) []fakeagent.Step { return s }

// open lets a step that waits for gate go on.
func open(t *testing.T, gate string) {
	t.Helper()
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// taken are the items the engine was told run took, a write each.
func (w *world) taken(run string) [][]string {
	var out [][]string
	for _, c := range w.eng.Of("Taken") {
		if c.Op == w.claimOf(run) && c.Err == nil {
			out = append(out, c.Taken)
		}
	}
	return out
}

// eachProgram runs f with each program that hears messages.
func eachProgram(t *testing.T, f func(t *testing.T, program string)) {
	for _, program := range agent.KnownNames() {
		t.Run(program, func(t *testing.T) {
			t.Parallel()
			f(t, program)
		})
	}
}

// What a run's person writes while the agent works reaches it then, marked
// as theirs; the engine is told of each once the program took it, after
// the run's accept and before its end; and the program's input is closed
// once its work is done and nothing waits, so it ends by itself.
func TestAnAgentHearsItsPersonWhileItWorks(t *testing.T) {
	t.Parallel()
	eachProgram(t, func(t *testing.T, program string) {
		zero := 0
		w := newWorld(t, program, script(at(program), steps(fakeagent.Step{Hear: true}, fakeagent.Step{Hear: true}, over(program), fakeagent.Step{Closed: true}, fakeagent.Step{Exit: &zero})))
		run := w.request(w.grant("SVA-12"))
		w.serve()
		w.waitFor(t, "the accept", func() bool { return w.accepted(run) != nil })
		first := w.write(run, "Use tabs, not spaces.")
		w.waitFor(t, "the first message taken", func() bool { return len(w.taken(run)) == 1 })
		second := w.write(run, "And add a test.")
		if end := w.waitEnd(t, run); end.State != wire.StateDone {
			t.Fatalf("the end %+v", end)
		}
		if got := w.taken(run); !slices.EqualFunc(got, [][]string{{first}, {second}}, slices.Equal) {
			t.Fatalf("taken %q", got)
		}
		heard := w.heard()
		if len(heard) != 2 || !strings.Contains(heard[0], "Use tabs, not spaces.") || !strings.Contains(heard[0], "from @bea") ||
			strings.Contains(heard[0], "add a test") || !strings.Contains(heard[1], "And add a test.") {
			t.Fatalf("heard %q", heard)
		}
		methods := w.eng.Methods(w.claimOf(run))
		if a, b, c := slices.Index(methods, "Accept"), slices.Index(methods, "Taken"), slices.Index(methods, "End"); a < 0 || a > b || b > c {
			t.Fatalf("in this order: %q", methods)
		}
		if n := len(w.starts()); n != 1 {
			t.Fatalf("%d starts", n)
		}
	})
}

// One message is on its way at a time: what is written before the program
// took it goes together in the next.
func TestWhatIsWrittenMeanwhileGoesInTheNextMessage(t *testing.T) {
	t.Parallel()
	eachProgram(t, func(t *testing.T, program string) {
		zero := 0
		gate := filepath.Join(t.TempDir(), "gate")
		w := newWorld(t, program, script(at(program), steps(fakeagent.Step{WaitFor: gate}, fakeagent.Step{Hear: true}, fakeagent.Step{Hear: true}, over(program), fakeagent.Step{Closed: true}, fakeagent.Step{Exit: &zero})))
		run := w.request(w.grant("SVA-12"))
		w.serve()
		w.waitFor(t, "the accept", func() bool { return w.accepted(run) != nil })
		a := w.write(run, "one")
		w.waitFor(t, "the first given", func() bool { return w.given() == 1 })
		b, c := w.write(run, "two"), w.write(run, "three")
		time.Sleep(10 * w.times.round)
		if n := w.given(); n != 1 {
			t.Fatalf("given %d times with one on its way", n)
		}
		open(t, gate)
		if end := w.waitEnd(t, run); end.State != wire.StateDone {
			t.Fatalf("the end %+v", end)
		}
		if got := w.taken(run); !slices.EqualFunc(got, [][]string{{a}, {b, c}}, slices.Equal) {
			t.Fatalf("taken %q, want %q then %q", got, a, []string{b, c})
		}
	})
}

// A message the program ended without taking is told as taken by nobody:
// it is the engine's to give the next run.
func TestAMessageNeverTakenIsNotToldAsTaken(t *testing.T) {
	t.Parallel()
	eachProgram(t, func(t *testing.T, program string) {
		one := 1
		gate := filepath.Join(t.TempDir(), "gate")
		w := newWorld(t, program, script(at(program), steps(fakeagent.Step{WaitFor: gate}, fakeagent.Step{Err: "boom"}, fakeagent.Step{Exit: &one})))
		run := w.request(w.grant("SVA-12"))
		w.serve()
		w.waitFor(t, "the accept", func() bool { return w.accepted(run) != nil })
		w.write(run, "Use tabs.")
		w.waitFor(t, "it given", func() bool { return w.given() == 1 })
		open(t, gate)
		if end := w.waitEnd(t, run); end.State != wire.StateFailed {
			t.Fatalf("the end %+v", end)
		}
		if got := w.taken(run); len(got) != 0 {
			t.Fatalf("taken %q", got)
		}
		if n := len(w.starts()); n != 1 {
			t.Fatalf("%d starts: one that worked is not started again", n)
		}
	})
}

// Nothing is given before the program took its task on (its prompt may
// yet go to another start), nor once a stop was asked.
func TestAMessageIsGivenOnlyToAnAgentAtWork(t *testing.T) {
	t.Parallel()
	gate := filepath.Join(t.TempDir(), "gate")
	w := newWorld(t, "claude", script(steps(working[0], fakeagent.Step{WaitFor: gate}, working[1], fakeagent.Step{Hear: true}, working[2])))
	run := w.request(w.grant("SVA-12"))
	w.serve()
	w.waitFor(t, "the start", func() bool { return len(w.starts()) == 1 })
	item := w.write(run, "Use tabs.")
	time.Sleep(10 * w.times.round)
	if n := len(w.eng.Of("Give")); n != 0 {
		t.Fatal("asked for before the program took its task on")
	}
	open(t, gate)
	w.waitFor(t, "it taken", func() bool { return len(w.taken(run)) == 1 })
	if got := w.taken(run)[0]; !slices.Equal(got, []string{item}) {
		t.Fatalf("taken %q", got)
	}
	w.ready(t)
	w.askStop(run, false)
	w.write(run, "Too late.")
	w.waitEnd(t, run)
	if got := w.heard(); len(got) != 1 {
		t.Fatalf("heard %q", got)
	}
}

// A secret of the run in what a person wrote is masked before the program
// is told it.
func TestAMessageIsMaskedAsAPromptIs(t *testing.T) {
	t.Parallel()
	zero := 0
	w := newWorld(t, "claude", script(at("claude"), steps(fakeagent.Step{Hear: true}, over("claude"), fakeagent.Step{Closed: true}, fakeagent.Step{Exit: &zero})))
	g := w.grant("SVA-12")
	run := w.request(g)
	w.serve()
	w.waitFor(t, "the accept", func() bool { return w.accepted(run) != nil })
	w.write(run, "Is it "+g.Token+"?")
	w.waitEnd(t, run)
	if got := w.heard(); len(got) != 1 || strings.Contains(got[0], g.Token) || !strings.Contains(got[0], "Is it") {
		t.Fatalf("heard %q", got)
	}
}

// In a chat what is said to the agent asks for an answer there at once, by
// a message of its own; on a task it asks for none.
func TestAMessageAtWorkIsAnsweredAtOnceInAChat(t *testing.T) {
	t.Parallel()
	items := []wire.Item{{Seq: 81, Type: "comment", Author: "@bea", Text: "Did you make a task of it?"}}
	answer := "Answer @bea now, before anything else you do: `quadit comment C-3 \"…\"`"
	chat, task := buildMessage("C-3", "bea", items, "a1b2"), buildMessage("SVA-12", "bea", items, "a1b2")
	if !strings.Contains(chat, answer) || !strings.Contains(chat, "> Did you make a task of it?") || strings.Contains(chat, "{") {
		t.Errorf("in a chat: %s", chat)
	}
	if strings.Contains(task, "quadit comment") || !strings.Contains(task, "> Did you make a task of it?") {
		t.Errorf("on a task: %s", task)
	}
	items[0].Question = "01a27e00-0000-7000-8000-000000000001"
	for key, said := range map[string]string{"C-3": answer, "SVA-12": "Act on them now"} {
		if got := buildMessage(key, "bea", items, "a1b2"); !strings.Contains(got, said) || !strings.Contains(got, "the question stays open") || strings.Contains(got, "{") {
			t.Errorf("on its question in %s: %s", key, got)
		}
	}
	items[0].Question = ""
	items[0].Type, items[0].Decision = "unclear", "01a27e00-0000-7000-8000-000000000001"
	if said := buildMessage("C-3", "bea", items, "a1b2"); strings.Contains(said, "quadit comment") {
		t.Errorf("a decision sent back is not answered by a message: %s", said)
	}
}
