package server

// A computer's own routes (/runner), which it calls with its token: it
// registers itself, and adds and removes its folders. Its token is good
// here and nowhere else, and these routes take nothing else: identifyByToken
// decides both, as it resolves every token (TestARunnerTokenOpensOnlyTheRunnerRoutes).

import (
	"context"
	"net/http"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

func (s *Server) runnerAPIRoutes() []route {
	const w = "/api/v1/w/{ws}/runner"
	return []route{
		{"PUT " + w, s.computer(s.handleRegisterRunner), "The computer registers itself when its runner starts: {machine_id, name, version, programs: [{program, version, signed_in}]}. Its machine is fixed the first time; a name renames it. Each program found gets its account. Answers the computer as the server holds it, its folders among it. The computer's token only.", "", "computers"},
		{"PUT " + w + "/folders/{project}", s.computer(s.handleSetRunnerFolder), "Add or replace the computer's folder for a project, by key or id: {label, mode}. The label is what people see (~/devel/game); mode is in_place. The computer's owner must be able to write in the project. The computer's token only.", "", "computers"},
		{"DELETE " + w + "/folders/{project}", s.computer(s.handleRemoveRunnerFolder), "Remove the computer's folder for a project, by key or id. The computer's token only.", "", "computers"},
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
		return nil, errUnauthorized("this computer was removed")
	}
	return &r, nil
}

// handleRegisterRunner records what the computer says of itself, and
// answers it as the server holds it.
func (s *Server) handleRegisterRunner(x *c) error {
	var reg registration
	if err := x.body(&reg); err != nil {
		return err
	}
	now := time.Now()
	programs, err := reg.check(now)
	if err != nil {
		return err
	}
	var first bool
	err = s.st.Write(x.ctx(), x.ws.ID, func(tx store.Tx) error {
		first, err = register(x.ctx(), tx, *x.runner, reg, programs, now)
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
		return err
	}
	return x.ok(map[string]any{"runner": view})
}

// folderProject is the project the path names, which the computer's owner
// must be able to write in now.
func (x *c) folderProject() (core.Project, error) {
	p, err := x.resolver(x.ctx()).Project(x.r.PathValue("project"))
	if err != nil {
		return p, err
	}
	if !x.canProject(p.ID) {
		return p, errForbidden("the computer's owner may not work in project %s", p.Key)
	}
	return p, x.mayWrite()
}

// handleSetRunnerFolder adds the computer's folder for a project, or
// replaces the one it had.
func (s *Server) handleSetRunnerFolder(x *c) error {
	var b struct {
		Label string `json:"label"`
		Mode  string `json:"mode"`
	}
	if err := x.body(&b); err != nil {
		return err
	}
	if err := engine.CheckFolderLabel("label", b.Label); err != nil {
		return err
	}
	if b.Mode != core.FolderInPlace {
		return &engine.Error{Code: engine.CodeInvalid, Field: "mode", Message: "a folder's mode is in_place", Allowed: []string{core.FolderInPlace}}
	}
	p, err := x.folderProject()
	if err != nil {
		return err
	}
	folder := core.RunnerFolder{ID: id.New(), RunnerID: x.runner.ID, ProjectID: p.ID, Label: b.Label, Mode: b.Mode, CreatedAt: time.Now().UnixMilli()}
	err = s.st.Write(x.ctx(), x.ws.ID, func(tx store.Tx) error {
		if _, err := tx.Delete(x.ctx(), "runner_folders", store.Eq("runner_id", x.runner.ID), store.Eq("project_id", p.ID)); err != nil {
			return err
		}
		return tx.Insert(x.ctx(), folder)
	})
	if err != nil {
		return err
	}
	s.audit(x.r, x.ws.ID, x.user, "runner.folder.set", "runner", x.runner.ID, map[string]string{"project": p.Key, "label": b.Label})
	return x.ok(map[string]any{"folder": folderView{ProjectID: p.ID, ProjectKey: p.Key, Label: folder.Label, Mode: folder.Mode}})
}

// handleRemoveRunnerFolder removes the computer's folder for a project.
// Removing one it does not have is done.
func (s *Server) handleRemoveRunnerFolder(x *c) error {
	p, err := x.resolver(x.ctx()).Project(x.r.PathValue("project"))
	if err != nil {
		return err
	}
	n, err := x.db.Delete(x.ctx(), "runner_folders", store.Eq("runner_id", x.runner.ID), store.Eq("project_id", p.ID))
	if err != nil {
		return err
	}
	if n > 0 {
		s.audit(x.r, x.ws.ID, x.user, "runner.folder.removed", "runner", x.runner.ID, map[string]string{"project": p.Key})
	}
	return x.ok(map[string]any{"ok": true})
}
