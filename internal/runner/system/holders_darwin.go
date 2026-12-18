package system

import (
	"bytes"
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// HoldHolders cannot be found on macOS without proc_pidinfo, which Go
// does not reach: the proofs decide.
func HoldHolders(string) ([]HeldBy, error) { return nil, ErrCannotList }

// ProcessCommand is the process's command name, as the kernel keeps it
// (its first 16 bytes); "" when it cannot be read.
func ProcessCommand(pid int) string {
	raw, err := unix.SysctlRaw("kern.proc.pid", pid)
	if err != nil || len(raw) != int(unsafe.Sizeof(unix.KinfoProc{})) {
		return ""
	}
	k := (*unix.KinfoProc)(unsafe.Pointer(&raw[0]))
	name := k.Proc.P_comm[:]
	if i := bytes.IndexByte(name, 0); i >= 0 {
		name = name[:i]
	}
	return string(name)
}

// GroupProcesses are the processes of the group pgid that have not
// ended, each with its start and command.
func GroupProcesses(pgid int) ([]HeldBy, error) {
	out, err := processesOf(pgid)
	if err != nil {
		return nil, fmt.Errorf("group %d: %w", pgid, err)
	}
	return out, nil
}
