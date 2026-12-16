package server

// Computers that run agents (runners): what one is as it is shown, who may
// see and change one, and every read and write of runners, their folders
// and their accounts. A person's routes are here; the computer's own, which
// take its token and nothing else, are in runner_api.go.
//
// None of this is an engine change. Runners are a person's machines, not
// the workspace's shared work: they are not in the feed nor in the web
// app's synced rows, each write goes on the audit record as an API token's
// does, and a computer's calls move its seen_at without an event.

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// runnerOnlineWithin is how recently a computer must have called to be
// online. It calls far more often while it runs.
const runnerOnlineWithin = 60 * time.Second

// runnerOnline reports whether a computer last seen at seenAt (ms) is
// online at now. Every read that says so asks this.
func runnerOnline(seenAt int64, now time.Time) bool {
	return seenAt != 0 && now.Sub(time.UnixMilli(seenAt)) < runnerOnlineWithin
}

// runnerView is a computer as it is shown, to people and to the computer
// itself: the row, whether it is online, its folders and its accounts.
type runnerView struct {
	core.Runner
	Online   bool          `json:"online"`
	Folders  []folderView  `json:"folders"`
	Accounts []accountView `json:"accounts"`
}

// folderView is a folder of a computer, with its project's key.
type folderView struct {
	ProjectID  string `json:"project_id"`
	ProjectKey string `json:"project_key"`
	Label      string `json:"label"`
	Mode       string `json:"mode"`
}

// accountView is what is shown of an account: its program, and the hold on
// it when there is one.
type accountView struct {
	Program    string `json:"program"`
	HeldUntil  int64  `json:"held_until,omitempty"`
	HeldReason string `json:"held_reason,omitempty"`
}

// runnerViews reads the live computers conds select, each with its folders
// (those of the projects the viewer may read) and its accounts, in the
// order they were made.
func (who *viewer) runnerViews(ctx context.Context, conds ...store.Cond) ([]runnerView, error) {
	var runners []core.Runner
	if err := who.db.List(ctx, &runners, store.Q{Where: append(conds, store.Null("removed_at")), Order: "created_at,id"}); err != nil {
		return nil, err
	}
	out := make([]runnerView, len(runners))
	if len(runners) == 0 {
		return out, nil
	}
	ids := make([]string, len(runners))
	for i, r := range runners {
		ids[i] = r.ID
	}
	var folders []core.RunnerFolder
	if err := who.db.List(ctx, &folders, store.Q{Where: []store.Cond{store.In("runner_id", ids)}, Order: "created_at,id"}); err != nil {
		return nil, err
	}
	var accounts []core.Account
	if err := who.db.List(ctx, &accounts, store.Q{Where: []store.Cond{store.In("runner_id", ids)}, Order: "program"}); err != nil {
		return nil, err
	}
	// A folder may be of a project since archived or put in the trash: it
	// keeps its key.
	var projects []core.Project
	if err := who.db.List(ctx, &projects, store.Q{}); err != nil {
		return nil, err
	}
	keyOf := map[string]string{}
	for _, p := range projects {
		keyOf[p.ID] = p.Key
	}
	now := time.Now()
	for i, r := range runners {
		out[i] = runnerView{Runner: r, Online: runnerOnline(r.SeenAt, now), Folders: []folderView{}, Accounts: []accountView{}}
		for _, f := range folders {
			if f.RunnerID == r.ID && who.canProject(f.ProjectID) {
				out[i].Folders = append(out[i].Folders, folderView{ProjectID: f.ProjectID, ProjectKey: keyOf[f.ProjectID], Label: f.Label, Mode: f.Mode})
			}
		}
		for _, a := range accounts {
			if a.RunnerID == r.ID {
				out[i].Accounts = append(out[i].Accounts, accountView{Program: a.Program, HeldUntil: a.HeldUntil, HeldReason: a.HeldReason})
			}
		}
	}
	return out, nil
}

// runnerView reads one live computer as it is shown.
func (who *viewer) runnerView(ctx context.Context, runnerID string) (runnerView, error) {
	views, err := who.runnerViews(ctx, store.Eq("id", runnerID))
	if err != nil {
		return runnerView{}, err
	}
	if len(views) == 0 {
		return runnerView{}, errNotFound("computer")
	}
	return views[0], nil
}

