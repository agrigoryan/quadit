package runner

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// TestEachReaderTakesOnlyWhatItsEvidenceSays plays, for each case the
// evidence at the top of claude.go and codex.go leaves out, a stream
// written by hand.
func TestEachReaderTakesOnlyWhatItsEvidenceSays(t *testing.T) {
	t.Parallel()
	const (
		init       = `{"type":"system","subtype":"init","session_id":"11111111-1111-1111-1111-111111111111"}`
		said       = `{"type":"assistant","message":{"content":[{"type":"text","text":"Done it."}]}}`
		ok         = `{"type":"result","subtype":"success","is_error":false,"result":"Done it."}`
		subInit    = `{"type":"system","subtype":"init","session_id":"22222222-2222-2222-2222-222222222222","parent_tool_use_id":"toolu_1"}`
		subSaid    = `{"type":"assistant","parent_tool_use_id":"toolu_1","message":{"content":[{"type":"text","text":"sub"}]}}`
		subErr     = `{"type":"assistant","parent_tool_use_id":"toolu_1","error":"rate_limit","message":{"content":[]}}`
		subResult  = `{"type":"result","subtype":"success","is_error":false,"result":"sub","parent_tool_use_id":"toolu_1"}`
		threadA    = `{"type":"thread.started","thread_id":"33333333-3333-3333-3333-333333333333"}`
		turn       = `{"type":"turn.started"}`
		message    = `{"type":"item.completed","item":{"id":"item_1","type":"agent_message","text":"Done it."}}`
		completed  = `{"type":"turn.completed"}`
		turnFailed = `{"type":"turn.failed","error":{"message":"stream disconnected"}}`
	)
	cases := []struct {
		name     string
		program  agent.Program
		lines    []string
		exit     int
		want     agent.OutcomeKind
		accepted bool
		session  string
		final    string
	}{
		{"claude: a turn answered and a well-formed success", agent.ClaudeCode{}, []string{init, said, ok}, 0, agent.OutcomeOK, true, "11111111-1111-1111-1111-111111111111", "Done it."},
		{"claude: a result lacking is_error", agent.ClaudeCode{}, []string{init, said, `{"type":"result","subtype":"success","result":"Done it."}`}, 0, agent.OutcomeFailed, true, "", ""},
		{"claude: a result of another subtype", agent.ClaudeCode{}, []string{init, said, `{"type":"result","subtype":"error_max_turns","is_error":false,"result":""}`}, 0, agent.OutcomeFailed, true, "", ""},
		{"claude: a malformed result after a success", agent.ClaudeCode{}, []string{init, said, ok, `{"type":"result","subtype":"success","is_error":"no"}`}, 0, agent.OutcomeFailed, true, "", ""},
		{"claude: a success with a failing exit", agent.ClaudeCode{}, []string{init, said, ok}, 1, agent.OutcomeFailed, true, "", ""},
		{"claude: a subagent's init is not the session", agent.ClaudeCode{}, []string{subInit, init, said, ok}, 0, agent.OutcomeOK, true, "11111111-1111-1111-1111-111111111111", "Done it."},
		{"claude: a subagent's words are not the acceptance", agent.ClaudeCode{}, []string{init, subSaid}, 1, agent.OutcomeFailed, false, "", ""},
		{"claude: a subagent's error is not the run's", agent.ClaudeCode{}, []string{init, said, subErr, ok}, 0, agent.OutcomeOK, true, "", "Done it."},
		{"claude: a subagent's result is not the run's", agent.ClaudeCode{}, []string{init, said, subResult}, 0, agent.OutcomeFailed, true, "", ""},
		{"claude: a result alone, no turn", agent.ClaudeCode{}, []string{init, ok}, 0, agent.OutcomeOK, false, "", "Done it."},
		{"claude: a subagent's rejected rate limit is not the run's", agent.ClaudeCode{}, []string{init, said,
			`{"type":"rate_limit_event","parent_tool_use_id":"toolu_1","rate_limit_info":{"status":"rejected"}}`, ok}, 0, agent.OutcomeOK, true, "", "Done it."},
		{"claude: an empty message is not the acceptance", agent.ClaudeCode{}, []string{init, `{"type":"assistant","message":{}}`,
			`{"type":"assistant","message":{"content":[]}}`}, 1, agent.OutcomeFailed, false, "", ""},
		{"codex: an answer of an earlier turn is not a later turn's", agent.Codex{}, []string{threadA, turn, message, completed, turn,
			`{"type":"item.completed","item":{"id":"item_2","type":"reasoning","text":"thinking"}}`, completed}, 0, agent.OutcomeOK, true, "", ""},
		{"codex: an item after the turn completed is not the acceptance", agent.Codex{}, []string{threadA, turn, completed, message}, 0, agent.OutcomeOK, false, "", ""},
		{"codex: a message of a phase not known is not the answer", agent.Codex{}, []string{threadA, turn,
			`{"type":"item.completed","item":{"id":"item_1","type":"agent_message","phase":"aside","text":"Hmm."}}`, completed}, 0, agent.OutcomeOK, true, "", ""},
		{"codex: a turn completed", agent.Codex{}, []string{threadA, turn, message, completed}, 0, agent.OutcomeOK, true, "33333333-3333-3333-3333-333333333333", "Done it."},
		{"codex: a turn failed after it completed", agent.Codex{}, []string{threadA, turn, message, completed, turnFailed}, 0, agent.OutcomeFailed, true, "", ""},
		{"codex: a turn started again with no end", agent.Codex{}, []string{threadA, turn, message, completed, turn}, 0, agent.OutcomeFailed, true, "", ""},
		{"codex: an empty item is not the acceptance", agent.Codex{}, []string{threadA, turn, `{"type":"item.started","item":{}}`}, 1, agent.OutcomeFailed, false, "", ""},
		{"codex: an unknown item is not the acceptance", agent.Codex{}, []string{threadA, turn, `{"type":"item.completed","item":{"id":"item_0","type":"novelty"}}`}, 1, agent.OutcomeFailed, false, "", ""},
		{"codex: an item before the turn is not the acceptance", agent.Codex{}, []string{threadA, message}, 1, agent.OutcomeFailed, false, "", ""},
		{"codex: a phase-less message a tool followed is not the answer", agent.Codex{}, []string{threadA, turn, message,
			`{"type":"item.started","item":{"id":"item_2","type":"command_execution","command":"make"}}`, completed}, 0, agent.OutcomeOK, true, "", ""},
		{"codex: a final answer a tool followed stays the answer", agent.Codex{}, []string{threadA, turn,
			`{"type":"item.completed","item":{"id":"item_1","type":"agent_message","phase":"final_answer","text":"Done it."}}`,
			`{"type":"item.started","item":{"id":"item_2","type":"command_execution","command":"make"}}`, completed}, 0, agent.OutcomeOK, true, "", "Done it."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			reader := c.program.Reader(agent.RunSpec{Folder: "/p/game", Now: time.Now})
			accepted, session := false, ""
			for _, line := range c.lines {
				for _, ev := range reader.Line([]byte(line)) {
					switch ev := ev.(type) {
					case agent.TurnTaken:
						accepted = true
					case agent.SessionSaid:
						if session == "" {
							session = ev.Session
						}
					}
				}
			}
			out := reader.End(c.exit, nil)
			if out.Kind != c.want || accepted != c.accepted || c.session != "" && session != c.session || out.Final != c.final {
				t.Fatalf("read as %d (%s), accepted %v, session %q, final %q", out.Kind, out.Detail, accepted, session, out.Final)
			}
		})
	}
}

