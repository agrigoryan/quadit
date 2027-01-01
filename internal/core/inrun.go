// The one sentence every command a run may not use says, and how a quadit
// knows it works for a run.

package core

import "os"

// InsideRun reports whether this quadit works for a run Quadit started:
// QUADIT_RUN alone says so. A person's shell with QUADIT_URL and
// QUADIT_TOKEN exported is not a run.
func InsideRun() bool { return os.Getenv("QUADIT_RUN") != "" }

// RunsQuadit is the quadit binary of the server that started the run this
// one works for, "" for none. It is first in the run's PATH, but a program
// whose shell reads the person's own settings (Codex) may find another
// quadit before it, of another version.
func RunsQuadit() string {
	if !InsideRun() {
		return ""
	}
	return os.Getenv("QUADIT_BIN")
}

// NotInRun is what a command refused inside a run says: the install's own
// commands (serve, admin, backup, restore, upgrade) and the person's own
// setup (login, logout, use, runner). It guards against an accident, not
// against the program, which runs as the person.
func NotInRun(cmd string) string {
	return "quadit " + cmd + " is not available inside a run: it acts on this computer's install or the person's own setup, not on the run's task"
}
