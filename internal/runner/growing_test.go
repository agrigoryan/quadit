package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/masker"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// recordedLines are a fixture's output lines, its header left out.
func recordedLines(t *testing.T, name string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "programs", name+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(raw), "{folder}", "/home/p/game")), "\n")
	return lines[1:]
}

// newPlainTranscript is a transcript that masks nothing.
func newPlainTranscript() *transcript {
	plain := func(s string) string { return s }
	return newTranscript(1, plain, plain, time.Now)
}

// A text said as it grows (Claude Code with partial messages) is one
// item: running from its first letters, its body growing at each take,
// never on a word alone, then ended ok by its whole under the same
// ordinal. The other deltas (a tool's input, thinking) make nothing.
func TestATextIsOneItemRunningAsItIsSaidThenEndedByItsWhole(t *testing.T) {
	t.Parallel()
	reader := agent.ClaudeCode{}.Reader(agent.RunSpec{Now: time.Now})
	tr := newPlainTranscript()
	tr.workIn("/home/p/game", true)
	seen := map[int][]wire.RunItem{} // each ordinal's versions, as written
	for _, line := range recordedLines(t, "claude-recorded-partial-tools") {
		events := reader.Line([]byte(line))
		tr.mu.Lock()
		versions := map[int]int{}
		for ordinal, h := range tr.held {
			versions[ordinal] = h.version
		}
		tr.mu.Unlock()
		tr.said(events)
		words := len(events) > 0
		for _, ev := range events {
			_, grew := ev.(agent.TextGrew)
			words = words && grew
		}
		tr.mu.Lock()
		for ordinal, h := range tr.held {
			if words && versions[ordinal] != 0 && h.version != versions[ordinal] {
				t.Fatalf("a word alone changed item %d: written outside a take", ordinal)
			}
		}
		tr.mu.Unlock()
		if w, ok := tr.take(); ok {
			for _, it := range w.Items {
				seen[it.Ordinal] = append(seen[it.Ordinal], it)
			}
			tr.sent(w)
		}
	}
	texts := 0
	for _, versions := range seen {
		if versions[0].Kind == wire.ItemText {
			texts++
		}
	}
	first := seen[2]
	last := first[len(first)-1]
	if texts != 2 || len(first) < 10 || first[0].State != wire.ItemRunning || last.State != wire.ItemOK || last.Body == "" {
		t.Fatalf("%d texts; item 2 written %d times, first %+v, last %+v", texts, len(first), first[0], last)
	}
	for i, it := range first[:len(first)-1] {
		if it.Kind != wire.ItemText || it.State != wire.ItemRunning || !strings.HasPrefix(last.Body, it.Body) || i > 0 && len(it.Body) <= len(first[i-1].Body) {
			t.Fatalf("version %d of item 2 %+v, not a growing part of %q", i, it, last.Body)
		}
	}
}

// A text still being said when the run ends is ended ok with what came
// of it, and is the agent's last words; the usage counts each message
// once, at its start, with what its end adds (message_delta), as the
// result's sums then say.
func TestATextStillSaidAtTheEndIsOKAndTheLastWords(t *testing.T) {
	t.Parallel()
	lines := recordedLines(t, "claude-recorded-partial-tools")
	reader := agent.ClaudeCode{}.Reader(agent.RunSpec{Now: time.Now})
	tr := newPlainTranscript()
	tr.workIn("/home/p/game", true)
	deltas := 0
	var usage *wire.Usage
	for _, line := range lines {
		if strings.Contains(line, `"type":"result"`) {
			usage = tr.usageNow()
		}
		events := reader.Line([]byte(line))
		tr.said(events)
		for _, ev := range events {
			if _, ok := ev.(agent.TextGrew); ok {
				deltas++
			}
		}
		if deltas == 20 && usage == nil {
			break
		}
	}
	words := tr.lastText()
	tr.endOpen()
	items := transcriptOf(tr)
	text := items[len(items)-1]
	if text.Kind != wire.ItemText || text.State != wire.ItemOK || text.Body == "" || words != text.Body || text.EndedAt == 0 {
		t.Fatalf("the last item %+v, the last words %q", text, words)
	}

	// The whole run: the usage before its result is the result's.
	reader = agent.ClaudeCode{}.Reader(agent.RunSpec{Now: time.Now})
	tr = newPlainTranscript()
	tr.workIn("/home/p/game", true)
	for _, line := range lines {
		if strings.Contains(line, `"type":"result"`) {
			usage = tr.usageNow()
		}
		tr.said(reader.Line([]byte(line)))
	}
	end := tr.usageNow()
	if usage == nil || usage.InputTokens != end.InputTokens || usage.OutputTokens != end.OutputTokens || usage.CacheReadTokens != end.CacheReadTokens ||
		usage.CacheWriteTokens != end.CacheWriteTokens || usage.ContextTokens != end.ContextTokens {
		t.Fatalf("counted before the result %+v, the result's %+v", usage, end)
	}
}

