// Agents bound to their workspace (C19am): how each workspace's grant and
// own settings are viewed by its members, changed by install admins
// (GET/PATCH /admin/agents/workspaces) and workspace admins
// (workspace.agents.set), and helper reads.

package engine

import (
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// WorkspaceAgentsView is a workspace's use of the install's agents as its
// members see it (row kind workspace_agents): its own switch and runs at
// once, the install admin's grant, and the limit in force. Roots go to its
// admins who are persons alone.
type WorkspaceAgentsView struct {
	WorkspaceID string `json:"workspace_id"`
	Enabled     bool   `json:"enabled"`
	Parallel    *int   `json:"parallel"`
	Allowed     bool   `json:"allowed"`
	Ceiling     *int   `json:"ceiling"`
	Limit       int    `json:"limit"`
	// AtLimit is, by program, the one that goes on while it is at its usage
	// limit (core.WorkspaceAgents.AtLimit).
	AtLimit    map[string]string `json:"at_limit"`
	Roots      *[]string         `json:"roots,omitempty"`
	UpdatedSeq int64             `json:"updated_seq"`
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
		AtLimit:     w.AtLimit,
		UpdatedSeq:  w.UpdatedSeq,
	}
	if v.AtLimit == nil {
		v.AtLimit = map[string]string{}
	}
	if admin {
		roots := make([]string, len(w.Roots))
		copy(roots, w.Roots)
		v.Roots = &roots
	}
	return v
}

// InstallParallel is the install's runs-at-once limit in force, the default
// too when the settings row has not been written yet.
func InstallParallel(ctx context.Context, db store.DB) (int, error) {
	var s core.AgentSettings
	if _, err := store.Find(ctx, db, &s, store.Eq("id", 1)); err != nil {
		return 0, err
	}
	return s.AtOnce(), nil
}

// WorkspaceGrantWorkspace identifies a workspace in GET/PATCH /admin/agents/workspaces.
type WorkspaceGrantWorkspace struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// WorkspaceGrant is one workspace's agent grant as the install admin's
// Agents page lists it (GET /api/v1/admin/agents/workspaces).
type WorkspaceGrant struct {
	Workspace           WorkspaceGrantWorkspace `json:"workspace"`
	Allowed             bool                    `json:"allowed"`
	Ceiling             *int                    `json:"ceiling"`
	Roots               []string                `json:"roots"`
	Enabled             bool                    `json:"enabled"`
	Parallel            *int                    `json:"parallel"`
	Runs                int                     `json:"runs"`
	SourcesOutsideRoots int                     `json:"sources_outside_roots"`
}

// WorkspaceGrantChange is what an install admin changes on a workspace's
// grant (PATCH /api/v1/admin/agents/workspaces/{id}).
type WorkspaceGrantChange struct {
	Allowed *bool     `json:"allowed"`
	Ceiling Opt[int]  `json:"ceiling"`
	Roots   *[]string `json:"roots"`
}

