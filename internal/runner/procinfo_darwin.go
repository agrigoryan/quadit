package runner

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// zombie is the state of a process that ended and is not reaped yet
// (SZOMB in sys/proc.h).
const zombie = 5

// processInfo is what the kernel keeps of the process pid (sysctl
// kern.proc.pid): its start, seconds and microseconds, and whether it
// ended unreaped.
func processInfo(pid int) (start string, ended bool, err error) {
	raw, err := unix.SysctlRaw("kern.proc.pid", pid)
	if err != nil {
		return "", false, err
	}
	if len(raw) == 0 {
		return "", false, errNoProcess
	}
	if len(raw) != int(unsafe.Sizeof(unix.KinfoProc{})) {
		return "", false, fmt.Errorf("the kernel's record of process %d has %d bytes", pid, len(raw))
	}
	k := (*unix.KinfoProc)(unsafe.Pointer(&raw[0]))
	if int(k.Proc.P_pid) != pid {
		return "", false, fmt.Errorf("the kernel answered for process %d, not %d", k.Proc.P_pid, pid)
	}
	t := k.Proc.P_starttime
	return fmt.Sprintf("darwin:%d.%06d", t.Sec, t.Usec), k.Proc.P_stat == zombie, nil
}

// groupLive counts the processes of the group pgid that have not ended
// (sysctl kern.proc.pgrp).
func groupLive(pgid int) (int, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", pgid)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range procs {
		if p.Proc.P_stat != zombie {
			n++
		}
	}
	return n, nil
}
