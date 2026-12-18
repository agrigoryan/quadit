package runner

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

func TestASetupThatNamesAnotherComputerIsPassedOverWhileServing(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	w.serve()
	w.srv.waitFor(t, "registration", func(f *fakeServer) bool { return len(f.regs) > 0 })
	setup, err := ReadSetup(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	workspace := setup.Workspace.ID
	setup.Workspace.ID, setup.Computer, setup.Server = id.New(), "computer-2", "https://elsewhere.test"
	if err := WriteSetup(w.dir, setup); err != nil {
		t.Fatal(err)
	}
	run := w.srv.request(w.claim("SVA-12"))
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone {
		t.Fatalf("the end: %+v", end)
	}
	if env := w.starts()[0].Env; env["QUADIT_WORKSPACE"] != workspace || env["QUADIT_URL"] != "https://quadit.test" {
		t.Fatalf("the program was given %v", env)
	}
	if !strings.Contains(w.out.String(), "names another computer or server") {
		t.Fatalf("not said:\n%s", w.out.String())
	}
}

func TestAClaimWithNoTokenOfQuaditsFormIsNotStarted(t *testing.T) {
	t.Parallel()
	for _, token := range []string{"-", "qrun_x", "type", "qd_abcdefgh_" + strings.Repeat("x", 39) + "\""} {
		w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
		w.srv.token = token
		run := w.srv.request(w.claim("SVA-12"))
		w.serve()
		if end := w.srv.waitEnd(t, run); end.State != wire.StateFailed || end.Reason != wire.ReasonStartFailed || !strings.Contains(end.Final, "no token of Quadit's form") {
			t.Fatalf("token %q, the end: %+v", token, end)
		}
		if len(w.starts()) != 0 {
			t.Fatalf("a program started with the token %q", token)
		}
	}
}

func TestARunIsMatchedToItsFolderByTheProjectsIDAndOnlyThatVeryFolder(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	w.srv.anyFolder = true
	renamed := w.claim("SVA-12")
	renamed.Task.Key, renamed.Task.ProjectKey = "NEW-12", "NEW" // the project's key changed; its id did not
	byID := w.srv.request(renamed)
	disagree := w.claim("SVA-13")
	disagree.FolderLabel = "~/elsewhere"
	labels := w.srv.request(disagree)
	// The folder for GAM is replaced by another of the same name: the old
	// one renamed aside, so the new one cannot get its identity back.
	if err := os.Rename(w.folders["GAM"], w.folders["GAM"]+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(w.folders["GAM"], 0o700); err != nil {
		t.Fatal(err)
	}
	replaced := w.srv.request(w.claim("GAM-1"))
	w.serve()
	if end := w.srv.waitEnd(t, byID); end.State != wire.StateDone || w.starts()[0].Dir != w.folders["SVA"] {
		t.Fatalf("the run of the renamed project: %+v", end)
	}
	if end := w.srv.waitEnd(t, labels); end.Reason != wire.ReasonStartFailed || !strings.Contains(end.Final, "disagree") || !strings.Contains(end.Final, "~/elsewhere") {
		t.Fatalf("the run whose folder the server labels otherwise: %+v", end)
	}
	if end := w.srv.waitEnd(t, replaced); end.Reason != wire.ReasonStartFailed || !strings.Contains(end.Final, "no longer the one added") {
		t.Fatalf("the run in a folder replaced: %+v", end)
	}
	if len(w.starts()) != 1 {
		t.Fatalf("%d starts", len(w.starts()))
	}
}

func TestARetryKeepsTheSessionOfTheAttemptThatWorked(t *testing.T) {
	t.Parallel()
	failing := 1
	w := newWorld(t, "codex",
		[]fakeagent.Step{{Out: `{"type":"thread.started","thread_id":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"}`}, {Err: "stream error: connection reset"}, {Exit: &failing}},
		fixture("codex-fresh", 0, ""))
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	if end := w.srv.waitEnd(t, run); end.State != wire.StateDone || end.SessionState != wire.SessionOK {
		t.Fatalf("the end: %+v", end)
	}
	if r := w.srv.run(run); len(w.starts()) != 2 || r.accepted == nil || r.accepted.ProgramSession != "44444444-4444-4444-4444-444444444444" {
		t.Fatalf("%d starts, accepted %+v", len(w.starts()), r.accepted)
	}
}

func TestNothingIsTriedAgainOnceTheProgramAccepted(t *testing.T) {
	t.Parallel()
	failing := 1
	w := newWorld(t, "claude", []fakeagent.Step{
		{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"Looking."}]}}`},
		{Out: `{"type":"result","subtype":"error_during_execution","is_error":true,"errors":["No conversation found with session ID: {session}"]}`},
		{Err: "No conversation found with session ID: {session}"}, {Exit: &failing},
	}, fixture("claude-fresh", 0, ""))
	c := w.claim("SVA-12")
	c.Session.NativeSession, c.Session.Resume = id.New(), true
	run := w.srv.request(c)
	w.serve()
	end := w.srv.waitEnd(t, run)
	if r := w.srv.run(run); len(w.starts()) != 1 || end.State != wire.StateFailed || end.SessionState != wire.SessionLost || r.accepted == nil {
		t.Fatalf("%d starts, the end %+v, accepted %+v", len(w.starts()), end, r.accepted)
	}
}

func TestAnAgentNotOfTheFormsTheServerChecksIsNotStarted(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "codex", fixture("codex-fresh", 0, ""))
	var runs []string
	for i, set := range []func(c *wire.Claim){
		func(c *wire.Claim) { c.Agent.Model = "--config=x" },
		func(c *wire.Claim) { c.Agent.Effort = "high reasoning" },
		func(c *wire.Claim) { c.Agent.Instructions = strings.Repeat("a", 8001) },
		func(c *wire.Claim) { c.Agent.Instructions = "ok\x1b[2J" },
	} {
		c := w.claim(fmt.Sprintf("SVA-%d", i+1))
		set(&c)
		runs = append(runs, w.srv.request(c))
	}
	w.serve()
	for _, run := range runs {
		if end := w.srv.waitEnd(t, run); end.Reason != wire.ReasonStartFailed || !strings.Contains(end.Final, "not of a form") {
			t.Fatalf("the end: %+v", end)
		}
	}
	if len(w.starts()) != 0 {
		t.Fatal("a program started")
	}
}

// B2: a value of merge or push not of the forms, in runner.json, is
// refused with words, never read as the default; a missing one is.
func TestAFoldersSettingNotOfTheFormsIsRefusedNotDefaulted(t *testing.T) {
	t.Parallel()
	for _, f := range []LocalFolder{{Mode: wire.ModeWorktree, Push: "nevr"}, {Mode: wire.ModeWorktree, Merge: "ASK"}, {Mode: wire.ModeInPlace, Push: wire.PushNever}} {
		dir := t.TempDir()
		f.ProjectID, f.Project, f.Path, f.Label, f.Identity = "p1", "SVA", "/x", "~/x", "i"
		s := Setup{Server: "https://q", Workspace: wire.SetupWorkspace{ID: "w"}, Computer: "c", Token: "t", MachineID: "m", Folders: []LocalFolder{f}}
		if err := WriteSetup(dir, s); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadSetup(dir); err == nil || !strings.Contains(err.Error(), "the folder ~/x of SVA") || !strings.Contains(err.Error(), "nothing is read from it") {
			t.Errorf("%+v read: %v", f, err)
		}
	}
	dir := t.TempDir()
	s := Setup{Server: "https://q", Workspace: wire.SetupWorkspace{ID: "w"}, Computer: "c", Token: "t", MachineID: "m",
		Folders: []LocalFolder{{ProjectID: "p1", Project: "SVA", Path: "/x", Label: "~/x", Identity: "i", Mode: wire.ModeWorktree}}}
	if err := WriteSetup(dir, s); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadSetup(dir); err != nil || got.Folders[0].Spec().Merge != wire.MergeAuto || got.Folders[0].Spec().Push != wire.PushAfterMerge {
		t.Fatalf("missing ones: %+v, %v", got.Folders, err)
	}
}

// C8b: a folder of worktree mode merges without asking and pushes after,
// unless it says otherwise, and is told so; one in place has neither, and
// takes neither when asked.
func TestAFoldersMergeAndPushDefaultAndAreForWorktreesOnly(t *testing.T) {
	t.Parallel()
	for f, want := range map[LocalFolder]wire.FolderSpec{
		{Label: "~/a", Mode: wire.ModeWorktree}:                                             {Label: "~/a", Mode: wire.ModeWorktree, Merge: wire.MergeAuto, Push: wire.PushAfterMerge},
		{Label: "~/a", Mode: wire.ModeWorktree, Merge: wire.MergeAsk, Push: wire.PushNever}: {Label: "~/a", Mode: wire.ModeWorktree, Merge: wire.MergeAsk, Push: wire.PushNever},
		{Label: "~/a", Mode: wire.ModeWorktree, Base: "dev"}:                                {Label: "~/a", Mode: wire.ModeWorktree, Base: "dev", Merge: wire.MergeAuto, Push: wire.PushAfterMerge},
		{Label: "~/a"}: {Label: "~/a", Mode: wire.ModeInPlace},
		{Label: "~/a", Mode: wire.ModeInPlace, Merge: wire.MergeAsk}: {Label: "~/a", Mode: wire.ModeInPlace},
	} {
		if got := f.Spec(); got != want {
			t.Errorf("%+v told as %+v", f, got)
		}
	}
	if got := (LocalFolder{Mode: wire.ModeWorktree, Push: wire.PushNever}).Settings(); got != "merge auto, push never" {
		t.Errorf("the settings listed: %q", got)
	}
	for _, c := range [][3]string{{wire.ModeWorktree, "", ""}, {wire.ModeWorktree, wire.MergeAsk, wire.PushNever}, {"", "", ""}, {wire.ModeInPlace, "", ""}} {
		if err := CheckFolderSettings(c[0], c[1], c[2]); err != nil {
			t.Errorf("%q refused: %v", c, err)
		}
	}
	for c, words := range map[[3]string]string{
		{wire.ModeInPlace, wire.MergeAsk, ""}:  "--merge and --push are for worktree mode",
		{wire.ModeInPlace, "", wire.PushNever}: "--merge and --push are for worktree mode",
		{wire.ModeWorktree, "always", ""}:      `--merge is auto or ask, not "always"`,
		{wire.ModeWorktree, "", "now"}:         `--push is after_merge or never, not "now"`,
	} {
		if err := CheckFolderSettings(c[0], c[1], c[2]); err == nil || !strings.Contains(err.Error(), words) {
			t.Errorf("%q: %v", c, err)
		}
	}
}
