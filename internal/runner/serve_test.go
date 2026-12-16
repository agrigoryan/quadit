package runner

import (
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
	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
)

func TestARunIsClaimedAcceptedReportedAndEndsDone(t *testing.T) {
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	end := w.srv.waitEnd(t, run)
	if end.State != StateDone || end.Final != "Added a line saying hello to README." || end.SessionState != SessionOK {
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
	// person's login or of another Claude Code session.
	if start.Env["QUADIT_URL"] != "https://quadit.test" || start.Env["QUADIT_TOKEN"] != r.claim.Token || !id.Valid(start.Env["QUADIT_WORKSPACE"]) ||
		start.Env["QUADIT_RUN"] != run || start.Env["CLAUDECODE"] != "" || len(start.Env) != 4 {
		t.Fatalf("the environment: %v", start.Env)
	}
	for _, want := range []string{"Quadit started you, @builder, on Test Mac in ~/sva, for task SVA-12.", "This is run " + run,
		`ITEM #41 assigned SVA-12 from @bea: "Please add hello to the readme."`, "your reply to @bea"} {
		if !strings.Contains(start.Stdin, want) {
			t.Fatalf("the prompt has no %q:\n%s", want, start.Stdin)
		}
	}
	steps := make([]string, len(r.steps))
	for i, s := range r.steps {
		steps[i] = s.Tool + ":" + s.Text
		if s.At == 0 {
			t.Fatalf("a step with no time: %+v", s)
		}
	}
	if !slices.Equal(steps, []string{":I'll add the line.", "Bash:Show the readme", "Edit:README.md"}) {
		t.Fatalf("steps %q", steps)
	}
	w.srv.waitFor(t, "the run's files dropped", func(*fakeServer) bool { return len(w.open()) == 0 })
	if _, err := os.Stat(filepath.Join(w.dir, "logs", run+".log")); err != nil {
		t.Fatalf("no log: %v", err)
	}
}

func TestTheProgramFindsThisQuaditFirstOnItsPath(t *testing.T) {
	env := programEnv([]string{"PATH=/usr/bin", "HOME=/h", "QUADIT_URL=x", "QUADIT_CONFIG=y", "CLAUDE_CODE_ENTRYPOINT=z", "ELECTRON_RUN_AS_NODE=1", "ANTHROPIC_BASE_URL=u"},
		filepath.Join("/opt", "q", "quadit"), &runVars{URL: "https://q", Workspace: "w", Token: "t", Run: "r"})
	want := []string{"PATH=" + filepath.Join("/opt", "q") + string(os.PathListSeparator) + "/usr/bin", "HOME=/h", "ANTHROPIC_BASE_URL=u", "QUADIT_URL=https://q",
		"QUADIT_WORKSPACE=w", "QUADIT_TOKEN=t", "QUADIT_RUN=r"}
	if !slices.Equal(env, want) {
		t.Fatalf("got %q", env)
	}
}

func TestStepsAreSentInBatchesOfFiftyAfterTheAccept(t *testing.T) {
	steps := []fakeagent.Step{{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`}}
	for i := range 120 {
		steps = append(steps, fakeagent.Step{Out: `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"description":"step ` + strings.Repeat("x", i%3) + `"}}]}}`})
	}
	steps = append(steps, fakeagent.Step{Out: `{"type":"result","subtype":"success","is_error":false,"result":"ok"}`})
	w := newWorld(t, "claude", steps)
	w.times.steps = time.Hour // only the end sends what is left, then all of it
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	if end := w.srv.waitEnd(t, run); end.State != StateDone {
		t.Fatalf("the end: %+v", end)
	}
	r := w.srv.run(run)
	if len(r.steps) != 120 {
		t.Fatalf("%d steps", len(r.steps))
	}
	for _, b := range r.batches {
		if len(b.Steps) > 50 {
			t.Fatalf("a batch of %d", len(b.Steps))
		}
	}
	calls := w.srv.callsSoFar()
	if slices.Index(calls, "accept "+run) > slices.Index(calls, "steps "+run) {
		t.Fatalf("steps before the accept: %v", calls)
	}
}

func TestAStopEndsTheRunStoppedWithTheProgramGone(t *testing.T) {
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
	// On Windows a stop ends the job at once: the program has no last word.
	want := "Stopped halfway."
	if runtime.GOOS == "windows" {
		want = ""
	}
	if end.State != StateStopped || end.Final != want {
		t.Fatalf("the end: %+v", end)
	}
	if pid := w.starts()[0].PID; alive(pid) || alive(child(w.record)) {
		t.Fatal("something of the program still runs")
	}
}

func TestAPromptTheProgramNeverReadsHoldsNothingUp(t *testing.T) {
	// The program leaves its prompt unread, starts a child that holds its
	// standard input and output, and ends: the run ends, the child with it.
	w := newWorld(t, "claude", []fakeagent.Step{
		{LeaveStdin: true},
		{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"Done."}]}}`},
		{Child: true},
		{Out: `{"type":"result","subtype":"success","is_error":false,"result":"Done."}`},
	})
	var items []Item
	for i := range maxPromptItems { // past what a Linux pipe holds
		items = append(items, Item{ID: id.New(), Seq: int64(40 + i), Type: "comment", Author: "bea", Text: strings.Repeat("\U0001F600", 300)})
	}
	run := w.srv.request(w.claim("SVA-12", items...))
	w.serve()
	// It ends. Where its pipe held the prompt all (macOS's grows), it
	// is done; else it said it did well what it was not all told: failed.
	end := w.srv.waitEnd(t, run)
	log, _ := os.ReadFile(filepath.Join(w.dir, "logs", run+".log"))
	cut := strings.Contains(string(log), "the prompt was not all given")
	done := end.State == StateDone && !cut
	failedSo := end.State == StateFailed && end.Reason == ReasonProgramError && cut
	if !done && !failedSo {
		t.Fatalf("the end: %+v; the prompt cut: %v", end, cut)
	}
	kid := child(w.record)
	if took, gone := endsWithin(kid, 5*time.Second); kid == 0 || !gone {
		t.Fatalf("the child %d outlived the run by %s:%s", kid, took, w.said())
	}
}

