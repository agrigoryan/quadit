package system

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
// (field 3), the parent (4), the process group (5) and the start in clock ticks after
// boot (22). The command's name (2) is in parentheses and may hold
// anything, so fields are counted from the last ')'.
type procStat struct {
	state byte
	ppid  int
	pgrp  int
	ticks string
}

func readProcStat(pid int) (procStat, error) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return procStat{}, ErrNoProcess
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
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return procStat{}, fmt.Errorf("/proc/%d/stat cannot be read", pid)
	}
	pgrp, err := strconv.Atoi(fields[2])
	if err != nil {
		return procStat{}, fmt.Errorf("/proc/%d/stat cannot be read", pid)
	}
	return procStat{state: fields[0][0], ppid: ppid, pgrp: pgrp, ticks: fields[19]}, nil
}

// ProcessInfo is what the kernel keeps of the process pid: its start, as
// the boot's id, the pid namespace its pid is read in (containers share
// a boot) and the clock ticks after the boot, and whether it ended
// unreaped.
func ProcessInfo(pid int) (start string, ended bool, err error) {
	st, err := readProcStat(pid)
	if err != nil {
		return "", false, err
	}
	since, err := startsSince()
	if err != nil {
		return "", false, err
	}
	if strings.Trim(st.ticks, "0123456789") != "" || st.ticks == "" {
		return "", false, fmt.Errorf("what the kernel keeps of process %d cannot be read", pid)
	}
	return since + st.ticks, st.ended(), nil
}

// ended says whether the process ended unreaped.
func (st procStat) ended() bool { return st.state == 'Z' || st.state == 'X' }

// startsSince is what every start is recorded with before its ticks: the
// boot's id and the pid namespace.
func startsSince() (string, error) {
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", err
	}
	ns, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		return "", err
	}
	bootID := strings.TrimSpace(string(boot))
	if bootID == "" || ns == "" {
		return "", errors.New("the kernel's boot id or pid namespace cannot be read")
	}
	return "linux:" + bootID + ":" + ns + ":", nil
}

// processTable is every process that has not ended, those that cannot be
// read passed over.
func processTable() ([]tableEntry, error) {
	since, err := startsSince()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var out []tableEntry
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if st, err := readProcStat(pid); err == nil && !st.ended() {
			out = append(out, tableEntry{pid: pid, ppid: st.ppid, pgid: st.pgrp, start: since + st.ticks})
		}
	}
	return out, nil
}

// GroupLive counts the processes of the group pgid that have not ended.
// The kernel is asked first whether the group has any process at all; only
// then is /proc read, where a process that cannot be read is passed over
// unless no live member was seen (it may be the one): "not known" then,
// never a reason to take every other group for not known.
func GroupLive(pgid int) (int, error) {
	pids, err := groupMembers(pgid)
	return len(pids), err
}

// groupMembers are the processes of the group pgid that have not ended,
// as GroupLive counts them.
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
		if errors.Is(err, ErrNoProcess) {
			continue // it ended meanwhile
		}
		if err != nil {
			unread = err
			continue
		}
		if st.pgrp == pgid && !st.ended() {
			pids = append(pids, pid)
		}
	}
	if len(pids) == 0 && unread != nil {
		return nil, fmt.Errorf("group %d has a process, and one that cannot be read may be it: %w", pgid, unread)
	}
	return pids, nil
}