// A text being said never shows the first letters of a secret before the
// rest says whether it is one: held back, then masked whole.
func TestATextBeingSaidHoldsBackWhatMayBeginASecret(t *testing.T) {
	t.Parallel()
	const secret = "qd_0123456789abcdef"
	tr := newTranscript(1, func(s string) string { return strings.ReplaceAll(s, secret, "[run token]") },
		func(s string) string { return masker.HeldBack(s, secret) }, time.Now)
	grow := func(text string) string {
		tr.said([]agent.Event{agent.TextGrew{ID: "m#0", Text: text}})
		w, _ := tr.take()
		tr.sent(w)
		tr.mu.Lock()
		defer tr.mu.Unlock()
		return tr.held[1].item.Body
	}
	// Inside a word, a short end is the word's.
	for text, want := range map[string]string{"the tests": "the tests", "the s": "the ", "costsk-ant-0": "cost"} {
		if got := masker.HeldBack(text, "sk-ant-0123456789"); got != want {
			t.Fatalf("%q held back as %q, want %q", text, got, want)
		}
	}
	for _, step := range []struct{ text, body string }{{"The token is qd_01", "The token is "}, {"23456789ab", "The token is "},
		{"cdef, and q", "The token is [run token], and "}, {"uite so.", "The token is [run token], and quite so."}} {
		if body := grow(step.text); body != step.body {
			t.Fatalf("after %q: %q, want %q", step.text, body, step.body)
		}
	}
}

// A stop while a text is being said ends the run stopped, its final
// message what came of the text, the item ended ok.
func TestARunStoppedMidTextEndsWithWhatWasSaid(t *testing.T) {
	t.Parallel()
	stream := func(event string) fakeagent.Step {
		return fakeagent.Step{Out: `{"type":"stream_event","api_message_id":"msg_1","parent_tool_use_id":null,"event":` + event + `}`}
	}
	w := newWorld(t, "claude", []fakeagent.Step{
		{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
		stream(`{"type":"message_start","message":{"id":"msg_1","model":"claude-haiku-5-5","usage":{"input_tokens":3,"output_tokens":1}}}`),
		stream(`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`),
		stream(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"I will add "}}`),
		stream(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"the line"}}`),
		{UntilSignal: []string{`{"type":"result","subtype":"error_during_execution","is_error":true}`}},
	})
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitFor(t, "the text said", func(f *fakeServer) bool { return len(f.runs[run].items) > 0 })
	w.srv.askStop(run)
	end := w.srv.waitEnd(t, run)
	items := itemsSaid(w.srv.transcript(run))
	if end.State != wire.StateStopped || end.Final != "I will add the line" || len(items) != 1 || items[0] != "text ok I will add the line" || w.srv.run(run).accepted == nil {
		t.Fatalf("the end %+v, the transcript %q, accepted %v", end, items, w.srv.run(run).accepted)
	}
}

// A recording played at its pace shows its text as it grows, on a beat
// the test gives: the server is written the text running at the accept
// (its first letters) and at each beat that finds it longer, then ok,
// under one ordinal; nothing else writes it. On a slow machine the accept
// may already hold what a beat would have brought, so a beat may write
// nothing: two to four writes, each running one longer than the last.
func TestARecordingPlayedAtItsPaceShowsItsTextGrowing(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", pacedFixture("claude-recorded-partial-tools", 0))
	beat := make(chan time.Time)
	w.times.itemsBeat = beat
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	deltas := func() int {
		raw, _ := os.ReadFile(filepath.Join(w.dir, "logs", run+".log"))
		return strings.Count(string(raw), `"text_delta"`)
	}
	for _, after := range []int{10, 30} {
		eventually(t, fmt.Sprintf("%d words said", after), func() bool { return deltas() >= after })
		select {
		case beat <- time.Now():
		case <-time.After(5 * time.Second): // the run is past its words already
		}
	}
	end := w.srv.waitEnd(t, run)
	var bodies []string
	for _, write := range w.srv.run(run).writes {
		for _, it := range write.Items {
			if it.Ordinal == 2 {
				if it.Kind != wire.ItemText {
					t.Fatalf("item 2 is a %s", it.Kind)
				}
				bodies = append(bodies, it.State+" "+it.Body)
			}
		}
	}
	last := len(bodies) - 1
	if end.State != wire.StateDone || last < 1 || last > 3 || !strings.HasPrefix(bodies[last], wire.ItemOK+" ") {
		t.Fatalf("ended %s; item 2 written as %q", end.State, bodies)
	}
	whole := strings.TrimPrefix(bodies[last], wire.ItemOK+" ")
	for i, b := range bodies[:last] {
		said, running := strings.CutPrefix(b, wire.ItemRunning+" ")
		if !running || !strings.HasPrefix(whole, said) || i > 0 && len(b) <= len(bodies[i-1]) {
			t.Fatalf("item 2 written as %q", bodies)
		}
	}
}
