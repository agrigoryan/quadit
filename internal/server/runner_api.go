package server

// A computer's own routes (/runner), which it calls with its token: it
// registers itself (registration, register), and adds and removes its
// folders. Its token is good here and nowhere else, and these routes take
// nothing else: identifyByToken decides both, as it resolves every token
// (TestARunnerTokenOpensOnlyTheRunnerRoutes).

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

func (s *Server) runnerAPIRoutes() []route {
	const w = "/api/v1/w/{ws}/runner"
	return []route{
		{"PUT " + w, s.computer(s.handleRegisterRunner), "The computer registers itself when its runner starts: {machine_id, name, version, programs: [{program, version, signed_in}], computer}; computer, when given, is the id the token is taken to be for, and a token of another computer is refused (409) before anything is written. Its machine is fixed the first time; a name renames it. Each program found gets its account. Answers {runner, workspace: {id, slug, name}}: the computer as the server holds it, its folders among it, and the workspace it is in. The computer's token only.", "", "computers"},
		{"DELETE " + w, s.computer(s.handleRemoveItself), "The computer removes itself (quadit runner forget), as its owner's removal does: its token stops working, its open runs end (a claimed one goes back to the queue unless its program already made changes; that one and a running one are interrupted), and its folders and accounts go. The computer's token only.", "", "computers"},
		{"PUT " + w + "/folders/{project}", s.computer(s.handleSetRunnerFolder), "Add or replace the computer's folder for a project, by key or id: {label, mode, base, merge, push}. The label is what people see (~/devel/game); mode is in_place (runs work in the folder itself, one at a time) or worktree (each task works in its own worktree of the folder's repository, on its own branch, tasks side by side); base, with worktree only, is the branch worktrees are made from (left out: the computer chooses); merge (auto: a chat's agent merges a task's finished branch into the base by itself; ask: it asks its person first) and push (after_merge: it then pushes the base to origin, never forced; never: the person pushes), with worktree only, left out kept from the worktree folder it replaces, else auto and after_merge. The computer's owner must be able to write in the project. The computer's token only.", "", "computers"},
		{"DELETE " + w + "/folders/{project}", s.computer(s.handleRemoveRunnerFolder), "Remove the computer's folder for a project, by key or id. A run to go on in that folder's program session (a continuation after a usage limit or a sign-in) starts afresh instead, on any computer with a folder for the project. The computer's token only.", "", "computers"},
	}
}

// computer wraps a handler of a computer's own route: workspaceMember, for
// the computer's token alone (identifyByToken refuses any other credential
// here), with the computer calling in x.runner. One whose owner is
// suspended or gone is refused (enter).
func (s *Server) computer(h handler) http.HandlerFunc { return s.inWorkspace(true, h) }

// tokensComputer is the computer a computer's token is for, refused when it
// was removed since.
func tokensComputer(ctx context.Context, db store.DB, token *core.APIToken) (*core.Runner, error) {
	var r core.Runner
	there, err := store.Find(ctx, db, &r, store.Eq("id", token.RunnerID), store.Null("removed_at"))
	if err != nil {
		return nil, err
	}
	if !there {
		return nil, computerGone(401, "this computer was removed")
	}
	return &r, nil
}

// revokedComputerToken says whether tok is a computer's token that was
// revoked (a new one was made, or the computer removed); any other token
// not found is refused as an unknown token is.
func (s *Server) revokedComputerToken(ctx context.Context, tok string) (bool, error) {
	var t core.APIToken
	there, err := store.Find(ctx, s.st, &t, store.Eq("token_hash", auth.Hash(tok)), store.NotNull("revoked_at"))
	return there && t.Kind == core.TokenRunner, err
}

// ownerStands turns a computer's failure to enter its workspace into
// computerGone when the reason is its owner's standing there (the
// workspace is gone, or the owner was removed, suspended or disabled), and
// leaves any other as it is.
func (s *Server) ownerStands(ctx context.Context, token *core.APIToken, failed error) error {
	if token == nil || token.Kind != core.TokenRunner {
		return failed
	}
	var ws core.Workspace
	there, err := store.Find(ctx, s.st, &ws, store.Eq("id", token.WorkspaceID), store.Live)
	if err != nil {
		return err
	}
	stands := false
	if there {
		// Read, not locked: this only says why the computer was refused, and
		// a refused call takes none of the workspace's writes.
		if stands, err = memberStands(ctx, s.st.In(ws.ID), token.UserID); err != nil {
			return err
		}
	}
	if !stands {
		return computerGone(403, "the computer's owner may no longer act in this workspace")
	}
	return failed
}

