// task.create, task.delete and task.restore.

package engine

import (
	"strconv"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/rank"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("task.create", core.RoleMember, taskCreate)
	register("task.delete", core.RoleMember, taskDelete)
	register("task.restore", core.RoleMember, taskRestore)
}

type taskCreateArgs struct {
	ID            string `json:"id"`
	Project       string `json:"project"`
	Title         string `json:"title"`
	Description   string `json:"description"`
	Status        string `json:"status"`
	Priority      int    `json:"priority"`
	Assignee      string `json:"assignee"`
	WaitingOn     string `json:"waiting_on"`
	WaitingOnNote string `json:"waiting_on_note"`
	Parent        string `json:"parent"`
	Epic          string `json:"epic"`
	Milestone     string `json:"milestone"`
	Cycle         string `json:"cycle"`
	// Estimate left out is the template's, or none; null is none, whatever
	// the template says; a value is held to the project's scale.
	Estimate Opt[int] `json:"estimate"`
	// KeepEstimate takes the estimate as given, on the project's scale or
	// not, 0 included: an import brings a task's estimate as it was there.
	// For admins, who alone import.
	KeepEstimate bool     `json:"keep_estimate"`
	Labels       []string `json:"labels"`
	// Review is whether the task's change is reviewed before it merges: yes,
	// no, or left out for as the project is set.
	Review string `json:"review"`
	// Program, Model and Effort are the provider, the model and the level its assignee,
	// an agent, works on it with, left out for as the agent is set.
	Program string `json:"program"`
	Model   string `json:"model"`
	Effort  string `json:"effort"`
	// MergeInto is the branch its work is merged into, left out for its
	// project's; one that is not there yet is made with the first work.
	MergeInto string `json:"merge_into"`
	// Promises are the promises of its epic's goal it is to keep, by number.
	Promises []int  `json:"promises"`
	DueOn    string `json:"due_on"`
	Rank     string `json:"rank"`
	Template string `json:"template"`
	// HandoffLimit is how many times the task may be passed from agent to
	// agent in all; 0 is no limit.
	HandoffLimit int `json:"handoff_limit"`
	// Number gives the task this number instead of the next one, so an
	// import keeps SVA-12 as SVA-12. For admins; the number must be free.
	Number int `json:"number"`
	// Attachments are files the caller uploaded, and Links web addresses,
	// that the task comes with: each is made as attachment.add or link.set
	// makes it, in the same change, so one refused refuses the task.
	Attachments []attachArgs   `json:"attachments"`
	Links       []taskLinkArgs `json:"links"`
	// BlockedBy are the tasks that block it (keys or ids), related in the
	// same change before anyone is told of it, as relation.add relates
	// them: an agent's run on it is requested blocked, never started
	// before them.
	BlockedBy []string `json:"blocked_by"`
	// Message is a first comment on the task, by its creator, made in the
	// same change: what the assignee is given the task with (an agent's run
	// is handed it whole), or without an assignee just the first comment.
	Message string `json:"message"`
}

// taskLinkArgs is a web address a new task links to, under a title of its
// own if one is given.
type taskLinkArgs struct {
	URL   string `json:"url"`
	Title string `json:"title"`
}