func TestAProgramThatEndsWellWithoutTakingTheTaskOnIsNotDone(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-recorded-compaction", 0, ""))
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	end := w.srv.waitEnd(t, run)
	if r := w.srv.run(run); end.State != wire.StateFailed || end.Reason != wire.ReasonProgramError || !strings.Contains(end.Final, "without taking the task on") || r.accepted != nil {
		t.Fatalf("the end %+v, accepted %+v", end, r.accepted)
	}
}

func TestAnAnswerCutIsCutBetweenCharacters(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", agent.MaxFinal-1) + "é and more"
	for _, p := range []agent.Program{agent.ClaudeCode{}, agent.Codex{}} {
		reader := p.Reader(agent.RunSpec{Now: time.Now})
		quoted, _ := json.Marshal(long)
		lines := map[string][]string{
			"claude": {`{"type":"assistant","message":{"content":[{"type":"text","text":"x"}]}}`, `{"type":"result","subtype":"success","is_error":false,"result":` + string(quoted) + `}`},
			"codex": {`{"type":"turn.started"}`, `{"type":"item.completed","item":{"id":"i","type":"agent_message","phase":"final_answer","text":` + string(quoted) + `}}`,
				`{"type":"turn.completed"}`},
		}[p.Name()]
		for _, line := range lines {
			reader.Line([]byte(line))
		}
		out := reader.End(0, nil)
		if out.Kind != agent.OutcomeOK || !utf8.ValidString(out.Final) || len(out.Final) != agent.MaxFinal-1 {
			t.Fatalf("%s: %d, %d bytes, valid %v", p.Name(), out.Kind, len(out.Final), utf8.ValidString(out.Final))
		}
	}
}

