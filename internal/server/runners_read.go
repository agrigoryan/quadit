package server

// What of a computer that runs agents is shown, and to whom: the one
// place that says it (runnerViews), for a person's routes (runners.go)
// and the computer's own (runner_api.go).

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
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
