package runner

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// The desktop app reads these names: they change only with it.
func TestTheStatusJSONKeepsItsFieldNames(t *testing.T) {
	t.Parallel()
	probed := "2026-12-16T09:59:00Z"
	st := Status{Version: "1.2.3",
		Setup:    &StatusSetup{Server: "https://q.example", Workspace: StatusWorkspace{ID: "w1", Slug: "acme", Name: "Acme"}, Computer: StatusComputer{ID: "c1", Name: "Desk"}},
		Serving:  true,
		Folders:  []StatusFolder{{ProjectID: "p1", Project: "SVA", Path: "/home/a/game", Label: "~/game", Tied: true, Mode: wire.ModeWorktree, Base: "develop", Merge: wire.MergeAuto, Push: wire.PushAfterMerge}},
		ProbedAt: &probed,
		Programs: []StatusProgram{{Program: "claude", Found: true, Version: "2.1", SignedIn: true, SignIn: agent.SignInSubscription}},
		Runs:     []StatusRun{{Run: "r1", Key: "SVA-12", Agent: "@builder", State: RunWorking, Words: "working", Since: "2026-12-16T10:00:00Z", Folder: "~/game"}},
		Closed:   []StatusClosed{{Why: ClosedStuck, Folder: "~/game", Run: "r0", Key: "SVA-11", Words: "stays closed"}},
	}
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"version":"1.2.3",` +
		`"setup":{"server":"https://q.example","workspace":{"id":"w1","slug":"acme","name":"Acme"},"computer":{"id":"c1","name":"Desk"}},` +
		`"serving":true,` +
		`"folders":[{"project_id":"p1","project":"SVA","path":"/home/a/game","label":"~/game","tied":true,"mode":"worktree","base":"develop","merge":"auto","push":"after_merge"}],` +
		`"probed_at":"2026-12-16T09:59:00Z",` +
		`"programs":[{"program":"claude","found":true,"version":"2.1","signed_in":true,"sign_in":"subscription"}],` +
		`"runs":[{"run":"r1","key":"SVA-12","agent":"@builder","state":"working","words":"working","since":"2026-12-16T10:00:00Z","folder":"~/game"}],` +
		`"closed":[{"why":"stuck","folder":"~/game","run":"r0","key":"SVA-11","words":"stays closed"}]}`
	if string(raw) != want {
		t.Fatalf("status --json is\n%s\nwant\n%s", raw, want)
	}
}

func TestTheStatusOfAComputerNotSetUpHasNoSetupAndEmptyLists(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	cfg := w.config()
	cfg.Dir = filepath.Join(t.TempDir(), "runner")
	st, err := ReadStatus(t.Context(), cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	// Never probed: no time, no programs; nothing made.
	raw, _ := json.Marshal(st)
	if want := `{"version":"1.0.0-test","setup":null,"serving":false,"folders":[],"probed_at":null,"programs":[],"runs":[],"closed":[]}`; string(raw) != want {
		t.Fatalf("status: %s\nwant   %s", raw, want)
	}
	if _, err := os.Stat(cfg.Dir); !os.IsNotExist(err) {
		t.Fatalf("status made the runner's folder: %v", err)
	}
	// Probed when asked, and written down for the next status.
	before := time.Now().UTC().Add(-time.Second)
	st, err = ReadStatus(t.Context(), cfg, true)
	if err != nil || st.ProbedAt == nil || len(st.Programs) != 2 || st.Programs[0].Program != "claude" || !st.Programs[0].Found || st.Programs[1].Found {
		t.Fatalf("status --probe: %+v %v", st, err)
	}
	if at, err := time.Parse(time.RFC3339, *st.ProbedAt); err != nil || at.Before(before) {
		t.Fatalf("probed at %s: %v", *st.ProbedAt, err)
	}
	again, err := ReadStatus(t.Context(), cfg, false)
	if err != nil || again.ProbedAt == nil || *again.ProbedAt != *st.ProbedAt || !slices.Equal(again.Programs, st.Programs) {
		t.Fatalf("status after the probe: %+v %v", again, err)
	}
}

func TestTheStatusSaysTheSetupTheRunsAndTheProgramsAsTheyAreHere(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", []fakeagent.Step{
		{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
		{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"Working."}]}}`},
		{UntilSignal: []string{"{}"}},
	})
	run := w.srv.request(w.claim("SVA-12"))
	before := time.Now().UTC().Add(-time.Second)
	w.serve()
	w.srv.waitFor(t, "the accept", func(f *fakeServer) bool { return f.runs[run].accepted != nil })
	st, err := ReadStatus(t.Context(), w.config(), false) // the programs as serve probed them
	if err != nil {
		t.Fatal(err)
	}
	if st.Version != "1.0.0-test" || st.Setup == nil || st.Setup.Computer.ID == "" || !st.Serving || len(st.Folders) == 0 {
		t.Fatalf("status: %+v", st)
	}
	for _, f := range st.Folders {
		if !f.Tied || f.ProjectID == "" || f.Path == "" {
			t.Fatalf("a folder: %+v", f)
		}
	}
	if len(st.Programs) != 2 || st.Programs[0] != (StatusProgram{Program: "claude", Found: true, Version: st.Programs[0].Version, SignedIn: true, SignIn: agent.SignInSubscription}) ||
		st.Programs[0].Version == "" || st.Programs[1] != (StatusProgram{Program: "codex", SignIn: agent.SignInUnknown}) {
		t.Fatalf("the programs: %+v", st.Programs)
	}
	if len(st.Runs) != 1 {
		t.Fatalf("the runs: %+v", st.Runs)
	}
	r := st.Runs[0]
	since, err := time.Parse(time.RFC3339, r.Since)
	if r.Run != run || r.Key != "SVA-12" || r.Agent != "@builder" || r.State != RunWorking || r.Folder != "~/sva" || err != nil || since.Before(before) || since.After(time.Now()) {
		t.Fatalf("the run: %+v", r)
	}
	if err := w.stop(); err != nil {
		t.Fatal(err)
	}

	// A folder moved is no longer the one tied.
	if err := os.Rename(w.folders["SVA"], w.folders["SVA"]+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(w.folders["SVA"], 0o700); err != nil {
		t.Fatal(err)
	}
	st, err = ReadStatus(t.Context(), w.config(), false)
	if err != nil || st.Serving || !slices.ContainsFunc(st.Folders, func(f StatusFolder) bool { return f.Project == "SVA" }) {
		t.Fatalf("after SVA's folder moved: %+v %v", st, err)
	}
	for _, f := range st.Folders {
		if f.Project == "SVA" && f.Tied || f.Project != "SVA" && !f.Tied {
			t.Fatalf("after SVA's folder moved: %+v", st)
		}
	}
}