// ReadWorkspaceGrants lists every live workspace's agent grant, runs under
// way, and count of live project sources outside its roots.
func (e *Engine) ReadWorkspaceGrants(ctx context.Context) ([]WorkspaceGrant, error) {
	hold, err := heldBy(ctx, e.st.Install())
	if err != nil {
		return nil, err
	}
	var spaces []core.Workspace
	if err := e.st.In("").List(ctx, &spaces, store.Q{Where: []store.Cond{store.Null("deleted_at")}, Order: "name,id"}); err != nil {
		return nil, err
	}
	out := make([]WorkspaceGrant, 0, len(spaces))
	for _, ws := range spaces {
		g, err := e.readWorkspaceGrant(ctx, ws, hold.Binding)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, nil
}

func (e *Engine) readWorkspaceGrant(ctx context.Context, ws core.Workspace, binding int64) (WorkspaceGrant, error) {
	db := e.st.In(ws.ID)
	var wa core.WorkspaceAgents
	if _, err := store.Find(ctx, db, &wa, store.Eq("workspace_id", ws.ID)); err != nil {
		return WorkspaceGrant{}, err
	}
	runs, err := db.Count(ctx, "runs", store.Eq("binding", binding), store.NotNull("claimed_at"), store.Null("reaped_at"))
	if err != nil {
		return WorkspaceGrant{}, err
	}
	var sources []core.ProjectSource
	if err := db.List(ctx, &sources, store.Where(store.Null("retired_at"))); err != nil {
		return WorkspaceGrant{}, err
	}
	outside := 0
	for _, s := range sources {
		out, err := SourceOutsideRoots(ctx, db, s, wa.Roots)
		if err != nil {
			return WorkspaceGrant{}, err
		}
		if out {
			outside++
		}
	}
	roots := make([]string, len(wa.Roots))
	copy(roots, wa.Roots)
	return WorkspaceGrant{
		Workspace:           WorkspaceGrantWorkspace{ID: ws.ID, Slug: ws.Slug, Name: ws.Name},
		Allowed:             wa.Allowed,
		Ceiling:             wa.Ceiling,
		Roots:               roots,
		Enabled:             wa.Enabled,
		Parallel:            wa.Parallel,
		Runs:                runs,
		SourcesOutsideRoots: outside,
	}, nil
}

// cleanRoots validates and cleans a list of workspace source roots: each
// must be absolute, must not overlap dataDir (neither inside it nor holding
// it), and is cleaned and deduplicated. Existence on disk is not required.
func cleanRoots(raw []string, dataDir string) ([]string, error) {
	var dataPaths []string
	if dataDir != "" {
		abs, err := filepath.Abs(dataDir)
		if err != nil {
			return nil, invalid("roots", "cannot resolve Quadit's data folder: %v", err)
		}
		cleaned := filepath.Clean(abs)
		dataPaths = append(dataPaths, cleaned)
		if realD, ok := core.ResolvePath(cleaned); ok && realD != cleaned {
			dataPaths = append(dataPaths, realD)
		}
	}
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		r = strings.TrimSpace(r)
		if !filepath.IsAbs(r) {
			return nil, invalid("roots", "each folder must be a full path: %q", r)
		}
		r = filepath.Clean(r)
		realR, hasRealR := core.ResolvePath(r)
		for _, d := range dataPaths {
			if core.PathsOverlap(r, d) || (hasRealR && core.PathsOverlap(realR, d)) {
				return nil, invalid("roots", "a folder cannot be inside Quadit's data folder or hold it: %s", r)
			}
		}
		dup := false
		for _, existing := range out {
			if core.PathHolds(existing, r) && core.PathHolds(r, existing) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, r)
		}
	}
	return out, nil
}

// NotifyInstallParallel emits workspace_agents.updated in every live
// workspace after the install's parallel limit changes, so open browsers
// update their effective workspace limit without reloading.
func (e *Engine) NotifyInstallParallel(ctx context.Context, by string) (map[string]int64, error) {
	var spaces []core.Workspace
	if err := e.st.In("").List(ctx, &spaces, store.Where(store.Null("deleted_at"))); err != nil {
		return nil, err
	}
	seqs := make(map[string]int64, len(spaces))
	for _, ws := range spaces {
		var seq int64
		if err := e.st.Write(ctx, ws.ID, func(tx store.Tx) error {
			var wa core.WorkspaceAgents
			there, err := store.Find(ctx, tx, &wa, store.Eq("workspace_id", ws.ID))
			if err != nil || !there {
				return err
			}
			parallel, err := InstallParallel(ctx, tx)
			if err != nil {
				return err
			}
			seq = tx.NextSeq()
			if _, err := tx.Update(ctx, "workspace_agents", map[string]any{"updated_seq": seq}, store.Eq("workspace_id", ws.ID)); err != nil {
				return err
			}
			wa.UpdatedSeq = seq
			data, err := json.Marshal(core.EventData{Row: ViewWorkspaceAgents(wa, parallel, false)})
			if err != nil {
				return err
			}
			return tx.Emit(ctx, core.Event{
				WorkspaceID: ws.ID,
				Seq:         seq,
				At:          e.now().UnixMilli(),
				ActorID:     by,
				ChangeID:    id.New(),
				Type:        "workspace_agents.updated",
				EntityType:  "workspace_agents",
				EntityID:    ws.ID,
				ScopeType:   "workspace",
				ScopeID:     ws.ID,
				Data:        data,
			})
		}); err != nil {
			return nil, err
		}
		if seq > 0 {
			seqs[ws.ID] = seq
		}
	}
	return seqs, nil
}

