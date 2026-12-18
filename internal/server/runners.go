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
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// runnerView is a computer as it is shown, to people and to the computer
// itself: the row, whether it is online, and, for its owner and admins
// (Details), its folders, programs, version and accounts.
type runnerView struct {
	core.Runner
	Online   bool          `json:"online"`
	Details  bool          `json:"details"`
	Folders  []folderView  `json:"folders,omitempty"`
	Accounts []accountView `json:"accounts,omitempty"`
}

// folderView is a folder of a computer, with its project's key, and in a
// worktree folder its live worktrees.
type folderView struct {
	ProjectID  string         `json:"project_id"`
	ProjectKey string         `json:"project_key"`
	Label      string         `json:"label"`
	Mode       string         `json:"mode"`
	Base       string         `json:"base,omitempty"`
	Merge      string         `json:"merge,omitempty"`
	Push       string         `json:"push,omitempty"`
	Worktrees  []worktreeView `json:"worktrees,omitempty"`
}

// viewOfFolder is a folder as the pages show it; a worktree folder told
// before it had merge and push settings shows the defaults.
func viewOfFolder(f core.RunnerFolder, projectKey string) folderView {
	view := folderView{ProjectID: f.ProjectID, ProjectKey: projectKey, Label: f.Label, Mode: f.Mode, Base: f.Base}
	if f.Mode == core.FolderWorktree {
		view.Merge, view.Push = cmp.Or(f.Merge, core.MergeAuto), cmp.Or(f.Push, core.PushAfterMerge)
	}
	return view
}

// worktreeView is a task's worktree as its computer's folder shows it:
// the row, with where it is on the computer (its owner's business, as the
// folder's label is) and the task's key now; to the computer's owner
// alone, the agents' sessions made in it, which the owner may resume
// there by hand.
type worktreeView struct {
	core.Worktree
	Path     string        `json:"path"`
	TaskKey  string        `json:"task_key"`
	Sessions []sessionView `json:"sessions,omitempty"`
}

// sessionView is an agent's program session in a task's worktree: the
// agent, its program, the program's own id of the session, and the
// conversation's generation it is of (a run of that generation and
// program is one of the session).
type sessionView struct {
	AgentID    string `json:"agent_id"`
	Program    string `json:"program"`
	Session    string `json:"session"`
	Generation int    `json:"generation"`
}

// withSessions is what runnerViews is asked to add: the sessions made in
// each worktree, to its computer's owner (GET /runners alone).
type withSessions bool

// accountView is what is shown of an account: its program, and the hold on
// it when there is one.
type accountView struct {
	Program    string `json:"program"`
	HeldUntil  int64  `json:"held_until,omitempty"`
	HeldReason string `json:"held_reason,omitempty"`
}

