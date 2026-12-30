//go:build unix

package system

import (
	"os"
	"syscall"
)

// tableEntry is a process as the kernel's table shows it: whose child it
// is, the group it is in, and its start (ProcessStart's), read together,
// so what is found is signaled only while it is still that process.
type tableEntry struct {
	pid, ppid, pgid int
	start           string
}

// killRounds bounds how often killAll looks for more: what it found is
// stopped and starts nothing, so a look past the second finds something
// only when a process it may not signal keeps starting others.
const killRounds = 8

// killAll ends every process of the group and everything they started,
// in whatever group it is: the agent programs start each command in a
// group of its own and end it themselves when they are asked to stop,
// which SIGKILL gives them no turn to do. Everything is stopped where it
// is (SIGSTOP) before anything is killed: a process killed first would
// leave its children to init, no longer to be told from any other's, and
// one left running could start more meanwhile. What a process that has
// ended left behind is found by the group's marker alone (GroupMarker).
func (g *ProcessGroup) killAll() {
	_ = syscall.Kill(-g.Pgid, syscall.SIGSTOP)
	g.killOutside()
	_ = syscall.Kill(-g.Pgid, syscall.SIGKILL)
}

// killOutside is killAll for what the group started outside itself.
func (g *ProcessGroup) killOutside() {
	for _, p := range g.outside {
		p.send(syscall.SIGSTOP)
	}
	for range killRounds {
		stopped := false
		for _, p := range g.startedOutside() {
			g.outside = append(g.outside, p)
			stopped = p.send(syscall.SIGSTOP) || stopped
		}
		if !stopped {
			break
		}
	}
	for _, p := range g.outside {
		p.send(syscall.SIGKILL)
	}
}

// noteOutside remembers what the group runs outside itself, before it is
// asked to stop: a program may end and leave the command it was running,
// which then has no parent to be told by, nor a marker macOS shows.
func (g *ProcessGroup) noteOutside() {
	g.outside = append(g.outside, g.startedOutside()...)
}

// endLeft ends what the group left running outside itself, once nothing
// of the group is there to end it.
func (g *ProcessGroup) endLeft() {
	if n, err := GroupLive(g.Pgid); err == nil && n == 0 && !g.outsideGone() {
		g.killOutside()
	}
}

// startedOutside are the processes the group started that are in no group
// of its id, those known already (g.outside) left out: the descendants of
// its members and of the known ones, and those that carry its marker. A
// table that cannot be read finds none: the proofs decide (Gone).
func (g *ProcessGroup) startedOutside() []HeldBy {
	table, err := processTable()
	if err != nil {
		return nil
	}
	known := map[int]bool{}
	for _, p := range g.outside {
		known[p.PID] = true
	}
	children := map[int][]tableEntry{}
	var from []int
	for _, p := range table {
		children[p.ppid] = append(children[p.ppid], p)
		if p.pgid == g.Pgid || known[p.pid] {
			from = append(from, p.pid)
		}
	}
	var found []HeldBy
	add := func(p HeldBy) {
		known[p.PID] = true
		found = append(found, p)
		from = append(from, p.PID)
	}
	if g.id != "" {
		marked, _ := MarkedProcesses(g.id) // not to be read: the proofs decide
		for _, p := range marked {
			if pgid, err := syscall.Getpgid(p.PID); err == nil && pgid != g.Pgid && !known[p.PID] {
				add(p)
			}
		}
	}
	for i := 0; i < len(from); i++ {
		for _, p := range children[from[i]] {
			if p.pgid != g.Pgid && !known[p.pid] && p.pid != os.Getpid() {
				add(HeldBy{PID: p.pid, Start: p.start, Command: ProcessCommand(p.pid)})
			}
		}
	}
	return found
}

// outsideGone reports whether everything found outside the group, as it
// was asked to stop or killed, has ended.
func (g *ProcessGroup) outsideGone() bool {
	for _, p := range g.outside {
		start, ended, err := ProcessInfo(p.PID)
		if err == nil && !ended && start == p.Start {
			return false
		}
	}
	return true
}