func TestALineNotInUTF8OrLostIsUnreadableAndTakesBackAnEnd(t *testing.T) {
	t.Parallel()
	for _, p := range []agent.Program{agent.ClaudeCode{}, agent.Codex{}} {
		lines := map[string][]string{
			"claude": {`{"type":"assistant","message":{"content":[{"type":"text","text":"x"}]}}`, `{"type":"result","subtype":"success","is_error":false,"result":"Done."}`},
			"codex":  {`{"type":"turn.started"}`, `{"type":"item.completed","item":{"id":"i","type":"agent_message","text":"Done."}}`, `{"type":"turn.completed"}`},
		}[p.Name()]
		for _, last := range [][]byte{[]byte("{\"type\":\"result\",\"result\":\"\xff\"}"), nil} {
			reader := p.Reader(agent.RunSpec{Now: time.Now})
			for _, line := range lines {
				reader.Line([]byte(line))
			}
			if last == nil {
				reader.Lost()
			} else if evs := reader.Line(last); len(evs) != 1 || evs[0] != agent.Event(agent.UnreadableLine{}) {
				t.Fatalf("%s: a line not in UTF-8 read as %+v", p.Name(), evs)
			}
			if out := reader.End(0, nil); out.Kind == agent.OutcomeOK {
				t.Fatalf("%s: done, though a line after its end could not be read", p.Name())
			}
		}
	}
}

func TestCodexForgetsAToolOnceBothItsEdgesWereSeen(t *testing.T) {
	t.Parallel()
	r := agent.Codex{}.Reader(agent.RunSpec{Now: time.Now}).(*agent.CodexReader)
	r.Line([]byte(`{"type":"turn.started"}`))
	begun := 0
	for i := range 5000 {
		for _, edge := range []string{"started", "completed"} {
			for _, ev := range r.Line(fmt.Appendf(nil, `{"type":"item.%s","item":{"id":"item_%d","type":"command_execution"}}`, edge, i)) {
				if _, ok := ev.(agent.ToolBegun); ok {
					begun++
				}
			}
		}
	}
	if begun != 5000 || len(r.Begun) != 0 {
		t.Fatalf("%d tools begun, %d kept", begun, len(r.Begun))
	}
}

func TestTheLinesQueuedAreBoundedAndHoldTheReaderBack(t *testing.T) {
	t.Parallel()
	q := agent.NewLineQueue()
	q.Most = 100
	q.Add(agent.OutputLine{Text: make([]byte, 80)})
	added := make(chan struct{})
	go func() {
		q.Add(agent.OutputLine{Text: make([]byte, 80)})
		close(added)
	}()
	select {
	case <-added:
		t.Fatal("a line queued past the bound")
	case <-time.After(50 * time.Millisecond):
	}
	if _, ok := q.Next(); !ok {
		t.Fatal("no line")
	}
	<-added
}

func TestTheLinesQueuedAreBoundedInNumberToo(t *testing.T) {
	t.Parallel()
	q := agent.NewLineQueue()
	q.MostLines = 3
	for range 3 {
		q.Add(agent.OutputLine{})
	}
	added := make(chan struct{})
	go func() {
		q.Add(agent.OutputLine{})
		close(added)
	}()
	select {
	case <-added:
		t.Fatal("an empty line queued past the bound")
	case <-time.After(50 * time.Millisecond):
	}
	q.Next()
	<-added
}

func TestCodexKeepsNoHugeToolID(t *testing.T) {
	t.Parallel()
	r := agent.Codex{}.Reader(agent.RunSpec{Now: time.Now}).(*agent.CodexReader)
	r.Line([]byte(`{"type":"turn.started"}`))
	huge := strings.Repeat("x", 100000)
	r.Line([]byte(`{"type":"item.started","item":{"id":"` + huge + `","type":"command_execution"}}`))
	for k := range r.Begun {
		if len(k) > 64 {
			t.Fatalf("an id of %d bytes kept", len(k))
		}
	}
	events := r.Line([]byte(`{"type":"item.completed","item":{"id":"` + huge + `","type":"command_execution"}}`))
	if len(events) != 1 || len(events[0].(agent.ToolEnded).ID) > 64 || len(r.Begun) != 0 {
		t.Fatalf("the second edge read as %#v, %d kept", events, len(r.Begun))
	}
}

func TestAQueueLetGoOfWakesTheReaderWaitingForRoomAndSaysLinesWereLost(t *testing.T) {
	t.Parallel()
	q := agent.NewLineQueue()
	q.Most = 100
	q.Add(agent.OutputLine{Text: make([]byte, 80)})
	added := make(chan struct{})
	go func() {
		q.Add(agent.OutputLine{Text: make([]byte, 80)})
		close(added)
	}()
	eventually(t, "the reader waiting", q.Full)
	q.Abandon()
	select {
	case <-added:
	case <-time.After(time.Second):
		t.Fatal("the reader still waits")
	}
	if _, ok := q.Next(); ok {
		t.Fatal("a line given after the queue was let go of")
	}
	if !q.Lost() {
		t.Fatal("the lines left are not said lost")
	}
}