// SetWorkspaceGrant updates a workspace's agent grant as an install admin,
// emits workspace_agents.updated in the workspace feed, and returns the
// updated grant row and event sequence.
func (e *Engine) SetWorkspaceGrant(ctx context.Context, workspaceID, by, dataDir string, ch WorkspaceGrantChange) (WorkspaceGrant, int64, error) {
	if !id.Valid(workspaceID) {
		return WorkspaceGrant{}, 0, notFound("workspace", workspaceID)
	}
	set := map[string]any{}
	if ch.Allowed != nil {
		set["allowed"] = *ch.Allowed
	}
	if ch.Ceiling.Set {
		if ch.Ceiling.Null {
			set["ceiling"] = nil
		} else {
			if ch.Ceiling.V < 1 || ch.Ceiling.V > core.AgentsParallelMost {
				return WorkspaceGrant{}, 0, invalid("ceiling", "ceiling is how many runs at once: 1 to %d", core.AgentsParallelMost)
			}
			set["ceiling"] = ch.Ceiling.V
		}
	}
	if ch.Roots != nil {
		cleaned, err := cleanRoots(*ch.Roots, dataDir)
		if err != nil {
			return WorkspaceGrant{}, 0, err
		}
		if len(cleaned) == 0 {
			set["roots"] = nil
		} else {
			raw, err := json.Marshal(cleaned)
			if err != nil {
				return WorkspaceGrant{}, 0, err
			}
			set["roots"] = json.RawMessage(raw)
		}
	}
	if len(set) == 0 {
		return WorkspaceGrant{}, 0, invalid("", "send allowed, ceiling or roots")
	}
	var ws core.Workspace
	there, err := store.Find(ctx, e.st.In(""), &ws, store.Eq("id", workspaceID), store.Null("deleted_at"))
	if err != nil {
		return WorkspaceGrant{}, 0, err
	}
	if !there {
		return WorkspaceGrant{}, 0, notFound("workspace", workspaceID)
	}
	var seq int64
	err = e.st.Write(ctx, workspaceID, func(tx store.Tx) error {
		seq = tx.NextSeq()
		set["updated_seq"] = seq
		if _, err := tx.Update(ctx, "workspace_agents", set, store.Eq("workspace_id", workspaceID)); err != nil {
			return err
		}
		var wa core.WorkspaceAgents
		if err := tx.Get(ctx, &wa, store.Eq("workspace_id", workspaceID)); err != nil {
			return err
		}
		parallel, err := InstallParallel(ctx, tx)
		if err != nil {
			return err
		}
		row := ViewWorkspaceAgents(wa, parallel, false)
		data, err := json.Marshal(core.EventData{Row: row})
		if err != nil {
			return err
		}
		return tx.Emit(ctx, core.Event{
			WorkspaceID: workspaceID,
			Seq:         seq,
			At:          e.now().UnixMilli(),
			ActorID:     by,
			ChangeID:    id.New(),
			Type:        "workspace_agents.updated",
			EntityType:  "workspace_agents",
			EntityID:    workspaceID,
			ScopeType:   "workspace",
			ScopeID:     workspaceID,
			Data:        data,
		})
	})
	if err != nil {
		return WorkspaceGrant{}, 0, err
	}
	hold, err := heldBy(ctx, e.st.Install())
	if err != nil {
		return WorkspaceGrant{}, 0, err
	}
	grant, err := e.readWorkspaceGrant(ctx, ws, hold.Binding)
	return grant, seq, err
}

