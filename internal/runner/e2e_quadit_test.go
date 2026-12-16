//go:build unix

package runner_test

// The test binary as the quadit command, for the end-to-end tests: a
// program the runner starts finds it on its PATH by that name (a link to
// the binary), and the tests run it so for a person's commands too.

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/agrigoryan/quadit/internal/cli"
	"github.com/agrigoryan/quadit/internal/runner"
)

// The hook is in place before TestMain runs: package variables are set
// first.
var _ = setAsQuadit()

func setAsQuadit() bool {
	runner.AsQuadit = func() bool {
		if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == "quadit-app" {
			asApp()
			return true
		}
		if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") != "quadit" {
			return false
		}
		cli.Version = "1.0.0-test"
		os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
		return true
	}
	return true
}

// asApp is the test binary as the desktop app holding a runner: it starts
// the quadit beside it with ARGS, holding the write end of its standard
// input and the read ends of its standard output and error (copied to
// QUADIT_TEST_APP_SAID while it lives), writes the runner's pid to
// QUADIT_TEST_APP_PID, and waits until it is killed.
func asApp() {
	cmd := exec.Command(filepath.Join(filepath.Dir(os.Args[0]), "quadit"), os.Args[1:]...)
	in, err := cmd.StdinPipe()
	if err != nil {
		os.Exit(1)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		os.Exit(1)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		os.Exit(1)
	}
	said, err := os.OpenFile(os.Getenv("QUADIT_TEST_APP_SAID"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		os.Exit(1)
	}
	if err := os.WriteFile(os.Getenv("QUADIT_TEST_APP_PID"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600); err != nil {
		os.Exit(1)
	}
	_, _ = io.Copy(said, out)
	_ = in.Close()
	_ = cmd.Wait()
	os.Exit(0)
}
