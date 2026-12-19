// The programs the runner itself runs, found once on the PATH of the
// environment it is given: never looked up again while it runs.

package place

import (
	"context"
	"fmt"
	"runtime"

	"github.com/agrigoryan/quadit/internal/runner/system"
)

// Tools are the runner's own programs, by full path.
type Tools struct {
	Git        string // git, gitLeast or later
	Docker     string // docker CLI for container isolation; "" when not installed
	Caffeinate string // macOS's keep-awake helper; "" elsewhere, or none found
	Sh         string // Git for Windows' sh, which runs setup scripts there; "" elsewhere
}

// FindTools finds the runner's programs on env's PATH, once: git, which
// must be there and new enough; caffeinate on macOS, which may be
// missing (nothing is kept awake); on Windows the sh of that git's Git
// for Windows, which must be there.
//
// Its git runs through run's groups (run.Exe is the git found), in dir:
// an empty folder of the runner's.
func FindTools(ctx context.Context, env system.Environment, run GitRun, dir string) (Tools, error) {
	var t Tools
	git, err := system.LookPathIn("git", env)
	if err != nil {
		return Tools{}, fmt.Errorf("%w: %w", ErrOldGit, err)
	}
	run.Exe = git
	v, err := run.In(dir, env.Vars()).Line(ctx, "version")
	if err != nil {
		return Tools{}, fmt.Errorf("%w: git could not be run (%w)", ErrOldGit, err)
	}
	if err := GitVersionOK(v); err != nil {
		return Tools{}, err
	}
	t.Git = git
	t.Docker, _ = system.LookPathIn("docker", env)
	switch runtime.GOOS {
	case "darwin":
		t.Caffeinate, _ = system.LookPathIn("caffeinate", env)
	case "windows":
		if t.Sh, err = gitSh(ctx, run.In(dir, env.Vars())); err != nil {
			return Tools{}, err
		}
	}
	return t, nil
}
