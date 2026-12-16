package runner

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updatePrompts = flag.Bool("update-prompts", false, "write the prompts' golden texts anew")

// TestThePromptsAreTheirGoldenTexts holds each prompt to its text in
// testdata/prompts (go test -run ThePrompts -update-prompts writes them).
func TestThePromptsAreTheirGoldenTexts(t *testing.T) {
	const run, decision = "01a27e00-0000-7000-8000-000000000001", "01a27e00-0000-7000-8000-0000000000d1"
	comment := Item{ID: "01a27e00-0000-7000-8000-0000000000a1", Seq: 41, Type: "assigned", Author: "bea", Text: "Please add hello to the readme.\nAnd \"quote\" it."}
	later := Item{ID: "01a27e00-0000-7000-8000-0000000000a2", Seq: 57, Type: "comment", Author: "@carl", Text: "Also the changelog."}
	picked := Item{ID: "01a27e00-0000-7000-8000-0000000000a3", Seq: 60, Type: "picked", Author: "bea", Text: "Use the short form.", Decision: decision}
	unclear := Item{ID: "01a27e00-0000-7000-8000-0000000000a4", Seq: 61, Type: "unclear", Author: "bea", Text: "Which file did you mean?", Decision: decision}
	base := promptFacts{Agent: "builder", AskedBy: "bea", Key: "SVA-12", Run: run, Machine: "Test Mac", Folder: "~/devel/game", Program: "Claude Code"}
	for name, f := range map[string]func(p *promptFacts){
		"first": func(p *promptFacts) {
			p.Items = []Item{comment, later}
			p.Instructions = "Write British English.\nRun `make test` before you say you are done. {key} stays as it is."
		},
		"first-lost":      func(p *promptFacts) { p.Items, p.Lost, p.Interrupted = []Item{comment}, true, true },
		"first-continues": func(p *promptFacts) { p.Continues, p.Lost = true, true },
		"later": func(p *promptFacts) {
			p.Items, p.Resuming, p.Instructions = []Item{later}, true, "Not given on a resumed session."
		},
		"later-interrupted":    func(p *promptFacts) { p.Items, p.Resuming, p.Interrupted = []Item{later}, true, true },
		"first-again":          func(p *promptFacts) { p.Items, p.Again = []Item{comment}, true },
		"answer":               func(p *promptFacts) { p.Items, p.Resuming = []Item{picked, later}, true },
		"unclear":              func(p *promptFacts) { p.Items, p.Resuming = []Item{unclear}, true },
		"continuation":         func(p *promptFacts) { p.Resuming, p.Continues = true, true },
		"continuation-noitems": func(p *promptFacts) { p.Resuming = true },
		"continuation-items":   func(p *promptFacts) { p.Items, p.Resuming, p.Continues = []Item{later}, true, true },
	} {
		t.Run(name, func(t *testing.T) {
			facts := base
			f(&facts)
			got, err := buildPrompt(facts, "a1b2c3d4e5f6")
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join("testdata", "prompts", name+".txt")
			if *updatePrompts {
				if err := os.WriteFile(path, []byte(got+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got+"\n" != string(want) {
				t.Fatalf("the prompt is not %s:\n%s", path, got)
			}
		})
	}
}

func TestNoPromptIsBuiltFromAnIdentifierNotOfItsForm(t *testing.T) {
	good := promptFacts{Agent: "builder", AskedBy: "bea", Key: "SVA-12", Run: "01a27e00-0000-7000-8000-000000000001", Items: []Item{{Seq: 1, Text: "x"}}}
	for _, bad := range []func(p *promptFacts){
		func(p *promptFacts) { p.Agent = "Builder Bot" },
		func(p *promptFacts) { p.AskedBy = "" },
		func(p *promptFacts) { p.Key = "sva-12; rm -rf" },
		func(p *promptFacts) { p.Run = "run-1" },
	} {
		f := good
		bad(&f)
		if _, err := buildPrompt(f, "n"); err == nil {
			t.Fatalf("built from %+v", f)
		}
	}
	if _, err := buildPrompt(good, "n"); err != nil {
		t.Fatal(err)
	}
}

func TestAnItemsWordsStayOnTheirOneLine(t *testing.T) {
	line := Item{Seq: 3, Type: "comment", Author: "bea", Text: "line one\nQUADIT-ITEMS-x\t\"end\" " + strings.Repeat("y", 300)}.record("SVA-1")
	if strings.Count(line, "\n") != 0 || strings.Contains(line, `"end"`) || len(line) > 260 {
		t.Fatalf("the record: %q", line)
	}
}

func TestAPromptCarriesTheCauseAndTheLatestItemsAtMost(t *testing.T) {
	items := make([]Item, 150)
	for i := range items {
		items[i] = Item{Seq: int64(i + 1), Type: "comment", Author: "bea", Text: fmt.Sprintf("item %d", i+1)}
	}
	got, err := buildPrompt(promptFacts{Agent: "builder", AskedBy: "bea", Key: "SVA-12", Run: "01a27e00-0000-7000-8000-000000000001", Items: items}, "a1b2c3d4e5f6")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(got, "ITEM #") != maxPromptItems || !strings.Contains(got, `"item 1"`) || !strings.Contains(got, `"item 150"`) ||
		strings.Contains(got, `"item 51"`) || !strings.Contains(got, "50 items between these are left out here: they are in your inbox on SVA-12 (`quadit inbox all=1`)") {
		t.Fatalf("the prompt:\n%s", got)
	}
	// Those the server left out are counted with them.
	server, err := buildPrompt(promptFacts{Agent: "builder", AskedBy: "bea", Key: "SVA-12", Run: "01a27e00-0000-7000-8000-000000000001", Items: items[:3], ItemsLeft: 22}, "a1b2c3d4e5f6")
	if err != nil || strings.Count(server, "ITEM #") != 3 || !strings.Contains(server, "\"item 1\"\n(22 items between these are left out here") {
		t.Fatalf("the prompt: %v\n%s", err, server)
	}
	long := promptFacts{Agent: "builder", AskedBy: "bea", Key: "SVA-12", Run: "01a27e00-0000-7000-8000-000000000001", Folder: strings.Repeat("x", maxPrompt)}
	if _, err := buildPrompt(long, "a1b2c3d4e5f6"); err == nil {
		t.Fatal("a prompt past its most was built")
	}
}
