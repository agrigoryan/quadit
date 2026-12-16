//go:build unix

package runner_test

// The test binary as the quadit command, for the end-to-end tests: a
// program the runner starts finds it on its PATH by that name (a link to
// the binary), and the tests run it so for a person's commands too.

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/agrigoryan/quadit/internal/cli"
	"github.com/agrigoryan/quadit/internal/runner"
)

// The hook is in place before TestMain runs: package variables are set
// first.
var _ = setAsQuadit()

func setAsQuadit() bool {
	runner.AsQuadit = func() bool {
		if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") != "quadit" {
			return false
		}
		cli.Version = "1.0.0-test"
		os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
		return true
	}
	return true
}
