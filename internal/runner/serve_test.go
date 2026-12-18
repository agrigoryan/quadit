package runner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/masker"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

func TestARunIsClaimedAcceptedReportedAndEndsDone(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	end := w.srv.waitEnd(t, run)
	if end.State != wire.StateDone || end.Final != "Added a line saying hello to README." || end.SessionState != wire.SessionOK {
		t.Fatalf("the end: %+v", end)
	}
	r := w.srv.run(run)
	starts := w.starts()
	if len(starts) != 1 || r.accepted == nil || r.accepts != 1 {
		t.Fatalf("%d starts, accepted %+v (%d)", len(starts), r.accepted, r.accepts)
	}
	start := starts[0]
	session := start.Argv[slices.Index(start.Argv, "--session-id")+1]
	if r.accepted.ProgramSession != session || !r.accepted.Fresh || !id.Valid(session) {
		t.Fatalf("accepted %+v, the program was given session %s", r.accepted, session)
	}
	if start.Dir != w.folders["SVA"] {
		t.Fatalf("started in %s", start.Dir)
	}
	// The program's environment: the run's own Quadit, nothing of the
	// person's login or of another Claude Code session; Claude Code's
	// task tools on, for the plan.
	if start.Env["QUADIT_URL"] != "https://quadit.test" || start.Env["QUADIT_TOKEN"] != r.claim.Token || !id.Valid(start.Env["QUADIT_WORKSPACE"]) ||
		start.Env["QUADIT_RUN"] != run || start.Env["CLAUDECODE"] != "" || start.Env["CLAUDE_CODE_ENABLE_TODO_TOOLS"] != "1" || start.Env["QUADIT_RUNNER_DIR"] != w.dir || len(start.Env) != 6 {
		t.Fatalf("the environment: %v", start.Env)
	}
	for _, want := range []string{"Quadit started you, @builder, on Test Mac in ~/sva, for task SVA-12.", "This is run " + run,
		"ITEM #41 assigned SVA-12 from @bea:\n> Please add hello to the readme.", "your reply to @bea"} {
		if !strings.Contains(start.Stdin, want) {
			t.Fatalf("the prompt has no %q:\n%s", want, start.Stdin)
		}
	}
	if items := itemsSaid(w.srv.transcript(run)); !slices.Equal(items, []string{"text ok I'll add the line.", "tool:Bash ok cat README.md", "tool:Edit ok README.md"}) {
		t.Fatalf("the transcript %q", items)
	}
	// Each stage as it changed, or the one after it when both came between
	// two writes; working last.
	stages := slices.DeleteFunc([]string{wire.StagePreparing, wire.StageStarting, wire.StageWorking}, func(s string) bool { return !slices.Contains(r.stages, s) })
	if !slices.Equal(r.stages, stages) || !slices.Contains(r.stages, wire.StageWorking) {
		t.Fatalf("the stages %q", r.stages)
	}
	if end.Usage == nil || end.Model != "claude-x" || end.Usage.Turns != 3 {
		t.Fatalf("the end's usage %+v, model %q", end.Usage, end.Model)
	}
	w.srv.waitFor(t, "the run's files dropped", func(*fakeServer) bool { return len(w.open()) == 0 })
	if _, err := os.Stat(filepath.Join(w.dir, "logs", run+".log")); err != nil {
		t.Fatalf("no log: %v", err)
	}
}

// itemsSaid are a transcript's items in short: kind, tool, state, and the
// title, else the body; each with its time.
func itemsSaid(items []wire.RunItem) []string {
	var out []string
	for _, it := range items {
		kind := it.Kind
		if it.Tool != "" {
			kind += ":" + it.Tool
		}
		line := kind + " " + it.State + " " + cmp.Or(it.Title, it.Body)
		if it.StartedAt == 0 {
			line += " (no time)"
		}
		out = append(out, line)
	}
	return out
}

func TestTheProgramFindsThisQuaditFirstOnItsPath(t *testing.T) {
	t.Parallel()
	env := agent.ProgramEnv([]string{"PATH=/usr/bin", "HOME=/h", "QUADIT_URL=x", "QUADIT_CONFIG=y", "CLAUDE_CODE_ENTRYPOINT=z", "ELECTRON_RUN_AS_NODE=1", "ANTHROPIC_BASE_URL=u"},
		nil, filepath.Join("/opt", "q", "quadit"), &agent.RunVars{URL: "https://q", Workspace: "w", Token: "t", Run: "r", Dir: "/d"})
	want := []string{"PATH=" + filepath.Join("/opt", "q") + string(os.PathListSeparator) + "/usr/bin", "HOME=/h", "ANTHROPIC_BASE_URL=u", "QUADIT_URL=https://q",
		"QUADIT_WORKSPACE=w", "QUADIT_TOKEN=t", "QUADIT_RUN=r", "QUADIT_RUNNER_DIR=/d"}
	if !slices.Equal(env, want) {
		t.Fatalf("got %q", env)
	}
}

