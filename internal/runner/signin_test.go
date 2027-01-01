package runner

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/seam"
)

// signedOut is a world whose program is signed out, and waits for its
// person's browser once its sign-in is started: finish is them done there.
func signedOut(t *testing.T, program string) (w *world, waiting func() string, finish func()) {
	t.Helper()
	w = newWorld(t, program)
	browser := filepath.Join(w.root, "browser")
	w.env = append(w.env, "FAKEAGENT_SIGNIN="+filepath.Join(w.root, "signed-in"), "FAKEAGENT_BROWSER="+browser, "DISPLAY=:7")
	return w, func() string {
			env, _ := os.ReadFile(browser + ".waiting")
			return string(env)
		}, func() {
			write(t, browser, "")
		}
}

// Each program is signed in the same way: its own sign-in runs, in the
// folder the setup in force has it in, until its person is done in their
// browser; the programs are then looked at again, and the answer says it.
func TestAProgramIsSignedInByItsOwnSignIn(t *testing.T) {
	t.Parallel()
	for _, program := range core.Programs {
		for _, setup := range core.Setups {
			t.Run(program+" "+setup, func(t *testing.T) {
				t.Parallel()
				w, waiting, finish := signedOut(t, program)
				w.eng.Setup = setup
				w.serving(t)
				probes := len(w.eng.Of("Programs"))
				go func() {
					w.waitFor(t, "the browser", func() bool { return waiting() != "" })
					finish()
				}()
				var in seam.SignInDone
				bodyOf(t, w.ask(t, seam.RequestSignIn, seam.SignInArgs{Program: program}), &in)
				if !in.SignedIn || len(w.eng.Of("Programs")) != probes+1 {
					t.Fatalf("signed in %v, looked at %d times more", in.SignedIn, len(w.eng.Of("Programs"))-probes)
				}
				prog, _ := agent.Known(program)
				env := strings.Split(waiting(), "\n")
				own := filepath.Join(w.dir, dirHomes, program)
				if v := prog.Folder().Variable; v != "" && (valueOf(env, v) == own) != agent.OwnFolder(prog, setup) {
					t.Errorf("%s=%q", v, valueOf(env, v))
				}
				if valueOf(env, "DISPLAY") != ":7" {
					t.Error("it is not told where its person's screen is")
				}
				if slices.ContainsFunc(w.runner().probeEnv(setup)(prog), func(kv string) bool { return strings.HasPrefix(kv, "DISPLAY=") }) {
					t.Error("a run is told where its person's screen is")
				}
			})
		}
	}
}

// Asked again, the sign-in under way ends and a new one starts; one left
// alone ends by itself, and says that nobody is signed in.
func TestASignInAskedAgainStartsAnew(t *testing.T) {
	t.Parallel()
	w, waiting, finish := signedOut(t, core.ProgramCodex)
	w.serving(t)
	first := make(chan seam.Answer, 1)
	go func() { first <- w.ask(t, seam.RequestSignIn, seam.SignInArgs{Program: core.ProgramCodex}) }()
	w.waitFor(t, "the first", func() bool { return waiting() != "" })
	second := make(chan seam.Answer, 1)
	go func() { second <- w.ask(t, seam.RequestSignIn, seam.SignInArgs{Program: core.ProgramCodex}) }()
	if a := <-first; a.State != seam.AnswerRefused || a.Reason != seam.AnswerInterrupted {
		t.Fatalf("the first %+v", a)
	}
	finish()
	var in seam.SignInDone
	if bodyOf(t, <-second, &in); !in.SignedIn {
		t.Fatal("the second signed nobody in")
	}
	if a := w.ask(t, seam.RequestSignIn, seam.SignInArgs{Program: "gemini"}); a.State != seam.AnswerRefused || a.Reason != seam.AnswerBadArgs {
		t.Fatalf("a program not there %+v", a)
	}

	w, _, _ = signedOut(t, core.ProgramClaude)
	w.times.signInWithin = 1
	w.serving(t)
	in.SignedIn = true
	if bodyOf(t, w.ask(t, seam.RequestSignIn, seam.SignInArgs{Program: core.ProgramClaude}), &in); in.SignedIn {
		t.Fatal("signed in with nobody at the browser")
	}
}

// Another setup's folder holds no session of the one before: the agent
// starts a new one, and is told that it goes on without it. One that works
// in its person's folder is given theirs, and Quadit's hook beside it.
func TestTheSetupSaysWhichFolderAProgramWorksIn(t *testing.T) {
	t.Parallel()
	r := &Runner{env: []string{"PATH=/bin", "HOME=/Users/ann"}, d: Deps{Home: "/Users/ann", Dir: t.TempDir()}}
	for _, c := range []struct {
		prog            agent.Program
		clean, personal string
	}{
		{agent.ClaudeCode{}, "/Users/ann/.claude", "/Users/ann/.claude"},
		{agent.Codex{}, filepath.Join(r.d.Dir, dirHomes, "codex"), "/Users/ann/.codex"},
		{agent.Antigravity{}, filepath.Join(r.d.Dir, dirHomes, "agy"), "/Users/ann/.gemini"},
	} {
		for setup, want := range map[string]string{core.SetupClean: c.clean, core.SetupPersonal: c.personal} {
			cl := &claim{r: r, prog: c.prog, home: "/Users/ann", g: &seam.Grant{Agent: seam.GrantAgent{Setup: setup}}}
			if got := cl.programFolder(); got != filepath.FromSlash(want) {
				t.Errorf("%s, %s: %s, want %s", c.prog.Name(), setup, got, want)
			}
			if got := cl.madeFolder(); got != filepath.Join(r.d.Dir, dirHomes, c.prog.Name()) {
				t.Errorf("%s, %s: Quadit's folder is %s", c.prog.Name(), setup, got)
			}
		}
	}
}
