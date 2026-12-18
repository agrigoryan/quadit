package system

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// HoldHolders are the processes that hold the file at path open, found by
// each process's open files (/proc/<pid>/fd), the file compared by its
// identity, not its name.
func HoldHolders(path string) ([]HeldBy, error) {
	want, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var out []HeldBy
	self := os.Getpid()
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		fds, err := os.ReadDir(filepath.Join("/proc", e.Name(), "fd"))
		if err != nil {
			continue // ended meanwhile, or not ours to read: not a holder found
		}
		for _, fd := range fds {
			st, err := os.Stat(filepath.Join("/proc", e.Name(), "fd", fd.Name()))
			if err != nil || !os.SameFile(st, want) {
				continue
			}
			start, err := ProcessStart(pid)
			if errors.Is(err, ErrNoProcess) {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("process %d holds it and cannot be read: %w", pid, err)
			}
			out = append(out, HeldBy{PID: pid, Start: start, Command: ProcessCommand(pid)})
			break
		}
	}
	return out, nil
}

// ProcessCommand is the process's command name ("" when it cannot be
// read).
func ProcessCommand(pid int) string {
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "comm"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// GroupProcesses are the processes of the group pgid that have not
// ended, each with its start and command.
func GroupProcesses(pgid int) ([]HeldBy, error) {
	return processesOf(pgid)
}