// A program gets of the runner's environment only what is named: the
// system's, the network's, the programs' own sign-in and providers', git's
// (but what points it elsewhere), the toolchains' places, and what the
// install passes by name or by NAME*; no other token or key.
func TestAProgramGetsOnlyTheVariablesNamed(t *testing.T) {
	t.Parallel()
	base := []string{"PATH=/usr/bin", "HOME=/h", "LANG=en_US.UTF-8", "LC_ALL=C", "TMPDIR=/t", "HTTPS_PROXY=http://p", "SSL_CERT_FILE=/c",
		"ANTHROPIC_BASE_URL=u", "CLAUDE_CONFIG_DIR=/cc", "CLAUDE_CODE_USE_VERTEX=1", "AWS_PROFILE=dev", "CODEX_HOME=/x", "OPENAI_BASE_URL=o",
		"GIT_AUTHOR_NAME=Bea", "GOPATH=/go", "JAVA_HOME=/j", "SSH_AUTH_SOCK=/s",
		"GITHUB_TOKEN=g", "NPM_TOKEN=n", "STRIPE_SECRET_KEY=s", "DATABASE_URL=d", "MY_PROVIDER_KEY=k", "TEAM_A=1", "TEAM_B=2", "TEAMS=3",
		"CLAUDE_CODE_ENTRYPOINT=cli", "CLAUDECODE=1", "QUADIT_TOKEN=q", "ELECTRON_RUN_AS_NODE=1", "GIT_DIR=/g"}
	env := agent.ProgramEnv(base, []string{"MY_PROVIDER_KEY", "TEAM_*", "*"}, "", nil)
	want := []string{"PATH=/usr/bin", "HOME=/h", "LANG=en_US.UTF-8", "LC_ALL=C", "TMPDIR=/t", "HTTPS_PROXY=http://p", "SSL_CERT_FILE=/c",
		"ANTHROPIC_BASE_URL=u", "CLAUDE_CONFIG_DIR=/cc", "CLAUDE_CODE_USE_VERTEX=1", "AWS_PROFILE=dev", "CODEX_HOME=/x", "OPENAI_BASE_URL=o",
		"GIT_AUTHOR_NAME=Bea", "GOPATH=/go", "JAVA_HOME=/j", "SSH_AUTH_SOCK=/s", "MY_PROVIDER_KEY=k", "TEAM_A=1", "TEAM_B=2"}
	if !slices.Equal(env, want) {
		t.Fatalf("got  %q\nwant %q", env, want)
	}
}

// B7: three environments, each from its own list. Git gets the least
// (where things are, who runs it, the network, its own settings); a setup
// script or a hook that and what a person's commands build with, and the
// names passed; a program that and its sign-in and provider. No provider
// key reaches a script or git, and nothing passed reaches git.
func TestGitScriptsAndProgramsEachGetTheirOwnList(t *testing.T) {
	t.Parallel()
	base := []string{"PATH=/usr/bin", "HOME=/h", "LANG=en_US.UTF-8", "LC_CTYPE=UTF-8", "TMPDIR=/t", "HTTPS_PROXY=http://p", "SSH_AUTH_SOCK=/s",
		"XDG_CONFIG_HOME=/x", "GIT_SSL_NO_VERIFY=0", "SHELL=/bin/zsh", "TZ=UTC", "GOPATH=/go", "JAVA_HOME=/j", "NODE_EXTRA_CA_CERTS=/n",
		"TERM=xterm", "ANTHROPIC_API_KEY=a", "OPENAI_API_KEY=o", "AWS_PROFILE=dev", "CLAUDE_CODE_OAUTH_TOKEN=c", "GH_TOKEN=g", "MY_TOOL=m",
		"QUADIT_TOKEN=q", "GIT_DIR=/elsewhere"}
	pass := []string{"MY_TOOL"}
	git := place.GitAllowed(base)
	gitWant := []string{"PATH=/usr/bin", "HOME=/h", "LANG=en_US.UTF-8", "LC_CTYPE=UTF-8", "TMPDIR=/t", "HTTPS_PROXY=http://p", "SSH_AUTH_SOCK=/s",
		"XDG_CONFIG_HOME=/x", "GIT_SSL_NO_VERIFY=0"}
	if !slices.Equal(git, gitWant) {
		t.Errorf("git's:\ngot  %q\nwant %q", git, gitWant)
	}
	script := place.ScriptEnv(base, pass, "")
	scriptWant := append(slices.Clone(gitWant), "SHELL=/bin/zsh", "TZ=UTC", "GOPATH=/go", "JAVA_HOME=/j", "NODE_EXTRA_CA_CERTS=/n", "MY_TOOL=m")
	if !slices.Equal(script, scriptWant) {
		t.Errorf("a script's:\ngot  %q\nwant %q", script, scriptWant)
	}
	program := agent.ProgramEnv(base, pass, "", nil)
	programWant := append(slices.Clone(gitWant), "SHELL=/bin/zsh", "TZ=UTC", "GOPATH=/go", "JAVA_HOME=/j", "NODE_EXTRA_CA_CERTS=/n",
		"TERM=xterm", "ANTHROPIC_API_KEY=a", "OPENAI_API_KEY=o", "AWS_PROFILE=dev", "CLAUDE_CODE_OAUTH_TOKEN=c", "MY_TOOL=m")
	if !slices.Equal(program, programWant) {
		t.Errorf("a program's:\ngot  %q\nwant %q", program, programWant)
	}
	// The runner's git pins what it must do on top of its list.
	if env := place.GitEnv(base); slices.Contains(env, "MY_TOOL=m") || slices.Contains(env, "GOPATH=/go") || !slices.Contains(env, "GIT_TERMINAL_PROMPT=0") {
		t.Errorf("the runner's git: %q", env)
	}
}