// handleRegisterRunner records what the computer says of itself, and
// answers it as the server holds it.
func (s *Server) handleRegisterRunner(x *c) error {
	var reg registration
	if err := x.body(&reg); err != nil {
		return err
	}
	now := s.now()
	programs, err := reg.check(now)
	if err != nil {
		return err
	}
	var first bool
	err = s.st.Write(x.ctx(), x.ws.ID, func(tx store.Tx) error {
		r, _, err := computerFor(x.ctx(), tx, x.token, reg.MachineID, now)
		if err != nil {
			return err
		}
		if reg.Computer != "" && reg.Computer != r.ID {
			return &engine.Error{Code: engine.CodeConflict, Field: "computer",
				Message: "this token is of another computer than the one given: nothing was changed; make the computer again"}
		}
		first, err = register(x.ctx(), tx, r, reg, programs, now)
		return err
	})
	if err != nil {
		return err
	}
	if first {
		s.audit(x.r, x.ws.ID, x.user, "runner.registered", "runner", x.runner.ID, map[string]string{"machine_id": reg.MachineID})
	}
	view, err := x.runnerView(x.ctx(), x.runner.ID)
	if err != nil {
		// Removed between the registration and this read: said as such
		// (computer_gone), as the next call would.
		if _, gone := tokensComputer(x.ctx(), s.st, x.token); gone != nil {
			return gone
		}
		return err
	}
	// Its workspace too, which a computer's token learns no other way.
	return x.ok(map[string]any{"runner": view, "workspace": map[string]string{"id": x.ws.ID, "slug": x.ws.Slug, "name": x.ws.Name}})
}

// handleRemoveItself removes the computer whose token calls, as its
// owner's removal does (removeRunner). Called again, its token is
// refused as a removed computer's (computer_gone).
func (s *Server) handleRemoveItself(x *c) error {
	var r core.Runner
	now := s.now()
	err := s.st.Write(x.ctx(), x.ws.ID, func(tx store.Tx) error {
		var err error
		if r, _, err = computerFor(x.ctx(), tx, x.token, "", now); err != nil {
			return err
		}
		return removeRunner(x.ctx(), tx, r, now)
	})
	if err != nil {
		return err
	}
	s.accessChanged()
	s.audit(x.r, x.ws.ID, x.user, "runner.removed", "runner", r.ID, map[string]string{"name": r.Name, "by": "itself"})
	return x.ok(map[string]any{"ok": true})
}

// computerFor reads, inside the write tx of a computer's own route, the
// computer token stands for and its owner's membership, both as they are
// now, and refuses a call that may no longer change anything: the token is
// no longer the computer's live token (a new one was made, or it was
// revoked or expired), the computer was removed, its owner no longer stands
// in the workspace, or machineID is given and the computer is bound to
// another machine (a computer not yet bound is bound by its registration).
// Every write of a computer's own route calls it first in its write, so
// that nothing begun before a removal or a new token writes anything.
func computerFor(ctx context.Context, tx store.Tx, token *core.APIToken, machineID string, now time.Time) (core.Runner, core.Member, error) {
	r, err := tokensLiveComputer(ctx, tx, token, now)
	if err != nil {
		return r, core.Member{}, err
	}
	owner, stands, err := standsIn(ctx, tx, r.OwnerID)
	if err != nil || !stands {
		return r, owner, cmp.Or(err, computerGone(403, "the computer's owner may no longer act in this workspace"))
	}
	if machineID != "" && r.MachineID != "" && r.MachineID != machineID {
		return r, owner, &engine.Error{Code: engine.CodeConflict, Field: "machine_id",
			Message: "this computer's token belongs to another machine; make the computer again on this one"}
	}
	return r, owner, nil
}

