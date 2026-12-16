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
// The kernel is asked first whether the group has any process at all; only
// then is /proc read, where a process that cannot be read is passed over
// unless no live member was seen (it may be the one): "not known" then,
// never a reason to take every other group for not known.
func groupLive(pgid int) (int, error) {
	pids, err := groupMembers(pgid)
	return len(pids), err
}

// groupMembers are the processes of the group pgid that have not ended,
// as groupLive counts them.
func groupMembers(pgid int) ([]int, error) {
	if pgid <= 1 {
		return nil, fmt.Errorf("no group %d to look at", pgid)
	}
	if err := syscall.Kill(-pgid, 0); errors.Is(err, syscall.ESRCH) {
		return nil, nil // no process in it, ended or not
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var pids []int
	var unread error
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
			unread = err
			continue
		}
		if st.pgrp == pgid && st.state != 'Z' && st.state != 'X' {
			pids = append(pids, pid)
		}
	}
	if len(pids) == 0 && unread != nil {
		return nil, fmt.Errorf("group %d has a process, and one that cannot be read may be it: %w", pgid, unread)
	}
	return pids, nil
}

// sameBoot is whether a process start (processInfo's) is of this boot:
// the boot's id it names is this one's.
func sameBoot(start string) (bool, error) {
	parts := strings.SplitN(start, ":", 3)
	if len(parts) < 3 || parts[0] != "linux" || parts[1] == "" {
		return false, fmt.Errorf("the start %q cannot be read", start)
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return false, err
	}
	return parts[1] == strings.TrimSpace(string(boot)), nil
}
