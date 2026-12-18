// Package runner is the runner component of the holder (§2): it is
// granted claims by the engine across the seam (seam.Engine) and runs the
// agent programs for them in the sources and trees on this host, and its
// dispatcher runs the operations on them (merges, removals, clean-ups).
// Its face is New, Run, Wake and Await (seam.Host). It reads no
// process-global state: the environment, the home and the clock are its
// Deps; its tools are found once as it starts, through its groups.
//
// It hides each claim's life on the seam (a reservation, the grant,
// Preparing, the locks, the tree, setup, Launched before the gate, the
// accept, the transcript, the end and the reap), each program's command
// line, output format, error words and session files, and each system's
// way of grouping and stopping processes.
//
// Below it, each a package of its own: seam (the engine's calls), agent
// (the programs), place (git, trees and their facts), locks (the lock
// files beside git), system (each system's processes, groups and files),
// masker (what is never written), ops (the operations on trees) and wire
// (the shapes written across the seam).
//
// Files:
//
//	runner.go       Deps, New, Run: the holder's loop, the reservations and the grants
//	fence.go        the fence guard every engine call goes through
//	logmask.go      the server's log, masked
//	claim.go        one claim: its life from its grant to its Reaped
//	prepare.go      its place: the sources, the folder of a chat of no project, the locks
//	tree.go         a task's worktree: observed, made, set up
//	attempt.go      one start of a program, held until Launched, watched until it ends
//	items.go        the claim's one writer of its accept and its transcript
//	transcript.go   a run's transcript: the program's events made items, held until written
//	claim_prompt.go the prompt of a claim, from its grant
//	prompt.go       the prompts a run gives its program
//	retain.go       what is kept until its groups are proven gone: a claim's place, an operation's locks
//	recover.go      the recovery pass: groups left reaped or quarantined, Settle, Reaped, operations classified, trees observed
//	sources.go      a source's check (§8)
//	requests.go     the requests of this binding: taken, acted on, answered
//	dispatch.go     the dispatcher: operations from their locks to Finish, held calls, clean-ups
//	logs.go         the logs kept
//	runlog.go       a run's log of what its program printed, masked
//	fakeagent/      a stand-in for the programs, for tests
package runner
