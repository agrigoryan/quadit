package runner

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"
)

func newTestTranscript() *transcript {
	now := time.UnixMilli(1_800_000_000_000)
	tr := newTranscript(1, func(s string) string { return strings.ReplaceAll(s, "qd_secret", "[run token]") }, func(s string) string { return s }, func() time.Time { return now })
	tr.workIn("/home/p/game", false)
	return tr
}

func TestEachToolsItemCarriesWhatItsKindOfWorkCallsFor(t *testing.T) {
	t.Parallel()
	tr := newTestTranscript()
	exit := 2
	long := strings.Repeat("é", maxOutputBody) + "the end"
	tr.said([]programEvent{
		toolBegun{ID: "c", Call: toolCall{Tool: "Bash", Class: toolCommand, Command: "go test ./...\n  -run X qd_secret"}},
		toolEnded{ID: "c", Result: toolResult{Failed: true, Output: long, Exit: &exit}},
		toolBegun{ID: "e", Call: toolCall{Tool: "Edit", Class: toolEdit, Path: "/home/p/game/src/a.go"}},
		toolEnded{ID: "e", Result: diffResult("@@ -1,2 +1,2 @@\n-old\n+new\n+more\n" + strings.Repeat("+x\n", maxDiffBody))},
		toolBegun{ID: "r", Call: toolCall{Tool: "Read", Class: toolRead, Path: "/etc/hosts"}},
		toolEnded{ID: "r", Result: toolResult{Output: "the file's text"}},
		toolBegun{ID: "s", Call: toolCall{Tool: "Grep", Class: toolSearch, Pattern: "func main"}},
		toolEnded{ID: "s", Result: toolResult{Output: "a.go\nb.go", Found: 2}},
		toolBegun{ID: "o", Call: toolCall{Tool: "mcp.docs", Input: "\n  first words\nsecond"}},
		toolBegun{ID: "l", Call: toolCall{Tool: "Bash", Class: toolCommand, Command: strings.Repeat("a", 300)}},
	})
	items := transcriptOf(tr)
	cmd, edit, read, search, other, longTitle := items[0], items[1], items[2], items[3], items[4], items[5]
	if cmd.Title != "go test ./... -run X [run token]" || cmd.State != ItemFailed || *cmd.Meta.Exit != 2 || !cmd.Meta.Cut ||
		len(cmd.Body) > maxOutputBody || !strings.HasSuffix(cmd.Body, "the end") || cmd.EndedAt == 0 {
		t.Fatalf("the command %+v", cmd)
	}
	if edit.Title != "src/a.go" || edit.Meta.Path != "src/a.go" || *edit.Meta.Added < 2 || *edit.Meta.Removed != 1 || !edit.Meta.Cut ||
		len(edit.Body) > maxDiffBody || !strings.HasPrefix(edit.Body, "@@ -1,2 +1,2 @@\n-old") {
		t.Fatalf("the edit %+v %+v", edit, edit.Meta)
	}
	if read.Title != "hosts" || read.Body != "" || read.State != ItemOK {
		t.Fatalf("the read %+v", read)
	}
	if search.Title != "func main (2 found)" || search.Body != "" {
		t.Fatalf("the search %+v", search)
	}
	if other.Title != "mcp.docs first words" || other.State != ItemRunning || other.EndedAt != 0 {
		t.Fatalf("a tool with no rule %+v", other)
	}
	if n := len([]rune(longTitle.Title)); n != maxTitle {
		t.Fatalf("a title of %d characters", n)
	}
}

