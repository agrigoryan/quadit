package runner

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/masker"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// streamLine is a stream_event of a message (no id: "") under a parent
// ("" the agent).
func streamLine(parent, message, event string) string {
	p := "null"
	if parent != "" {
		p = `"` + parent + `"`
	}
	id := ""
	if message != "" {
		id = `"api_message_id":"` + message + `",`
	}
	return `{"type":"stream_event",` + id + `"parent_tool_use_id":` + p + `,"event":` + event + `}`
}

func messageStart(id string, output int) string {
	return `{"type":"message_start","message":{"id":"` + id + `","model":"m","usage":{"input_tokens":1,"output_tokens":` + strconv.Itoa(output) + `}}}`
}

func blockStart(index int, kind string) string {
	return `{"type":"content_block_start","index":` + strconv.Itoa(index) + `,"content_block":{"type":"` + kind + `"}}`
}

func textDelta(index int, text string) string {
	return `{"type":"content_block_delta","index":` + strconv.Itoa(index) + `,"delta":{"type":"text_delta","text":"` + text + `"}}`
}

func wholeText(message, text string) string {
	return `{"type":"assistant","message":{"id":"` + message + `","content":[{"type":"text","text":"` + text + `"}]}}`
}

// readLines reads lines through Claude Code's reader into a transcript,
// taking a write after each, and gives the items as the server would
// hold them.
func readLines(t *testing.T, lines ...string) []wire.RunItem {
	t.Helper()
	reader := agent.ClaudeCode{}.Reader(agent.RunSpec{Now: time.Now})
	tr := newPlainTranscript()
	for _, line := range lines {
		tr.said(reader.Line([]byte(line)))
	}
	return transcriptOf(tr)
}

// A message the program begins again (a retry, a new id) leaves the text
// it was saying ended as it got, and a late word of the old one is not
// the new one's; a message with no id is read whole only; a subagent's
// stream and the agent's, of one id, are two texts.
func TestTextsBeingSaidAreTheirMessagesOwn(t *testing.T) {
	t.Parallel()
	items := readLines(t,
		streamLine("", "msg_a", messageStart("msg_a", 1)), streamLine("", "msg_a", blockStart(0, "text")), streamLine("", "msg_a", textDelta(0, "Half")),
		streamLine("", "msg_b", messageStart("msg_b", 1)), streamLine("", "msg_b", blockStart(0, "text")), streamLine("", "msg_b", textDelta(0, "Whole ")),
		streamLine("", "msg_a", textDelta(0, "late")), streamLine("", "msg_b", textDelta(0, "answer")), wholeText("msg_b", "Whole answer."),
	)
	if said := itemsSaid(items); strings.Join(said, "|") != "text ok Half|text ok Whole answer." {
		t.Fatalf("a retried message: %q", said)
	}
	items = readLines(t,
		streamLine("", "", `{"type":"message_start","message":{"model":"m"}}`), streamLine("", "", blockStart(0, "text")), streamLine("", "", textDelta(0, "No id")),
		`{"type":"assistant","message":{"content":[{"type":"text","text":"No id, whole."}]}}`,
	)
	if said := itemsSaid(items); strings.Join(said, "|") != "text ok No id, whole." {
		t.Fatalf("a message with no id: %q", said)
	}
	items = readLines(t,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_a","name":"Agent","input":{"description":"Help"}}]}}`,
		streamLine("", "msg_1", messageStart("msg_1", 1)), streamLine("", "msg_1", blockStart(0, "text")), streamLine("", "msg_1", textDelta(0, "Mine")),
		streamLine("toolu_a", "msg_1", messageStart("msg_1", 1)), streamLine("toolu_a", "msg_1", blockStart(0, "text")), streamLine("toolu_a", "msg_1", textDelta(0, "Its")),
		strings.Replace(wholeText("msg_1", "Its own."), `{"type":"assistant",`, `{"type":"assistant","parent_tool_use_id":"toolu_a",`, 1), wholeText("msg_1", "Mine too."),
	)
	if said := itemsSaid(items); strings.Join(said, "|") != "subagent:Agent running Help|text ok Mine too.|text ok Its own." || items[2].Parent != items[0].Ordinal {
		t.Fatalf("two parents, one id: %q", said)
	}
}

