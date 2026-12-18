// workspace.update and workspace.delete.

package engine

import (
	"encoding/json"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("workspace.update", core.RoleAdmin, workspaceUpdate)
	register("workspace.delete", core.RoleOwner, workspaceDelete)
	register("workspace.agents.set", core.RoleAdmin, workspaceAgentsSet)
}

type workspaceUpdateArgs struct {
	Name     Opt[string]          `json:"name"`
	Icon     Opt[string]          `json:"icon"`
	Settings Opt[json.RawMessage] `json:"settings"`
}

// workspaceUpdate changes the workspace's name, icon and settings.
func workspaceUpdate(c *cx, a workspaceUpdateArgs) error {
	var w core.Workspace
	if err := c.tx.Get(c.ctx, &w, store.Eq("id", c.ws)); err != nil {
		return err
	}
	p := newPatch()
	if err := p.name("name", a.Name, &w.Name); err != nil {
		return err
	}
	p.setText("icon", a.Icon, &w.Icon)
	if a.Settings.Set {
		if !json.Valid(a.Settings.V) {
			return invalid("settings", "settings must be a JSON object")
		}
		p.put("settings", string(w.Settings), string(a.Settings.V))
	}
	if p.empty() {
		return nil
	}
	seq := c.tx.NextSeq()
	if _, err := c.tx.Update(c.ctx, "workspaces", p.set, store.Eq("id", c.ws)); err != nil {
		return err
	}
	return c.emit(event{seq: seq, typ: "workspace.updated", entity: "workspace", entityID: c.ws, place: inWorkspace(c.ws), data: core.EventData{ID: c.ws, Changes: p.changes}})
}

type workspaceDeleteArgs struct {
	// Confirm must be the workspace's slug, so nothing deletes one by accident.
	Confirm string `json:"confirm" quadit:"required,handler"`
}

// workspaceDelete puts the whole workspace in the trash. Nobody can enter
// it from then on; the people who run the install can bring it back for 30
// days, after which it and its files are removed for good.
func workspaceDelete(c *cx, a workspaceDeleteArgs) error {
	var w core.Workspace
	if err := c.tx.Get(c.ctx, &w, store.Eq("id", c.ws)); err != nil {
		return err
	}
	if a.Confirm != w.Slug {
		return invalid("confirm", "to delete this workspace, send its slug as confirm: %q", w.Slug)
	}
	if c.actor.Kind != core.KindPerson {
		return forbidden("only a person who owns the workspace can delete it")
	}
	if err := c.workspaceLetGo(); err != nil {
		return err
	}
	seq := c.tx.NextSeq()
	if _, err := c.tx.Update(c.ctx, "workspaces", map[string]any{"deleted_at": c.at}, store.Eq("id", c.ws)); err != nil {
		return err
	}
	c.ref = w.ID
	return c.emit(event{seq: seq, typ: "workspace.deleted", entity: "workspace", entityID: w.ID, place: inWorkspace(w.ID), data: core.EventData{ID: w.ID, Gone: true, Slug: w.Slug}})
}

// workspaceLetGo readies the workspace's trash (3.5): refused in_use while
// the agents hold anything of it (an unreaped claim of any binding, which
// the holder's Settle reaps after a rebind's quiet and whose write a
// trashed workspace would refuse (S11); a running or unresolved
// operation of the hold's binding) or a quarantine keeps one of
// its sources or trees; else its requested runs end not_started and its
// queued operations are canceled, workspace_deleted. Its sources keep
// their paths: nothing on the host is asked.
func (c *cx) workspaceLetGo() error {
	binding, err := HeldBinding(c.ctx, c.tx)
	if err != nil {
		return err
	}
	var use store.InUse
	if use.Runs, err = c.tx.Count(c.ctx, "runs", store.NotNull("claimed_at"), store.Null("reaped_at")); err != nil {
		return err
	}
	if use.Operations, err = c.tx.Count(c.ctx, "operations", store.Eq("binding", binding),
		store.In("state", []string{core.OpRunning, core.OpUnresolved})); err != nil {
		return err
	}
	var sources []core.ProjectSource
	if err := c.tx.List(c.ctx, &sources, store.Q{}); err != nil {
		return err
	}
	var trees []core.Worktree
	if err := c.tx.List(c.ctx, &trees, store.Q{Where: []store.Cond{store.Eq("end_state", "")}}); err != nil {
		return err
	}
	ids := func(n int, id func(int) string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = id(i)
		}
		return out
	}
	held, err := c.tx.Install().OpenQuarantines(c.ctx, binding, ids(len(sources), func(i int) string { return sources[i].ID }),
		ids(len(trees), func(i int) string { return trees[i].ID }))
	if err != nil {
		return err
	}
	if use.Quarantined = len(held); use.Busy() {
		return &Error{Code: CodeInUse, Counts: use,
			Message: "the agents are at work in this workspace: stop its runs and let its operations end first"}
	}
	var runs []core.Run
	if err := c.tx.List(c.ctx, &runs, store.Q{Where: []store.Cond{store.Eq("state", core.RunRequested)}}); err != nil {
		return err
	}
	for i := range runs {
		if _, err := c.end(&runs[i], []string{core.RunRequested}, ending{state: core.RunNotStarted, reason: core.RunWorkspaceDeleted, last: true}); err != nil {
			return err
		}
	}
	var ops []core.Operation
	if err := c.tx.List(c.ctx, &ops, store.Q{Where: []store.Cond{store.Eq("state", core.OpQueued)}}); err != nil {
		return err
	}
	for i := range ops {
		if err := c.setOp(&ops[i], map[string]any{"state": core.OpCanceled, "outcome": "workspace_deleted", "ended_at": c.at},
			store.Eq("state", core.OpQueued)); err != nil {
			return err
		}
	}
	return nil
}
