//go:build unix

// A worktree's setup on macOS and Linux: its file run by its #! line.

package place

import (
	"context"
	"os/exec"
)

// SetupCommand is the command that runs a worktree's .quadit/setup: the
// file itself, by its #! line. It is stopped by its group, never by a
// context.
func SetupCommand(prep context.Context, _ []string, setup string) (*exec.Cmd, error) {
	return exec.CommandContext(context.WithoutCancel(prep), setup), nil
}
