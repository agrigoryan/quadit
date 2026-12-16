//go:build unix

package runner

import (
	"bytes"
	"os/exec"
	"strconv"
	"syscall"
)

// alive reports whether a process lives (a zombie not reaped counts as gone).
func alive(pid int) bool {
	if pid == 0 || syscall.Kill(pid, 0) != nil {
		return false
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	return err == nil && len(bytes.TrimSpace(out)) > 0 && !bytes.HasPrefix(bytes.TrimSpace(out), []byte("Z"))
}

// groupLeft reports whether anything of the process group pid leads is left.
func groupLeft(pid int) bool { return syscall.Kill(-pid, 0) == nil && alive(pid) }

// killLeft kills what a failed test left: a process, and its group.
func killLeft(pid int) {
	if pid == 0 {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL) // a group left by a failed test
	_ = syscall.Kill(pid, syscall.SIGKILL)
}
