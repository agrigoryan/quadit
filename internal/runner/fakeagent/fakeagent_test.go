package fakeagent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The prompt is the first text given, the messages those after it, each
// under the id it came with, until the input is closed.
func TestTheFakeHearsAsEachProgramIsSpokenTo(t *testing.T) {
	for _, c := range []struct {
		which   string
		args    []string
		lines   string
		session string
	}{
		{"claude", []string{"-p", "--session-id", "S1", "--name", "K"},
			`{"type":"user","uuid":"a","message":{"role":"user","content":"Do it."}}` + "\n" + `{"type":"user","uuid":"b","message":{"role":"user","content":"And this."}}` + "\n", "S1"},
		{"claude", []string{"-p", "--resume", "S2"},
			`{"type":"user","uuid":"a","message":{"role":"user","content":"Do it."}}` + "\n" + `{"type":"user","uuid":"b","message":{"role":"user","content":"And this."}}` + "\n", "S2"},
		{"codex", []string{"app-server"},
			`{"method":"initialized"}` + "\n" + `{"id":1,"method":"thread/resume","params":{"threadId":"S3"}}` + "\n" +
				`{"id":2,"method":"turn/start","params":{"clientUserMessageId":"a","input":[{"type":"text","text":"Do it."}]}}` + "\n" +
				`{"id":3,"method":"turn/steer","params":{"clientUserMessageId":"b","input":[{"type":"text","text":"And this."}]}}` + "\n", "S3"},
		{"agy", []string{"acp"},
			`{"id":2,"method":"session/resume","params":{"sessionId":"S4"}}` + "\n" + `{"id":"a","method":"session/prompt","params":{"prompt":[{"type":"text","text":"Do it."}]}}` + "\n" +
				`{"id":"b","method":"session/prompt","params":{"prompt":[{"type":"text","text":"And this."}]}}` + "\n", "S4"},
	} {
		talk := listen(c.which, c.args, strings.NewReader(c.lines))
		prompt, _ := talk.next()
		more, _ := talk.next()
		if _, open := talk.next(); open || prompt.text != "Do it." || strings.Trim(prompt.id, `"`) != "a" || more.text != "And this." || strings.Trim(more.id, `"`) != "b" || talk.session != c.session {
			t.Fatalf("%s: heard %+v, then %+v, in %q", c.which, prompt, more, talk.session)
		}
	}
}

func TestEachStartPlaysItsOwnScriptAndTheLastOneAfter(t *testing.T) {
	scripts := filepath.Join(t.TempDir(), "scripts.json")
	_ = os.WriteFile(scripts, []byte(`[[{"out":"one"}],[{"out":"two"}]]`), 0o600)
	t.Setenv("FAKEAGENT_SCRIPTS", scripts)
	for _, want := range []string{"one", "two", "two"} {
		if got := script(claimStart(scripts)); len(got) != 1 || got[0].Out != want {
			t.Fatalf("got %+v, want %s", got, want)
		}
	}
}

func TestAWindowsFolderGoesIntoAJSONLineEscaped(t *testing.T) {
	if got := inJSON(`C:\work\game "x"`); got != `C:\\work\\game \"x\"` {
		t.Fatalf("%s", got)
	}
}
