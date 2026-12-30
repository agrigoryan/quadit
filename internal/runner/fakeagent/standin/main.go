// Command standin is fakeagent as a program of its own, for the desktop
// app's end-to-end tests (desktop/test/e2e/agents.spec.ts): copied as
// claude, codex or agy onto the PATH a test's login shell says, it is the
// program the app's runner starts, with no real agent program anywhere.
// It plays FAKEAGENT_SCRIPTS and reads the rest of the environment as
// fakeagent says. Built only for those tests:
//
//	go build -o bin/fakeagent ./internal/runner/fakeagent/standin
package main

import (
	"fmt"
	"os"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
)

func main() {
	// It is a stand-in whatever its environment: nothing else is in this program.
	if err := fakeagent.Mark(); err != nil {
		fmt.Fprintln(os.Stderr, "standin:", err)
		os.Exit(2)
	}
	fakeagent.Main(nil)
	fmt.Fprintln(os.Stderr, "standin: name it claude, codex or agy (or set FAKEAGENT), to be that program")
	os.Exit(2)
}