// runnerTokenFor stores a new token for computer r, made by madeBy, and
// revokes every one it had: a computer holds one token at a time. The
// token is returned, to be shown once. Its account is the computer's
// owner's, which names who did what on the record; it is good for the
// computer's own routes and nothing else (identifyByToken).
func runnerTokenFor(ctx context.Context, tx store.Tx, r core.Runner, madeBy string, now time.Time) (string, error) {
	if _, err := tx.Update(ctx, "api_tokens", map[string]any{"revoked_at": now.UnixMilli()}, store.Eq("runner_id", r.ID), store.Null("revoked_at")); err != nil {
		return "", err
	}
	token, prefix := auth.NewAPIToken()
	row := core.APIToken{ID: id.New(), UserID: r.OwnerID, Name: r.Name, TokenHash: auth.Hash(token), Prefix: prefix, Kind: core.TokenRunner,
		RunnerID: r.ID, CreatedBy: madeBy, CreatedAt: now.UnixMilli()}
	return token, tx.Insert(ctx, row)
}

// removeRunner removes computer r: its token stops working, and its
// folders and accounts go. A computer removed already stays as it was.
func removeRunner(ctx context.Context, tx store.Tx, r core.Runner, now time.Time) error {
	if n, err := tx.Update(ctx, "runners", map[string]any{"removed_at": now.UnixMilli()}, store.Eq("id", r.ID), store.Null("removed_at")); err != nil || n == 0 {
		return err
	}
	if _, err := tx.Update(ctx, "api_tokens", map[string]any{"revoked_at": now.UnixMilli()}, store.Eq("runner_id", r.ID), store.Null("revoked_at")); err != nil {
		return err
	}
	if _, err := tx.Delete(ctx, "runner_folders", store.Eq("runner_id", r.ID)); err != nil {
		return err
	}
	_, err := tx.Delete(ctx, "accounts", store.Eq("runner_id", r.ID))
	return err
}

// The routes of a person's computers.

func (s *Server) runnerRoutes() []route {
	const w = "/api/v1/w/{ws}"
	return []route{
		{"GET " + w + "/runners", s.workspaceMember(s.handleListRunners), "The computers that run agents: one's own, every one for an admin. Each with its owner, folders (project, label, mode), programs, accounts and their holds, whether it is online, when it was last seen, whether it is paused, and how many runs it takes at once.", "", "computers"},
		{"POST " + w + "/runners", s.workspaceMember(s.handleCreateRunner), "Make a computer of one's own that runs agents: {name}. The computer's token is in the answer once; it is good for the computer's own routes (/runner) and nothing else. A person's credential with all they may do.", "", "computers"},
		{"PATCH " + w + "/runners/{id}", s.workspaceMember(s.handleUpdateRunner), "Rename a computer, pause or resume it, or set how many runs it takes at once (1 to 8): {name, paused, parallel}. Its owner or an admin.", "", "computers"},
		{"POST " + w + "/runners/{id}/token", s.workspaceMember(s.handleMakeRunnerToken), "A new token for a computer, shown once; the one it had stops working. Its owner or an admin, with all they may do.", "", "computers"},
		{"DELETE " + w + "/runners/{id}", s.workspaceMember(s.handleRemoveRunner), "Remove a computer: its token stops working, and its folders and accounts go. Its owner or an admin.", "", "computers"},
	}
}

// asPerson refuses an agent: computers are people's.
func (x *c) asPerson() error {
	if x.member.Kind != core.KindPerson {
		return errForbidden("computers that run agents are people's; an agent has none")
	}
	return nil
}

// mayChangeRunner refuses a caller who is neither the computer's owner nor
// an admin, or who may only read.
func (x *c) mayChangeRunner(r core.Runner) error {
	if r.OwnerID != x.member.UserID {
		if err := x.admin(); err != nil {
			return errForbidden("a computer is changed by its owner or an admin")
		}
	}
	return x.mayWrite()
}

