// Package runner is the runner: what serves a person's computer to Quadit,
// claiming the runs of agents given work by that person and starting the
// agent programs for them in the person's folders. Its face is Serve and
// its Config; the person's commands (quadit runner …) read and write the
// computer's Setup and call the Server for it.
//
// It hides the protocol's rhythm (claims, renewals, long polls, reports
// sent again under their ids), each program's command line, output
// format, error words and session files, and each system's way of
// grouping and stopping processes. Nothing in it reads a login file or
// assumes a terminal or a desktop.
//
// Files:
//
//	serve.go           Serve: one runner per computer, recovery first, registration, the claims
//	run.go             one run: its record, folder, session, attempts and end
//	attempt.go         one start of a program, watched until it ends
//	recover.go         what an earlier runner left, finished before anything new
//	runfiles.go        a run's files, by its id and its claim's
//	inspect.go         what the person's commands read of the runs (status, clear, forget)
//	server.go          the Server interface and the shapes of its calls
//	httpserver.go      the Server over HTTP
//	local.go           the computer's local state: Setup, run records, locks, logs, session marks
//	lock_unix.go       file locks on macOS and Linux
//	lock_windows.go    file locks on Windows
//	programs.go        finding and probing the programs; their environment
//	prompt.go          the prompts a run gives its program
//	program.go         the agentProgram interface, the run spec, events, steps and outcomes
//	claude.go          Claude Code
//	codex.go           Codex
//	lines.go           reading a program's output a line at a time
//	ladder.go          stopping a process group, a signal at a time
//	process.go         knowing a process by its kernel start time
//	procinfo_*.go      reading that start time (sysctl on macOS, /proc on Linux)
//	identity_*.go      a folder's identity, whatever its spelling
//	system_unix.go     process groups, the launch barrier and keep-awake on macOS and Linux
//	system_windows.go  job objects, a suspended start and keep-awake on Windows
//	runlog.go          a run's log of what its program printed
//	fakeagent/         a stand-in for the programs, for tests
package runner
