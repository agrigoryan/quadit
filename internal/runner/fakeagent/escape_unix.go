//go:build unix

package fakeagent

import (
	"os"
	"os/exec"
	"syscall"
)

// escape starts cmd in a session of its own, out of the program's group:
// with keep, holding every descriptor the program inherited past the
// three (its locks, its group's hold file); without, holding none.
func escape(cmd *exec.Cmd, keep bool) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if keep {
		for fd := 3; fd < 256; fd++ {
			f := os.NewFile(uintptr(fd), "")
			if f == nil {
				continue
			}
			if _, err := f.Stat(); err == nil {
				cmd.ExtraFiles = append(cmd.ExtraFiles, f)
			}
		}
	}
	return cmd.Start()
}