// mayMakeRunnerToken refuses a credential that may not make a computer's
// token: one that is narrowed (read-only, kept to some projects, an OAuth
// client's), since the computer would take runs beyond what it reaches.
func (x *c) mayMakeRunnerToken() error {
	if !x.hasFullAccess() {
		return errForbidden("a computer's token is made signed in, or with a token of your own that may do all you may")
	}
	return nil
}

// liveRunner reads a computer of the workspace that is not removed.
func (x *c) liveRunner() (core.Runner, error) {
	var r core.Runner
	err := x.db.Get(x.ctx(), &r, store.Eq("id", x.r.PathValue("id")), store.Null("removed_at"))
	return r, err
}

// handleListRunners lists the computers the caller may see: their own, and
// every one for an admin.
func (s *Server) handleListRunners(x *c) error {
	if err := x.asPerson(); err != nil {
		return err
	}
	var conds []store.Cond
	if x.admin() != nil {
		conds = append(conds, store.Eq("owner_id", x.member.UserID))
	}
	runners, err := x.runnerViews(x.ctx(), conds...)
	if err != nil {
		return err
	}
	return x.ok(map[string]any{"runners": runners})
}

// runnerName is a computer's name as given, trimmed, or the refusal.
func runnerName(name string) (string, error) {
	name = strings.TrimSpace(name)
	return name, engine.CheckMachineName("name", name)
}

// handleCreateRunner makes a computer owned by the caller, with its token.
func (s *Server) handleCreateRunner(x *c) error {
	var b struct {
		Name string `json:"name"`
	}
	if err := x.body(&b); err != nil {
		return err
	}
	if err := x.asPerson(); err != nil {
		return err
	}
	if err := x.mayWrite(); err != nil {
		return err
	}
	if err := x.mayMakeRunnerToken(); err != nil {
		return err
	}
	name, err := runnerName(b.Name)
	if err != nil {
		return err
	}
	now := time.Now()
	r := core.Runner{ID: id.New(), WorkspaceID: x.ws.ID, OwnerID: x.member.UserID, Name: name, Parallel: core.RunnerParallelDefault, CreatedAt: now.UnixMilli()}
	var token string
	// Made only while its owner still stands, in a write a removal or a
	// suspension waits for, or that waits for it.
	err = s.st.Write(x.ctx(), x.ws.ID, func(tx store.Tx) error {
		if _, stands, err := standsIn(x.ctx(), tx, x.member.UserID); err != nil || !stands {
			return cmp.Or(err, errForbidden("you may no longer act in this workspace"))
		}
		if err := tx.Insert(x.ctx(), r); err != nil {
			return err
		}
		token, err = runnerTokenFor(x.ctx(), tx, r, x.user.ID, now)
		return err
	})
	if err != nil {
		return err
	}
	s.audit(x.r, x.ws.ID, x.user, "runner.created", "runner", r.ID, map[string]string{"name": r.Name})
	view, err := x.runnerView(x.ctx(), r.ID)
	if err != nil {
		return err
	}
	return x.json(201, map[string]any{"runner": view, "token": token, "note": "this is the only time the token is shown"})
}

// handleUpdateRunner renames a computer, pauses or resumes it, or sets how
// many runs it takes at once.
func (s *Server) handleUpdateRunner(x *c) error {
	var b struct {
		Name     *string `json:"name"`
		Paused   *bool   `json:"paused"`
		Parallel *int    `json:"parallel"`
	}
	if err := x.body(&b); err != nil {
		return err
	}
	if err := x.asPerson(); err != nil {
		return err
	}
	r, err := x.liveRunner()
	if err != nil {
		return err
	}
	if err := x.mayChangeRunner(r); err != nil {
		return err
	}
	set := map[string]any{}
	if b.Name != nil {
		name, err := runnerName(*b.Name)
		if err != nil {
			return err
		}
		set["name"] = name
	}
	if b.Paused != nil {
		set["paused"] = *b.Paused
	}
	if b.Parallel != nil {
		if *b.Parallel < 1 || *b.Parallel > core.RunnerParallelMost {
			return &engine.Error{Code: engine.CodeInvalid, Field: "parallel", Message: "a computer takes 1 to 8 runs at once"}
		}
		set["parallel"] = *b.Parallel
	}
	if len(set) > 0 {
		if _, err := x.db.Update(x.ctx(), "runners", set, store.Eq("id", r.ID), store.Null("removed_at")); err != nil {
			return err
		}
		s.audit(x.r, x.ws.ID, x.user, "runner.updated", "runner", r.ID, set)
	}
	view, err := x.runnerView(x.ctx(), r.ID)
	if err != nil {
		return err
	}
	return x.ok(map[string]any{"runner": view})
}

