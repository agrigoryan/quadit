// The task commands: new, update, status, assign, take and the like.

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// newTask makes a task in a project; the words after the project are its
// title. It comes with the files given as file=PATH, uploaded first, and the
// web addresses given as link=URL.
func (r *runner) newTask(in input) error {
	a, err := argsFrom(in.f, "file", "link")
	if err != nil {
		return err
	}
	a["project"], a["title"] = in.pos[0], strings.Join(in.pos[1:], " ")
	if links := in.f["link"]; len(links) > 0 {
		list := make([]map[string]any, len(links))
		for i, u := range links {
			list[i] = map[string]any{"url": u}
		}
		a["links"] = list
	}
	if err := r.attachUploads(a, in.f["file"]); err != nil {
		return err
	}
	return r.change("task.create", a, in.approval)
}

// update changes a task's fields.
func (r *runner) update(in input) error {
	return r.changeTask("task.update", in)
}

// changeNamed is take, release, delete and restore: each is the change of
// its own name on one task.
func (r *runner) changeNamed(in input) error {
	return r.changeTask("task."+in.name, in)
}

// changeTask sends one change to the task the first argument names, with
// the field=value arguments as the rest of it.
func (r *runner) changeTask(typ string, in input) error {
	a, err := argsFrom(in.f)
	if err != nil {
		return err
	}
	a["id"] = in.pos[0]
	return r.change(typ, a, in.approval)
}

// status moves a task to the status named by the words after its key.
func (r *runner) status(in input) error {
	return r.change("task.update", map[string]any{"id": in.pos[0], "status": strings.Join(in.pos[1:], " ")}, in.approval)
}

// assign gives a task to a member, or to nobody.
func (r *runner) assign(in input) error {
	return r.change("task.update", map[string]any{"id": in.pos[0], "assignee": apiValue("assignee", in.pos[1])}, in.approval)
}

// relate relates two tasks: KEY blocks|blocked_by|relates|duplicates
// OTHER, as relation.add does.
func (r *runner) relate(in input) error {
	if len(in.pos) != 3 {
		return errors.New("usage: quadit " + relateUsage)
	}
	return r.change("relation.add", map[string]any{"task": in.pos[0], "type": in.pos[1], "other": in.pos[2]}, in.approval)
}

// relateUsage is what relate takes.
const relateUsage = "relate KEY blocks|blocked_by|relates|duplicates OTHER"

// unrelate takes away every relation between two tasks, each as
// relation.remove does, found on the first task's page.
func (r *runner) unrelate(in input) error {
	if len(in.pos) != 2 {
		return errors.New("usage: quadit unrelate KEY OTHER")
	}
	var ends [2]struct {
		Task struct {
			Key string `json:"key"`
		} `json:"task"`
		Relations []struct {
			ID   string `json:"id"`
			Task string `json:"task"` // the other end's key
		} `json:"relations"`
	}
	for i, ref := range in.pos {
		raw, err := r.c.JSON(r.ctx, "/tasks/"+url.PathEscape(ref), nil)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &ends[i]); err != nil {
			return err
		}
	}
	removed := 0
	for _, rel := range ends[0].Relations {
		if rel.ID != "" && rel.Task == ends[1].Task.Key {
			if err := r.change("relation.remove", map[string]any{"id": rel.ID}, in.approval); err != nil {
				return err
			}
			removed++
		}
	}
	if removed == 0 {
		return fmt.Errorf("%s and %s are not related", ends[0].Task.Key, ends[1].Task.Key)
	}
	return nil
}
