package agent

import (
	"testing"
)

type heardInput struct{}

func (*heardInput) WriteLine([]byte) {}
func (*heardInput) Close()           {}

// What Claude Code or Codex said in a turn that ended before a check began
// another is no part of the answer; before a person's message, it is.
func TestATurnBeforeACheckIsNoAnswer(t *testing.T) {
	t.Parallel()
	for _, check := range []bool{true, false} {
		spec := RunSpec{}
		want := "All built."
		if !check {
			want = spec.final([]string{"Waiting.", "All built."})
		}

		claude := &claudeTalk{in: &heardInput{}, aside: 1} // a subagent at work keeps its input open
		claude.Begin(Message{ID: "p", Text: "Build."})
		claude.Line([]byte(`{"type":"result","subtype":"success","is_error":false,"result":"Waiting."}`))
		if !claude.Say(Message{ID: "m", Text: "Look.", Check: check}) {
			t.Fatal("Claude Code was not told")
		}
		claude.Line([]byte(`{"type":"user","isReplay":true,"uuid":"m","message":{"role":"user","content":"Look."}}`))
		claude.Line([]byte(`{"type":"result","subtype":"success","is_error":false,"result":"All built."}`))
		if got := spec.final(append(claude.answers, claude.result.Result)); got != want {
			t.Errorf("Claude Code, check %v: %q, want %q", check, got, want)
		}

		codex := Codex{}.Talk(spec, &heardInput{}).(*codexTalk)
		codex.final = "Waiting."
		if !codex.Say(Message{ID: "m", Text: "Look.", Check: check}) {
			t.Fatal("Codex was not told")
		}
		if got := spec.final(append(codex.answers, "All built.")); got != want {
			t.Errorf("Codex, check %v: %q, want %q", check, got, want)
		}
	}
}