// computerStands is computerFor's check, read through db and locking
// nothing (no owner's row held against a change of them): for a write
// beside the workspace's feed, which takes none of its locks.
func computerStands(ctx context.Context, db store.DB, token *core.APIToken, now time.Time) error {
	r, err := tokensLiveComputer(ctx, db, token, now)
	if err != nil {
		return err
	}
	if stands, err := memberStands(ctx, db, r.OwnerID); err != nil || !stands {
		return cmp.Or(err, computerGone(403, "the computer's owner may no longer act in this workspace"))
	}
	return nil
}

// tokensLiveComputer is the computer token is the live token of: not
// revoked (replaced, or the computer removed) or expired, of a computer
// not removed.
func tokensLiveComputer(ctx context.Context, db store.DB, token *core.APIToken, now time.Time) (core.Runner, error) {
	var t core.APIToken
	there, err := store.Find(ctx, db, &t, store.Eq("id", token.ID), store.Null("revoked_at"))
	if err != nil {
		return core.Runner{}, err
	}
	if !there || t.Kind != core.TokenRunner || t.RunnerID == "" || (t.ExpiresAt != 0 && t.ExpiresAt < now.UnixMilli()) {
		return core.Runner{}, computerGone(401, "this computer's token was revoked: the computer was given a new one, or removed")
	}
	var r core.Runner
	there, err = store.Find(ctx, db, &r, store.Eq("id", t.RunnerID), store.Null("removed_at"))
	if err != nil {
		return r, err
	}
	if !there {
		return r, computerGone(401, "this computer was removed")
	}
	return r, nil
}

// folderProject is the project ref names, as owner may work in it now: one
// they may not read is not found, as one that is not there is, and one
// they may only read is refused.
func folderProject(ctx context.Context, tx store.Tx, owner core.Member, ref string, now time.Time) (core.Project, error) {
	scope := engine.Effective(owner, engine.Actor{})
	p, err := engine.NewResolver(ctx, tx, owner, now.UnixMilli()).Project(ref)
	var e *engine.Error
	if (errors.As(err, &e) && e.Code == engine.CodeNotFound) || (err == nil && !scope.MayRead(p.ID)) {
		return p, &engine.Error{Code: engine.CodeNotFound, Field: "project", Message: "no project " + ref + " the computer's owner may work in"}
	}
	if err != nil {
		return p, err
	}
	if scope.ReadOnly {
		return p, errForbidden("the computer's owner may only read in this workspace")
	}
	return p, nil
}

// handleSetRunnerFolder adds the computer's folder for a project, or
// replaces the one it had.
func (s *Server) handleSetRunnerFolder(x *c) error {
	var b struct {
		Label string `json:"label"`
		Mode  string `json:"mode"`
		Base  string `json:"base"`
		Merge string `json:"merge"`
		Push  string `json:"push"`
	}
	if err := x.body(&b); err != nil {
		return err
	}
	if err := engine.CheckFolderLabel("label", b.Label); err != nil {
		return err
	}
	if !slices.Contains(core.FolderModes, b.Mode) {
		return &engine.Error{Code: engine.CodeInvalid, Field: "mode", Message: "a folder's mode is in_place or worktree", Allowed: core.FolderModes}
	}
	if b.Base != "" && b.Mode != core.FolderWorktree {
		return &engine.Error{Code: engine.CodeInvalid, Field: "base", Message: "a base is the branch a worktree folder's worktrees are made from: give it with mode worktree"}
	}
	if b.Base != "" {
		if err := engine.CheckBranch("base", b.Base); err != nil {
			return err
		}
	}
	if err := mergeAndPush(b.Mode, &b.Merge, &b.Push); err != nil {
		return err
	}
	now := s.now()
	var p core.Project
	folder := core.RunnerFolder{ID: id.New(), RunnerID: x.runner.ID, Label: b.Label, Mode: b.Mode, Base: b.Base,
		Merge: b.Merge, Push: b.Push, CreatedAt: now.UnixMilli()}
	err := s.st.Write(x.ctx(), x.ws.ID, func(tx store.Tx) error {
		_, owner, err := computerFor(x.ctx(), tx, x.token, "", now)
		if err != nil {
			return err
		}
		if p, err = folderProject(x.ctx(), tx, owner, x.r.PathValue("project"), now); err != nil {
			return err
		}
		folder.ProjectID = p.ID
		var old []core.RunnerFolder
		if err := tx.List(x.ctx(), &old, store.Where(store.Eq("runner_id", x.runner.ID), store.Eq("project_id", p.ID))); err != nil {
			return err
		}
		keepSettings(&folder, old)
		if _, err := tx.Delete(x.ctx(), "runner_folders", store.Eq("runner_id", x.runner.ID), store.Eq("project_id", p.ID)); err != nil {
			return err
		}
		if err := tx.Insert(x.ctx(), folder); err != nil {
			return err
		}
		return engine.FolderReplaced(x.ctx(), tx, x.ws.ID, x.runner.ID, p.ID, now)
	})
	if err != nil {
		return err
	}
	// The label and the project's key stay off the record, which admins
	// kept to other projects read.
	s.audit(x.r, x.ws.ID, x.user, "runner.folder.set", "runner", x.runner.ID, map[string]string{"project_id": p.ID})
	return x.ok(map[string]any{"folder": viewOfFolder(folder, p.Key)})
}

