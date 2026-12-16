package runner

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// procStat is the fields of /proc/PID/stat a runner reads: the state
// (field 3), the process group (5) and the start in clock ticks after
// boot (22). The command's name (2) is in parentheses and may hold
// anything, so fields are counted from the last ')'.
type procStat struct {
	state byte
	pgrp  int
	ticks string
}

func readProcStat(pid int) (procStat, error) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return procStat{}, errNoProcess
	}
	if err != nil {
		return procStat{}, err
	}
	end := bytes.LastIndexByte(raw, ')')
	if end < 0 {
		return procStat{}, fmt.Errorf("/proc/%d/stat cannot be read", pid)
	}
	fields := strings.Fields(string(raw[end+1:]))
	if len(fields) < 20 || len(fields[0]) != 1 {
		return procStat{}, fmt.Errorf("/proc/%d/stat cannot be read", pid)
	}
	pgrp, err := strconv.Atoi(fields[2])
	if err != nil {
		return procStat{}, fmt.Errorf("/proc/%d/stat cannot be read", pid)
	}
	return procStat{state: fields[0][0], pgrp: pgrp, ticks: fields[19]}, nil
}

// processInfo is what the kernel keeps of the process pid: its start, as
// the boot's id, the pid namespace its pid is read in (containers share
// a boot) and the clock ticks after the boot, and whether it ended
// unreaped.
func processInfo(pid int) (start string, ended bool, err error) {
	st, err := readProcStat(pid)
	if err != nil {
		return "", false, err
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", false, err
	}
	ns, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		return "", false, err
	}
	bootID := strings.TrimSpace(string(boot))
	if bootID == "" || ns == "" || strings.Trim(st.ticks, "0123456789") != "" || st.ticks == "" {
		return "", false, fmt.Errorf("what the kernel keeps of process %d cannot be read", pid)
	}
	return "linux:" + bootID + ":" + ns + ":" + st.ticks, st.state == 'Z' || st.state == 'X', nil
}

// groupLive counts the processes of the group pgid that have not ended.
func groupLive(pgid int) (int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		st, err := readProcStat(pid)
		if errors.Is(err, errNoProcess) {
			continue // it ended meanwhile
		}
		if err != nil {
			return 0, err // a process that cannot be read may be of the group: not known
		}
		if st.pgrp == pgid && st.state != 'Z' && st.state != 'X' {
			n++
		}
	}
	return n, nil
}