// The program's home is the run's: HOME replaced or added; on Windows
// USERPROFILE, and HOME only where there was one.
func TestTheProgramRunsWithTheRunsHome(t *testing.T) {
	t.Parallel()
	if got := agent.WithHome([]string{"PATH=/bin", "HOME=/old"}, ""); !slices.Equal(got, []string{"PATH=/bin", "HOME=/old"}) {
		t.Fatalf("no home: %q", got)
	}
	cases := map[string][2][]string{
		"unix replaced": {{"PATH=/bin", "HOME=/old"}, {"PATH=/bin", "HOME=/h"}},
		"unix added":    {{"PATH=/bin"}, {"PATH=/bin", "HOME=/h"}},
		"windows":       {{"Path=C:\\bin", "UserProfile=C:\\old"}, {"Path=C:\\bin", "UserProfile=/h"}},
		"windows home":  {{"HOME=C:\\old"}, {"HOME=/h", "USERPROFILE=/h"}},
		"windows added": {{"Path=C:\\bin"}, {"Path=C:\\bin", "USERPROFILE=/h"}},
	}
	for name, c := range cases {
		if strings.HasPrefix(name, "windows") != (runtime.GOOS == "windows") {
			continue
		}
		if got := agent.WithHome(c[0], "/h"); !slices.Equal(got, c[1]) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestItemsAreSentAHundredAWriteEachAsItIsNow(t *testing.T) {
	t.Parallel()
	steps := []fakeagent.Step{{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`}}
	for i := range 250 {
		steps = append(steps,
			fakeagent.Step{Out: fmt.Sprintf(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t%d","name":"Bash","input":{"command":"make %d"}}]}}`, i, i)},
			fakeagent.Step{Out: fmt.Sprintf(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t%d","content":"ok"}]}}`, i)})
	}
	steps = append(steps, fakeagent.Step{Out: `{"type":"result","subtype":"success","is_error":false,"result":"ok"}`})
	w := newWorld(t, "claude", steps)
	w.times.items = time.Hour // only the end sends what is left, then all of it
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone {
		t.Fatalf("the end: %+v", end)
	}
	r := w.srv.run(run)
	items := w.srv.transcript(run)
	if len(items) != 250 || items[0].Ordinal != 1 || items[249].Title != "make 249" {
		t.Fatalf("%d items", len(items))
	}
	for _, it := range items {
		if it.State != wire.ItemOK || it.Body != "ok" {
			t.Fatalf("an item not as it ended: %+v", it)
		}
	}
	for _, write := range r.writes {
		if len(write.Items) > wire.MaxItemsWrite {
			t.Fatalf("a write of %d", len(write.Items))
		}
	}
}

func TestAStopEndsTheRunStoppedWithTheProgramGone(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", []fakeagent.Step{
		{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"Working."}]}}`},
		{Child: true},
		{UntilSignal: []string{`{"type":"result","subtype":"success","is_error":false,"result":"Stopped halfway."}`}},
	})
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitFor(t, "the accept", func(f *fakeServer) bool { return f.runs[run].accepted != nil })
	eventually(t, "the program's child", func() bool { return child(w.record) != 0 })
	w.ready(t)
	w.srv.askStop(run)
	end := w.srv.waitEnd(t, run)
	// On Windows a stop ends the job at once: the program says nothing more,
	// and its last words are what it had said.
	want := "Stopped halfway."
	if runtime.GOOS == "windows" {
		want = "Working."
	}
	if end.State != wire.StateStopped || end.Final != want {
		t.Fatalf("the end: %+v", end)
	}
	if pid := w.starts()[0].PID; alive(pid) || alive(child(w.record)) {
		t.Fatal("something of the program still runs")
	}
}

func TestAPromptTheProgramNeverReadsHoldsNothingUp(t *testing.T) {
	t.Parallel()
	// The program leaves its prompt unread, starts a child that holds its
	// standard input and output, and ends: the run ends, the child with it.
	w := newWorld(t, "claude", []fakeagent.Step{
		{LeaveStdin: true},
		{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"Done."}]}}`},
		{Child: true},
		{Out: `{"type":"result","subtype":"success","is_error":false,"result":"Done."}`},
	})
	var items []wire.Item
	for i := range maxPromptItems { // past what a Linux pipe holds
		items = append(items, wire.Item{ID: id.New(), Seq: int64(40 + i), Type: "comment", Author: "bea", Text: strings.Repeat("\U0001F600", 300)})
	}
	run := w.srv.request(w.claim("SVA-12", items...))
	w.serve()
	// It ends. Where its pipe held the prompt all (macOS's grows), it
	// is done; else it said it did well what it was not all told: failed.
	end := w.srv.waitEnd(t, run)
	log, _ := os.ReadFile(filepath.Join(w.dir, "logs", run+".log"))
	cut := strings.Contains(string(log), "the prompt was not all given")
	done := end.State == wire.StateDone && !cut
	failedSo := end.State == wire.StateFailed && end.Reason == wire.ReasonProgramError && cut
	if !done && !failedSo {
		t.Fatalf("the end: %+v; the prompt cut: %v", end, cut)
	}
	kid := child(w.record)
	if took, gone := endsWithin(kid, 5*time.Second); kid == 0 || !gone {
		t.Fatalf("the child %d outlived the run by %s:%s", kid, took, w.said())
	}
}