// Every word status --json says in its enums, pinned: the desktop app
// reads these, and a word changed here is a change it must make too.
func TestStatusEnumsAreTheseWordsAndNoOthers(t *testing.T) {
	t.Parallel()
	for got, want := range map[string]string{
		RunWorking: "working", RunWaiting: "waiting", RunEnding: "ending", RunProgramEnded: "program_ended",
		RunClosed: "closed", RunUnreadable: "unreadable", RunAnotherComputers: "another_computers",
		ClosedStuck: "stuck", ClosedCannotTell: "cannot_tell",
		agent.SignInSubscription: "subscription", agent.SignInAPIKey: "api_key", agent.SignInUnknown: "unknown",
	} {
		if got != want {
			t.Errorf("%q is said where the app reads %q", got, want)
		}
	}
	raw, err := json.Marshal(Status{Folders: []StatusFolder{}, Programs: []StatusProgram{{Program: "claude", SignIn: agent.SignInAPIKey}},
		Runs:   []StatusRun{{State: RunProgramEnded}, {State: RunAnotherComputers}},
		Closed: []StatusClosed{{Why: ClosedCannotTell}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"sign_in":"api_key"`, `"state":"program_ended"`, `"state":"another_computers"`, `"why":"cannot_tell"`, `"setup":null`, `"probed_at":null`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("status --json has no %s: %s", want, raw)
		}
	}
}

// A file the runner rewrites, busy for a moment as Windows makes it
// (status reading it while the serving runner renames over it), is read
// once it is free; a file busy for longer, or failing otherwise, gives
// its error.
func TestAFileBusyForAMomentIsReadOnceItIsFree(t *testing.T) {
	errBusy := errors.New("busy")
	busy := func(err error) bool { return errors.Is(err, errBusy) }
	failing := func(times int, fault error) (func(string) ([]byte, error), *int) {
		tries := 0
		return func(string) ([]byte, error) {
			tries++
			if tries <= times {
				return nil, fault
			}
			return []byte("{}"), nil
		}, &tries
	}

	read, tries := failing(2, errBusy)
	if raw, err := system.ReadTrying("record.json", read, busy); err != nil || string(raw) != "{}" || *tries != 3 {
		t.Fatalf("busy twice: %q, %v after %d tries", raw, err, *tries)
	}

	read, tries = failing(1, fs.ErrNotExist)
	if _, err := system.ReadTrying("record.json", read, busy); !errors.Is(err, fs.ErrNotExist) || *tries != 1 {
		t.Fatalf("missing: %v after %d tries", err, *tries)
	}

	start := time.Now()
	read, tries = failing(1000, errBusy)
	if _, err := system.ReadTrying("record.json", read, busy); !errors.Is(err, errBusy) || *tries < 2 {
		t.Fatalf("busy throughout: %v after %d tries", err, *tries)
	}
	if took := time.Since(start); took < system.BusyFor || took > system.BusyFor+time.Second {
		t.Fatalf("busy throughout took %v, want about %v", took, system.BusyFor)
	}
}