func TestTheRunnerStoppingEndsEachRunInterruptedNeverStopped(t *testing.T) {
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
	if end == nil || end.State != StateFailed || end.Reason != ReasonInterrupted {
		t.Fatalf("the end: %+v", end)
	}
	if alive(w.starts()[0].PID) || len(w.open()) != 0 {
		t.Fatal("the program runs on, or the run was kept")
	}
}

func TestASecondRunnerOnTheComputerIsRefused(t *testing.T) {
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
	w := newWorld(t, "codex")
	w.srv.computer.Folders = []Folder{{ProjectID: "p-OLD", ProjectKey: "OLD", Label: "~/old"}}
	w.serve()
	// The folders as they end, read under the server's lock: two of them
	// are there halfway too (the old one not yet removed).
	var reg Registration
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
		reg.Programs[0] != (ProgramFound{Program: "codex", Version: "0.170.0", SignedIn: true, SignIn: SignInSubscription, path: reg.Programs[0].path}) {
		t.Fatalf("registered %+v", reg)
	}
}

func TestARunWithNoFolderOnTheComputerFailsToStartSayingWhich(t *testing.T) {
	w := newWorld(t, "claude")
	if err := os.Remove(w.folders["GAM"]); err != nil {
		t.Fatal(err)
	}
	gone := w.srv.request(w.claim("GAM-3"))
	none := w.srv.request(w.claim("XYZ-1"))
	w.serve()
	if end := w.srv.waitEnd(t, gone); end.Reason != ReasonStartFailed || !strings.Contains(end.Final, "~/gam") {
		t.Fatalf("the end: %+v", end)
	}
	if end := w.srv.waitEnd(t, none); end.Reason != ReasonStartFailed || !strings.Contains(end.Final, "XYZ") {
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
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""), fixture("claude-fresh", 0, ""))
	w.srv.anyFolder = true
	c := w.claim("SVA-12")
	c.Conversation.Generation = 1 // a session begun, on another computer: no resume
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
	w := newWorld(t, "claude", fixture("claude-lost", 1, "No conversation found with session ID: {session}"), fixture("claude-fresh", 0, ""))
	c := w.claim("SVA-12")
	old := id.New()
	c.Conversation.NativeSession, c.Conversation.Resume = old, true
	run := w.srv.request(c)
	w.serve()
	if end := w.srv.waitEnd(t, run); end.State != StateDone || end.SessionState != SessionOK {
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
	w := newWorld(t, "claude", fixture("claude-limit", 1, ""))
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	end := w.srv.waitEnd(t, run)
	if end.State != StateFailed || end.Reason != ReasonUsageLimit || end.ResetsAt != time.Unix(1732471200, 0).UnixMilli() {
		t.Fatalf("the end: %+v", end)
	}
}