func TestEachItemIsSentAsItIsNowAndAgainOnlyWhenItChanged(t *testing.T) {
	t.Parallel()
	tr := newTestTranscript()
	tr.setStage(StagePreparing)
	tr.setStage(StageStarting)
	tr.said([]programEvent{toolBegun{ID: "a", Call: toolCall{Tool: "Bash", Class: toolCommand, Command: "make"}}, toolEnded{ID: "a"}})
	w, ok := tr.take()
	if !ok || len(w.Items) != 1 || w.Items[0].State != ItemOK || w.Stage != StageWorking {
		t.Fatalf("the first write %+v", w.ItemsWrite)
	}
	tr.said([]programEvent{toolBegun{ID: "b", Call: toolCall{Tool: "Bash", Class: toolCommand, Command: "make b"}}})
	w2, _ := tr.take() // taken before the first was answered: it holds what changed since too
	tr.sent(w)
	if len(w2.Items) != 2 || w2.Stage != StageWorking {
		t.Fatalf("the second write %+v", w2.ItemsWrite)
	}
	tr.sent(w2)
	if w, ok := tr.take(); ok {
		t.Fatalf("a write of nothing changed: %+v", w.ItemsWrite)
	}
	tr.said([]programEvent{toolEnded{ID: "b", Result: toolResult{Output: "done"}}})
	w3, _ := tr.take()
	if len(w3.Items) != 1 || w3.Items[0].Ordinal != 2 || w3.Items[0].State != ItemOK || w3.Items[0].Body != "done" {
		t.Fatalf("an item changed was sent as %+v", w3.Items)
	}
	tr.sent(w3)
	if len(tr.held) != 0 || tr.heldBytes != 0 {
		t.Fatalf("held after all was sent: %d items, %d bytes", len(tr.held), tr.heldBytes)
	}
}

func TestWhatIsHeldIsBoundedAndWhatWasLetGoOfIsSaid(t *testing.T) {
	t.Parallel()
	tr := newTestTranscript()
	tr.said([]programEvent{toolBegun{ID: "keep", Call: toolCall{Tool: "Bash", Class: toolCommand, Command: "sleep"}}})
	text := strings.Repeat("x", maxTextBody)
	for range 2 * maxHeld / maxTextBody {
		tr.said([]programEvent{textSaid{Text: text}})
	}
	if tr.heldBytes > maxHeld || tr.lost == 0 {
		t.Fatalf("%d bytes held, %d lost", tr.heldBytes, tr.lost)
	}
	items := transcriptOf(tr)
	_, lost := lostNotice(items)
	if items[0].Title != "sleep" || items[0].State != ItemRunning || lost < 1 {
		t.Fatalf("the running item let go of, or nothing said: %d lost, first %+v", lost, items[0])
	}
}

func TestASubagentsWorkIsItsChildrenAndItsAnswerItsBody(t *testing.T) {
	t.Parallel()
	tr := newTestTranscript()
	tr.said([]programEvent{
		subagentBegun{ID: "s", Tool: "Agent", Task: "Look around"},
		textSaid{Parent: "s", Text: "Looking."},
		thought{Parent: "s", MS: 1500},
		toolBegun{ID: "t", Parent: "s", Call: toolCall{Tool: "Bash", Class: toolCommand, Command: "ls"}},
		subagentEnded{ID: "s", Result: "Found two files."},
		textSaid{Text: "Done."},
	})
	items := transcriptOf(tr)
	if len(items) != 5 || items[0].Title != "Look around" || items[0].Body != "Found two files." || items[0].State != ItemOK ||
		items[1].Parent != 1 || items[2].Parent != 1 || items[2].Meta.MS != 1500 || items[2].Body != "" || items[3].Parent != 1 || items[4].Parent != 0 {
		t.Fatalf("the transcript %q", itemsSaid(items))
	}
	if tr.lastText() != "Done." {
		t.Fatalf("the last words %q", tr.lastText())
	}
}