type workspaceAgentsSetArgs struct {
	Enabled  *bool    `json:"enabled"`
	Parallel Opt[int] `json:"parallel"`
	// AtLimit says, for each program it names, which one goes on with the
	// work while that is at its usage limit, "" for none: the work waits. A
	// program left out stays as it is.
	AtLimit map[string]string `json:"at_limit"`
}

// workspaceAgentsSet is workspace.agents.set: a workspace admin who is a
// person turns agents on or off for this workspace, sets its own
// runs-at-once limit (at most its ceiling, or the install's limit when the
// ceiling is null) and which program goes on for one at its usage limit.
func workspaceAgentsSet(c *cx, a workspaceAgentsSetArgs) error {
	if !c.system && (c.run != nil || c.actor.Kind != core.KindPerson || !c.actor.Role.AtLeast(core.RoleAdmin)) {
		return forbidden("changing a workspace's agents is for a person who is an admin of the workspace")
	}
	if !c.system && (c.scope.Projects != nil || (c.actor.Scope != nil && c.actor.Scope.Projects != nil)) {
		return forbidden("changing a workspace's agents needs full workspace access")
	}
	if a.Enabled == nil && !a.Parallel.Set && len(a.AtLimit) == 0 {
		return invalid("", "send enabled, parallel or at_limit")
	}
	var wa core.WorkspaceAgents
	if err := c.tx.Get(c.ctx, &wa, store.Eq("workspace_id", c.ws)); err != nil {
		return err
	}
	installParallel, err := InstallParallel(c.ctx, c.tx)
	if err != nil {
		return err
	}
	set := map[string]any{}
	if a.Enabled != nil {
		set["enabled"] = *a.Enabled
	}
	if a.Parallel.Set {
		if a.Parallel.Null {
			set["parallel"] = nil
		} else {
			maxAllowed := installParallel
			if wa.Ceiling != nil {
				maxAllowed = *wa.Ceiling
			}
			if a.Parallel.V < 1 || a.Parallel.V > maxAllowed {
				return invalid("parallel", "parallel must be between 1 and %d", maxAllowed)
			}
			set["parallel"] = a.Parallel.V
		}
	}
	if len(a.AtLimit) > 0 {
		next := maps.Clone(wa.AtLimit)
		if next == nil {
			next = map[string]string{}
		}
		for program, to := range a.AtLimit {
			if err := checkProgram(program); err != nil {
				return err
			}
			delete(next, program)
			if to == "" {
				continue
			}
			if err := checkProgram(to); err != nil {
				return err
			}
			if to == program {
				return invalid("at_limit", "%s cannot go on for itself: name another program, or none for the work to wait", program)
			}
			next[program] = to
		}
		raw, err := json.Marshal(next)
		if err != nil {
			return err
		}
		set["at_limit"] = json.RawMessage(raw)
	}
	seq := c.tx.NextSeq()
	set["updated_seq"] = seq
	if _, err := c.tx.Update(c.ctx, "workspace_agents", set, store.Eq("workspace_id", c.ws)); err != nil {
		return err
	}
	if err := c.tx.Get(c.ctx, &wa, store.Eq("workspace_id", c.ws)); err != nil {
		return err
	}
	c.ref = c.ws
	return c.emit(event{
		seq:      seq,
		typ:      "workspace_agents.updated",
		entity:   "workspace_agents",
		entityID: c.ws,
		place:    inWorkspace(c.ws),
		data:     core.EventData{Row: ViewWorkspaceAgents(wa, installParallel, false)},
	})
}
