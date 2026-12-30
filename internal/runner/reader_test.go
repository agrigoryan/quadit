package runner

import (
	"encoding/json"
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
		init      = `{"type":"system","subtype":"init","session_id":"11111111-1111-1111-1111-111111111111"}`
		said      = `{"type":"assistant","message":{"content":[{"type":"text","text":"Done it."}]}}`
		ok        = `{"type":"result","subtype":"success","is_error":false,"result":"Done it."}`
		subInit   = `{"type":"system","subtype":"init","session_id":"22222222-2222-2222-2222-222222222222","parent_tool_use_id":"toolu_1"}`
		subSaid   = `{"type":"assistant","parent_tool_use_id":"toolu_1","message":{"content":[{"type":"text","text":"sub"}]}}`
		subErr    = `{"type":"assistant","parent_tool_use_id":"toolu_1","error":"rate_limit","message":{"content":[]}}`
		subResult = `{"type":"result","subtype":"success","is_error":false,"result":"sub","parent_tool_use_id":"toolu_1"}`
	)
	var (
		turn       = codexTurn("t1", "inProgress")
		message    = codexItem("completed", `"id":"i1","type":"agentMessage","text":"Done it."`)
		final      = codexItem("completed", `"id":"i1","type":"agentMessage","phase":"final_answer","text":"Done it."`)
		command    = codexItem("started", `"id":"i2","type":"commandExecution","command":"make"`)
		completed  = codexTurn("t1", "completed")
		turnFailed = codexTurn("t1", "failed")
	)
	codex := func(lines ...string) []string { return append(codexOpening(), lines...) }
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
		{"codex: an answer of an earlier turn is not a later turn's", agent.Codex{}, codex(turn, message, completed, codexTurn("t2", "inProgress"),
			codexItem("completed", `"id":"i2","type":"reasoning"`), codexTurn("t2", "completed")), 0, agent.OutcomeOK, true, "", ""},
		{"codex: an item after the turn completed is not the acceptance", agent.Codex{}, codex(turn, completed, message), 0, agent.OutcomeOK, false, "", ""},
		{"codex: a message of a phase not known is not the answer", agent.Codex{}, codex(turn,
			codexItem("completed", `"id":"i1","type":"agentMessage","phase":"aside","text":"Hmm."`), completed), 0, agent.OutcomeOK, true, "", ""},
		{"codex: a turn completed", agent.Codex{}, codex(turn, message, completed), 0, agent.OutcomeOK, true, codexThread, "Done it."},
		{"codex: a turn completed and a failing exit", agent.Codex{}, codex(turn, message, completed), 1, agent.OutcomeFailed, true, "", ""},
		{"codex: a turn failed after it completed", agent.Codex{}, codex(turn, message, completed, turnFailed), 0, agent.OutcomeFailed, true, "", ""},
		{"codex: a turn interrupted", agent.Codex{}, codex(turn, message, codexTurn("t1", "interrupted")), 0, agent.OutcomeFailed, true, "", ""},
		{"codex: a turn started again with no end", agent.Codex{}, codex(turn, message, completed, codexTurn("t2", "inProgress")), 0, agent.OutcomeFailed, true, "", ""},
		{"codex: an empty item is not the acceptance", agent.Codex{}, codex(turn, codexItem("started", "")), 1, agent.OutcomeFailed, false, "", ""},
		{"codex: an unknown item is not the acceptance", agent.Codex{}, codex(turn, codexItem("completed", `"id":"i0","type":"novelty"`)), 1, agent.OutcomeFailed, false, "", ""},
		{"codex: the prompt told again is not the acceptance", agent.Codex{}, codex(turn, codexItem("started", `"id":"i0","type":"userMessage"`)), 1, agent.OutcomeFailed, false, "", ""},
		{"codex: another thread's item and end are not the run's", agent.Codex{}, codex(turn, strings.Replace(message, codexThread, "other", 1),
			strings.Replace(completed, codexThread, "other", 1)), 0, agent.OutcomeFailed, false, "", ""},
		{"codex: skills that cannot be read end it", agent.Codex{}, []string{`{"id":1,"result":{}}`, `{"id":2,"error":{"message":"no such method"}}`}, 0, agent.OutcomeFailed, false, "", ""},
		{"codex: a phase-less message a tool followed is not the answer", agent.Codex{}, codex(turn, message, command, completed), 0, agent.OutcomeOK, true, "", ""},
		{"codex: a final answer a tool followed stays the answer", agent.Codex{}, codex(turn, final, command, completed), 0, agent.OutcomeOK, true, "", "Done it."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			reader := reading(c.program, agent.RunSpec{Folder: "/p/game"})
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
	run := w.request(w.grant("SVA-12"))
	w.serve()
	end := w.waitEnd(t, run)
	if end.State != wire.StateFailed || end.Reason != wire.ReasonProgramError || !strings.Contains(end.Final, "without taking the task on") || w.accepted(run) != nil {
		t.Fatalf("the end %+v, accepted %+v", end, w.accepted(run))
	}
}

func TestAnAnswerCutIsCutBetweenCharacters(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", agent.MaxFinal-1) + "é and more"
	for _, p := range everyProgram() {
		reader := reading(p, agent.RunSpec{})
		quoted, _ := json.Marshal(long)
		lines := map[string][]string{
			"claude": {`{"type":"assistant","message":{"content":[{"type":"text","text":"x"}]}}`, `{"type":"result","subtype":"success","is_error":false,"result":` + string(quoted) + `}`},
			"codex": append(codexOpening(), codexTurn("t1", "inProgress"),
				codexItem("completed", `"id":"i","type":"agentMessage","phase":"final_answer","text":`+string(quoted)), codexTurn("t1", "completed")),
			"agy": append(agyOpening(), agyWords("step-1", string(quoted)), agyDone),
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
	for _, p := range everyProgram() {
		lines := map[string][]string{
			"claude": {`{"type":"assistant","message":{"content":[{"type":"text","text":"x"}]}}`, `{"type":"result","subtype":"success","is_error":false,"result":"Done."}`},
			"codex":  append(codexOpening(), codexTurn("t1", "inProgress"), codexItem("completed", `"id":"i","type":"agentMessage","text":"Done."`), codexTurn("t1", "completed")),
			"agy":    append(agyOpening(), agyWords("step-1", `"Done."`), agyDone),
		}[p.Name()]
		for _, last := range [][]byte{[]byte("{\"type\":\"result\",\"result\":\"\xff\"}"), nil} {
			reader := reading(p, agent.RunSpec{})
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

// A tool's second edge begins nothing again, and is forgotten: the same id
// later is another call. No id of any length is told whole.
func TestCodexBeginsAToolOnceAndTellsNoHugeID(t *testing.T) {
	t.Parallel()
	r := begunCodex(agent.RunSpec{})
	huge := strings.Repeat("x", 100000)
	for range 2 {
		var ids []string
		for _, edge := range []string{"started", "started", "completed"} {
			for _, ev := range r.Line([]byte(codexItem(edge, `"id":"`+huge+`","type":"commandExecution"`))) {
				switch ev := ev.(type) {
				case agent.ToolBegun:
					ids = append(ids, "begun "+ev.ID)
				case agent.ToolEnded:
					ids = append(ids, "ended "+ev.ID)
				}
			}
		}
		if len(ids) != 2 || len(ids[0]) > 70 || strings.TrimPrefix(ids[0], "begun ") != strings.TrimPrefix(ids[1], "ended ") {
			t.Fatalf("one call read as %.200q", ids)
		}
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