// taskCreate makes a task. The checks run in this order, and the first thing
// wrong is what the caller is told.
func taskCreate(c *cx, a taskCreateArgs) error {
	tid, err := c.claimID("id", "task", a.ID)
	if err != nil {
		return err
	}

	// The parent, when it has one, and the project: the one named, or else
	// the parent's.
	var parent core.Task
	if a.Parent != "" {
		if parent, err = c.task("parent", a.Parent); err != nil {
			return err
		}
		if a.Project == "" {
			a.Project = parent.ProjectID
		}
	}
	project, err := c.project(a.Project)
	if err != nil {
		return err
	}
	if project.ArchivedAt != 0 {
		return conflictErr("project %s is archived", project.Key)
	}

	// The template fills what the caller left empty, and may open a
	// decision on the task once it is made.
	var preset Preset
	if a.Template != "" {
		if preset, err = c.applyTemplate(project, &a); err != nil {
			return err
		}
	}

	// What the task says of itself.
	title := strings.TrimSpace(a.Title)
	if title == "" {
		return invalid("title", "a task needs a title")
	}
	if !priorityOK(a.Priority) {
		return invalid("priority", priorityHelp)
	}
	// The estimate: the one named, held to the project's scale unless an
	// admin's import keeps it as given; none for null; the template's, as it
	// is, when none is named.
	if a.KeepEstimate && !c.system && !c.actor.Role.AtLeast(core.RoleAdmin) {
		return forbidden("keep_estimate is for imports and needs the admin role; leave it out and the estimate is held to the project's scale")
	}
	estimate := preset.Estimate
	switch {
	case !a.Estimate.Set:
	case a.Estimate.Null:
		estimate = nil
	case a.KeepEstimate:
		estimate = &a.Estimate.V
	default:
		if estimate, err = taskEstimate(project.Settings, a.Estimate.V); err != nil {
			return err
		}
	}
	if estimate != nil && *estimate < 0 {
		return invalid("estimate", estimateHelp)
	}
	if err := c.checkTaskHandoffLimit(0, a.HandoffLimit); err != nil {
		return err
	}
	var st core.Status
	if a.Status != "" {
		st, err = c.status(project, "status", a.Status)
	} else {
		st, err = c.defaultStatus(project)
	}
	if err != nil {
		return err
	}
	t := core.Task{ID: tid, WorkspaceID: c.ws, ProjectID: project.ID, Title: title, Description: a.Description, StatusID: st.ID,
		Priority: a.Priority, WaitingOnNote: a.WaitingOnNote, ParentID: parent.ID, Estimate: estimate, DueOn: a.DueOn,
		HandoffLimit: a.HandoffLimit, CreatedBy: c.actor.UserID, CreatedAt: c.at, UpdatedAt: c.at}

	// Who it is given to, who it is worked for, and whose move it is.
	if t.AssigneeID, err = c.personOnTask("assignee", a.Assignee, t); err != nil {
		return err
	}
	if t.AskedBy, err = c.askedBy(t); err != nil {
		return err
	}
	if err := c.reviewWish(&t, a.Review); err != nil {
		return err
	}
	if err := c.chooseFor(&t, saidChoice{&a.Program, &a.Model, &a.Effort}); err != nil {
		return err
	}
	if err := c.chooseBranch(&t, a.MergeInto); err != nil {
		return err
	}
	if isOutside(a.WaitingOn) {
		// The next move is not a member's: a build, a reply, a date. The
		// note says what the task waits for.
		if err := checkOutsideNote(a.WaitingOnNote); err != nil {
			return err
		}
		t.WaitingOutside = true
	} else if t.WaitingOnID, err = c.personOnTask("waiting_on", a.WaitingOn, t); err != nil {
		return err
	}

	if err := checkDate("due_on", a.DueOn); err != nil {
		return err
	}
	if t.LabelIDs, err = c.labelIDs(project, "labels", a.Labels); err != nil {
		return err
	}

	// Its epic, milestone and cycle. A sub-task that names no epic is in its
	// parent's, when they share a project.
	if a.Epic != "" {
		if t.EpicID, err = c.taskEpic(project, a.Epic); err != nil {
			return err
		}
	} else if parent.EpicID != "" && parent.ProjectID == project.ID {
		t.EpicID = parent.EpicID
	}
	if a.Milestone != "" {
		ms, err := c.taskMilestone(project, a.Milestone, t.EpicID)
		if err != nil {
			return err
		}
		t.MilestoneID, t.EpicID = ms.ID, ms.EpicID
	}
	if t.Promises, err = c.taskPromises(t.EpicID, a.Promises); err != nil {
		return err
	}
	if t.CycleID, err = c.taskCycle(project, a.Cycle); err != nil {
		return err
	}

	// A run makes at most core.RunTasksMost.
	if err := c.countTaskMade(); err != nil {
		return err
	}

	// Its number, and with it its key and its place in the order.
	if t.Number, err = c.newTaskNumber(project, a.Number); err != nil {
		return err
	}
	t.Key = project.Key + "-" + strconv.Itoa(t.Number)
	t.Rank = a.Rank
	if t.Rank == "" {
		t.Rank = rank.ForNumber(t.Number)
	} else if !rank.Valid(t.Rank) {
		return invalid("rank", "%q is not a rank", t.Rank)
	}

	// Write it and say so: in the feed, to search, and to the people it
	// names.
	stampStatus(&t.StartedAt, &t.CompletedAt, &t.CanceledAt, st.Category, c.at)
	seq := c.tx.NextSeq()
	t.CreatedSeq, t.UpdatedSeq, t.ActivitySeq = seq, seq, seq
	if err := c.insertOwned(&t); err != nil {
		return err
	}
	for _, l := range t.LabelIDs {
		if err := c.tx.Insert(c.ctx, core.TaskLabel{TaskID: t.ID, LabelID: l, WorkspaceID: c.ws}); err != nil {
			return err
		}
	}
	if err := c.created(seq, "task", t.ID, place{scopeType: "task", scopeID: t.ID, projectID: project.ID}, t); err != nil {
		return err
	}
	c.key = t.Key
	// What blocks it, before anyone is told of it: a run it starts waits.
	for _, b := range a.BlockedBy {
		if err := c.applyNested("relation.add", map[string]any{"task": t.ID, "type": "blocked_by", "other": b}); err != nil {
			return fieldOf(err, "blocked_by")
		}
	}
	if err := c.handOff(t, core.HandoffCreated); err != nil {
		return err
	}
	// A first message is what the assignee, and the one it waits on, are
	// given the task with: their items, made after it, are about it, and
	// are the ones they get of it. Those its title or description mention
	// hear of that before anyone hears of the message as a follower.
	if strings.TrimSpace(a.Message) != "" {
		given := about{entity: "message", id: id.New(), text: a.Message}
		if err := c.toldLater(t, []string{t.AssigneeID, t.WaitingOnID}, func() error {
			if err := c.afterTaskText(t); err != nil {
				return err
			}
			return c.applyNested("message.create", map[string]any{"id": given.id, "task": t.ID, "body": a.Message})
		}); err != nil {
			return err
		}
		if err := c.afterTaskPeople(t, t.AssigneeID, t.WaitingOnID, given); err != nil {
			return err
		}
	} else {
		if err := c.afterTaskPeople(t, t.AssigneeID, t.WaitingOnID, about{entity: "task", id: t.ID}); err != nil {
			return err
		}
		if err := c.afterTaskText(t); err != nil {
			return err
		}
	}

	// What it comes with: on the task, whatever else an attachment names.
	for _, aa := range a.Attachments {
		if err := c.applyNested("attachment.add", attachArgs{ID: aa.ID, File: aa.File, Role: aa.Role, Caption: aa.Caption, Task: t.ID}); err != nil {
			return err
		}
	}
	for _, l := range a.Links {
		if err := c.applyNested("link.set", linkSetArgs{Task: t.ID, Kind: core.LinkURL, URL: l.URL, Title: l.Title}); err != nil {
			return err
		}
	}

	// The decision the template opens on it.
	if preset.Decision == nil {
		return nil
	}
	o := *preset.Decision
	o.ID, o.Task = "", t.ID
	c.templateFiles = preset.files()
	defer func() { c.templateFiles = nil }()
	return c.applyNested("decision.open", o)
}