func TestTheRunnerStoppingEndsEachRunInterruptedNeverStopped(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", []fakeagent.Step{
		{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"Working."}]}}`},
		{UntilSignal: []string{"{}"}},
	})
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitFor(t, "the accept", func(f *fakeServer) bool { return f.runs[run].accepted != nil })
	if err := w.stop(); err != nil {
		t.Fatal(err)
	}
	end := w.srv.run(run).end
	if end == nil || end.State != wire.StateFailed || end.Reason != wire.ReasonInterrupted {
		t.Fatalf("the end: %+v", end)
	}
	if alive(w.starts()[0].PID) || len(w.open()) != 0 {
		t.Fatal("the program runs on, or the run was kept")
	}
}

func TestASecondRunnerOnTheComputerIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	w.serve()
	w.srv.waitFor(t, "registration", func(f *fakeServer) bool { return len(f.regs) > 0 })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := Serve(ctx, w.config()); !errors.Is(err, ErrAnotherServes) {
		t.Fatalf("a second runner: %v", err)
	}
}

func TestTheComputerRegistersWhatItFoundAndItsFolders(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "codex")
	w.srv.computer.Folders = []wire.Folder{{ProjectID: "p-OLD", ProjectKey: "OLD", Label: "~/old"}}
	w.serve()
	// The folders as they end, read under the server's lock: two of them
	// are there halfway too (the old one not yet removed).
	var reg wire.Registration
	w.srv.waitFor(t, "this computer's folders and none other", func(f *fakeServer) bool {
		labels := make([]string, 0, len(f.computer.Folders))
		for _, folder := range f.computer.Folders {
			labels = append(labels, folder.Label)
		}
		slices.Sort(labels)
		if len(f.regs) > 0 {
			reg = f.regs[0]
		}
		return slices.Equal(labels, []string{"~/gam", "~/sva"}) && len(f.regs) > 0
	})
	if reg.MachineID != "3f9c0a7d5e21b864" || reg.Version != "1.0.0-test" || len(reg.Programs) != 1 ||
		reg.Programs[0] != (wire.ProgramFound{Program: "codex", Version: "0.170.0", SignedIn: true, SignIn: agent.SignInSubscription, Path: reg.Programs[0].Path}) {
		t.Fatalf("registered %+v", reg)
	}
}

func TestARunWithNoFolderOnTheComputerFailsToStartSayingWhich(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	if err := os.Remove(w.folders["GAM"]); err != nil {
		t.Fatal(err)
	}
	gone := w.srv.request(w.claim("GAM-3"))
	none := w.srv.request(w.claim("XYZ-1"))
	w.serve()
	if end := w.srv.waitEnd(t, gone); end.Reason != wire.ReasonStartFailed || !strings.Contains(end.Final, "~/gam") {
		t.Fatalf("the end: %+v", end)
	}
	if end := w.srv.waitEnd(t, none); end.Reason != wire.ReasonStartFailed || !strings.Contains(end.Final, "XYZ") {
		t.Fatalf("the end: %+v", end)
	}
	if len(w.starts()) != 0 {
		t.Fatal("a program started")
	}
}

// An earlier session the claim says cannot be resumed here (a session
// begun, no resume) starts fresh and is told so; a conversation that never
// had one is not.
func TestAnEarlierSessionNotToBeResumedIsSaidFromTheClaim(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""), fixture("claude-fresh", 0, ""))
	w.srv.anyFolder = true
	c := w.claim("SVA-12")
	c.Session.Generation = 1 // a session begun, on another computer: no resume
	earlier := w.srv.request(c)
	w.serve()
	w.srv.waitEnd(t, earlier)
	never := w.srv.request(w.claim("SVA-13"))
	w.srv.waitEnd(t, never)
	starts := w.starts()
	if len(starts) != 2 || !strings.Contains(starts[0].Stdin, "cannot be resumed on this computer, so this one starts fresh") || strings.Contains(starts[1].Stdin, "starts fresh") {
		t.Fatalf("the prompts:\n%s\n---\n%s", starts[0].Stdin, starts[1].Stdin)
	}
}

// A run handed out again (its attempt above 1) is told an earlier start
// may have begun.
func TestARunHandedOutAgainIsToldAnEarlierStartMayHaveBegun(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	c := w.claim("SVA-12")
	c.Run.Attempt = 2
	run := w.srv.request(c)
	w.serve()
	w.srv.waitEnd(t, run)
	if starts := w.starts(); len(starts) != 1 || !strings.Contains(starts[0].Stdin, "An earlier start of this same request may have begun") {
		t.Fatalf("the prompt: %+v", starts)
	}
}

func TestALostSessionGivesOneFreshStartThatSaysSo(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-lost", 1, "No conversation found with session ID: {session}"), fixture("claude-fresh", 0, ""))
	c := w.claim("SVA-12")
	old := id.New()
	c.Session.NativeSession, c.Session.Resume = old, true
	run := w.srv.request(c)
	w.serve()
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone || end.SessionState != wire.SessionOK {
		t.Fatalf("the end: %+v", end)
	}
	starts := w.starts()
	if len(starts) != 2 || !slices.Contains(starts[0].Argv, "--resume") || starts[0].Argv[slices.Index(starts[0].Argv, "--resume")+1] != old {
		t.Fatalf("starts: %+v", starts)
	}
	fresh := starts[1].Argv[slices.Index(starts[1].Argv, "--session-id")+1]
	if r := w.srv.run(run); r.accepted.ProgramSession != fresh || !r.accepted.Fresh || fresh == old {
		t.Fatalf("accepted %+v", r.accepted)
	}
	if !strings.Contains(starts[1].Stdin, "cannot be resumed on this computer, so this one starts fresh") || strings.Contains(starts[0].Stdin, "starts fresh") {
		t.Fatalf("the prompts:\n%s\n---\n%s", starts[0].Stdin, starts[1].Stdin)
	}
}

func TestAUsageLimitEndsTheRunWithItsResetTime(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-limit", 1, ""))
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	end := w.srv.waitEnd(t, run)
	if end.State != wire.StateFailed || end.Reason != wire.ReasonUsageLimit || end.ResetsAt != time.Unix(1732471200, 0).UnixMilli() || end.Final != "Looking at the code." {
		t.Fatalf("the end: %+v", end)
	}
}

func TestNotSignedInEndsTheRunAndProbesAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-signedout", 1, ""))
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	if end := w.srv.waitEnd(t, run); end.Reason != wire.ReasonNotSignedIn {
		t.Fatalf("the end: %+v", end)
	}
	w.srv.waitFor(t, "a second registration", func(f *fakeServer) bool { return len(f.regs) >= 2 })
}

// A name asked for is sent until the server takes it, and kept here; a
// rename made on the server since is kept here too, never overwritten.
func TestTheComputersNameIsTheServersOnceTaken(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-signedout", 1, ""))
	w.serveAs("New Mac")
	named := func(want string) func() bool {
		return func() bool { s, err := ReadSetup(w.dir); return err == nil && s.Name == want }
	}
	eventually(t, "the name kept here", named("New Mac"))
	w.srv.mu.Lock()
	w.srv.computer.Name = "Renamed There"
	w.srv.mu.Unlock()
	run := w.srv.request(w.claim("SVA-12")) // signed out: the computer registers again
	w.srv.waitEnd(t, run)
	w.srv.waitFor(t, "a second registration", func(f *fakeServer) bool { return len(f.regs) >= 2 })
	eventually(t, "the server's rename kept here", named("Renamed There"))
	w.srv.mu.Lock()
	defer w.srv.mu.Unlock()
	if w.srv.regs[0].Name != "New Mac" || w.srv.regs[1].Name != "" || w.srv.computer.Name != "Renamed There" {
		t.Fatalf("the registrations %+v, the server's name %q", w.srv.regs, w.srv.computer.Name)
	}
}

func TestAProgramSilentForHalfAnHourAwakeIsStoppedAsIdle(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", []fakeagent.Step{
		{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"Thinking."}]}}`},
		{UntilSignal: []string{"{}"}},
	})
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	w.srv.waitFor(t, "the accept", func(f *fakeServer) bool { return f.runs[run].accepted != nil })
	w.clock.holdAwake()
	for range 62 { // half an hour awake, its claim renewed all along
		w.clock.advance(30 * time.Second)
		time.Sleep(3 * w.times.renew)
	}
	if end := w.srv.waitEnd(t, run); end.Reason != wire.ReasonIdle {
		t.Fatalf("the end: %+v", end)
	}
}

