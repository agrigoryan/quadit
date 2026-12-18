package system

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"strconv"
	"syscall"
)

// MarkedProcesses are the processes of this user that carry the marker
// of the group id (/proc/<pid>/environ). A process whose environment
// cannot be read is skipped only when it is gone, another user's, or
// made itself non-dumpable: its /proc entry is root's, so the marker
// proof does not see it (a declared limit).
func MarkedProcesses(id string) ([]HeldBy, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	uid, self := uint32(os.Getuid()), os.Getpid()
	var out []HeldBy
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		dir := "/proc/" + e.Name()
		st, err := os.Stat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if s, ok := st.Sys().(*syscall.Stat_t); !ok || s.Uid != uid {
			continue
		}
		env, err := processEnviron(pid)
		switch {
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ESRCH):
			continue // gone meanwhile
		case errors.Is(err, fs.ErrPermission):
			continue // not dumpable: its /proc is root's, its environment not this user's to read
		case err != nil:
			return nil, err
		}
		if !carries(env, id) {
			continue
		}
		start, err := ProcessStart(pid)
		if errors.Is(err, ErrNoProcess) {
			continue
		}
		out = append(out, HeldBy{PID: pid, Start: start, Command: ProcessCommand(pid)})
	}
	return out, nil
}

// splitNUL is NUL-separated strings.
func splitNUL(raw []byte) []string {
	var out []string
	for f := range bytes.SplitSeq(raw, []byte{0}) {
		if len(f) > 0 {
			out = append(out, string(f))
		}
	}
	return out
}

// processEnviron is the environment of pid, as the system shows it.
func processEnviron(pid int) ([]string, error) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
	if err != nil {
		return nil, err
	}
	return splitNUL(raw), nil
}