func TestNotSignedInEndsTheRunAndProbesAgain(t *testing.T) {
	w := newWorld(t, "claude", fixture("claude-signedout", 1, ""))
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	if end := w.srv.waitEnd(t, run); end.Reason != ReasonNotSignedIn {
		t.Fatalf("the end: %+v", end)
	}
	w.srv.waitFor(t, "a second registration", func(f *fakeServer) bool { return len(f.regs) >= 2 })
}

// A name asked for is sent until the server takes it, and kept here; a
// rename made on the server since is kept here too, never overwritten.
func TestTheComputersNameIsTheServersOnceTaken(t *testing.T) {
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
	if end := w.srv.waitEnd(t, run); end.Reason != ReasonIdle {
		t.Fatalf("the end: %+v", end)
	}
}

func TestTheRunTokenIsNeverInTheLogTheStepsOrTheReply(t *testing.T) {
	long := strings.Repeat("a", maxStepText-20) // a cut leaves 20 characters of the token
	w := newWorld(t, "claude", []fakeagent.Step{
		{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"My token is {token}."}]}}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"Spelled: {token_escaped}."}]}}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"` + long + `{token}"}]}}`},
		// A field Go reads as no number: the line is still read, its token
		// withheld from the log.
		{Out: `{"type":"assistant","n":1e999,"message":{"content":[{"type":"text","text":"Odd: {token_escaped}."}]}}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"{token}","input":{"description":"echo {token}"}}]}}`},
		// Escaped twice: one reading of the escapes (JSON's) leaves them
		// escaped once, in the step as in the log.
		{Out: `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"description":"Twice: {token_escaped_twice}"}}]}}`},
		{Err: "token {token}"},
		{Err: "escaped {token_escaped}"},
		{Err: "escaped twice {token_escaped_twice}"},
		{Out: `{"type":"result","subtype":"success","is_error":false,"result":"` + strings.Repeat("b", maxFinal-20) + `{token}"}`},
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
	for _, s := range r.steps {
		everything += s.Tool + "\n" + s.Text + "\n"
	}
	// Not the token, nor the start of it a cut left, nor it spelled in
	// escapes.
	var escaped strings.Builder
	for _, c := range token[:8] {
		fmt.Fprintf(&escaped, `\u%04x`, c)
	}
	if token == "" || strings.Contains(everything, token[:len("qd_")+8]) || strings.Contains(everything, escaped.String()) || hidesToken(everything, token) {
		t.Fatalf("the run token is out:\n%s", everything)
	}
	if !strings.Contains(string(log), "[run token]") || !strings.Contains(string(log), lineWithheld) || !strings.HasPrefix(end.Final, "bbb") ||
		!slices.ContainsFunc(r.steps, func(s Step) bool { return s.Text == "Odd: [run token]." }) ||
		!slices.ContainsFunc(r.steps, func(s Step) bool { return s.Text == textWithheld }) || strings.Count(string(log), lineWithheld) < 3 {
		t.Fatalf("the token was not masked where it was: %d steps\n%s", len(r.steps), log)
	}
}

func TestARunNoLongerTheComputersIsStoppedAndForgotten(t *testing.T) {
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
		if !errors.Is(err, ErrComputerGone) {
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
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	// Each report is taken once with its answer lost, so it is sent again
	// under its own id; and the server is away while the program works.
	w.srv.set(func(f *fakeServer) { f.loseAnswer = map[string]bool{"accept": true, "steps": true, "end": true} })
	w.times.lastSends = 10 * time.Second // the last steps wait for the server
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
	var steps []string
	for _, s := range r.steps {
		steps = append(steps, s.Tool+":"+s.Text)
	}
	if end.State != StateDone || r.accepted == nil || r.accepts != 1 || r.ends != 1 || sent["accept"] < 2 || sent["end"] < 2 || sent["steps"] < 2 ||
		!slices.Equal(steps, []string{":I'll add the line.", "Bash:Show the readme", "Edit:README.md"}) {
		t.Fatalf("the end %+v, accepted %+v (%d), %d ends, sent %v, steps %q", end, r.accepted, r.accepts, r.ends, sent, steps)
	}
}

func TestTwoRunsWorkAtOnceInTwoFoldersButNeverTwoInOne(t *testing.T) {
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
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	identity, err := FolderIdentity(w.folders["SVA"])
	if err != nil {
		t.Fatal(err)
	}
	left, err := folderLock(w.dir, identity) // as a child of an earlier run's program holds it
	if err != nil {
		t.Fatal(err)
	}
	if err := tryLock(left); err != nil {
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
	if end := w.srv.waitEnd(t, run); end.State != StateDone {
		t.Fatalf("the end: %+v", end)
	}
}

func TestASessionWrittenOutsideQuaditAMomentAgoIsWaitedFor(t *testing.T) {
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	c := w.claim("SVA-12")
	session := id.New()
	c.Conversation.NativeSession, c.Conversation.Resume = session, true
	file := filepath.Join(claudeHome(w.home), "projects", claudeProjectName(w.folders["SVA"]), session+".jsonl")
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
	if end := w.srv.waitEnd(t, run); end.State != StateDone || !slices.Contains(w.starts()[0].Argv, session) {
		t.Fatalf("the end %+v", end)
	}
}

func TestFoldersAreReconciledOnlyWhileNoCommandChangesTheSetup(t *testing.T) {
	w := newWorld(t, "codex")
	w.srv.computer.Folders = []Folder{{ProjectID: "p-OLD", ProjectKey: "OLD", Label: "~/old"}}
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
	w := newWorld(t, "claude")
	cfg := w.config()
	srv := cfg.Server
	cfg.Server = nil
	var given atomic.Pointer[Setup]
	cfg.Connect = func(s Setup) Server { given.Store(&s); return srv }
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
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	var items []Item
	// The most a prompt holds: its items, each of 200 characters of four
	// bytes, past the 64 KiB a Linux pipe holds.
	for i := range maxPromptItems {
		items = append(items, Item{ID: id.New(), Seq: int64(40 + i), Type: "comment", Author: "bea", Text: fmt.Sprintf("c%03d", i) + strings.Repeat("\U0001F600", 300)})
	}
	run := w.srv.request(w.claim("SVA-12", items...))
	w.serve()
	if end := w.srv.waitEnd(t, run); end.State != StateDone {
		t.Fatalf("the end: %+v", end)
	}
	if got := w.starts()[0].Stdin; len(got) < 64<<10 || !strings.Contains(got, fmt.Sprintf("c%03d", maxPromptItems-1)) {
		t.Fatalf("the program was given %d bytes", len(got))
	}
}

// Serve given the computer it serves as (quadit runner --computer ID
// serve) serves no other: the setup it reads under its lock is checked.
func TestServeGivenAComputerServesNoOther(t *testing.T) {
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
