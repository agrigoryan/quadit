package runner

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func newTestTranscript() *transcript {
	now := time.UnixMilli(1_800_000_000_000)
	tr := newTranscript(1, func(s string) string { return strings.ReplaceAll(s, "qd_secret", "[run token]") }, func() time.Time { return now })
	tr.workIn("/home/p/game", false)
	return tr
}

func TestEachToolsItemCarriesWhatItsKindOfWorkCallsFor(t *testing.T) {
	tr := newTestTranscript()
	exit := 2
	long := strings.Repeat("é", maxOutputBody) + "the end"
	tr.said([]programEvent{
		toolBegun{ID: "c", Call: toolCall{Tool: "Bash", Class: toolCommand, Command: "go test ./...\n  -run X qd_secret"}},
		toolEnded{ID: "c", Result: toolResult{Failed: true, Output: long, Exit: &exit}},
		toolBegun{ID: "e", Call: toolCall{Tool: "Edit", Class: toolEdit, Path: "/home/p/game/src/a.go"}},
		toolEnded{ID: "e", Result: toolResult{Diff: "@@ -1,2 +1,2 @@\n-old\n+new\n+more\n" + strings.Repeat("+x\n", maxDiffBody)}},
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

func TestToolsWhoseEndsAreForgottenAreHeldNoLongerThanTheServerTakesThem(t *testing.T) {
	tr := newTestTranscript()
	for i := range 3 * maxOpen {
		tr.said([]programEvent{toolBegun{ID: fmt.Sprint(i), Call: toolCall{Tool: "Bash", Class: toolCommand, Command: "sleep"}}})
		if w, ok := tr.take(); ok {
			tr.sent(w)
		}
	}
	if len(tr.held) > maxOpen || len(tr.open) > maxOpen {
		t.Fatalf("%d items held, %d open", len(tr.held), len(tr.open))
	}
}

func TestAUsageOutOfRangeIsNotTold(t *testing.T) {
	tr := newTestTranscript()
	tr.workIn("/home/p/game", true)
	tr.said([]programEvent{usageSaid{Usage: Usage{InputTokens: -5, OutputTokens: 1 << 60, CacheReadTokens: 7, CostUSD: math.Inf(1), Turns: -1}}})
	if u := tr.usageNow(); *u != (Usage{CacheReadTokens: 7}) {
		t.Fatalf("told %+v", u)
	}
	tr.said([]programEvent{usageSaid{Usage: Usage{CostUSD: -0.5}}})
	if u := tr.usageNow(); u.CostUSD != 0 {
		t.Fatalf("told %+v", u)
	}
}

func TestWhatStillRunsAtTheEndEndsFailed(t *testing.T) {
	tr := newTestTranscript()
	tr.said([]programEvent{toolBegun{ID: "a", Call: toolCall{Tool: "Bash", Class: toolCommand, Command: "make"}}})
	tr.endOpen()
	if items := transcriptOf(tr); len(items) != 1 || items[0].State != ItemFailed || items[0].EndedAt == 0 {
		t.Fatalf("the transcript %+v", items)
	}
}