func TestNoticesSayACompactionAndALimitNearOnce(t *testing.T) {
	t.Parallel()
	tr := newTestTranscript()
	resets := time.Date(2026, 12, 17, 15, 4, 0, 0, time.Local)
	tr.said([]programEvent{compacted{Before: 152_000, After: 31_000}, limitNear{ResetsAt: resets}, limitNear{ResetsAt: resets}, noticed{Text: "Not allowed: Bash"}})
	items := transcriptOf(tr)
	if len(items) != 3 || items[0].Title != "Compacted: 152k to 31k tokens" || items[0].Meta.Before != 152_000 || items[0].Meta.After != 31_000 ||
		items[1].Title != "Close to the usage limit, which resets Dec 17 at 15:04" || items[2].Title != "Not allowed: Bash" {
		t.Fatalf("the notices %q", itemsSaid(items))
	}
}

func TestACostIsToldOnlyOfAProgramBilledByItsKey(t *testing.T) {
	t.Parallel()
	tr := newTestTranscript()
	tr.said([]programEvent{usageSaid{Usage: Usage{Model: "m", OutputTokens: 5, CostUSD: 0.25}}})
	if u := tr.usageNow(); u.CostUSD != 0 || u.OutputTokens != 5 {
		t.Fatalf("under a plan: %+v", u)
	}
	tr.workIn("/home/p/game", true)
	tr.said([]programEvent{usageSaid{Usage: Usage{Model: "m", OutputTokens: 6, CostUSD: 0.25}}})
	if u := tr.usageNow(); u.CostUSD != 0.25 {
		t.Fatalf("billed by its key: %+v", u)
	}
}

// Tools past maxOpen running at once are forgotten here: they stay as
// the server has them, running, until the run's end ends them failed.
func TestToolsWhoseEndsAreForgottenEndFailedWithTheRun(t *testing.T) {
	t.Parallel()
	tr := newTestTranscript()
	for i := range 3 * maxOpen {
		tr.said([]programEvent{toolBegun{ID: fmt.Sprint(i), Call: toolCall{Tool: "Bash", Class: toolCommand, Command: "sleep"}}})
		if w, ok := tr.take(); ok {
			tr.sent(w)
		}
	}
	if len(tr.open) > maxOpen {
		t.Fatalf("%d open", len(tr.open))
	}
	tr.endOpen()
	items := transcriptOf(tr)
	if len(items) != 3*maxOpen {
		t.Fatalf("%d items ended, want %d", len(items), 3*maxOpen)
	}
	for _, it := range items {
		if it.State != ItemFailed {
			t.Fatalf("left %+v", it)
		}
	}
}

func TestAUsageOutOfRangeIsNotTold(t *testing.T) {
	t.Parallel()
	tr := newTestTranscript()
	tr.workIn("/home/p/game", true)
	tr.said([]programEvent{usageSaid{Usage: Usage{InputTokens: -5, OutputTokens: 1 << 60, CacheReadTokens: 7, CostUSD: math.Inf(1), Turns: -1}}})
	if u := tr.usageNow(); *u != (Usage{CacheReadTokens: 7}) {
		t.Fatalf("told %+v", u)
	}
	for _, u := range []Usage{{CostUSD: -0.5}, {CostUSD: 1 << 54}, {Turns: 1<<53 + 1}} {
		tr.said([]programEvent{usageSaid{Usage: u}})
		if u := tr.usageNow(); u.CostUSD != 0 || u.Turns != 0 {
			t.Fatalf("told %+v", u)
		}
	}
	tr.said([]programEvent{usageSaid{Usage: Usage{Model: "opus qd_secret\nx", Turns: 1 << 53}}})
	if u := tr.usageNow(); u.Model != "opus [run token] x" || u.Turns != 1<<53 {
		t.Fatalf("told %+v", u)
	}
}

func TestWhatStillRunsAtTheEndEndsFailed(t *testing.T) {
	t.Parallel()
	tr := newTestTranscript()
	tr.said([]programEvent{toolBegun{ID: "a", Call: toolCall{Tool: "Bash", Class: toolCommand, Command: "make"}}})
	tr.endOpen()
	if items := transcriptOf(tr); len(items) != 1 || items[0].State != ItemFailed || items[0].EndedAt == 0 {
		t.Fatalf("the transcript %+v", items)
	}
}

