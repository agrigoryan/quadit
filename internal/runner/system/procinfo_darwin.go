package system

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// zombie is the state of a process that ended and is not reaped yet
// (SZOMB in sys/proc.h).
const zombie = 5

// ProcessInfo is what the kernel keeps of the process pid (sysctl
// kern.proc.pid): its start, seconds and microseconds, and whether it
// ended unreaped.
func ProcessInfo(pid int) (start string, ended bool, err error) {
	raw, err := unix.SysctlRaw("kern.proc.pid", pid)
	if err != nil {
		return "", false, err
	}
	if len(raw) == 0 {
		return "", false, ErrNoProcess
	}
	if len(raw) != int(unsafe.Sizeof(unix.KinfoProc{})) {
		return "", false, fmt.Errorf("the kernel's record of process %d has %d bytes", pid, len(raw))
	}
	k := (*unix.KinfoProc)(unsafe.Pointer(&raw[0]))
	if int(k.Proc.P_pid) != pid {
		return "", false, fmt.Errorf("the kernel answered for process %d, not %d", k.Proc.P_pid, pid)
	}
	return startOf(k), k.Proc.P_stat == zombie, nil
}

// startOf is a process's start as it is recorded.
func startOf(k *unix.KinfoProc) string {
	t := k.Proc.P_starttime
	return fmt.Sprintf("darwin:%d.%06d", t.Sec, t.Usec)
}

// processTable is every process that has not ended (sysctl
// kern.proc.all).
func processTable() ([]tableEntry, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	var out []tableEntry
	for i := range procs {
		if p := &procs[i]; p.Proc.P_stat != zombie {
			out = append(out, tableEntry{pid: int(p.Proc.P_pid), ppid: int(p.Eproc.Ppid), pgid: int(p.Eproc.Pgid), start: startOf(p)})
		}
	}
	return out, nil
}

// GroupLive counts the processes of the group pgid that have not ended.
func GroupLive(pgid int) (int, error) {
	pids, err := groupMembers(pgid)
	return len(pids), err
}

// groupMembers are the processes of the group pgid that have not ended
// (sysctl kern.proc.pgrp).
func groupMembers(pgid int) ([]int, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", pgid)
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, p := range procs {
		if p.Proc.P_stat != zombie {
			pids = append(pids, int(p.Proc.P_pid))
		}
	}
	return pids, nil
}
