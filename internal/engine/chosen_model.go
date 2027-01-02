// The program, the model and the reasoning level chosen for one piece of
// work, where that is not what its agent is set to: a task, the replies in a
// chat, those to a schedule's messages. They count from the next run
// (core.Works).

package engine

import (
	"cmp"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// asSet is the word for a choice taken back: the agent's own holds.
const asSet = "default"

// ifSaid is what an argument says, "" for null; nil for one left out.
func ifSaid(o Opt[string]) *string {
	if !o.Set {
		return nil
	}
	v := refOf(o)
	return &v
}

// levelNamed is a reasoning level as it is kept, "" for asSet.
func levelNamed(said string) (string, error) {
	level := strings.ToLower(strings.TrimSpace(said))
	switch {
	case level == "" || level == asSet:
		return "", nil
	case !slices.Contains(core.Levels(), level):
		return "", oneOf("effort", "reasoning level", level, append(core.Levels(), asSet))
	}
	return level, nil
}

// saidChoice is what a change says of the program, the model and the level
// of some work, nil for each it does not say.
type saidChoice struct{ program, model, effort *string }

// choose is what is chosen for some work, given what was before and what is
// said now; own is the program the work is done with while it chooses none.
// A model said without a program is of the one chosen before, else of own;
// another program leaves the model before behind. A level the model does not
// take is kept, and lowered as a run starts.
func (c *cx) choose(own string, before core.ModelChoice, said saidChoice) (core.ModelChoice, error) {
	now := before
	var err error
	if said.effort != nil {
		if now.Effort, err = levelNamed(*said.effort); err != nil {
			return before, err
		}
	}
	if said.program != nil {
		now.Program = strings.ToLower(strings.TrimSpace(*said.program))
		if now.Program == asSet {
			now.Program = ""
		}
		if now.Program != "" && !slices.Contains(core.Programs, now.Program) {
			return before, oneOf("program", "program", now.Program, append(slices.Clone(core.Programs), asSet))
		}
		if now.Program != before.Program {
			now.Model = ""
		}
	}
	if said.model == nil {
		return now, nil
	}
	name := strings.TrimSpace(*said.model)
	if name == "" || strings.EqualFold(name, asSet) {
		now.Model = ""
		if said.program == nil && now.Program == own {
			now.Program = "" // it came with the model
		}
		return now, nil
	}
	if now.Program = cmp.Or(now.Program, own); now.Program == "" {
		return before, invalid("model", "a model is one of a program's: say which with program=, or first assign the task to an agent, or pick who answers in the chat")
	}
	if name == before.Model && now.Program == before.Program {
		now.Model = name // it stays, offered or not
		return now, nil
	}
	now.Model, err = c.modelNamed(now.Program, name)
	return now, err
}

// programOf is the program agentID is set to, "" for no agent.
func (c *cx) programOf(agentID string) (string, error) {
	var agent core.Member
	if agentID == "" {
		return "", nil
	}
	_, err := store.Find(c.ctx, c.tx, &agent, store.Eq("user_id", agentID))
	return agent.Program, err
}

// modelNamed is the id of the model of program said.
func (c *cx) modelNamed(program, said string) (string, error) {
	var p core.Program
	if _, err := store.Find(c.ctx, c.tx, &p, store.Eq("program", program)); err != nil {
		return "", err
	}
	if len(p.Models) == 0 {
		return "", invalid("model", "%s has not said yet which models it has: leave the model out", program)
	}
	m, ok := core.ModelNamed(p.Models, said)
	if !ok {
		ids := []string{asSet}
		for _, m := range p.Models {
			ids = append(ids, m.ID)
		}
		return "", oneOf("model", "model of "+program, said, ids)
	}
	return m.ID, nil
}

// chooseFor applies what is said of what t's agent works on it with. An
// agent working by itself does not change what another chose: that may have
// been a person's word, passed on.
func (c *cx) chooseFor(t *core.Task, said saidChoice) error {
	before := *t
	own, err := c.programOf(t.AssigneeID)
	if err != nil {
		return err
	}
	now, err := c.choose(own, t.Chosen(), said)
	if err != nil || now == before.Chosen() {
		return err
	}
	if _, persons, err := c.personsWord(); err != nil {
		return err
	} else if !persons && before.ModelBy != "" && before.ModelBy != c.actor.UserID {
		return forbidden("someone else chose the model and the reasoning level of %s: a person changes them, or an agent a person asks in a chat", cmp.Or(t.Key, "this task"))
	}
	t.Program, t.Model, t.Effort, t.ModelBy = now.Program, now.Model, now.Effort, c.actor.UserID
	if now == (core.ModelChoice{}) {
		t.ModelBy = ""
	}
	return nil
}

// leaveChoice takes from t, given to another agent than was before, the
// program and the model chosen for that one's work: the other works as it is
// set. A level holds for any, and so does what was chosen while nobody had
// the task.
func leaveChoice(t *core.Task, was string) {
	if was != "" && t.AssigneeID != was {
		t.Program, t.Model = "", ""
	}
}

// putChoice writes what is chosen for t where it is not as before; chosen
// by nobody once nothing is.
func putChoice(p *patch, before core.Task, t *core.Task) {
	if t.Chosen() == (core.ModelChoice{}) {
		t.ModelBy = ""
	}
	p.put("program", before.Program, t.Program)
	p.put("model", before.Model, t.Model)
	p.put("effort", before.Effort, t.Effort)
	p.putRef("model_by", before.ModelBy, t.ModelBy)
}

// chosenIn is what was chosen for what run is of, w, the nearest first
// (core.Works): a task's for its assignee's own work on it; for a reply in
// a chat, what was for the schedule it answers alone, then the chat's. A
// review of the task, or another agent asked something there, works as that
// agent is set.
func chosenIn(run core.Run, w Work, schedule core.Schedule) []core.ModelChoice {
	switch {
	case w.Chat != nil:
		return []core.ModelChoice{schedule.Chosen(), w.Chat.Chosen()}
	case w.Task != nil && run.ReviewID == "" && run.AgentID == w.Task.AssigneeID:
		return []core.ModelChoice{w.Task.Chosen()}
	}
	return nil
}

// readChosen is what was chosen for each of runs (chosenIn), by run; works
// are what they are of.
func (r runReads) readChosen(runs []core.Run, works map[core.ThreadID]Work) (map[string][]core.ModelChoice, error) {
	var chats []core.ChatID
	for _, run := range runs {
		if w := works[run.ThreadID]; w.Chat != nil {
			chats = append(chats, w.Chat.ID)
		}
	}
	schedules, err := store.ListIn[core.Schedule](r.ctx, r.db, "chat_id", chats)
	if err != nil {
		return nil, err
	}
	// Which schedule a run answers is asked only where one chose something.
	choosing := map[core.ChatID]bool{}
	for _, s := range schedules {
		if s.Chosen() != (core.ModelChoice{}) {
			choosing[s.ChatID] = true
		}
	}
	out := make(map[string][]core.ModelChoice, len(runs))
	for _, run := range runs {
		w := works[run.ThreadID]
		var s core.Schedule
		if w.Chat != nil && choosing[w.Chat.ID] {
			if s, err = r.scheduleAlone(run); err != nil {
				return nil, err
			}
		}
		out[run.ID] = chosenIn(run, w, s)
	}
	return out, nil
}

// scheduleAlone is the schedule whose message run answers, the last to post
// of several; none once a person's own words are among what it answers.
func (r runReads) scheduleAlone(run core.Run) (core.Schedule, error) {
	var s core.Schedule
	ids, asked, err := r.schedulesOf(run)
	if err != nil || asked || len(ids) == 0 {
		return s, err
	}
	_, err = store.Find(r.ctx, r.db, &s, store.Eq("id", ids[len(ids)-1]))
	return s, err
}
