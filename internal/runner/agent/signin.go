// A program's own sign-in, started for a person who asked for it in
// Quadit: the program opens their browser at its provider's page, and keeps
// what comes of it where it always does. Quadit sees none of it: it waits
// for the program to end, and then asks it whether it is signed in
// (signedIn), as it does of any.

package agent

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/system"
)

// SignInIn is how a program's sign-in is started: in Dir, with Env.
type SignInIn struct {
	Env []string
	Dir string
}

// screenNames are the variables by which a program on Linux finds the
// person's screen and their browser. No run is given them: nothing of a
// run's is to be shown there.
var screenNames = []string{"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "XDG_RUNTIME_DIR", "XDG_CURRENT_DESKTOP", "XDG_SESSION_TYPE",
	"DBUS_SESSION_BUS_ADDRESS", "BROWSER"}

// ScreenVars are the variables of env that lead to the person's screen.
func ScreenVars(env []string) []string {
	var out []string
	for _, kv := range env {
		if name, _, _ := strings.Cut(kv, "="); slices.Contains(screenNames, system.EnvName(name)) {
			out = append(out, kv)
		}
	}
	return out
}

// signInStop is how long a sign-in told to end has for it.
const signInStop = 2 * time.Second

// SignIn runs prog's own sign-in until the person finished it there, or
// ctx ends. What it prints is nobody's to read: it may name the person. It
// runs in no group of the runner's: a browser it opened outlives it, and is
// the person's.
func SignIn(ctx context.Context, prog Program, path string, in SignInIn) error {
	cmd, err := system.ProgramCommand(ctx, path, prog.SignIn())
	if err != nil {
		return err
	}
	cmd.Dir, cmd.Env = in.Dir, in.Env
	cmd.Cancel = func() error {
		if cmd.Process.Signal(syscall.SIGTERM) == nil { // passed on by a launcher to the program it started
			return nil
		}
		return cmd.Process.Signal(os.Kill) // Windows has no other
	}
	cmd.WaitDelay = signInStop
	system.NoWindow(cmd)
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%s's sign-in did not finish: %w", prog.Title(), err)
	}
	return nil
}
