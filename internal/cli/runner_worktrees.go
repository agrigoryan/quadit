// quadit runner worktrees and quadit runner worktree remove: the tasks'
// worktrees on this computer.

package cli

import (
	"fmt"
	"text/tabwriter"

	agentrunner "github.com/agrigoryan/quadit/internal/runner"
)

// worktrees lists the tasks' worktrees: task, branch, state, size.
func (rc *runnerCommand) worktrees() error {
	s, err := rc.setup()
	if err != nil {
		return err
	}
	all := agentrunner.Worktrees(rc.ctx, rc.dir, s.MachineID)
	if len(all) == 0 {
		fmt.Fprintln(rc.out, "no worktrees on this computer")
		return nil
	}
	tw := tabwriter.NewWriter(rc.out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "TASK\tBRANCH\tSTATE\tSIZE\tFOLDER")
	for _, w := range all {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", w.Key, w.Branch, w.Words(), sizeWords(w.Bytes), w.Label)
	}
	return tw.Flush()
}

// removeWorktree removes a task's worktree, as the person asks.
func (rc *runnerCommand) removeWorktree(key string, discard bool) error {
	s, err := rc.setup()
	if err != nil {
		return err
	}
	return agentrunner.RemoveWorktree(rc.ctx, rc.dir, s.MachineID, key, discard, func(line string) { fmt.Fprintln(rc.out, line) })
}

// sizeWords say a size in bytes as a person reads it.
func sizeWords(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