// A thinking shows running from its start, and its whole ends the same
// item ok, for as long as the program says; one left running at the end
// ends ok.
func TestAThinkingRunsFromItsStart(t *testing.T) {
	t.Parallel()
	reader := agent.ClaudeCode{}.Reader(agent.RunSpec{Now: time.Now})
	tr := newPlainTranscript()
	var seen []string
	for _, line := range recordedLines(t, "claude-recorded-partial") {
		tr.said(reader.Line([]byte(line)))
		if w, ok := tr.take(); ok {
			for _, it := range w.Items {
				if it.Kind == wire.ItemThinking {
					seen = append(seen, itemLine(it))
				}
			}
			tr.sent(w)
		}
	}
	if strings.Join(seen, "|") != "1 thinking running|1 thinking ok ms=138" {
		t.Fatalf("the thinking written as %q", seen)
	}
	items := readLines(t, streamLine("", "msg_1", messageStart("msg_1", 1)), streamLine("", "msg_1", blockStart(0, "thinking")))
	tr = newPlainTranscript()
	reader = agent.ClaudeCode{}.Reader(agent.RunSpec{Now: time.Now})
	for _, line := range []string{streamLine("", "msg_1", messageStart("msg_1", 1)), streamLine("", "msg_1", blockStart(0, "thinking"))} {
		tr.said(reader.Line([]byte(line)))
	}
	tr.endOpen()
	if ended := transcriptOf(tr); len(items) != 1 || items[0].State != wire.ItemRunning || len(ended) != 1 || ended[0].State != wire.ItemOK {
		t.Fatalf("running %+v, at the end %+v", items, ended)
	}
}

// Each message's usage is counted once, as far as its lines tell it: two
// messages said at once are not mixed up, a message's end adds to that
// message alone, and a later whole line telling more counts the more.
func TestUsageIsEachMessagesOwn(t *testing.T) {
	t.Parallel()
	reader := agent.ClaudeCode{}.Reader(agent.RunSpec{Now: time.Now})
	tr := newPlainTranscript()
	tr.workIn("/home/p/game", true)
	for _, line := range []string{
		streamLine("", "msg_a", messageStart("msg_a", 5)),
		streamLine("", "msg_b", messageStart("msg_b", 7)),
		`{"type":"assistant","message":{"id":"msg_a","model":"m","content":[{"type":"text","text":"A"}],"usage":{"input_tokens":1,"output_tokens":5}}}`,
		streamLine("", "msg_a", `{"type":"message_delta","usage":{"input_tokens":1,"output_tokens":50}}`),
		`{"type":"assistant","message":{"id":"msg_b","model":"m","content":[{"type":"text","text":"B"}],"usage":{"input_tokens":1,"output_tokens":40}}}`,
	} {
		tr.said(reader.Line([]byte(line)))
	}
	if u := tr.usageNow(); u.InputTokens != 2 || u.OutputTokens != 90 {
		t.Fatalf("the usage %+v, want 2 in and 50+40 out", u)
	}
}

// What is held stays bounded with texts being said: past MaxHeld (the
// texts counted in), nothing more of a text is kept, and a text cut once
// takes nothing more, which would leave a hole.
func TestTextsBeingSaidAreHeldWithinTheBound(t *testing.T) {
	t.Parallel()
	tr := newPlainTranscript()
	chunk := strings.Repeat("a", 64<<10)
	for i := range 400 {
		for range 3 {
			tr.said([]agent.Event{agent.TextGrew{ID: strconv.Itoa(i), Text: chunk}})
		}
	}
	tr.mu.Lock()
	held, cut := tr.heldBytes+tr.growingBytes, 0
	for _, g := range tr.growing {
		if g.cut {
			cut++
		}
	}
	tr.mu.Unlock()
	if held > wire.MaxHeld+(64<<10) || cut < 300 {
		t.Fatalf("%d bytes held, %d texts cut", held, cut)
	}
	tr = newPlainTranscript()
	tr.said([]agent.Event{agent.TextGrew{ID: "a", Text: strings.Repeat("b", wire.MaxGrowing-1) + "é"}, agent.TextGrew{ID: "a", Text: "c"}})
	w, _ := tr.take()
	if body := w.Items[0].Body; !w.Items[0].Meta.Cut || strings.HasSuffix(body, "c") || len(body) > wire.MaxTextBody {
		t.Fatalf("after a cut: %d bytes ending %q", len(body), body[len(body)-3:])
	}
}