// mergeAndPush checks a folder's merge and push settings as its computer
// tells them: a worktree folder's, each either missing (empty) or one of
// its values; a folder in place has neither.
func mergeAndPush(mode string, merge, push *string) error {
	if mode != core.FolderWorktree {
		if *merge != "" || *push != "" {
			field := "merge"
			if *merge == "" {
				field = "push"
			}
			return &engine.Error{Code: engine.CodeInvalid, Field: field, Message: "merging and pushing are a worktree folder's: give them with mode worktree"}
		}
		return nil
	}
	if *merge != "" && !slices.Contains(core.MergeModes, *merge) {
		return &engine.Error{Code: engine.CodeInvalid, Field: "merge", Message: "a folder's merge is auto (it merges by itself) or ask (it asks first)", Allowed: core.MergeModes}
	}
	if *push != "" && !slices.Contains(core.PushModes, *push) {
		return &engine.Error{Code: engine.CodeInvalid, Field: "push", Message: "a folder's push is after_merge (it pushes after it merges) or never", Allowed: core.PushModes}
	}
	return nil
}

// keepSettings fills a worktree folder's missing merge and push: from the
// worktree folder it replaces, so that a person's ask or never never goes
// back to the defaults by an omission; else, as the folder is made or
// becomes a worktree folder, the defaults (auto, after_merge).
func keepSettings(f *core.RunnerFolder, old []core.RunnerFolder) {
	if f.Mode != core.FolderWorktree {
		return
	}
	for _, o := range old {
		if o.Mode == core.FolderWorktree {
			f.Merge, f.Push = cmp.Or(f.Merge, o.Merge), cmp.Or(f.Push, o.Push)
		}
	}
	f.Merge, f.Push = cmp.Or(f.Merge, core.MergeAuto), cmp.Or(f.Push, core.PushAfterMerge)
}