func TestTheRunTokenIsNeverInTheLogTheTranscriptOrTheReply(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", wire.MaxTitle-20) // a cut leaves 20 characters of the token
	w := newWorld(t, "claude", []fakeagent.Step{
		{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"My token is {token}."}]}}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"Spelled: {token_escaped}."}]}}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t0","name":"Bash","input":{"command":"` + long + `{token}"}}]}}`},
		{Out: `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t0","content":"` + strings.Repeat("c", 2*wire.MaxOutputBody) + `{token}"}]}}`},
		// A field Go reads as no number: the line is still read, its token
		// withheld from the log.
		{Out: `{"type":"assistant","n":1e999,"message":{"content":[{"type":"text","text":"Odd: {token_escaped}."}]}}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"{token}","input":{"description":"echo {token}"}}]}}`},
		// Escaped twice: one reading of the escapes (JSON's) leaves them
		// escaped once, in the transcript as in the log.
		{Out: `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"Twice: {token_escaped_twice}"}}]}}`},
		{Err: "token {token}"},
		{Err: "escaped {token_escaped}"},
		{Err: "escaped twice {token_escaped_twice}"},
		{Out: `{"type":"result","subtype":"success","is_error":false,"result":"` + strings.Repeat("b", agent.MaxFinal-20) + `{token}"}`},
	})
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	end := w.srv.waitEnd(t, run)
	r := w.srv.run(run)
	token := r.claim.Token
	log, err := os.ReadFile(filepath.Join(w.dir, "logs", run+".log"))
	if err != nil {
		t.Fatal(err)
	}
	everything := string(log) + end.Final + w.out.String()
	items := w.srv.transcript(run)
	for _, it := range items {
		everything += it.Tool + "\n" + it.Title + "\n" + it.Body + "\n"
	}
	// Not the token, nor the start of it a cut left, nor it spelled in
	// escapes.
	var escaped strings.Builder
	for _, c := range token[:8] {
		fmt.Fprintf(&escaped, `\u%04x`, c)
	}
	if token == "" || strings.Contains(everything, token[:len("qd_")+8]) || strings.Contains(everything, escaped.String()) || masker.Hides(everything, token) {
		t.Fatalf("the run token is out:\n%s", everything)
	}
	if !strings.Contains(string(log), "[run token]") || !strings.Contains(string(log), masker.LineWithheld) || !strings.HasPrefix(end.Final, "bbb") ||
		!slices.ContainsFunc(items, func(it wire.RunItem) bool { return it.Body == "Odd: [run token]." }) ||
		!slices.ContainsFunc(items, func(it wire.RunItem) bool { return it.Title == masker.TextWithheld }) || strings.Count(string(log), masker.LineWithheld) < 3 {
		t.Fatalf("the token was not masked where it was: %q\n%s", itemsSaid(items), log)
	}
}

