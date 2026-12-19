//go:build unix

package place

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/system"
)

// R26: a git whose group could not be proven gone still writes what it
// says: its answer reads neither buffer (run with -race, it is a race).
func TestAGitLeftRunningIsAnsweredWithoutItsOutput(t *testing.T) {
	t.Parallel()
	gs, err := system.OpenGroups(filepath.Join(t.TempDir(), "groups"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ended := filepath.Join(dir, "ended")
	fake := filepath.Join(t.TempDir(), "git")
	script := "#!/bin/sh\necho said >&2\ni=0\nwhile [ $i -lt 40 ]; do echo out; echo more said >&2; sleep 0.02; i=$((i+1)); done\ntouch " + ended + "\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for range 200 {
			if _, err := os.Stat(ended); err == nil {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	never := &system.Ladders{Poll: 10 * time.Millisecond} // no step: the group is not proven gone
	out, err := (GitRun{Exe: fake, Groups: gs, Owner: "op/o1", Ladders: never}).In(dir, nil).Run(ctx, "status")
	if !errors.Is(err, errGitLeft) || out != nil || strings.Contains(err.Error(), "said") {
		t.Fatalf("%q %v", out, err)
	}
}