// newTaskNumber is the number a new task in the project gets: asked, when
// it is not 0, or else the project's next one. A number asked for (by an
// import) must be free, and the project's count moves past it; the next
// one skips any a task was given that way.
func (c *cx) newTaskNumber(project core.Project, asked int) (int, error) {
	if asked != 0 {
		if asked < 0 {
			return 0, invalid("number", "a task's number is 1 or more")
		}
		if !c.system && !c.actor.Role.AtLeast(core.RoleAdmin) {
			return 0, forbidden("choosing a task's number is for imports and needs the admin role; leave number out and the task gets the next one")
		}
		key := project.Key + "-" + strconv.Itoa(asked)
		taken, err := c.tx.Count(c.ctx, "tasks", store.Eq("project_id", project.ID), store.Eq("number", asked))
		if err != nil {
			return 0, err
		}
		was, err := c.tx.Count(c.ctx, "task_keys", store.Eq("key", key))
		if err != nil {
			return 0, err
		}
		if taken+was > 0 {
			e := conflictErr("%s is taken; leave number out and the task gets the next one", key)
			e.Reason = ReasonNumberTaken
			return 0, e
		}
		// The project's own count moves past it, so the next task made the
		// usual way does not land on it.
		if over := asked - project.TaskCounter; over > 0 {
			if _, err := c.tx.Incr(c.ctx, "projects", "task_counter", int64(over), store.Eq("id", project.ID)); err != nil {
				return 0, err
			}
		}
		return asked, nil
	}
	for {
		n, err := c.tx.Incr(c.ctx, "projects", "task_counter", 1, store.Eq("id", project.ID))
		if err != nil {
			return 0, err
		}
		taken, err := c.tx.Count(c.ctx, "tasks", store.Eq("project_id", project.ID), store.Eq("number", int(n)))
		if err != nil {
			return 0, err
		}
		if taken == 0 {
			return int(n), nil
		}
	}
}

