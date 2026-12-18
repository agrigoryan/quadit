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
// Below it, each a package of its own: agent (the programs), place (git
// and worktrees), system (each system's processes, locks and files) and
// wire (the server's calls and their shapes).
//
// Files:
//
//	serve.go           Serve: one runner per computer, recovery first, registration, the claims
//	run.go             one run: its record, folder, session, attempts and end
//	attempt.go         one start of a program, watched until it ends
//	transcript.go      a run's transcript: the program's events made items, held until sent
//	recover.go         what an earlier runner left, finished before anything new
//	runfiles.go        a run's files, by its id and its claim's
//	inspect.go         what the person's commands read of the runs (status, clear, forget)
//	local.go           the computer's local state: Setup, run records, locks, logs, session marks
//	prompt.go          the prompts a run gives its program
//	worktree_run.go    a run in a folder of worktree mode
//	sweep.go           the worktrees looked at, kept or removed
//	merge.go           quadit runner merge
//	runlog.go          a run's log of what its program printed
//	fakeagent/         a stand-in for the programs, for tests
package runner
