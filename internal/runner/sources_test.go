package runner

import (
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/seam/seamtest"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// A source check the engine did not take (not a refusal: the write did
// not commit) is written again, and said, never dropped: the source would
// wait for a check forever.
func TestASourceCheckTheEngineDidNotTakeIsWrittenAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	repo, err := filepath.EvalSymlinks(gitRepo(t, map[string]string{"README.md": "# game\n"}))
	if err != nil {
		t.Fatal(err)
	}
	git(t, repo, "branch", "-M", "main")
	w.sources = []string{"s-repo"}
	w.eng.SourceFor = func(string) seam.SourceRef {
		return seam.SourceRef{Path: repo, Mode: wire.ModeWorktree, Base: "main"}
	}
	var failed atomic.Int32
	w.eng.SetFail(func(c seamtest.Call) error {
		if c.Method == "SourceChecked" && failed.Add(1) == 1 {
			return errors.New("the store is busy")
		}
		return nil
	})
	w.serve()
	w.waitFor(t, "the source checked", func() bool {
		for _, c := range w.eng.Of("SourceChecked") {
			if c.Err == nil && c.Source.State == "ready" {
				return true
			}
		}
		return false
	})
	if !strings.Contains(w.logs.String(), "the store is busy") {
		t.Fatalf("the failed write was not said:\n%s", w.logs.String())
	}
}
