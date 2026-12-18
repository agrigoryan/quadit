// Agents bound to their workspace (C19am): how each workspace's grant and
// own settings are viewed by its members, and helper reads.

package engine

import (
	"context"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// WorkspaceAgentsView is a workspace's use of the install's agents as its
// members see it (row kind workspace_agents): its own switch and runs at
// once, the install admin's grant, and the limit in force. Roots go to its
// admins who are persons alone.
type WorkspaceAgentsView struct {
	WorkspaceID string    `json:"workspace_id"`
	Enabled     bool      `json:"enabled"`
	Parallel    *int      `json:"parallel"`
	Allowed     bool      `json:"allowed"`
	Ceiling     *int      `json:"ceiling"`
	Limit       int       `json:"limit"`
	Roots       *[]string `json:"roots,omitempty"`
	UpdatedSeq  int64     `json:"updated_seq"`
}

// ViewWorkspaceAgents is w as a member sees it under an install whose limit
// is installParallel: Limit is the least of Parallel, Ceiling and
// installParallel. admin adds Roots (empty slice when none).
func ViewWorkspaceAgents(w core.WorkspaceAgents, installParallel int, admin bool) WorkspaceAgentsView {
	if installParallel < 1 {
		installParallel = core.AgentsParallelDefault
	}
	v := WorkspaceAgentsView{
		WorkspaceID: w.WorkspaceID,
		Enabled:     w.Enabled,
		Parallel:    w.Parallel,
		Allowed:     w.Allowed,
		Ceiling:     w.Ceiling,
		Limit:       w.Limit(installParallel),
		UpdatedSeq:  w.UpdatedSeq,
	}
	if admin {
		roots := make([]string, len(w.Roots))
		copy(roots, w.Roots)
		v.Roots = &roots
	}
	return v
}

// InstallParallel is the install's runs-at-once limit, or the default when
// the settings row has not been written yet.
func InstallParallel(ctx context.Context, db store.DB) (int, error) {
	var s core.AgentSettings
	there, err := store.Find(ctx, db, &s, store.Eq("id", 1))
	if err != nil {
		return 0, err
	}
	if !there || s.Parallel < 1 {
		return core.AgentsParallelDefault, nil
	}
	return s.Parallel, nil
}
