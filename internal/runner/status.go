// What quadit runner status --json says: this computer's runner as its
// own files and programs tell it, with no server asked and no person's
// sign-in. The desktop app reads it; the Status struct is the one place
// its shape is defined.

package runner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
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
	// ProbedAt is when the programs were last probed (RFC 3339): by serve,
	// when it registers and whenever it probes again, or by status --json
	// --probe. Null when they never were: Programs is empty then.
	ProbedAt *string `json:"probed_at"`
	// Programs are the agent programs a runner knows (Claude Code, Codex),
	// found here or not, as a runner found them when it last probed them:
	// reading the status starts none.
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
	// Mode is how it is worked in; Base, in worktree mode, the branch its
	// worktrees are made from ("": origin's default); Merge and Push, in
	// worktree mode, how a chat's finished tasks are merged and whether the
	// base is pushed after (C8b).
	Mode  string `json:"mode"`
	Base  string `json:"base,omitempty"`
	Merge string `json:"merge,omitempty"`
	Push  string `json:"push,omitempty"`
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
	Key   string `json:"key"`   // its task's key (SVA-12), or its chat's (C-7); empty when its record cannot be read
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
)

// StatusClosed is a folder no run is started in.
type StatusClosed struct {
	Why    string `json:"why"`    // stuck or cannot_tell
	Folder string `json:"folder"` // its label; empty when not known
	Run    string `json:"run"`    // the run that keeps it closed, when one does: quadit runner clear RUN
	Key    string `json:"key"`    // its task's key, or its chat's (C-N)
	Words  string `json:"words"`
}

// programsFile is the record of the programs as last probed.
const programsFile = "programs.json"

// programsRecord is that record.
type programsRecord struct {
	Format   int             `json:"format"`
	ProbedAt string          `json:"probed_at"`
	Programs []StatusProgram `json:"programs"`
}

// statusPrograms are the programs a runner knows, as found.
func statusPrograms(found []wire.ProgramFound) []StatusProgram {
	byName := map[string]wire.ProgramFound{}
	for _, p := range found {
		byName[p.Program] = p
	}
	out := []StatusProgram{}
	for _, name := range slices.Sorted(maps.Keys(agent.KnownPrograms)) {
		p, ok := byName[name]
		sp := StatusProgram{Program: name, Found: ok, SignIn: agent.SignInUnknown}
		if ok {
			sp.Version, sp.SignedIn = p.Version, p.SignedIn
			if p.SignedIn {
				sp.SignIn = p.SignIn
			}
		}
		out = append(out, sp)
	}
	return out
}

// writePrograms writes down the programs as just probed.
func writePrograms(dir string, now time.Time, found []wire.ProgramFound) error {
	return system.WriteJSONFile(filepath.Join(dir, programsFile), programsRecord{Format: recordFormat, ProbedAt: now.UTC().Format(time.RFC3339), Programs: statusPrograms(found)})
}

// ReadStatus is the runner's status from what is here: cfg's Dir (the
// runner's folder) and Version, and the programs as last probed. Nothing
// is asked of the server, no program is started, nothing is taken or
// written. With probe, the programs are probed now as Serve finds them
// (Programs, Quadit, Env: passively, their version and sign-in), and
// written down.
func ReadStatus(ctx context.Context, cfg Config, probe bool) (Status, error) {
	st := Status{Version: cfg.Version, Folders: []StatusFolder{}, Programs: []StatusProgram{}, Runs: []StatusRun{}, Closed: []StatusClosed{}}
	var rec programsRecord
	if probe {
		now := time.Now()
		found := FindPrograms(ctx, cfg)
		if err := writePrograms(cfg.Dir, now, found); err != nil {
			return st, err
		}
		rec = programsRecord{ProbedAt: now.UTC().Format(time.RFC3339), Programs: statusPrograms(found)}
	} else if err := system.ReadJSONFile(filepath.Join(cfg.Dir, programsFile), &rec); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return st, fmt.Errorf("the programs as last probed cannot be read: %w", err)
	}
	if rec.ProbedAt != "" {
		st.ProbedAt, st.Programs = &rec.ProbedAt, rec.Programs
		if st.Programs == nil {
			st.Programs = []StatusProgram{}
		}
	}
	s, err := ReadSetup(cfg.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	st.Setup = &StatusSetup{Server: s.Server, Workspace: StatusWorkspace(s.Workspace), Computer: StatusComputer{ID: s.Computer, Name: s.Name}}
	if st.Serving, err = ServingNow(cfg.Dir); err != nil {
		return st, err
	}
	for _, f := range s.Folders {
		now, err := system.FolderIdentity(f.Path)
		st.Folders = append(st.Folders, StatusFolder{ProjectID: f.ProjectID, Project: f.Project, Path: f.Path, Label: f.Label, Tied: err == nil && f.Identity != "" && now == f.Identity,
			Mode: f.mode(), Base: f.Base, Merge: f.merge(), Push: f.push()})
	}
	looks, err := LookAtRuns(cfg.Dir, s.MachineID)
	if err != nil {
		return st, err
	}
	for _, l := range looks {
		st.Runs = append(st.Runs, StatusRun{Run: l.Run, Key: l.Key, Agent: l.Agent, State: l.Is, Words: l.State, Since: l.Since, Folder: l.Label})
		if l.Closed {
			st.Closed = append(st.Closed, StatusClosed{Why: ClosedCannotTell, Folder: l.Label, Run: l.Run, Key: l.Key, Words: l.State})
		}
	}
	// What keeps a folder closed here, as stuckOver counts it: another
	// host's record, sharing this home, blocks nothing here and is not
	// shown.
	stuck, err := stuckRuns(cfg.Dir)
	for _, sr := range stuck {
		if sr.Host == hostName() && sr.left() {
			st.Closed = append(st.Closed, StatusClosed{Why: ClosedStuck, Folder: sr.Label, Run: sr.Run, Key: sr.Key, Words: sr.words()})
		}
	}
	if err != nil {
		st.Closed = append(st.Closed, StatusClosed{Why: ClosedStuck, Words: err.Error()})
	}
	return st, nil
}
