//go:build windows

// A worktree's setup on Windows: its file run by the sh of Git for Windows.

package place

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// SetupCommand is the command that runs a worktree's .quadit/setup:
// Windows starts no script by its #! line, so the sh of the Git for
// Windows whose git the runner runs (env is the runner's) runs it. It is
// stopped by its group, never by a context.
func SetupCommand(prep context.Context, env []string, setup string) (*exec.Cmd, error) {
	sh, err := gitSh(prep, "", env)
	if err != nil {
		return nil, err
	}
	return exec.CommandContext(context.WithoutCancel(prep), sh, filepath.ToSlash(setup)), nil
}

// gitSh is the sh of the Git for Windows the runner's git (exe; "": the
// one on this process's PATH) is of: its exec path is
// <git>\mingw64\libexec\git-core, its sh <git>\bin\sh.exe (which puts its
// tools on the PATH) or <git>\usr\bin\sh.exe.
func gitSh(ctx context.Context, exe string, env []string) (string, error) {
	execPath, err := GitCall{Exe: exe, Env: env}.Line(ctx, "--exec-path")
	if err != nil {
		return "", fmt.Errorf("git does not say where it is: %w", err)
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(filepath.FromSlash(execPath))))
	for _, sh := range []string{filepath.Join(root, "bin", "sh.exe"), filepath.Join(root, "usr", "bin", "sh.exe")} {
		if st, err := os.Stat(sh); err == nil && st.Mode().IsRegular() {
			return sh, nil
		}
	}
	return "", fmt.Errorf("on Windows the sh of Git for Windows runs it, and the git here (%s) has none: install Git for Windows (MinGit has no sh)", root)
}