// runnerViews reads the live computers conds select, in the order they
// were made. It is the one place that says what of a computer a member is
// shown: every member sees its name, its owner, whether it is online or
// when it was last seen, and whether it is paused; its owner and admins
// see too its folders (those of the projects the viewer may read), its
// programs and whether each is signed in, its version and its accounts;
// and, with sessions, its owner the sessions made in its worktrees.
func (who *viewer) runnerViews(ctx context.Context, sessions withSessions, conds ...store.Cond) ([]runnerView, error) {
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
	var trees []core.Worktree
	if err := who.db.List(ctx, &trees, store.Q{Where: []store.Cond{store.In("runner_id", ids), store.Null("removed_at")}, Order: "created_at,id"}); err != nil {
		return nil, err
	}
	// A worktree tells its task's key and branch: only to who may read the
	// task, as it is now (it may have moved since).
	treeTasks, err := store.ListIn[core.Task](ctx, who.db, "id", taskIDsOf(trees))
	if err != nil {
		return nil, err
	}
	taskOf := map[string]core.Task{}
	for _, t := range treeTasks {
		taskOf[t.ID] = t
	}
	// The sessions made in a worktree, for its computer's owner: a
	// conversation of its task last on that computer in worktree mode.
	// Read only of the reader's own computers.
	sessionsOf, err := who.sessionsIn(ctx, sessions, runners, trees)
	if err != nil {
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
	now := who.now()
	admin := who.admin() == nil
	for i, r := range runners {
		out[i] = runnerView{Runner: r, Online: engine.RunnerOnline(r.SeenAt, now.UnixMilli())}
		if out[i].Details = admin || r.OwnerID == who.member.UserID; !out[i].Details {
			out[i].Programs, out[i].Version = nil, ""
			continue
		}
		for _, f := range folders {
			if f.RunnerID != r.ID || !who.canProject(f.ProjectID) {
				continue
			}
			view := viewOfFolder(f, keyOf[f.ProjectID])
			for _, w := range trees {
				if t, there := taskOf[w.TaskID]; there && w.RunnerID == r.ID && w.ProjectID == f.ProjectID && who.canProject(t.ProjectID) {
					tree := worktreeView{Worktree: w, Path: w.Path, TaskKey: t.Key}
					tree.Sessions = sessionsOf[[2]string{w.RunnerID, w.TaskID}]
					view.Worktrees = append(view.Worktrees, tree)
				}
			}
			out[i].Folders = append(out[i].Folders, view)
		}
		for _, a := range accounts {
			if a.RunnerID == r.ID {
				out[i].Accounts = append(out[i].Accounts, accountView{Program: a.Program, HeldUntil: a.HeldUntil, HeldReason: a.HeldReason})
			}
		}
	}
	return out, nil
}

// sessionsIn reads, when asked, the sessions made in the worktrees trees
// of the reader's own computers among runners, by computer and task.
func (who *viewer) sessionsIn(ctx context.Context, asked withSessions, runners []core.Runner, trees []core.Worktree) (map[[2]string][]sessionView, error) {
	out := map[[2]string][]sessionView{}
	if !asked {
		return out, nil
	}
	own := map[string]bool{}
	var ownIDs []string
	for _, r := range runners {
		if r.OwnerID == who.member.UserID {
			own[r.ID] = true
			ownIDs = append(ownIDs, r.ID)
		}
	}
	var taskIDs []string
	for _, w := range trees {
		if own[w.RunnerID] {
			taskIDs = append(taskIDs, w.TaskID)
		}
	}
	if len(taskIDs) == 0 {
		return out, nil
	}
	tasks, err := store.ListIn[core.Task](ctx, who.db, "id", taskIDs)
	if err != nil {
		return nil, err
	}
	taskOn := map[core.ThreadID]string{}
	for _, t := range tasks {
		taskOn[t.ThreadID] = t.ID
	}
	convs, err := store.ListIn[core.AgentSession](ctx, who.db, "thread_id", slices.Collect(maps.Keys(taskOn)), store.In("runner_id", ownIDs),
		store.Eq("folder_mode", core.FolderWorktree), store.Eq("session_state", core.SessionOK))
	if err != nil {
		return nil, err
	}
	slices.SortFunc(convs, func(a, b core.AgentSession) int {
		return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	for _, conv := range convs {
		if conv.NativeSession != "" {
			at := [2]string{conv.RunnerID, taskOn[conv.ThreadID]}
			out[at] = append(out[at], sessionView{AgentID: conv.AgentID, Program: conv.Program, Session: conv.NativeSession, Generation: conv.Generation})
		}
	}
	return out, nil
}

// taskIDsOf is the tasks of worktrees.
func taskIDsOf(trees []core.Worktree) []string {
	ids := make([]string, len(trees))
	for i, w := range trees {
		ids[i] = w.TaskID
	}
	return ids
}

// runnerView reads one live computer as it is shown.
func (who *viewer) runnerView(ctx context.Context, runnerID string) (runnerView, error) {
	views, err := who.runnerViews(ctx, false, store.Eq("id", runnerID))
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

// removeRunner removes computer r: its token stops working, its open runs
// end (one claimed goes back to the queue, unless its program already
// made changes: that one and one running are interrupted),
// and its folders and accounts go. A computer removed already stays as it
// was. The caller tells the hub once tx commits.
func removeRunner(ctx context.Context, tx store.Tx, r core.Runner, now time.Time) error {
	if n, err := tx.Update(ctx, "runners", map[string]any{"removed_at": now.UnixMilli()}, store.Eq("id", r.ID), store.Null("removed_at")); err != nil || n == 0 {
		return err
	}
	if err := engine.EndComputerRuns(ctx, tx, r.WorkspaceID, r.ID, now); err != nil {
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
		{"GET " + w + "/runners", s.workspaceMember(s.handleListRunners), "The workspace's computers that run agents. Each with its owner, whether it is online, when it was last seen, whether it is paused, and how many runs it takes at once; for its owner and admins (details: true), also its folders (project, label, mode, base; under a worktree folder its live worktrees, of tasks the reader may read: task, task_key, path, branch, base, what each holds and why it is kept, and, to the computer's owner alone, sessions: the agents' sessions made in it, [{agent_id, program, session, generation}]), programs, version, accounts and their holds.", "", "computers"},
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

// mayManageRunners refuses what may not make or change a computer: an
// agent, a credential that is narrowed (read-only, kept to some projects,
// an OAuth client's), since a computer serves every project its owner
// works in, and a caller who may only read.
func (x *c) mayManageRunners() error {
	if err := x.asPerson(); err != nil {
		return err
	}
	if !x.hasFullAccess() {
		return errForbidden("a computer is made and changed signed in, or with a token of your own that may do all you may")
	}
	return x.mayWrite()
}

// mayChangeRunner refuses a caller who may not change computer r: one who
// may not manage computers, or is neither its owner nor an admin. ownerOnly
// keeps the change to its owner: a computer's token acts with its owner's
// reach, so nobody else makes one.
func (x *c) mayChangeRunner(r core.Runner, ownerOnly bool) error {
	if err := x.mayManageRunners(); err != nil {
		return err
	}
	switch {
	case r.OwnerID == x.member.UserID:
		return nil
	case ownerOnly:
		return errForbidden("only a computer's owner makes its token: the computer acts with its owner's reach")
	case x.admin() != nil:
		return errForbidden("a computer is changed by its owner or an admin")
	}
	return nil
}

// changingRunner reads, inside the write tx that changes it, the computer
// the path names and the caller's membership as it is now, and refuses
// unless the caller, as they are now, may still change it (mayChangeRunner):
// a demotion, a removal or a change to read-only that came while the
// request was on its way is not missed. A removed computer is returned as
// it is; the handler decides what that means.
func (x *c) changingRunner(tx store.Tx, ownerOnly bool) (core.Runner, error) {
	self, stands, err := standsIn(x.ctx(), tx, x.member.UserID)
	if err != nil || !stands {
		return core.Runner{}, cmp.Or(err, errForbidden("you may no longer act in this workspace"))
	}
	now := *x
	now.member = self
	var r core.Runner
	if err := tx.Get(x.ctx(), &r, store.Eq("id", x.r.PathValue("id"))); err != nil {
		return r, err
	}
	return r, now.mayChangeRunner(r, ownerOnly)
}

// handleListRunners lists the workspace's computers, each as the caller
// may see it (runnerViews).
func (s *Server) handleListRunners(x *c) error {
	if err := x.asPerson(); err != nil {
		return err
	}
	runners, err := x.runnerViews(x.ctx(), true)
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
	if err := x.mayManageRunners(); err != nil {
		return err
	}
	name, err := runnerName(b.Name)
	if err != nil {
		return err
	}
	now := time.Now()
	r := core.Runner{ID: id.New(), WorkspaceID: x.ws.ID, OwnerID: x.member.UserID, Name: name, Parallel: core.RunnerParallelDefault, CreatedAt: now.UnixMilli()}
	var token string
	// Made only while its owner still stands and may still make it, in a
	// write a removal, suspension or change to read-only waits for, or that
	// waits for it.
	err = s.st.Write(x.ctx(), x.ws.ID, func(tx store.Tx) error {
		self, stands, err := standsIn(x.ctx(), tx, x.member.UserID)
		if err != nil || !stands {
			return cmp.Or(err, errForbidden("you may no longer act in this workspace"))
		}
		asNow := *x
		asNow.member = self
		if err := asNow.mayManageRunners(); err != nil {
			return err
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
	var r core.Runner
	err := s.st.Write(x.ctx(), x.ws.ID, func(tx store.Tx) error {
		var err error
		if r, err = x.changingRunner(tx, false); err != nil {
			return err
		}
		if r.RemovedAt != 0 {
			return errNotFound("computer")
		}
		_, err = tx.Update(x.ctx(), "runners", set, store.Eq("id", r.ID))
		return err
	})
	if err != nil {
		return err
	}
	if len(set) > 0 {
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
	var r core.Runner
	var token string
	// Made only by its owner as they are now, while the computer is there.
	err := s.st.Write(x.ctx(), x.ws.ID, func(tx store.Tx) error {
		var err error
		if r, err = x.changingRunner(tx, true); err != nil {
			return err
		}
		if r.RemovedAt != 0 {
			return errNotFound("computer")
		}
		token, err = runnerTokenFor(x.ctx(), tx, r, x.user.ID, time.Now())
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
	var r core.Runner
	err := s.st.Write(x.ctx(), x.ws.ID, func(tx store.Tx) error {
		var err error
		if r, err = x.changingRunner(tx, false); err != nil || r.RemovedAt != 0 {
			return err
		}
		return removeRunner(x.ctx(), tx, r, time.Now())
	})
	if err != nil {
		return err
	}
	if r.RemovedAt != 0 {
		return x.ok(map[string]any{"ok": true})
	}
	s.accessChanged()
	s.audit(x.r, x.ws.ID, x.user, "runner.removed", "runner", r.ID, map[string]string{"name": r.Name})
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