// send takes every write of tr to a server that refuses a write holding
// any item refuse says of, a usage or a stage when badExtras; what it
// took, by ordinal, and the writes it was asked.
func send(tr *transcript, refuse func(RunItem) bool, badExtras bool) (map[int]RunItem, int) {
	took, asked := map[int]RunItem{}, 0
	for w, ok := tr.take(); ok; w, ok = tr.take() {
		asked++
		bad := badExtras && (w.Usage != nil || w.Stage != "")
		for _, it := range w.Items {
			bad = bad || refuse(it)
		}
		if bad {
			tr.refused(w)
			continue
		}
		for _, it := range w.Items {
			took[it.Ordinal] = it
		}
		tr.sent(w)
	}
	return took, asked
}

// A write the server refuses loses only the item it refuses alone: the
// others, and the usage and the stage, are sent; a notice says one was
// not, and is said once.
func TestARefusedWriteLosesOnlyTheItemRefusedAlone(t *testing.T) {
	t.Parallel()
	tr := newTestTranscript()
	tr.setStage(StageWorking)
	for i := range 250 {
		tr.said([]programEvent{textSaid{Text: fmt.Sprint("words ", i)}})
	}
	tr.said([]programEvent{usageSaid{Usage: Usage{InputTokens: 5}}})
	took, asked := send(tr, func(it RunItem) bool { return it.Body == "words 130" || it.Kind == ItemNotice }, false)
	if len(took) != 249 || asked > 30 {
		t.Fatalf("took %d items in %d writes", len(took), asked)
	}
	if tr.usageChanged || tr.stageChanged || tr.lost != 0 || len(tr.held) != 0 {
		t.Fatalf("left: usage %v, stage %v, %d lost, %d held", tr.usageChanged, tr.stageChanged, tr.lost, len(tr.held))
	}

	// A refused usage and stage, sent apart, take no item with them.
	tr = newTestTranscript()
	tr.setStage(StageWorking)
	tr.said([]programEvent{textSaid{Text: "a"}, textSaid{Text: "b"}, usageSaid{Usage: Usage{InputTokens: 5}}})
	took, _ = send(tr, func(RunItem) bool { return false }, true)
	if len(took) != 2 || tr.usageChanged || tr.stageChanged {
		t.Fatalf("took %d items; usage %v, stage %v left", len(took), tr.usageChanged, tr.stageChanged)
	}
}

// What is sent fits the server's bounds as it counts them: a NUL is
// U+FFFD (three bytes) before the cut, a meta weighs at most 4 KiB as
// JSON, its counts are in range, and a write weighs at most what the
// server reads.
func TestWhatIsSentFitsTheServersBounds(t *testing.T) {
	t.Parallel()
	tr := newTestTranscript()
	huge := 1 << 60
	tr.said([]programEvent{
		textSaid{Text: strings.Repeat("a", maxTextBody-1) + "\x00"},
		textSaid{Text: "bad \xff byte"},
		toolBegun{ID: "e", Call: toolCall{Tool: "Edit", Class: toolEdit, Path: "/home/p/game/" + strings.Repeat("&<", maxMetaPath)}},
		toolEnded{ID: "e", Result: toolResult{Diff: "+a", Added: 1, Exit: &huge}},
		thought{MS: -5},
	})
	items := transcriptOf(tr)
	if len(items[0].Body) > maxTextBody || !items[0].Meta.Cut || items[1].Body != "bad � byte" {
		t.Fatalf("bodies %d bytes, %q", len(items[0].Body), items[1].Body)
	}
	raw, _ := json.Marshal(items[2].Meta)
	if len(raw) > 4<<10 || items[2].Meta.Exit != nil || *items[2].Meta.Added != 1 {
		t.Fatalf("meta of %d bytes: %+v", len(raw), items[2].Meta)
	}
	if items[3].Meta != nil {
		t.Fatalf("thought %+v", items[3].Meta)
	}

	tr = newTestTranscript()
	for range maxItemsWrite {
		tr.said([]programEvent{textSaid{Text: strings.Repeat("<", maxTextBody)}})
	}
	w, _ := tr.take()
	raw, _ = json.Marshal(w.ItemsWrite)
	if len(raw) > 16<<20 || len(w.Items) == maxItemsWrite || len(w.Items) == 0 {
		t.Fatalf("a write of %d items weighs %d bytes", len(w.Items), len(raw))
	}
}

