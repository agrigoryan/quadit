// The model and the reasoning level chosen for one piece of work, where that
// is not what its agent is set to: a task, the replies in a chat, those to
// a schedule's messages. They count from the next run (grantFacts,
// core.Works).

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

// chosenModel is the model and the level chosen for work of agentID's, given
// those chosen before and what is said of each now, nil for one not said. A
// level the model does not take is kept, and lowered as a run starts.
func (c *cx) chosenModel(agentID, model, effort string, sayModel, sayEffort *string) (string, string, error) {
	var err error
	if sayEffort != nil {
		if effort, err = levelNamed(*sayEffort); err != nil {
			return "", "", err
		}
	}
	if sayModel != nil {
		if model, err = c.modelNamed(agentID, model, strings.TrimSpace(*sayModel)); err != nil {
			return "", "", err
		}
	}
	return model, effort, nil
}

// chooseModel applies what is said of the model and the level t's agent
// works on it with. An agent working by itself does not change
// what another chose: that may have been a person's word, passed on.
func (c *cx) chooseModel(t *core.Task, model, effort *string) error {
	before := *t
	var err error
	if t.Model, t.Effort, err = c.chosenModel(t.AssigneeID, t.Model, t.Effort, model, effort); err != nil {
		return err
	}
	if t.Model == before.Model && t.Effort == before.Effort {
		return nil
	}
	if _, persons, err := c.personsWord(); err != nil {
		return err
	} else if !persons && before.ModelBy != "" && before.ModelBy != c.actor.UserID {
		return forbidden("someone else chose the model and the reasoning level of %s: a person changes them, or an agent a person asks in a chat", cmp.Or(t.Key, "this task"))
	}
	t.ModelBy = c.actor.UserID
	if t.Model == "" && t.Effort == "" {
		t.ModelBy = ""
	}
	return nil
}

// modelNamed is the id of the model said, one agentID's program offers; ""
// for asSet. The one chosen before stays, offered or not.
func (c *cx) modelNamed(agentID, before, said string) (string, error) {
	switch {
	case said == "" || strings.EqualFold(said, asSet):
		return "", nil
	case said == before:
		return said, nil
	}
	var agent core.Member
	if agentID != "" {
		if _, err := store.Find(c.ctx, c.tx, &agent, store.Eq("user_id", agentID)); err != nil {
			return "", err
		}
	}
	if agent.Program == "" {
		return "", invalid("model", "a model is chosen for the agent that does the work: assign the task to one, or pick who answers in the chat, first")
	}
	var program core.Program
	if _, err := store.Find(c.ctx, c.tx, &program, store.Eq("program", agent.Program)); err != nil {
		return "", err
	}
	if len(program.Models) == 0 {
		return "", invalid("model", "@%s's program has not said yet which models it has: leave the model out", agent.Handle)
	}
	m, ok := core.ModelNamed(program.Models, said)
	if !ok {
		ids := []string{asSet}
		for _, m := range program.Models {
			ids = append(ids, m.ID)
		}
		return "", oneOf("model", "model of @"+agent.Handle, said, ids)
	}
	return m.ID, nil
}

// chosenFor is what was chosen for what run is of, the nearest first
// (core.Works): a task's for its assignee's own work on it; a schedule's
// for the replies to it alone, then its chat's. A review of the task, or
// another agent asked something there, works as that agent is set.
func (c *cx) chosenFor(run core.Run, w Work) ([]core.ModelChoice, error) {
	switch {
	case w.Chat != nil:
		chats := core.ModelChoice{Model: w.Chat.Model, Effort: w.Chat.Effort}
		s, err := c.scheduleAlone(run)
		return []core.ModelChoice{{Model: s.Model, Effort: s.Effort}, chats}, err
	case w.Task != nil && run.ReviewID == "" && run.AgentID == w.Task.AssigneeID:
		return []core.ModelChoice{{Model: w.Task.Model, Effort: w.Task.Effort}}, nil
	}
	return nil, nil
}

// scheduleAlone is the schedule whose message run answers, the last to post
// of several; none once a person's own words are among what it answers.
func (c *cx) scheduleAlone(run core.Run) (core.Schedule, error) {
	var s core.Schedule
	ids, asked, err := c.schedulesOf(run)
	if err != nil || asked || len(ids) == 0 {
		return s, err
	}
	_, err = store.Find(c.ctx, c.tx, &s, store.Eq("id", ids[len(ids)-1]))
	return s, err
}
