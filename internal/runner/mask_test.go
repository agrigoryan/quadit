package runner

import (
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/masker"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

const aSecret = "sk-a-secret-the-masker-knows-0123456789"

// R37: what the program is told of others' words is masked: an item
// that carries a secret the masker knows.
func TestThePromptIsMasked(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	if err := w.masker.Register(aSecret, masker.Secret); err != nil {
		t.Fatal(err)
	}
	run := w.request(w.grant("SVA-12", wire.Item{ID: "i1", Seq: 1, Type: "message", Author: "pat", Text: "use " + aSecret}))
	w.serve()
	w.waitFor(t, "the start", func() bool { return len(w.starts()) > 0 })
	if p := w.starts()[0].Stdin; strings.Contains(p, aSecret) || !strings.Contains(p, masker.Secret) {
		t.Fatalf("the prompt %q", p)
	}
	w.askStop(run, false)
}

// R37: an operation's outcome words are masked before Finish.
func TestAnOperationsWordsAreMaskedBeforeFinish(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	if err := w.masker.Register(aSecret, masker.Secret); err != nil {
		t.Fatal(err)
	}
	src, tree, branch, _ := w.doneTree("SVA-12")
	git(t, src.Path, "merge", "-q", "--ff-only", branch)
	w.eng.FailStep = func(_ string, to seam.StepName) error {
		if to == seam.StepInspected {
			return &seam.Refused{Reason: "bad_args", Words: "the engine said " + aSecret}
		}
		return nil
	}
	w.mu.Lock()
	w.due = []seam.DueTree{{Tree: tree, Version: 9, Source: src, Branch: branch}}
	w.mu.Unlock()
	w.serve()
	w.waitFor(t, "the finish", func() bool { return len(w.eng.Of("Finish")) > 0 })
	said := false
	for _, c := range w.eng.Of("Finish") {
		out, _ := w.eng.Outcome(c.Op)
		if strings.Contains(out.Words, aSecret) {
			t.Fatalf("finished with %q", out.Words)
		}
		said = said || strings.Contains(out.Words, masker.Secret)
	}
	if !said {
		t.Fatal("no outcome carried the engine's words")
	}
}