func taskDelete(c *cx, a idArgs) error {
	t, err := c.task("id", a.ID)
	if err != nil {
		return err
	}
	if err := c.noLiveTree(t.ID, "", "moving "+t.Key+" to the trash"); err != nil {
		return err
	}
	p := newPatch()
	p.put("deleted_at", int64(0), c.at)
	p.set["deleted_by"] = c.actor.UserID
	if err := c.saveTask(t, p, core.EventData{Deleted: true}); err != nil {
		return err
	}
	if err := c.dropImprovement(t); err != nil {
		return err
	}
	// Its open runs are asked to stop, and what waits for their agents is
	// settled with them: there is nothing to work on, nor is there if the
	// task comes back.
	if err := c.stopOpenRuns(TaskWork(t)); err != nil {
		return err
	}
	return c.tx.Unindex(c.ctx, t.ID)
}

// stopOpenRuns asks the open runs on w to stop, as a person's stop does,
// with all that waits for their agents, so that none starts another.
func (c *cx) stopOpenRuns(w Work) error {
	var open []core.Run
	if err := c.tx.List(c.ctx, &open, store.Where(store.Eq("thread_id", w.ThreadID), store.In("state", core.OpenRunStates))); err != nil {
		return err
	}
	for _, run := range open {
		var conv core.AgentSession
		if err := c.tx.Get(c.ctx, &conv, store.Eq("id", run.SessionID)); err != nil {
			return err
		}
		waiting, err := c.reads().pending(conv, "")
		if err != nil {
			return err
		}
		if err := c.carry(waiting, run.ID); err != nil {
			return err
		}
		if err := c.stopRun(run, false); err != nil {
			return err
		}
	}
	return nil
}

func taskRestore(c *cx, a idArgs) error {
	t, err := c.anyTask("id", a.ID)
	if err != nil {
		return err
	}
	if t.DeletedAt == 0 {
		c.ref, c.key = t.ID, t.Key
		return nil // not in the trash: nothing to do
	}
	p := newPatch()
	p.put("deleted_at", t.DeletedAt, int64(0))
	p.set["deleted_by"] = ""
	if err := c.saveTask(t, p, core.EventData{Restored: true}); err != nil {
		return err
	}
	return c.index(store.SearchDoc{Kind: "task", EntityID: t.ID, ScopeType: "task", ScopeID: t.ID, ProjectID: t.ProjectID, Title: t.Key + " " + t.Title, Body: t.Description})
}
