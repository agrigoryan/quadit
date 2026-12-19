// The one sentence every command a run may not use says, and how a quadit
// knows it works for a run.

package core

import "os"

// InsideRun reports whether this quadit works for a run Quadit started:
// QUADIT_RUN (cold runs) or QUADIT_RUN_FILE (warm sessions) says so. A
// person's shell with QUADIT_URL and QUADIT_TOKEN exported is not a run.
func InsideRun() bool { return os.Getenv("QUADIT_RUN") != "" || os.Getenv("QUADIT_RUN_FILE") != "" }

// NotInRun is what a command refused inside a run says: the install's own
// commands (serve, admin, backup, restore, upgrade) and the person's own
// setup (login, logout, use, runner). It guards against an accident, not
// against the program, which runs as the person.
func NotInRun(cmd string) string {
	return "quadit " + cmd + " is not available inside a run: it acts on this computer's install or the person's own setup, not on the run's task"
}
