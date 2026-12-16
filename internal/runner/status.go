// What quadit runner status --json says: this computer's runner as its
// own files and programs tell it, with no server asked and no person's
// sign-in. The desktop app reads it; the Status struct is the one place
// its shape is defined.

package runner

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"slices"
)

// Status is this computer's runner, as quadit runner status --json prints
// it. Lists are never null: empty when there is nothing.
type Status struct {
	// Version is the quadit binary's own.
	Version string `json:"version"`
	// Setup is the computer's setup; null when it is not set up (quadit
	// runner join or serve sets it up).
	Setup *StatusSetup `json:"setup"`
	// Serving is whether a runner serves this computer now.
	Serving bool `json:"serving"`
	// Folders are the setup's folders.
	Folders []StatusFolder `json:"folders"`
	// Programs are the agent programs a runner knows (Claude Code, Codex),
	// found here or not, as a runner would find and start them.
	Programs []StatusProgram `json:"programs"`
	// Runs are the runs whose files are here: those working now, and
	// those left by a runner that stopped.
	Runs []StatusRun `json:"runs"`
	// Closed are the folders no run is started in, and why, until what
	// keeps them closed ends or a person clears it.
	Closed []StatusClosed `json:"closed"`
}

// StatusSetup is the computer's setup: where it is, and which computer.
// Its token is never in it.
type StatusSetup struct {
	Server    string          `json:"server"` // https://quadit.example
	Workspace StatusWorkspace `json:"workspace"`
	Computer  StatusComputer  `json:"computer"`
}

// StatusWorkspace is the workspace the computer is in.
type StatusWorkspace struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// StatusComputer is the computer as the server knows it.
type StatusComputer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// StatusFolder is a folder an agent works in for a project's tasks.
type StatusFolder struct {
	ProjectID string `json:"project_id"`
	Project   string `json:"project"` // its key (SVA)
	Path      string `json:"path"`
	Label     string `json:"label"` // as the server shows it (~/game)
	// Tied is whether the folder at Path is still the one tied to the
	// project when it was added; a folder moved, or replaced by another,
	// is not, and no run starts in it until it is added again.
	Tied bool `json:"tied"`
}

// StatusProgram is an agent program: whether it is found, and signed in.
type StatusProgram struct {
	Program  string `json:"program"` // claude, codex
	Found    bool   `json:"found"`
	Version  string `json:"version"` // what its --version says; empty when not found or not told
	SignedIn bool   `json:"signed_in"`
	// SignIn is its kind of sign-in: subscription, api_key or unknown
	// (signed out, or not found, among it).
	SignIn string `json:"sign_in"`
}

// StatusRun is a run whose files are here.
type StatusRun struct {
	Run   string `json:"run"`
	Task  string `json:"task"`  // its key (SVA-12); empty when its record cannot be read
	Agent string `json:"agent"` // the agent's handle; empty when not known
	// State is one of working, waiting, ending, program_ended, closed,
	// unreadable, another_computers (the Run… constants); Words say it.
	State string `json:"state"`
	Words string `json:"words"`
	// Since is when this computer claimed the run (RFC 3339); empty when
	// not known (a run claimed by an earlier version).
	Since  string `json:"since"`
	Folder string `json:"folder"` // its folder's label, when known
}

// Why a folder is closed (StatusClosed.Why).
const (
	ClosedStuck      = "stuck"       // something of a run's program may still run in it
	ClosedCannotTell = "cannot_tell" // a run there could not be told about: it is left as it is
	ClosedBusy       = "busy"        // something of an earlier run still works in it; a run there waits
)

// StatusClosed is a folder no run is started in.
type StatusClosed struct {
	Why    string `json:"why"`    // stuck, cannot_tell or busy
	Folder string `json:"folder"` // its label; empty when not known
	Run    string `json:"run"`    // the run that keeps it closed, when one does: quadit runner clear RUN
	Task   string `json:"task"`
	Words  string `json:"words"`
}

// ReadStatus is the runner's status from what is here: cfg's Dir (the
// runner's folder), Version, and the programs as Serve finds them
// (Programs, Quadit, Env). Nothing is asked of the server; the programs
// are asked only their version and sign-in, passively.
func ReadStatus(ctx context.Context, cfg Config) (Status, error) {
	st := Status{Version: cfg.Version, Folders: []StatusFolder{}, Programs: []StatusProgram{}, Runs: []StatusRun{}, Closed: []StatusClosed{}}
	found := map[string]ProgramFound{}
	for _, p := range FindPrograms(ctx, cfg) {
		found[p.Program] = p
	}
	for _, name := range slices.Sorted(maps.Keys(knownPrograms)) {
		p, ok := found[name]
		sp := StatusProgram{Program: name, Found: ok, SignIn: SignInUnknown}
		if ok {
			sp.Version, sp.SignedIn = p.Version, p.SignedIn
			if p.SignedIn {
				sp.SignIn = p.SignIn
			}
		}
		st.Programs = append(st.Programs, sp)
	}
	s, err := ReadSetup(cfg.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	st.Setup = &StatusSetup{Server: s.Server, Workspace: StatusWorkspace(s.Workspace), Computer: StatusComputer{ID: s.Computer, Name: s.Name}}
	if held, err := HoldServe(cfg.Dir); errors.Is(err, ErrAnotherServes) {
		st.Serving = true
	} else if err == nil {
		held.Close()
	}
	for _, f := range s.Folders {
		now, err := FolderIdentity(f.Path)
		st.Folders = append(st.Folders, StatusFolder{ProjectID: f.ProjectID, Project: f.Project, Path: f.Path, Label: f.Label, Tied: err == nil && f.Identity != "" && now == f.Identity})
	}
	looks, err := LookAtRuns(cfg.Dir, s.MachineID)
	if err != nil {
		return st, err
	}
	for _, l := range looks {
		st.Runs = append(st.Runs, StatusRun{Run: l.Run, Task: l.Task, Agent: l.Agent, State: l.Is, Words: l.State, Since: l.Since, Folder: l.Label})
		if l.Closed {
			st.Closed = append(st.Closed, StatusClosed{Why: ClosedCannotTell, Folder: l.Label, Run: l.Run, Task: l.Task, Words: l.State})
		}
	}
	stuck, err := stuckRuns(cfg.Dir)
	for _, sr := range stuck {
		switch {
		case sr.Host != hostName():
			st.Closed = append(st.Closed, StatusClosed{Why: ClosedStuck, Folder: sr.Label, Run: sr.Run, Task: sr.Task, Words: sr.otherHostWords()})
		case sr.left():
			st.Closed = append(st.Closed, StatusClosed{Why: ClosedStuck, Folder: sr.Label, Run: sr.Run, Task: sr.Task, Words: sr.words()})
		}
	}
	if err != nil {
		st.Closed = append(st.Closed, StatusClosed{Why: ClosedStuck, Words: err.Error()})
	}
	for _, f := range BusyFolders(cfg.Dir, s) {
		st.Closed = append(st.Closed, StatusClosed{Why: ClosedBusy, Folder: f.Label, Words: f.Label + ": " + BusyWords})
	}
	return st, nil
}
