// A person asking back: a comment on a question that is still open. It
// answers nothing, and the question stays open; but whoever asked hears
// it, an agent is told that it is on its question, and what the agent
// says to it is put on the question, under the person's words.

package engine

import (
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// askerToAnswer is who asked the question a comment on task t is on, while
// that question is open; "" for a comment on none. In a chat it is nobody
// besides the chat's agent, whom every message there reaches.
func (c *cx) askerToAnswer(cm core.Message, t Work) (string, error) {
	if cm.DecisionID == "" || t.IsChat() {
		return "", nil
	}
	answerers, err := c.openQuestions([]string{cm.DecisionID}, t)
	return answerers[cm.DecisionID], err
}

// openQuestions says, of the decisions given, all on t, which are open and
// not in the trash: who answers what is asked back about each, by its id.
// It is who hears its answer (hearsAnswer): whoever asked it, or, for an
// agent's question in a chat, the agent that answers there now.
func (c *cx) openQuestions(ids []string, t Work) (map[string]string, error) {
	ds, err := store.ListIn[core.Decision](c.ctx, c.tx, "id", ids, store.Live, store.Eq("state", core.StateOpen))
	if err != nil {
		return nil, err
	}
	answerers := make(map[string]string, len(ds))
	for _, d := range ds {
		if answerers[d.ID], err = c.hearsAnswer(d, t); err != nil {
			return nil, err
		}
	}
	return answerers, nil
}

// questionOf is the open question on t, the agent's to answer for, that
// all run carried is about, and the option when it is all about one: where its reply belongs.
// Both are "" for a run that was asked anything else, or whose question
// was answered or closed while it worked: its reply is on the task.
func (c *cx) questionOf(run core.Run, t Work) (decisionID, optionID string, err error) {
	line := core.LineOf(run)
	carried, err := c.reads().lineItems([]string{line})
	if err != nil || len(carried[line]) == 0 {
		return "", "", err
	}
	var ids []string
	for _, n := range carried[line] {
		if n.EntityType != "message" {
			return "", "", nil
		}
		ids = append(ids, n.EntityID)
	}
	asked, err := store.ListIn[core.Message](c.ctx, c.tx, "id", ids)
	if err != nil || len(asked) == 0 {
		return "", "", err
	}
	// One in the trash asked the run nothing, unless all are: deleted
	// meanwhile, they still say where the run was asked.
	if live := slices.DeleteFunc(slices.Clone(asked), func(cm core.Message) bool { return cm.DeletedAt != 0 }); len(live) > 0 {
		asked = live
	}
	decisionID, optionID = asked[0].DecisionID, asked[0].OptionID
	for _, cm := range asked[1:] {
		if cm.DecisionID != decisionID {
			return "", "", nil
		}
		if cm.OptionID != optionID {
			optionID = ""
		}
	}
	if decisionID == "" {
		return "", "", nil
	}
	open, err := c.openQuestions([]string{decisionID}, t)
	if err != nil || open[decisionID] != run.AgentID {
		return "", "", err
	}
	return decisionID, optionID, nil
}