// While a refused write is cut in halves, a text growing all along does
// not take the place of the rest: what the server took is no suspect.
func TestARefusedWriteIsSplitPastATextBeingSaid(t *testing.T) {
	t.Parallel()
	tr := newPlainTranscript()
	tr.said([]agent.Event{agent.TextGrew{ID: "a", Text: "Going"}})
	for i := range 4 {
		tr.said([]agent.Event{agent.ToolBegun{ID: strconv.Itoa(i), Call: agent.ToolCall{Tool: "Bash", Class: agent.ToolCommand, Command: "ls"}}, agent.ToolEnded{ID: strconv.Itoa(i)}})
	}
	bad, took := 4, map[int]bool{}
	for range 20 {
		w, ok := tr.take()
		if !ok {
			break
		}
		refused := false
		for _, it := range w.Items {
			refused = refused || it.Ordinal == bad
		}
		if refused {
			tr.refused(w)
		} else {
			for _, it := range w.Items {
				took[it.Ordinal] = took[it.Ordinal] || it.Kind == wire.ItemTool || it.Kind == wire.ItemNotice
			}
			tr.sent(w)
		}
		tr.said([]agent.Event{agent.TextGrew{ID: "a", Text: " on"}})
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.held[bad] != nil || !took[2] || !took[3] || !took[5] || !took[6] || took[bad] || tr.suspects != nil || tr.writeMost != wire.MaxItemsWrite {
		t.Fatalf("the refused item held %v, taken %v, suspects %v", tr.held[bad] != nil, took, tr.suspects)
	}
}

// A text being said shows no secret's first letters, at its end or at
// the display's cut; one that ended (the program stopped) is shown whole,
// masked, as it ended, and is the run's last words; a word split in the
// log is no secret there: a delta is logged as its size.
func TestATextBeingSaidKeepsSecretsAtItsEdges(t *testing.T) {
	t.Parallel()
	const secret = "qd_0123456789abcdef"
	newTr := func() *transcript {
		return newTranscript(1, func(s string) string { return strings.ReplaceAll(s, secret, "[run token]") },
			func(s string) string { return masker.HeldBack(s, secret) }, time.Now)
	}
	tr := newTr()
	tr.said([]agent.Event{agent.TextGrew{ID: "a", Text: strings.Repeat("a", wire.MaxTextBody-6) + " qd_0123456"}})
	if w, _ := tr.take(); strings.Contains(w.Items[0].Body, "qd_") {
		t.Fatalf("the cut shows %q", w.Items[0].Body[len(w.Items[0].Body)-8:])
	}
	tr = newTr()
	tr.said([]agent.Event{agent.TextGrew{ID: "a", Text: "The letter q"}})
	words := tr.lastText()
	tr.endOpen()
	if items := transcriptOf(tr); words != "The letter q" || items[0].Body != words || items[0].State != wire.ItemOK {
		t.Fatalf("ended as %+v, the last words %q", items, words)
	}
	logged := string(agent.ClaudeCode{}.Logged([]byte(streamLine("", "msg_1", textDelta(0, "qd_01234")))))
	if strings.Contains(logged, "qd_") || !strings.Contains(logged, `"type":"text_delta","bytes":8`) {
		t.Fatalf("logged %s", logged)
	}
	if line := `{"type":"assistant"}`; string(agent.ClaudeCode{}.Logged([]byte(line))) != line {
		t.Fatal("a whole line not logged as it is")
	}
}

// The runner stopping, or the server taking no renewal, while a text is
// said: the end's last message is what the agent said; why it stopped is
// the end's reason.
func TestARunInterruptedMidTextEndsWithItsWords(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", []fakeagent.Step{
		{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
		{Out: streamLine("", "msg_1", messageStart("msg_1", 1))}, {Out: streamLine("", "msg_1", blockStart(0, "text"))},
		{Out: streamLine("", "msg_1", textDelta(0, "Halfway"))},
		{UntilSignal: []string{"{}"}},
	})
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitFor(t, "the text said", func(f *fakeServer) bool { return len(f.runs[run].items) > 0 })
	if err := w.stop(); err != nil {
		t.Fatal(err)
	}
	end := w.srv.run(run).end
	if end == nil || end.State != wire.StateFailed || end.Reason != wire.ReasonInterrupted || end.Final != "Halfway" {
		t.Fatalf("the end: %+v", end)
	}
	raw, _ := os.ReadFile(filepath.Join(w.dir, "logs", run+".log"))
	if strings.Contains(string(raw), "Halfway") || !strings.Contains(string(raw), `"bytes":7`) {
		t.Fatalf("the log holds the word said:\n%s", raw)
	}
}