func TestARunNoLongerTheComputersIsStoppedAndForgotten(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"claim lapsed", "ended by the server", "accept refused", "end refused"} {
		t.Run(phase, func(t *testing.T) {
			script := []fakeagent.Step{
				{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
				{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"Working."}]}}`},
				{UntilSignal: []string{"{}"}},
			}
			if phase == "end refused" {
				script = fixture("claude-fresh", 0, "")
			}
			if phase == "claim lapsed" {
				// Never accepted: the server lets only such a claim lapse
				// back to requested (the fake's lapse refuses another).
				script = []fakeagent.Step{{UntilSignal: []string{"{}"}}}
			}
			w := newWorld(t, "claude", script)
			if phase == "accept refused" {
				w.srv.refuse["accept"] = true
			}
			if phase == "end refused" {
				w.srv.refuse["end"] = true
			}
			run := w.srv.request(w.claim("SVA-12"))
			w.serve()
			eventually(t, "the program's start", func() bool { return len(w.starts()) == 1 })
			switch phase {
			case "claim lapsed":
				w.srv.set(func(f *fakeServer) { f.computer.Paused = true }) // not handed out again here
				w.srv.lapse(run)
			case "ended by the server":
				w.srv.waitFor(t, "the accept", func(f *fakeServer) bool { return f.runs[run].accepted != nil })
				w.srv.endByServer(run)
			}
			eventually(t, "the run forgotten", func() bool { return len(w.open()) == 0 })
			eventually(t, "the program gone", func() bool { return !alive(w.starts()[0].PID) })
			if r := w.srv.run(run); r.end != nil {
				log, _ := os.ReadFile(filepath.Join(w.dir, "logs", run+".log"))
				t.Fatalf("reported %+v\n%s\n%s", r.end, w.out.String(), log)
			}
		})
	}
}

func TestAComputerRemovedStopsWhatRunsAndServesNoMore(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", []fakeagent.Step{
		{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
		{UntilSignal: []string{"{}"}},
	})
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the program's start", func() bool { return len(w.starts()) == 1 })
	w.srv.set(func(f *fakeServer) { f.gone = true })
	select {
	case err := <-w.done:
		w.cancel = nil
		if !errors.Is(err, wire.ErrComputerGone) {
			t.Fatalf("serve ended with %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the runner went on serving a computer removed")
	}
	if alive(w.starts()[0].PID) {
		t.Fatal("the program still runs")
	}
	if len(w.open()) != 0 || w.srv.run(run).end != nil {
		t.Fatalf("the run kept or reported: %v", w.open())
	}
	if !strings.Contains(w.out.String(), "no longer set up on the server") {
		t.Fatalf("not said:\n%s", w.out.String())
	}
}

func TestTheServerAwayAndBackGetsEveryReport(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	// Each report is taken once with its answer lost, so it is sent again
	// under its own id; and the server is away while the program works.
	w.srv.set(func(f *fakeServer) { f.loseAnswer = map[string]bool{"accept": true, "items": true, "end": true} })
	w.times.lastSends = 10 * time.Second // the last of the transcript waits for the server
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the program's start", func() bool { return len(w.starts()) == 1 }) // on a renewal taken
	w.srv.set(func(f *fakeServer) { f.away = true })
	eventually(t, "the program's end", func() bool {
		raw, _ := os.ReadFile(filepath.Join(w.dir, "logs", run+".log"))
		return strings.Contains(string(raw), "1 ended")
	})
	w.srv.set(func(f *fakeServer) { f.away = false })
	end := w.srv.waitEnd(t, run)
	eventually(t, "the end known taken", func() bool {
		left, err := OpenRuns(w.dir)
		return err == nil && len(left) == 0
	})
	r := w.srv.run(run)
	sent := map[string]int{}
	for _, call := range w.srv.callsSoFar() {
		kind, _, _ := strings.Cut(call, " ")
		sent[kind]++
	}
	items := itemsSaid(w.srv.transcript(run))
	if end.State != wire.StateDone || r.accepted == nil || r.accepts != 1 || r.ends != 1 || sent["accept"] < 2 || sent["end"] < 2 || sent["items"] < 2 ||
		!slices.Equal(items, []string{"text ok I'll add the line.", "tool:Bash ok cat README.md", "tool:Edit ok README.md"}) {
		t.Fatalf("the end %+v, accepted %+v (%d), %d ends, sent %v, the transcript %q", end, r.accepted, r.accepts, r.ends, sent, items)
	}
}

func TestTwoRunsWorkAtOnceInTwoFoldersButNeverTwoInOne(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", []fakeagent.Step{
		{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"Working."}]}}`},
		{UntilSignal: []string{"{}"}},
	})
	w.srv.anyFolder = true // the runner's own lock is what keeps a folder to one run
	w.srv.computer.Parallel = 3
	sva1 := w.srv.request(w.claim("SVA-1"))
	gam := w.srv.request(w.claim("GAM-1"))
	sva2 := w.srv.request(w.claim("SVA-2"))
	w.serve()
	w.srv.waitFor(t, "all three claimed", func(f *fakeServer) bool {
		return f.runs[sva1].state != "requested" && f.runs[gam].state != "requested" && f.runs[sva2].state != "requested"
	})
	eventually(t, "two programs at once", func() bool { return len(w.starts()) == 2 })
	runOf := func(r fakeagent.Record) string {
		for _, run := range []string{sva1, gam, sva2} {
			if strings.Contains(r.Stdin, "This is run "+run) {
				return run
			}
		}
		return ""
	}
	started := []string{runOf(w.starts()[0]), runOf(w.starts()[1])}
	if !slices.Contains(started, gam) || w.starts()[0].Dir == w.starts()[1].Dir {
		t.Fatalf("started %v in %s and %s", started, w.starts()[0].Dir, w.starts()[1].Dir)
	}
	working, waiting := sva1, sva2
	if slices.Contains(started, sva2) {
		working, waiting = sva2, sva1
	}
	w.srv.askStop(working)
	w.srv.waitStopped(t, working)
	eventually(t, "the waiting run's start", func() bool { return len(w.starts()) == 3 })
	if third := w.starts()[2]; runOf(third) != waiting || third.Dir != w.folders["SVA"] {
		t.Fatalf("the third start: %s in %s", runOf(third), third.Dir)
	}
	w.srv.askStop(gam)
	w.srv.askStop(waiting)
	w.srv.waitStopped(t, gam)
	w.srv.waitStopped(t, waiting)
	eventually(t, "every run let go of", func() bool { return len(w.open()) == 0 })
}