// handleRemoveRunnerFolder removes the computer's folder for a project,
// found among its own folders by the project's id or key: whatever its
// owner may do in the project now, and whatever became of the project.
// Removing one it does not have is done.
func (s *Server) handleRemoveRunnerFolder(x *c) error {
	ref := x.r.PathValue("project")
	var gone string
	err := s.st.Write(x.ctx(), x.ws.ID, func(tx store.Tx) error {
		r, _, err := computerFor(x.ctx(), tx, x.token, "", s.now())
		if err != nil {
			return err
		}
		var folders []core.RunnerFolder
		if err := tx.List(x.ctx(), &folders, store.Where(store.Eq("runner_id", r.ID))); err != nil {
			return err
		}
		ids := make([]string, len(folders))
		for i, f := range folders {
			ids[i] = f.ProjectID
		}
		var projects []core.Project
		if len(ids) > 0 {
			if err := tx.List(x.ctx(), &projects, store.Where(store.In("id", ids))); err != nil {
				return err
			}
		}
		for _, f := range folders {
			named := f.ProjectID == ref
			for _, p := range projects {
				named = named || (p.ID == f.ProjectID && strings.EqualFold(p.Key, ref))
			}
			if named {
				gone = f.ProjectID
				if _, err := tx.Delete(x.ctx(), "runner_folders", store.Eq("id", f.ID)); err != nil {
					return err
				}
				return engine.FolderRemoved(x.ctx(), tx, x.ws.ID, r.ID, f.ProjectID, s.now())
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if gone != "" {
		s.audit(x.r, x.ws.ID, x.user, "runner.folder.removed", "runner", x.runner.ID, map[string]string{"project_id": gone})
	}
	return x.ok(map[string]any{"ok": true})
}

// registration is what a computer says of itself when its runner starts.
type registration struct {
	MachineID string `json:"machine_id"`
	// Computer, when given, is the computer the caller takes the token to
	// be for (quadit runner join): a token of another is refused before
	// anything is written.
	Computer string `json:"computer"`
	Name     string `json:"name"` // when given, the computer is renamed
	Version  string `json:"version"`
	Programs []struct {
		Program  string `json:"program"`
		Version  string `json:"version"`
		SignedIn bool   `json:"signed_in"`
	} `json:"programs"`
}

// check holds a registration to its forms, and makes the programs it names
// into what the computer keeps, checked at now.
func (reg *registration) check(now time.Time) ([]core.RunnerProgram, error) {
	if err := engine.CheckMachineID("machine_id", reg.MachineID); err != nil {
		return nil, err
	}
	reg.Name = strings.TrimSpace(reg.Name)
	if reg.Name != "" {
		if err := engine.CheckMachineName("name", reg.Name); err != nil {
			return nil, err
		}
	}
	if reg.Version != "" && !engine.PlainText(reg.Version, versionMost) {
		return nil, &engine.Error{Code: engine.CodeInvalid, Field: "version", Message: "version is one line of at most 64 characters"}
	}
	programs := make([]core.RunnerProgram, 0, len(reg.Programs))
	for _, p := range reg.Programs {
		if err := engine.CheckProgram("programs", p.Program); err != nil {
			return nil, err
		}
		if slices.ContainsFunc(programs, func(seen core.RunnerProgram) bool { return seen.Program == p.Program }) {
			return nil, &engine.Error{Code: engine.CodeInvalid, Field: "programs", Message: "program " + p.Program + " is named twice"}
		}
		if p.Version != "" && !engine.PlainText(p.Version, versionMost) {
			return nil, &engine.Error{Code: engine.CodeInvalid, Field: "programs", Message: "a program's version is one line of at most 64 characters"}
		}
		programs = append(programs, core.RunnerProgram{Program: p.Program, Version: p.Version, SignedIn: p.SignedIn, CheckedAt: now.UnixMilli()})
	}
	return programs, nil
}

// versionMost is the longest version a computer may give, of itself or of
// a program.
const versionMost = 64

// register records what computer r says of itself: the machine it is
// (fixed the first time), its name when given, its version, the programs it
// found, and that it was just seen. Each program found gets its account on
// the computer, kept from then on. It reports whether this was the
// computer's first registration. r is the computer as computerFor read it
// in tx, which refused another machine.
func register(ctx context.Context, tx store.Tx, r core.Runner, reg registration, programs []core.RunnerProgram, now time.Time) (first bool, err error) {
	first = r.MachineID == ""
	set := map[string]any{"machine_id": reg.MachineID, "version": reg.Version, "programs": programs, "seen_at": now.UnixMilli()}
	if reg.Name != "" {
		set["name"] = reg.Name
	}
	// The machine it is bound to is the one read in this write (computerFor):
	// set only while it still is.
	if _, err := tx.Update(ctx, "runners", set, store.Eq("id", r.ID), store.Eq("machine_id", r.MachineID)); err != nil {
		if first && errors.Is(err, store.ErrConflict) {
			return false, &engine.Error{Code: engine.CodeConflict, Field: "machine_id",
				Message: "this machine is another computer of this workspace already; remove that one first"}
		}
		return false, err
	}
	var accounts []core.Account
	if err := tx.List(ctx, &accounts, store.Where(store.Eq("runner_id", r.ID))); err != nil {
		return false, err
	}
	for _, p := range programs {
		if slices.ContainsFunc(accounts, func(a core.Account) bool { return a.Program == p.Program }) {
			continue
		}
		account := core.Account{ID: id.New(), Kind: core.AccountCLILogin, Program: p.Program, RunnerID: r.ID, OwnerID: r.OwnerID, Billing: core.BillingUnknown}
		if err := tx.Insert(ctx, account); err != nil {
			return false, err
		}
	}
	return first, nil
}
