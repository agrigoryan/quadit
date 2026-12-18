package server

// The agents' rows as each reader sees them (design note v3.2, 3.9):
// worktrees, operations and project sources, in the starting copy and
// /list, through one projection each.

import (
	"context"
	"path/filepath"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
)

// agentsDir is the agents' folder on this machine while this server holds
// them; "" otherwise, when a tree's folder is another machine's.
func (s *Server) agentsDir() string {
	if s.cfg.DataDir == "" || !s.agentsHost().Holding() {
		return ""
	}
	return filepath.Join(s.cfg.DataDir, "agents")
}

// projectAdmin says the viewer is a person, an admin, who reads the
// project, through no run's credential: whom a tree's path and a source's
// canonical place are shown to (engine's projectAdmin, 3.8; A4).
func (who *viewer) projectAdmin(projectID string) bool {
	return who.workspaceAdmin() && who.canProject(projectID)
}

// workspaceAdmin says the viewer is a person who is an admin of this
// workspace, through no run's credential.
func (who *viewer) workspaceAdmin() bool {
	return who.member.Kind == core.KindPerson && who.admin() == nil && who.runThread == ""
}

// canSeeRoots says the viewer may read the workspace's allowed source
// folders (roots): a full-access, non-read-only person admin of the
// workspace, never a scoped/read-only token or webhook delivery.
func (who *viewer) canSeeRoots() bool {
	return who.workspaceAdmin() && !who.limited() && !who.readOnly && !who.noRoots
}

// visibleOperations is the rule of operations: seen by whoever may read
// its task as it is now; one of a task gone, by nobody.
func visibleOperations(ctx context.Context, who *viewer, ops []core.Operation) []core.Operation {
	ids := make([]string, 0, len(ops))
	for _, op := range ops {
		if op.TaskID != "" {
			ids = append(ids, op.TaskID)
		}
	}
	mayRead := who.readableTasks(ctx, ids)
	return keep(ops, func(op core.Operation) bool { return op.TaskID != "" && mayRead(op.TaskID) })
}

// viewTrees is each tree without its binding, which reads as foreign, and
// with its folder's path for its project's admins while it lives here.
func viewTrees(ctx context.Context, who *viewer, trees []core.Worktree) ([]engine.TreeView, error) {
	binding, err := engine.HeldBinding(ctx, who.db)
	if err != nil {
		return nil, err
	}
	dir := ""
	if who.agentsDir != nil {
		dir = who.agentsDir()
	}
	out := make([]engine.TreeView, len(trees))
	for i, t := range trees {
		out[i] = engine.ViewTree(t, binding)
		if dir != "" && !out[i].Foreign && t.Live() && who.projectAdmin(t.ProjectID) {
			out[i].Path = filepath.Join(dir, "work", t.ID)
		}
	}
	return out, nil
}

// viewOperations is each operation as its task's readers see it, with its
// origin for whoever reaches the chat that asked it (ThreadReach);
// diagnostics are never in a list (GET /operations/{id} has them).
func viewOperations(ctx context.Context, who *viewer, ops []core.Operation) ([]engine.OperationView, error) {
	facts, err := engine.OpFactsOf(ctx, who.db, ops)
	if err != nil {
		return nil, err
	}
	var threads []core.ThreadID
	for _, f := range facts {
		if f.Merge != nil && f.Merge.ChatThreadID != "" {
			threads = append(threads, f.Merge.ChatThreadID)
		}
	}
	reaches := who.readableThreads(ctx, threads)
	out := make([]engine.OperationView, len(facts))
	for i, f := range facts {
		sight := engine.OperationSight{Origin: f.Merge != nil && f.Merge.ChatThreadID != "" && reaches(f.Merge.ChatThreadID)}
		out[i] = engine.ViewOperation(f, sight)
	}
	return out, nil
}

// viewSources is each source as its project's readers see it, the
// canonical place and base ref for its admins.
func viewSources(ctx context.Context, who *viewer, sources []core.ProjectSource) ([]engine.SourceView, error) {
	binding, err := engine.HeldBinding(ctx, who.db)
	if err != nil {
		return nil, err
	}
	out := make([]engine.SourceView, len(sources))
	for i, s := range sources {
		if out[i], err = engine.SourceFor(ctx, who.db, s, binding, who.projectAdmin(s.ProjectID), who.installAdmin, who.canProject); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// viewWorkspaceAgents is a workspace's use of the install's agents as the
// viewer sees it: its roots to its admins who are persons alone.
func viewWorkspaceAgents(ctx context.Context, who *viewer, rows []core.WorkspaceAgents) ([]engine.WorkspaceAgentsView, error) {
	parallel, err := engine.InstallParallel(ctx, who.db)
	if err != nil {
		return nil, err
	}
	admin := who.canSeeRoots()
	out := make([]engine.WorkspaceAgentsView, len(rows))
	for i, w := range rows {
		out[i] = engine.ViewWorkspaceAgents(w, parallel, admin)
	}
	return out, nil
}