func TestARunWaitsWhileSomethingFromAnEarlierRunStillWorksInItsFolder(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	identity, err := system.FolderIdentity(w.folders["SVA"])
	if err != nil {
		t.Fatal(err)
	}
	left, err := folderLock(w.dir, identity) // as a child of an earlier run's program holds it
	if err != nil {
		t.Fatal(err)
	}
	if err := system.TryLock(left); err != nil {
		t.Fatal(err)
	}
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	eventually(t, "the wait said", func() bool {
		return strings.Contains(w.out.String(), "something from an earlier run still works in ~/sva")
	})
	if len(w.starts()) != 0 {
		t.Fatal("the program started in a folder still in use")
	}
	left.Close()
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone {
		t.Fatalf("the end: %+v", end)
	}
}

func TestASessionWrittenOutsideQuaditAMomentAgoIsWaitedFor(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	c := w.claim("SVA-12")
	session := id.New()
	c.Session.NativeSession, c.Session.Resume = session, true
	file := filepath.Join(agent.ClaudeHome(w.home), "projects", agent.ClaudeProjectName(w.folders["SVA"]), session+".jsonl")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marks := &sessionMarks{path: filepath.Join(w.dir, "sessions.json")}
	marks.set(session, file)                                              // as the last run left it
	if err := os.WriteFile(file, []byte("{}\n{}\n"), 0o600); err != nil { // a person went on with it, just now
		t.Fatal(err)
	}
	run := w.srv.request(c)
	w.serve()
	eventually(t, "the wait said", func() bool { return strings.Contains(w.out.String(), "written outside Quadit") })
	if len(w.starts()) != 0 {
		t.Fatal("the program started on a session being written")
	}
	long := time.Now().Add(-10 * time.Minute)
	if err := os.Chtimes(file, long, long); err != nil {
		t.Fatal(err)
	}
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone || !slices.Contains(w.starts()[0].Argv, session) {
		t.Fatalf("the end %+v", end)
	}
}

