//go:build unix

package system

import (
	"errors"
	"syscall"
)

// processesOf are the members of pgid with their starts and commands.
func processesOf(pgid int) ([]HeldBy, error) {
	pids, err := groupMembers(pgid)
	if err != nil {
		return nil, err
	}
	var out []HeldBy
	for _, pid := range pids {
		start, err := ProcessStart(pid)
		if errors.Is(err, ErrNoProcess) {
			continue
		}
		out = append(out, HeldBy{PID: pid, Start: start, Command: ProcessCommand(pid)})
	}
	return out, nil
}

// Signal sends sig to the process h names, only while it is still that
// process (its start read again right before); it says whether it did.
func (h HeldBy) Signal(sig groupSignal) bool { return h.send(unixSignal(sig)) }

// send is Signal with a signal of the system's.
func (h HeldBy) send(s syscall.Signal) bool {
	if CheckProcess(h.PID, h.Start) != ProcessOurs {
		return false
	}
	return syscall.Kill(h.PID, s) == nil
}

// unixSignal is the system's signal for sig.
func unixSignal(sig groupSignal) syscall.Signal {
	return map[groupSignal]syscall.Signal{SigInterrupt: syscall.SIGINT, SigTerminate: syscall.SIGTERM, SigKill: syscall.SIGKILL}[sig]
}
