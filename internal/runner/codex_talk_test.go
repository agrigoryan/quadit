package runner

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/agent"
)

// asked keeps what a talk writes to its program.
type asked struct {
	lines  []map[string]any
	closed bool
}

func (a *asked) WriteLine(line []byte) {
	var l map[string]any
	_ = json.Unmarshal(line, &l) // what is no JSON shows as an empty line
	a.lines = append(a.lines, l)
}

func (a *asked) Close() { a.closed = true }

// methods are the requests written so far, by method.
func (a *asked) methods() []string {
	var out []string
	for _, l := range a.lines {
		method, _ := l["method"].(string)
		out = append(out, method)
	}
	return out
}

// params are those of the last request.
func (a *asked) params() map[string]any {
	params, _ := a.lines[len(a.lines)-1]["params"].(map[string]any)
	return params
}

// Codex is told a key before anything that needs a sign-in; is given the
// run's folder (so the project's settings count) and each of the person's
// skills switched off, the project's and Codex's own left on; then the
// prompt.
func TestCodexIsOpenedWithNothingOfThePersons(t *testing.T) {
	t.Parallel()
	in := &asked{}
	talk := agent.Codex{}.Talk(agent.RunSpec{Folder: "/p/game", APIKey: "sk-1", Effort: "high"}, in)
	talk.Begin(agent.Message{ID: "prompt", Text: "Draw the boss."})
	if got := in.methods(); !slices.Equal(got, []string{"initialize", "initialized", "account/login/start"}) {
		t.Fatalf("before the key was taken: %q", got)
	}
	if p := in.params(); p["type"] != "apiKey" || p["apiKey"] != "sk-1" {
		t.Fatalf("the key: %v", p)
	}
	talk.Line([]byte(`{"id":1,"result":{}}`))
	talk.Line([]byte(`{"id":2,"result":{"type":"apiKey"}}`))
	if got := in.methods()[3:]; !slices.Equal(got, []string{"skills/list"}) {
		t.Fatalf("after it: %q", got)
	}
	talk.Line([]byte(`{"id":3,"result":{"data":[{"skills":[{"path":"/Users/ann/.agents/skills/rex/SKILL.md","scope":"user"},
		{"path":"/p/game/.agents/skills/draw/SKILL.md","scope":"repo"},{"path":"/d/skills/.system/x/SKILL.md","scope":"system"}]}]}}`))
	if got := in.methods()[4:]; !slices.Equal(got, []string{"thread/start"}) {
		t.Fatalf("after the skills: %q", got)
	}
	p := in.params()
	config, _ := json.Marshal(p["config"])
	if want := `{"model_reasoning_effort":"high","projects":{"/p/game":{"trust_level":"trusted"}},"skills":{"config":[{"enabled":false,"path":"/Users/ann/.agents/skills/rex/SKILL.md"}]}}`; p["cwd"] != "/p/game" || string(config) != want {
		t.Fatalf("the thread: %v, %s", p, config)
	}
	talk.Line([]byte(`{"id":4,"result":{"thread":{"id":"` + codexThread + `"},"model":"gpt-x"}}`))
	if got := in.methods()[5:]; !slices.Equal(got, []string{"turn/start"}) || in.params()["threadId"] != codexThread {
		t.Fatalf("the prompt: %q, %v", got, in.params())
	}
}

// A message given while a turn goes on is steered into it; refused, it
// waits for that turn's end and begins one of its own; and the input is
// let go of only once nothing waits.
func TestCodexTakesAMessageInItsTurnOrTheNext(t *testing.T) {
	t.Parallel()
	in := &asked{}
	talk := agent.Codex{}.Talk(agent.RunSpec{Folder: "/p/game"}, in)
	talk.Begin(agent.Message{ID: "prompt", Text: "Draw the boss."})
	for _, line := range append(codexOpening(), codexTurn("t1", "inProgress")) {
		talk.Line([]byte(line))
	}
	if !talk.Say(agent.Message{ID: "m1", Text: "Red."}) {
		t.Fatal("not taken while it works")
	}
	if got := in.methods()[len(in.lines)-1]; got != "turn/steer" || in.params()["expectedTurnId"] != "t1" {
		t.Fatalf("a message: %s %v", got, in.params())
	}
	talk.Line([]byte(`{"id":5,"error":{"message":"no active turn to steer"}}`))
	if in.closed {
		t.Fatal("let go of with a message waiting")
	}
	talk.Line([]byte(codexTurn("t1", "completed")))
	if got := in.methods()[len(in.lines)-1]; got != "turn/start" || in.closed {
		t.Fatalf("after the turn: %s, closed %v", got, in.closed)
	}
	talk.Line([]byte(`{"id":6,"result":{"turn":{"id":"t2"}}}`))
	events := talk.Line([]byte(codexItem("started", `"id":"u","type":"userMessage","clientId":"m1"`)))
	if len(events) != 1 || events[0] != (agent.MessageTaken{ID: "m1"}) {
		t.Fatalf("taken: %v", events)
	}
	talk.Line([]byte(codexTurn("t2", "completed")))
	if !in.closed {
		t.Fatal("kept open with nothing waiting")
	}
	if talk.Say(agent.Message{ID: "m2", Text: "Late."}) {
		t.Fatal("a message taken once its work was over")
	}
}