func TestFoldersAreReconciledOnlyWhileNoCommandChangesTheSetup(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "codex")
	w.srv.computer.Folders = []wire.Folder{{ProjectID: "p-OLD", ProjectKey: "OLD", Label: "~/old"}}
	held, err := HoldSetup(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	w.serve()
	eventually(t, "registered", func() bool { return slices.Contains(w.srv.callsSoFar(), "register") })
	time.Sleep(200 * time.Millisecond)
	if slices.ContainsFunc(w.srv.callsSoFar(), func(c string) bool { return strings.HasPrefix(c, "folder ") || strings.HasPrefix(c, "unfolder ") }) {
		t.Fatalf("reconciled while the setup was held: %v", w.srv.callsSoFar())
	}
	held.Close()
	eventually(t, "reconciled", func() bool { return slices.Contains(w.srv.callsSoFar(), "unfolder p-OLD") })
}

func TestTheServerIsReachedWithTheSetupReadUnderTheServeLock(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	cfg := w.config()
	srv := cfg.Server
	cfg.Server = nil
	var given atomic.Pointer[Setup]
	cfg.Connect = func(s Setup) wire.Server { given.Store(&s); return srv }
	setup, err := ReadSetup(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	setup.Token = "qd_newtoken_" + strings.Repeat("x", 40) // replaced after the command read it
	if err := WriteSetup(w.dir, setup); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, cfg) }()
	eventually(t, "connected", func() bool { return given.Load() != nil })
	cancel()
	<-done
	if given.Load().Token != setup.Token {
		t.Fatalf("connected with %q", given.Load().Token)
	}
}

func TestAPromptLargerThanAPipeHoldsArrivesWhole(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	var items []wire.Item
	// The most a prompt holds: its items, each of 200 characters of four
	// bytes, past the 64 KiB a Linux pipe holds.
	for i := range maxPromptItems {
		items = append(items, wire.Item{ID: id.New(), Seq: int64(40 + i), Type: "comment", Author: "bea", Text: fmt.Sprintf("c%03d", i) + strings.Repeat("\U0001F600", 300)})
	}
	run := w.srv.request(w.claim("SVA-12", items...))
	w.serve()
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone {
		t.Fatalf("the end: %+v", end)
	}
	if got := w.starts()[0].Stdin; len(got) < 64<<10 || !strings.Contains(got, fmt.Sprintf("c%03d", maxPromptItems-1)) {
		t.Fatalf("the program was given %d bytes", len(got))
	}
}

// Serve given the computer it serves as (quadit runner --computer ID
// serve) serves no other: the setup it reads under its lock is checked.
func TestServeGivenAComputerServesNoOther(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	cfg := w.config()
	cfg.Computer = "0199cccc-0000-7000-8000-00000000000f"
	if err := Serve(t.Context(), cfg); !errors.Is(err, ErrNotThatComputer) {
		t.Fatalf("Serve as another computer: %v", err)
	}
	w.srv.set(func(f *fakeServer) {
		if len(f.calls) != 0 {
			t.Errorf("it called the server: %v", f.calls)
		}
	})
}

// A tool that prints its environment gives away none of the secrets the
// runner knows of: a provider's key, a password, the run token, in the
// transcript, the log or the reply; a short value, and one of a name that
// says no secret, are left as they are.
func TestASecretOfTheProgramsEnvironmentIsMaskedWhereverItGoes(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", []fakeagent.Step{
		{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"env"}}]}}`},
		{Out: `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"{env}"}]}}`},
		{Err: "{env}"},
		{Out: `{"type":"result","subtype":"success","is_error":false,"result":"the key is sk-provider-0123456789"}`},
	})
	w.env = []string{"SOME_PROVIDER_API_KEY=sk-provider-0123456789", "Db_Password=correct-horse-battery", "SHORT_TOKEN=abc", "GREETING=hello-there-everyone"}
	w.pass = []string{"SOME_PROVIDER_API_KEY", "Db_Password", "SHORT_TOKEN", "GREETING"}
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	end := w.srv.waitEnd(t, run)
	log, err := os.ReadFile(filepath.Join(w.dir, "logs", run+".log"))
	if err != nil {
		t.Fatal(err)
	}
	everything := string(log) + end.Final
	for _, it := range w.srv.transcript(run) {
		everything += it.Title + "\n" + it.Body + "\n"
	}
	for _, secret := range []string{"sk-provider-0123456789", "correct-horse-battery", w.srv.run(run).claim.Token} {
		if strings.Contains(everything, secret) {
			t.Fatalf("%q is out:\n%s", secret, everything)
		}
	}
	if end.Final != "the key is [secret]" || !strings.Contains(everything, "SHORT_TOKEN=abc") || !strings.Contains(everything, "GREETING=hello-there-everyone") ||
		!strings.Contains(everything, "QUADIT_TOKEN=[run token]") {
		t.Fatalf("masked otherwise:\n%s", everything)
	}
}
