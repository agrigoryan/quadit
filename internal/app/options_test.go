package app

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner"
)

// TestARelativeDataFolderHoldsAgentsToo: a data directory given from the
// folder the server starts in, as the default is, is the same absolute
// path to all that is handed it: the agents' runner takes no other.
func TestARelativeDataFolderHoldsAgentsToo(t *testing.T) {
	t.Chdir(t.TempDir())
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for want, how := range map[string]struct {
		args []string
		env  string
	}{
		"data":   {},
		"server": {args: []string{"--data", "server"}},
		"other":  {env: "./other"},
	} {
		t.Setenv("QUADIT_DATA", how.env)
		run := &serveRun{}
		run.parse(how.args)
		if run.o.Data != filepath.Join(here, want) {
			t.Fatalf("%v, QUADIT_DATA=%q: the data folder is %q", how.args, how.env, run.o.Data)
		}
		ag, err := newAgents(slog.New(slog.DiscardHandler), run.o.Data, runner.Deps{})
		if err != nil {
			t.Fatal(err)
		}
		if !filepath.IsAbs(ag.deps.Dir) {
			t.Fatalf("the agents' folder is %q", ag.deps.Dir)
		}
	}
}
