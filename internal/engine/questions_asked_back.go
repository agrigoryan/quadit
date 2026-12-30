// A person asking back: a comment on a question that is still open. It
// answers nothing, and the question stays open; but whoever asked hears
// it, an agent is told that it is on its question, and what the agent
// says to it is put on the question, under the person's words.

package engine

import (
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
	open, err := c.openQuestions([]string{cm.DecisionID})
	return open[cm.DecisionID], err
}

// openQuestions says, of the decisions given, which are open and not in
// the trash: who asked each, by its id.
func (c *cx) openQuestions(ids []string) (map[string]string, error) {
	ds, err := store.ListIn[core.Decision](c.ctx, c.tx, "id", ids, store.Live, store.Eq("state", core.StateOpen))
	if err != nil {
		return nil, err
	}
	askers := make(map[string]string, len(ds))
	for _, d := range ds {
		askers[d.ID] = d.CreatedBy
	}
	return askers, nil
}

// questionOf is the agent's own open question that all run carried is
// about, and the option when it is all about one: where its reply belongs.
// Both are "" for a run that was asked anything else, or whose question
// was answered or closed while it worked: its reply is on the task.
func (c *cx) questionOf(run core.Run) (decisionID, optionID string, err error) {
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
	// One deleted meanwhile still says where it was asked.
	asked, err := store.ListIn[core.Message](c.ctx, c.tx, "id", ids)
	if err != nil || len(asked) == 0 {
		return "", "", err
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
	open, err := c.openQuestions([]string{decisionID})
	if err != nil || open[decisionID] != run.AgentID {
		return "", "", err
	}
	return decisionID, optionID, nil
}