// The ordinals the server takes end: the last is a notice that says so,
// and nothing is kept past it.
func TestATranscriptPastTheLastOrdinalSaysSoAndKeepsNoMore(t *testing.T) {
	t.Parallel()
	now := time.UnixMilli(1_800_000_000_000)
	tr := newTranscript(maxOrdinal-1, func(s string) string { return s }, func(s string) string { return s }, func() time.Time { return now })
	tr.said([]programEvent{textSaid{Text: "a"}, textSaid{Text: "b"}, toolBegun{ID: "c", Call: toolCall{Tool: "Bash"}}, subagentBegun{ID: "s"}, textSaid{Parent: "s", Text: "c"}})
	items := transcriptOf(tr)
	if len(items) != 2 || items[1].Ordinal != maxOrdinal || items[1].Kind != ItemNotice || len(tr.open) != 0 || len(tr.parents) != 0 {
		t.Fatalf("items %+v; %d open, %d parents", items, len(tr.open), len(tr.parents))
	}
}

// An id the program begins again ends the item it named, failed; a
// subagent of no id leaves what comes after it at the top.
func TestARepeatedIdEndsTheItemItNamedAndAnEmptyOneParentsNothing(t *testing.T) {
	t.Parallel()
	tr := newTestTranscript()
	tr.said([]programEvent{
		toolBegun{ID: "c", Call: toolCall{Tool: "Bash", Class: toolCommand, Command: "one"}},
		toolBegun{ID: "c", Call: toolCall{Tool: "Bash", Class: toolCommand, Command: "two"}},
		toolEnded{ID: "c", Result: toolResult{Output: "done"}},
		subagentBegun{Task: "no id"},
		textSaid{Text: "at the top"},
	})
	items := transcriptOf(tr)
	if items[0].State != ItemFailed || items[1].State != ItemOK || items[1].Body != "done" || items[3].Parent != 0 {
		t.Fatalf("items %+v", items)
	}
}

// Letting go of what the server does not have counts it: an item sent
// running whose end is let go of, and a subagent never sent, with what
// happened inside it; a notice let go of is not counted.
func TestWhatIsLetGoOfIsCountedWithWhatHappenedInsideIt(t *testing.T) {
	t.Parallel()
	tr := newTestTranscript()
	tr.said([]programEvent{toolBegun{ID: "c", Call: toolCall{Tool: "Bash", Class: toolCommand, Command: "make"}}})
	w, _ := tr.take()
	tr.sent(w)
	tr.said([]programEvent{
		toolEnded{ID: "c", Result: toolResult{Output: "ok"}},
		subagentBegun{ID: "s", Task: "look"},
		textSaid{Parent: "s", Text: "inside"},
		subagentEnded{ID: "s", Result: "found"},
		noticed{Text: "a notice"},
	})
	for _, ordinal := range []int{1, 2, 4} {
		tr.letGo(ordinal)
	}
	if tr.lost != 3 || len(tr.held) != 0 {
		t.Fatalf("%d counted, %d held: %+v", tr.lost, len(tr.held), tr.held)
	}

	// The bound holds as items grow at their end.
	tr = newTestTranscript()
	for i := range 2 * maxHeld / maxTextBody {
		tr.said([]programEvent{subagentBegun{ID: fmt.Sprint(i)}, subagentEnded{ID: fmt.Sprint(i), Result: strings.Repeat("x", maxTextBody)}})
	}
	if tr.heldBytes > maxHeld {
		t.Fatalf("%d bytes held", tr.heldBytes)
	}
}

