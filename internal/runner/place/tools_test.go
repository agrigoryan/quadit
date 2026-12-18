package place

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/system"
)

// The runner's git is the one on the PATH it is given, never this
// process's own.
func TestToolsAreFoundOnTheGivenPath(t *testing.T) {
	t.Parallel()
	found, err := system.LookPathIn("git", system.SnapshotEnvironment())
	if err != nil {
		t.Skip("no git")
	}
	tools, err := FindTools(context.Background(), system.EnvironmentOf([]string{"PATH=" + filepath.Dir(found)}), Ungrouped(GitRun{}), t.TempDir())
	if err != nil || tools.Git != found {
		t.Fatalf("%+v, %v", tools, err)
	}
	if runtime.GOOS == "darwin" && tools.Caffeinate == "" && fileThere("/usr/bin/caffeinate") {
		t.Fatal("caffeinate not found")
	}
	if _, err := FindTools(context.Background(), system.EnvironmentOf([]string{"PATH=" + t.TempDir()}), Ungrouped(GitRun{}), t.TempDir()); err == nil {
		t.Fatal("a git found on a PATH without one")
	}
	if _, err := FindTools(context.Background(), system.EnvironmentOf([]string{"PATH=."}), Ungrouped(GitRun{}), t.TempDir()); err == nil {
		t.Fatal("a relative PATH was searched")
	}
}

func fileThere(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
