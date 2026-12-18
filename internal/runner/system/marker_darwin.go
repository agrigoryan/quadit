package system

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// MarkedProcesses are the processes of this user that carry the marker
// of the group id (sysctl kern.procargs2). macOS shows the environment of
// this user's processes but Apple's own programs (/bin/sh, /bin/sleep,
// /usr/bin/git ...): one of those is not found by its marker.
func MarkedProcesses(id string) ([]HeldBy, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Getuid())
	if err != nil {
		return nil, err
	}
	self := os.Getpid()
	var out []HeldBy
	for _, p := range procs {
		pid := int(p.Proc.P_pid)
		if pid == self || pid <= 0 || p.Proc.P_stat == zombie {
			continue
		}
		env, err := processEnviron(pid)
		if err != nil || !carries(env, id) {
			continue // gone meanwhile, or not to be read: not found
		}
		start, err := ProcessStart(pid)
		if errors.Is(err, ErrNoProcess) {
			continue
		}
		out = append(out, HeldBy{PID: pid, Start: start, Command: ProcessCommand(pid)})
	}
	return out, nil
}

// processEnviron is the environment of pid, as kern.procargs2 shows it:
// its argument count, its program's path, padding, its arguments, then
// its environment, each NUL-ended. Empty when the system hides it.
func processEnviron(pid int) ([]string, error) {
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return nil, err
	}
	if len(raw) < 4 {
		return nil, errors.New("the kernel's arguments of the process are short")
	}
	argc := int(binary.LittleEndian.Uint32(raw[:4]))
	rest := raw[4:]
	i := bytes.IndexByte(rest, 0) // the program's path
	if i < 0 {
		return nil, nil
	}
	rest = rest[i:]
	for len(rest) > 0 && rest[0] == 0 {
		rest = rest[1:]
	}
	for range argc {
		i := bytes.IndexByte(rest, 0)
		if i < 0 {
			return nil, nil
		}
		rest = rest[i+1:]
	}
	var env []string
	for len(rest) > 0 {
		i := bytes.IndexByte(rest, 0)
		if i <= 0 {
			break // an empty string ends the environment
		}
		env = append(env, string(rest[:i]))
		rest = rest[i+1:]
	}
	return env, nil
}