// How long a tool took is told only when its begin was told as it
// happened (Codex tells both at the end).
func TestHowLongAToolTookIsToldOnlyWhenMeasured(t *testing.T) {
	t.Parallel()
	at := time.UnixMilli(1_800_000_000_000)
	tr := newTranscript(1, func(s string) string { return s }, func(s string) string { return s }, func() time.Time { return at })
	tr.said([]programEvent{toolBegun{ID: "a", Call: toolCall{Tool: "Bash"}, Timed: true}, toolBegun{ID: "b", Call: toolCall{Tool: "shell"}}})
	at = at.Add(3 * time.Second)
	tr.said([]programEvent{toolEnded{ID: "a"}, toolEnded{ID: "b"}})
	items := transcriptOf(tr)
	if items[0].Meta == nil || items[0].Meta.MS != 3000 || items[1].Meta != nil {
		t.Fatalf("items %+v %+v", items[0].Meta, items[1].Meta)
	}
}

// An item's end changes no meta a write taken before still holds: the
// sender may be encoding it.
func TestAnItemsEndChangesNoMetaATakenWriteHolds(t *testing.T) {
	t.Parallel()
	tr := newTestTranscript()
	tr.said([]programEvent{toolBegun{ID: "e", Call: toolCall{Tool: "Edit", Class: toolEdit, Path: "/home/p/game/a.go"}}})
	w, _ := tr.take()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 200 {
			_, _ = json.Marshal(w.ItemsWrite)
		}
	}()
	exit := 1
	tr.said([]programEvent{toolEnded{ID: "e", Result: toolResult{Diff: "+a\n-b", Added: 1, Removed: 1, Exit: &exit}}})
	<-done
	if m := w.Items[0].Meta; m.Exit != nil || m.Added != nil {
		t.Fatalf("the taken write's meta changed: %+v", m)
	}
}

// diffResult is an edit's result of diff, as a reader makes it.
func diffResult(diff string) toolResult {
	d := &diffWriter{}
	for line := range strings.SplitSeq(strings.TrimSuffix(diff, "\n"), "\n") {
		d.line(line)
	}
	var res toolResult
	d.told(&res)
	return res
}

// An edit's diff is kept only as far as an item carries it, its lines
// all counted; its input is not held while it runs.
func TestAnEditsDiffIsKeptAsFarAsSentAndItsLinesAllCounted(t *testing.T) {
	t.Parallel()
	big := strings.Repeat("new line\n", 1<<20)
	d := inputDiff("Write", []byte(`{"content":`+strconv.Quote(big)+`}`))
	var res toolResult
	d.told(&res)
	if len(res.Diff) > 2*maxDiffBody || !res.DiffCut || res.Added != 1<<20 || res.Removed != 0 {
		t.Fatalf("a diff of %d bytes, cut %v, +%d -%d", len(res.Diff), res.DiffCut, res.Added, res.Removed)
	}
}

// The run token, the computer's token and the secrets of the program's
// environment are masked, the longest first; their escaped forms found.
func TestTheRunsSecretsAreMaskedAndTheirEscapedFormsFound(t *testing.T) {
	t.Parallel()
	mask, secrets := newMask("qd_runtoken123", "qrunner_computer", []string{"A_KEY=key-0123456789", "LONG_KEY=key-0123456789-more", "PATH=/usr/bin/long/enough", "X_TOKEN=qd_runtoken123"})
	got := mask.Replace("qd_runtoken123 qrunner_computer key-0123456789-more key-0123456789 /usr/bin/long/enough")
	if got != "[run token] [secret] [secret] [secret] /usr/bin/long/enough" || len(secrets) != 4 || secrets[0] != "qd_runtoken123" {
		t.Fatalf("masked %q; secrets %q", got, secrets)
	}
	if !hides(`\u0071runner_computer`, secrets...) || hides(`\u0071uiet`, secrets...) {
		t.Fatal("an escaped secret not found, or one found that is not there")
	}
}
