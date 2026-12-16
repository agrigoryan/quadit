// Package runner holds what a runner needs to start an agent program on a
// person's computer and to read it: the programs behind one interface,
// their output read as events and an outcome, the process group a program
// runs in and the ladder that stops it with everything it started, keeping
// the computer awake meanwhile, and the log of what it printed. Nothing
// runs a program with it yet; quadit guard borrows its process groups.
//
// It hides each program's command line, output format, error words and
// session files, and each system's way of grouping and stopping processes:
// a caller names a program, gives it a RunSpec, and reads Events and an
// Outcome.
//
// Files:
//
//	program.go         the Program interface, the run spec, events, steps and outcomes
//	claude.go          Claude Code
//	codex.go           Codex
//	lines.go           reading a program's output a line at a time
//	ladder.go          stopping a process group, a signal at a time
//	system_unix.go     process groups and keep-awake on macOS and Linux
//	system_windows.go  job objects and keep-awake on Windows
//	runlog.go          a run's log of what its program printed
//	fakeagent/         a stand-in for the programs, for tests
package runner
