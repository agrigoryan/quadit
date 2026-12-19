// template.create, template.update and template.delete.

package engine

import (
	"encoding/json"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/plainjson"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("template.create", core.RoleMember, templateCreate)
	register("template.update", core.RoleMember, templateUpdate)
	register("template.delete", core.RoleMember, templateDelete)
}

// Preset is what a template fills in on a new task.
type Preset struct {
	Status   string   `json:"status,omitempty"`
	Priority int      `json:"priority,omitempty"`
	Labels   []string `json:"labels,omitempty"`
	Assignee string   `json:"assignee,omitempty"`
	Estimate *int     `json:"estimate,omitempty"` // 0 is an estimate, nil none
	// Decision, when set, is opened on the new task: a review template
	// starts with its question and options.
	Decision *decisionOpenArgs `json:"decision,omitempty"`
}

// files are the ids of the files the preset's decision shows on its
// options, as a set.
func (ps Preset) files() map[string]bool {
	out := map[string]bool{}
	if ps.Decision != nil {
		for _, o := range ps.Decision.Options {
			for _, a := range o.Attachments {
				out[a.File] = true
			}
		}
	}
	return out
}

// checkPresetFiles holds the files a preset adds, beyond those it had, to
// what the actor may attach: whoever uses the template attaches them as
// they are, so a template is no way to pass on a file one may not. Each
// it adds is kept by its id, however it was named.
func (c *cx) checkPresetFiles(ps *Preset, had Preset) error {
	old := had.files()
	if ps.Decision == nil {
		return nil
	}
	for _, o := range ps.Decision.Options {
		for i, a := range o.Attachments {
			if old[a.File] {
				continue
			}
			f, err := c.attachable(a.File)
			if err != nil {
				return err
			}
			o.Attachments[i].File = f.ID
		}
	}
	return nil
}

type templateCreateArgs struct {
	ID          string  `json:"id"`
	Project     string  `json:"project"`
	Name        string  `json:"name" quadit:"required,handler"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Preset      *Preset `json:"preset"`
}

// templateCreate keeps a template for new tasks.
func templateCreate(c *cx, a templateCreateArgs) error {
	tid, err := c.claimID("id", "template", a.ID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(a.Name) == "" {
		return invalid("name", "a template needs a name")
	}
	tp := core.Template{ID: tid, WorkspaceID: c.ws, Name: strings.TrimSpace(a.Name), Title: a.Title, Description: a.Description, CreatedAt: c.at}
	if a.Preset != nil {
		if err := c.checkPresetFiles(a.Preset, Preset{}); err != nil {
			return err
		}
		tp.Preset = plainjson.Marshal(a.Preset)
	}
	if a.Project != "" {
		project, err := c.project(a.Project)
		if err != nil {
			return err
		}
		tp.ProjectID = project.ID
	}
	seq := c.tx.NextSeq()
	tp.UpdatedSeq = seq
	if err := c.tx.Insert(c.ctx, tp); err != nil {
		return alreadyInUse(err, "id", tid)
	}
	return c.created(seq, "template", tp.ID, c.inProjectOrWorkspace(tp.ProjectID), tp)
}

type templateUpdateArgs struct {
	ID          string      `json:"id" quadit:"required"`
	Name        Opt[string] `json:"name"`
	Title       Opt[string] `json:"title"`
	Description Opt[string] `json:"description"`
	Preset      Opt[Preset] `json:"preset"`
}

// templateUpdate changes what is given of a template; a preset sent as
// null clears it.
func templateUpdate(c *cx, a templateUpdateArgs) error {
	tp, err := loadLive[core.Template](c, "template", "id", a.ID)
	if err != nil {
		return err
	}
	p := newPatch()
	if err := p.name("name", a.Name, &tp.Name); err != nil {
		return err
	}
	p.setText("title", a.Title, &tp.Title)
	p.setText("description", a.Description, &tp.Description)
	if a.Preset.Set {
		var raw []byte
		if !a.Preset.Null {
			var had Preset
			if len(tp.Preset) > 0 {
				if err := json.Unmarshal(tp.Preset, &had); err != nil {
					return err
				}
			}
			if err := c.checkPresetFiles(&a.Preset.V, had); err != nil {
				return err
			}
			raw = plainjson.Marshal(a.Preset.V)
		}
		if string(raw) != string(tp.Preset) {
			p.set["preset"] = json.RawMessage(raw)
			p.changes["preset"] = core.FieldChange{From: tp.Preset, To: json.RawMessage(raw)}
		}
	}
	return c.save(p, target{table: "templates", entity: "template", id: tp.ID, place: c.inProjectOrWorkspace(tp.ProjectID)})
}

func templateDelete(c *cx, a idArgs) error {
	tp, err := loadLive[core.Template](c, "template", "id", a.ID)
	if err != nil {
		return err
	}
	return c.trash(target{table: "templates", entity: "template", id: tp.ID, place: c.inProjectOrWorkspace(tp.ProjectID)})
}

// loadTemplate loads a template usable in the project by id or name.
func (c *cx) loadTemplate(project core.Project, ref string) (core.Template, error) {
	var all []core.Template
	if err := c.tx.List(c.ctx, &all, store.Q{Where: []store.Cond{store.Live}, Order: "name"}); err != nil {
		return core.Template{}, err
	}
	var names []string
	for _, t := range all {
		if t.ProjectID != "" && t.ProjectID != project.ID {
			continue
		}
		if t.ID == ref || strings.EqualFold(t.Name, ref) {
			return t, nil
		}
		names = append(names, t.Name)
	}
	return core.Template{}, &Error{Code: CodeInvalid, Field: "template", Message: "no template " + ref + " in project " + project.Key,
		Allowed: names, Nearest: nearest(ref, names)}
}

// applyTemplate fills what the caller left empty on a new task from a
// template, and returns the template's preset for what is filled in later:
// the estimate and the decision the template opens.
func (c *cx) applyTemplate(project core.Project, a *taskCreateArgs) (Preset, error) {
	tp, err := c.loadTemplate(project, a.Template)
	if err != nil {
		return Preset{}, err
	}
	if a.Title == "" {
		a.Title = tp.Title
	} else if tp.Title != "" && !strings.HasPrefix(a.Title, tp.Title) && strings.HasSuffix(tp.Title, " ") {
		a.Title = tp.Title + a.Title // a title ending in a space is a prefix
	}
	if a.Description == "" {
		a.Description = tp.Description
	}
	var ps Preset
	if len(tp.Preset) > 0 {
		if err := json.Unmarshal(tp.Preset, &ps); err != nil {
			return ps, err
		}
	}
	if a.Status == "" {
		a.Status = ps.Status
	}
	if a.Priority == 0 {
		a.Priority = ps.Priority
	}
	if len(a.Labels) == 0 {
		a.Labels = ps.Labels
	}
	if a.Assignee == "" {
		a.Assignee = ps.Assignee
	}
	return ps, nil
}