// handleMakeRunnerToken gives a computer a new token; the one it had stops
// working.
func (s *Server) handleMakeRunnerToken(x *c) error {
	if err := x.asPerson(); err != nil {
		return err
	}
	r, err := x.liveRunner()
	if err != nil {
		return err
	}
	if err := x.mayChangeRunner(r); err != nil {
		return err
	}
	if err := x.mayMakeRunnerToken(); err != nil {
		return err
	}
	var token string
	// Made only while both the caller and the computer's owner still stand,
	// and the computer is still there.
	err = s.st.Write(x.ctx(), x.ws.ID, func(tx store.Tx) error {
		if _, stands, err := standsIn(x.ctx(), tx, x.member.UserID); err != nil || !stands {
			return cmp.Or(err, errForbidden("you may no longer act in this workspace"))
		}
		if _, stands, err := standsIn(x.ctx(), tx, r.OwnerID); err != nil || !stands {
			return cmp.Or(err, errForbidden("the computer's owner no longer works in this workspace"))
		}
		var now core.Runner
		if err := tx.Get(x.ctx(), &now, store.Eq("id", r.ID), store.Null("removed_at")); err != nil {
			return err
		}
		token, err = runnerTokenFor(x.ctx(), tx, now, x.user.ID, time.Now())
		return err
	})
	if err != nil {
		return err
	}
	s.accessChanged()
	s.audit(x.r, x.ws.ID, x.user, "runner.token", "runner", r.ID, nil)
	return x.json(201, map[string]any{"token": token, "note": "this is the only time the token is shown"})
}

// handleRemoveRunner removes a computer. Removing one removed already is
// done.
func (s *Server) handleRemoveRunner(x *c) error {
	if err := x.asPerson(); err != nil {
		return err
	}
	var r core.Runner
	if err := x.db.Get(x.ctx(), &r, store.Eq("id", x.r.PathValue("id"))); err != nil {
		return err
	}
	if err := x.mayChangeRunner(r); err != nil {
		return err
	}
	if r.RemovedAt != 0 {
		return x.ok(map[string]any{"ok": true})
	}
	if err := s.st.Write(x.ctx(), x.ws.ID, func(tx store.Tx) error { return removeRunner(x.ctx(), tx, r, time.Now()) }); err != nil {
		return err
	}
	s.accessChanged()
	s.audit(x.r, x.ws.ID, x.user, "runner.removed", "runner", r.ID, map[string]string{"name": r.Name})
	return x.ok(map[string]any{"ok": true})
}

// registration is what a computer says of itself when its runner starts.
type registration struct {
	MachineID string `json:"machine_id"`
	Name      string `json:"name"` // when given, the computer is renamed
	Version   string `json:"version"`
	Programs  []struct {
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
// computer's first registration.
func register(ctx context.Context, tx store.Tx, r core.Runner, reg registration, programs []core.RunnerProgram, now time.Time) (first bool, err error) {
	switch {
	case r.MachineID == "":
		first = true
	case r.MachineID != reg.MachineID:
		return false, &engine.Error{Code: engine.CodeConflict, Field: "machine_id",
			Message: "this computer's token belongs to another machine; make the computer again on this one"}
	}
	set := map[string]any{"machine_id": reg.MachineID, "version": reg.Version, "programs": programs, "seen_at": now.UnixMilli()}
	if reg.Name != "" {
		set["name"] = reg.Name
	}
	if _, err := tx.Update(ctx, "runners", set, store.Eq("id", r.ID)); err != nil {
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
