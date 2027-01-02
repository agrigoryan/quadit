// decision.*: open, update, pick, unclear, close, delete and restore.

package engine

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/rank"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("decision.open", core.RoleMember, decisionOpen)
	register("decision.update", core.RoleMember, decisionUpdate)
	register("decision.pick", core.RoleMember, decisionPick)
	register("decision.unclear", core.RoleMember, decisionUnclear)
	register("decision.close", core.RoleMember, decisionClose)
	register("decision.delete", core.RoleMember, decisionDelete)
	register("decision.restore", core.RoleMember, decisionRestore)
}

type optionArgs struct {
	ID          string       `json:"id"`
	Label       string       `json:"label"`
	Description string       `json:"description"`
	Attachments []attachArgs `json:"attachments"`
}

type decisionOpenArgs struct {
	ID       string       `json:"id"`
	Task     string       `json:"task"` // or chat: one of the two
	Chat     string       `json:"chat"`
	Kind     string       `json:"kind"` // choice (default when options are given) or approval
	Question string       `json:"question" quadit:"required,handler"`
	Details  string       `json:"details"`
	Options  []optionArgs `json:"options"`
	// Recommended is the option the asker would pick: its position in
	// options starting at 1, or its id.
	Recommended    any    `json:"recommended"`
	Recommendation string `json:"recommendation"`
	// Ask is who should answer. The task then waits on them. An agent that
	// names nobody asks the person the task is worked for (asked_by).
	Ask string `json:"ask"`
	// Action, on an approval, is the change type the asker wants to make,
	// and Args the arguments it will be sent with. The approval then covers
	// exactly that change, once.
	Action string          `json:"action"`
	Args   json.RawMessage `json:"args"`
}

func (c *cx) loadOptions(d *core.Decision) error {
	return c.tx.List(c.ctx, &d.Options, store.Q{Where: []store.Cond{store.Eq("decision_id", d.ID), store.Live}, Order: "rank"})
}

// decisionOpen asks a question on a task or in a chat: a choice between
// options, or an approval. The one asked is told, and a task waits on
// them.
func decisionOpen(c *cx, a decisionOpenArgs) error {
	did, err := c.claimID("id", "decision", a.ID)
	if err != nil {
		return err
	}
	t, err := c.taskOrChat(a.Task, a.Chat)
	if err != nil {
		return err
	}
	if strings.TrimSpace(a.Question) == "" {
		return invalid("question", "a decision needs a question")
	}
	kind, err := c.decisionKind(a)
	if err != nil {
		return err
	}
	asked, err := c.askedOf(a, kind, t)
	if err != nil {
		return err
	}
	// The secrets the change is to be sent with are kept as digests only.
	actionArgs, err := c.e.digestSecrets(a.Action, a.Args)
	if err != nil {
		return err
	}
	d := core.Decision{ID: did, WorkspaceID: c.ws, ThreadID: t.ThreadID, Kind: kind, Question: strings.TrimSpace(a.Question), Details: a.Details,
		Action: a.Action, ActionArgs: actionArgs, State: core.StateOpen, AskedID: asked, Recommendation: a.Recommendation,
		CreatedBy: c.actor.UserID, CreatedAt: c.at, UpdatedAt: c.at}
	if err := c.newOptions(&d, a); err != nil {
		return err
	}
	if err := c.insertDecision(&d, t, a); err != nil {
		return err
	}
	// Asking again moves on from an answer sent back.
	if err := c.settleSentBack(t); err != nil {
		return err
	}
	if asked == "" {
		return nil
	}
	return c.putQuestion(d, t)
}

// decisionKind is the kind of a new decision, the one given or the one its
// options imply, checked against what that kind takes.
func (c *cx) decisionKind(a decisionOpenArgs) (string, error) {
	kind := a.Kind
	if kind == "" {
		kind = core.DecisionChoice
		if len(a.Options) == 0 {
			kind = core.DecisionApproval
		}
	}
	switch kind {
	case core.DecisionChoice:
		if len(a.Options) < 2 {
			return "", invalid("options", "a choice needs at least two options; for a plain yes or no use kind \"approval\"")
		}
	case core.DecisionApproval:
		if len(a.Options) > 0 {
			return "", invalid("options", "an approval has no options: it is answered approved or declined")
		}
		if a.Action != "" {
			if _, ok := handlers[a.Action]; !ok {
				return "", oneOf("action", "change type", a.Action, ChangeTypes())
			}
			if p, is := proposals[a.Action]; is && !c.proposing {
				return "", invalid("action", "%s is put to a person with %s, which asks for it", a.Action, p.with)
			}
			// The arguments of an approval's change are kept with their
			// secrets as digests, which reach only one level: an approval
			// for opening another would keep that one's as sent. Nothing
			// asks for one, so none is taken.
			if strings.HasPrefix(a.Action, "decision.") {
				return "", invalid("action", "an approval is for a change of the workspace, not for opening or changing another decision; ask for the change itself")
			}
			var args map[string]any
			if len(a.Args) == 0 || json.Unmarshal(a.Args, &args) != nil || len(args) == 0 {
				return "", invalid("args", "say what exactly is to be approved: args are the arguments %s will be sent with, e.g. {\"id\": \"SVA-12\"}. The approval covers that change and no other", a.Action)
			}
		} else if len(a.Args) > 0 {
			return "", invalid("args", "args go with an action")
		}
	default:
		return "", oneOf("kind", "kind", kind, []string{core.DecisionChoice, core.DecisionApproval})
	}
	return kind, nil
}

// askedOf is who a new decision is put to: the member named, or for an
// agent that names nobody, the person the task is worked for (asked_by),
// which must be a person. Either is held to personOnTask's rule (one who
// cannot read the task's project is not asked), and neither is the asker.
func (c *cx) askedOf(a decisionOpenArgs, kind string, t Work) (string, error) {
	asked := ""
	if a.Ask != "" {
		var err error
		if asked, err = c.personOnTask("ask", a.Ask, core.Task{ProjectID: t.ProjectID}); err != nil {
			return "", err
		}
	} else if c.actor.Kind == core.KindAgent && c.run != nil {
		// In a run, nobody named is the person the run is for.
		var err error
		if asked, err = c.personOnTask("ask", c.run.AskedBy, core.Task{ProjectID: t.ProjectID}); err != nil {
			return "", err
		}
	} else if c.actor.Kind == core.KindAgent {
		if t.AskedBy == "" {
			return "", invalid("ask", "nobody gave %s to an agent, so there is no one to ask by default: name who to ask with ask", t.Key)
		}
		agent, err := c.isAgent(t.AskedBy)
		if err != nil {
			return "", err
		}
		if agent {
			return "", invalid("ask", "%s was not given to you by a person, so there is no one to ask by default: name who to ask with ask", t.Key)
		}
		if asked, err = c.personOnTask("ask", t.AskedBy, core.Task{ProjectID: t.ProjectID}); err != nil {
			return "", err
		}
	}
	if asked != "" && asked == c.actor.UserID {
		return "", invalid("ask", "you cannot ask yourself: someone else has to answer")
	}
	if t.IsChat() && t.ProjectID == "" && asked != "" && asked != t.Chat.PersonID && asked != t.Chat.AgentID {
		return "", invalid("ask", "%s is a private chat: a question in it is asked of its person or its agent", t.Key)
	}
	if t.IsChat() && asked != "" && asked != t.Chat.AgentID {
		// A chat has one agent: a question in it is a person's or that agent's.
		agent, err := c.isAgent(asked)
		if err != nil {
			return "", err
		}
		if agent {
			return "", invalid("ask", "one agent answers in %s: a question in it is asked of a person or of that agent", t.Key)
		}
	}
	if kind == core.DecisionApproval && a.Action != "" && asked != "" {
		m, err := c.memberRef("ask", asked)
		if err != nil && !isRefusal(err) {
			return "", err
		}
		if err == nil && m.Kind != core.KindPerson {
			return "", invalid("ask", "an approval for a change is asked of a person; @%s is an agent", m.Handle)
		}
	}
	return asked, nil
}

// newOptions gives a new decision its options, and marks the one the asker
// recommends.
func (c *cx) newOptions(d *core.Decision, a decisionOpenArgs) error {
	seen := map[string]bool{}
	for i, o := range a.Options {
		oid, err := c.claimID("options.id", "option", o.ID)
		if err != nil {
			return err
		}
		if seen[oid] {
			return invalid("options", "two options share the id %s", oid)
		}
		seen[oid] = true
		if strings.TrimSpace(o.Label) == "" {
			return invalid("options", "option %d needs a label", i+1)
		}
		d.Options = append(d.Options, core.Option{ID: oid, WorkspaceID: c.ws, DecisionID: d.ID, Label: strings.TrimSpace(o.Label),
			Description: o.Description, Rank: rank.ForNumber(i + 1), CreatedAt: c.at})
	}
	switch r := a.Recommended.(type) {
	case nil:
	case float64:
		if r < 1 || int(r) > len(d.Options) {
			return invalid("recommended", "recommended is the position of an option, 1 to %d, or its id", len(d.Options))
		}
		d.RecommendedOptionID = d.Options[int(r)-1].ID
	case string:
		if !seen[r] {
			return invalid("recommended", "the recommended option is not one of the options")
		}
		d.RecommendedOptionID = r
	default:
		return invalid("recommended", "recommended is the position of an option, or its id")
	}
	return nil
}

// insertDecision writes a new decision with its options and their files,
// and says so in the task's feed and to search.
func (c *cx) insertDecision(d *core.Decision, t Work, a decisionOpenArgs) error {
	// Decisions keep the order they were asked in.
	n, err := c.tx.Count(c.ctx, "decisions", store.Eq("thread_id", t.ThreadID))
	if err != nil {
		return err
	}
	d.Rank = rank.ForNumber(n + 1)
	seq := c.tx.NextSeq()
	d.CreatedSeq, d.UpdatedSeq = seq, seq
	if err := c.tx.Insert(c.ctx, *d); err != nil {
		return alreadyInUse(err, "id", d.ID)
	}
	var atts []core.Attachment
	for i, o := range d.Options {
		if err := c.tx.Insert(c.ctx, o); err != nil {
			return alreadyInUse(err, "option id", o.ID)
		}
		for _, aa := range a.Options[i].Attachments {
			at, err := c.attach(aa, core.Attachment{ThreadID: t.ThreadID, DecisionID: d.ID, OptionID: o.ID})
			if err != nil {
				return err
			}
			atts = append(atts, at)
		}
	}
	if err := c.touchWork(t, seq); err != nil {
		return err
	}
	if d.Kind == core.DecisionMerge {
		if err := fillMerge(c.ctx, c.tx, d); err != nil {
			return err
		}
	}
	data := core.EventData{Row: *d, Key: &t.Key, Attachments: atts}
	c.ref, c.key = d.ID, t.Key
	if err := c.emit(event{seq: seq, typ: "decision.opened", entity: "decision", entityID: d.ID, place: t.place(), data: data}); err != nil {
		return err
	}
	if err := c.watch(c.actor.UserID, t.Kind(), t.ID); err != nil {
		return err
	}
	return c.indexDecision(*d, t)
}

// indexDecision puts decision d of t into search; one in a chat is not
// searched for.
func (c *cx) indexDecision(d core.Decision, t Work) error {
	if t.IsChat() {
		return nil
	}
	return c.index(store.SearchDoc{Kind: "decision", EntityID: d.ID, ScopeType: "task", ScopeID: t.ID, ProjectID: t.ProjectID, Title: d.Question, Body: decisionText(d.Details, d.Options)})
}

// taskOrChat loads the live task or chat a change names: one of the two.
func (c *cx) taskOrChat(task, chat string) (Work, error) {
	switch {
	case task != "" && chat != "":
		return Work{}, invalid("chat", "give task or chat, not both")
	case chat != "":
		ch, err := c.chat("chat", chat)
		return ChatWork(ch), err
	case task == "":
		return Work{}, invalid("task", "task is required (or chat)")
	}
	t, err := c.task("task", task)
	return TaskWork(t), err
}

// waitOn sets whom task t waits on (setWaitingOn); a chat waits on no one.
func (c *cx) waitOn(t Work, userID, note string) error {
	if t.Task == nil {
		return nil
	}
	return c.setWaitingOn(*t.Task, userID, note)
}

// putQuestion puts a new decision to the one who should answer it: they
// follow the task, are told, and the task waits on them.
func (c *cx) putQuestion(d core.Decision, t Work) error {
	asked := d.AskedID
	if err := c.watch(asked, t.Kind(), t.ID); err != nil {
		return err
	}
	if err := c.notifyTask(asked, core.NoteAsked, t, about{entity: "decision", id: d.ID, text: d.Question}); err != nil {
		return err
	}
	if t.Task != nil {
		if err := c.outcomeOfQuestion(*t.Task, d); err != nil {
			return err
		}
	}
	// On a closed task the question still reaches the inbox (setWaitingOn).
	return c.waitOn(t, asked, "answer: "+snippet(d.Question, 80))
}

type decisionUpdateArgs struct {
	ID             string      `json:"id" quadit:"required"`
	Question       Opt[string] `json:"question"`
	Details        Opt[string] `json:"details"`
	Recommendation Opt[string] `json:"recommendation"`
	Recommended    Opt[string] `json:"recommended"` // an option id
}

// decisionTask loads a decision, named by its id or by its task or chat
// ("SVA-7", "SVA-7#2", "C-3#1"), and the task or chat it is on.
func (c *cx) decisionTask(ref string) (core.Decision, Work, error) {
	named := ref
	if ref != "" && !looksLikeID(ref) {
		// By its task: "SVA-7" is that task's one open decision, "SVA-7#2"
		// its second decision in the order they were asked.
		id, err := c.decisionOnTask(ref)
		if err != nil {
			return core.Decision{}, Work{}, err
		}
		ref = id
	}
	d, err := loadLive[core.Decision](c, "decision", "id", ref)
	if err != nil {
		return d, Work{}, err
	}
	if err := c.loadOptions(&d); err != nil {
		return d, Work{}, err
	}
	o, err := c.readableOwner("id", named, d.ThreadID)
	return d, o.work, err
}

// decisionUpdate changes an open decision, by the one who asked it.
func decisionUpdate(c *cx, a decisionUpdateArgs) error {
	d, t, err := c.decisionTask(a.ID)
	if err != nil {
		return err
	}
	if err := notMerge(d); err != nil {
		return err
	}
	if d.CreatedBy != c.actor.UserID && !c.actor.Role.AtLeast(core.RoleAdmin) {
		return forbidden("only the one who asked can edit a decision")
	}
	if d.State != core.StateOpen {
		return conflictErr("this decision was already answered; open a new one to ask again")
	}
	if p, is := proposals[d.Action]; is {
		return p.fixed
	}
	p := newPatch()
	if err := p.name("question", a.Question, &d.Question); err != nil {
		return err
	}
	p.setText("details", a.Details, &d.Details)
	p.setText("recommendation", a.Recommendation, &d.Recommendation)
	if a.Recommended.Set {
		if !a.Recommended.Null && !hasOption(d, a.Recommended.V) {
			return &Error{Code: CodeInvalid, Field: "recommended", Message: "recommended must be one of this decision's options", Allowed: optionIDs(d)}
		}
		p.setText("recommended_option_id", a.Recommended, &d.RecommendedOptionID)
	}
	if p.empty() {
		c.ref = d.ID
		return nil // nothing to change: no event, and the work is not touched
	}
	p.set["updated_at"] = c.at
	if err := c.save(p, target{table: "decisions", entity: "decision", id: d.ID, place: t.place(), extra: core.EventData{Key: &t.Key}}); err != nil {
		return err
	}
	return c.touchWork(t, c.tx.Seq())
}

type decisionPickArgs struct {
	ID string `json:"id" quadit:"required"`
	// Option is the option picked: its id, its position starting at 1, or
	// its label.
	Option  any    `json:"option"`
	Outcome string `json:"outcome"`
	Note    string `json:"note"`
	// Review, with the approval of a goal, is whether every change made for
	// it is reviewed before it merges: yes, no, or left out for as the
	// project is set.
	Review string `json:"review"`
}

// decisionPick answers a decision: an option of a choice, with or without
// changes, or approved or declined for an approval; or sends it back. The
// asker is told, and the task goes back to them.
func decisionPick(c *cx, a decisionPickArgs) error {
	before := c.tx.Seq()
	d, t, err := c.decisionTask(a.ID)
	if err != nil {
		return err
	}
	if err := notMerge(d); err != nil {
		return err
	}
	if err := c.mayAnswer(d); err != nil {
		return err
	}
	optionID, err := pickedOption(d, a.Option)
	if err != nil {
		return err
	}
	outcome, state, err := pickOutcome(d, a, optionID)
	if err != nil {
		return err
	}
	p, proposed := proposals[d.Action]
	if a.Review != "" && !p.reviewed {
		return invalid("review", "review goes with the approval of a goal")
	}
	told := false
	if proposed {
		if told, err = p.answered(c, d, t, a, state == core.StatePicked); err != nil {
			return err
		}
	}
	seq := c.tx.NextSeq()
	answer := map[string]any{"state": state, "picked_option_id": optionID, "outcome": outcome,
		"outcome_note": a.Note, "decided_by": c.actor.UserID, "decided_at": c.at, "unclear_note": "", "updated_at": c.at, "updated_seq": seq}
	if d.Kind == core.DecisionApproval && d.Action != "" && !c.system {
		// The approval reaches what its giver reaches now, through the
		// credential they answer with too: checkApproval holds the change to
		// it. Every project is an empty list, never NULL, which is an answer
		// whose reach is unknown.
		reach := c.scope.Projects
		if reach == nil {
			reach = []string{}
		}
		answer["approver_projects"] = reach
	}
	if _, err := c.tx.Update(c.ctx, "decisions", answer, store.Eq("id", d.ID)); err != nil {
		return err
	}
	d.State, d.PickedOptionID, d.Outcome, d.OutcomeNote, d.DecidedBy, d.DecidedAt, d.UpdatedSeq, d.UnclearNote = state, optionID, outcome, a.Note, c.actor.UserID, c.at, seq, ""
	if err := c.touchWork(t, seq); err != nil {
		return err
	}
	c.ref, c.key = d.ID, t.Key
	if err := c.emit(event{seq: seq, typ: "decision.picked", entity: "decision", entityID: d.ID, place: t.place(), data: core.EventData{Row: d, Key: &t.Key}}); err != nil {
		return err
	}
	// Answered, the question asks nothing of anyone any more; and the one
	// who answered has acted on the task.
	if err := c.readQuestion(d); err != nil {
		return err
	}
	if err := c.readWrittenOn(t.ThreadID, before); err != nil {
		return err
	}
	if err := c.watch(c.actor.UserID, t.Kind(), t.ID); err != nil {
		return err
	}
	text := answerText(d)
	// The answer is in, so the next move is the asker's.
	asker, err := c.hearsAnswer(d, t)
	if err != nil {
		return err
	}
	if !told {
		if err := c.notifyTask(asker, core.NotePicked, t, about{entity: "decision", id: d.ID, text: text}); err != nil {
			return err
		}
	}
	if _, err := c.memberRef("id", d.CreatedBy); isRefusal(err) {
		return nil // the asker left the workspace
	} else if err != nil {
		return err
	}
	// Other open questions on the task keep it with whoever must answer them.
	if n, err := c.tx.Count(c.ctx, "decisions", store.Eq("thread_id", t.ThreadID), store.Eq("state", core.StateOpen), store.Live,
		store.Eq("asked_id", c.actor.UserID)); err != nil || n > 0 {
		return err
	}
	if told { // what was approved is under way: nobody is waited for
		return c.waitOn(t, "", "")
	}
	return c.waitOn(t, d.CreatedBy, "answered: "+snippet(text, 80))
}

// hearsAnswer is who is told the answer to question d on t: the one who
// asked it; for an agent's question in a chat, the agent that answers
// there now.
func (c *cx) hearsAnswer(d core.Decision, t Work) (string, error) {
	if !t.IsChat() || d.CreatedBy == t.Chat.AgentID || t.Chat.AgentID == "" {
		return d.CreatedBy, nil
	}
	if agent, err := c.isAgent(d.CreatedBy); err != nil || !agent {
		return d.CreatedBy, err
	}
	return t.Chat.AgentID, nil
}

// answerText is a question's answer in words: the option picked, or the
// outcome, and the note.
func answerText(d core.Decision) string {
	text := d.Outcome
	for _, o := range d.Options {
		if o.ID == d.PickedOptionID {
			text = o.Label
		}
	}
	if d.OutcomeNote != "" {
		text += ": " + d.OutcomeNote
	}
	return text
}

// waitSetBy is the wait the last write of question d left on its task, as
// that write set it: on the one asked while it is open (asked, or found
// unclear), on the asker once an answer sent it back. A wait that is not
// that one, whom and note alike, another write set.
func waitSetBy(d core.Decision) (userID, note string) {
	switch {
	case d.State == core.StateOpen && d.UnclearNote != "":
		return d.AskedID, "unclear: " + snippet(d.UnclearNote, 80)
	case d.State == core.StateOpen:
		return d.AskedID, "answer: " + snippet(d.Question, 80)
	case d.State == core.StateSentBack:
		return d.CreatedBy, "answered: " + snippet(answerText(d), 80)
	}
	return "", ""
}

// mayAnswer says whether the actor may answer a decision.
func (c *cx) mayAnswer(d core.Decision) error {
	// The first answer stands. A second one is refused, not merged.
	if d.State == core.StateNotNeeded {
		return conflictErr("this question was closed as no longer needed; open a new one to ask again")
	}
	if d.State != core.StateOpen {
		return conflictErr("this decision was already answered (%s); open a new one to ask again", d.State)
	}
	if d.CreatedBy == c.actor.UserID {
		return forbidden("you asked this question, so someone else has to answer it")
	}
	if d.Kind == core.DecisionApproval && d.Action != "" && !c.system {
		// An approval for a change is given by a person who could make the
		// change, and, when it was asked of someone, by them. Whether the
		// approver reaches what the change touches is held when it is used
		// (checkApproval).
		if c.actor.Kind != core.KindPerson {
			return forbidden("an approval for a change is a person's to give, not an agent's")
		}
		if d.AskedID != "" && d.AskedID != c.actor.UserID {
			return forbidden("this approval was asked of someone else; only they can give it")
		}
		if h, ok := handlers[d.Action]; ok && !c.actor.Role.AtLeast(h.min) {
			return forbidden("%s needs the %s role, so a %s cannot approve it", d.Action, h.min, c.actor.Role)
		}
	}
	if c.actor.Kind == core.KindAgent && d.AskedID != "" && d.AskedID != c.actor.UserID {
		return forbidden("this question was asked of someone else")
	}
	return nil
}

// pickedOption is the id of the option an answer names: by its position
// starting at 1, its id or its label. Naming none gives "".
func pickedOption(d core.Decision, option any) (string, error) {
	optionID := ""
	switch o := option.(type) {
	case nil:
	case float64:
		if o < 1 || int(o) > len(d.Options) {
			return "", invalid("option", "option is a position, 1 to %d, an option id or a label", len(d.Options))
		}
		optionID = d.Options[int(o)-1].ID
	case string:
		for _, opt := range d.Options {
			if opt.ID == o || strings.EqualFold(opt.Label, o) {
				optionID = opt.ID
			}
		}
		// A position written as text ("2") is a position still.
		if n, err := strconv.Atoi(strings.TrimSpace(o)); optionID == "" && err == nil && n >= 1 && n <= len(d.Options) {
			optionID = d.Options[n-1].ID
		}
		if optionID == "" && o != "" {
			labels := make([]string, len(d.Options))
			for i, opt := range d.Options {
				labels[i] = opt.Label
			}
			return "", &Error{Code: CodeInvalid, Field: "option", Message: "that is not one of this decision's options", Allowed: labels, Nearest: nearest(o, labels)}
		}
	default:
		return "", invalid("option", "option is a position, an option id or a label")
	}
	return optionID, nil
}

// pickOutcome works out how a decision is answered and the state that
// leaves it in: picked, or sent back to the asker.
func pickOutcome(d core.Decision, a decisionPickArgs, optionID string) (outcome, state string, err error) {
	if d.Kind == core.DecisionApproval {
		return approvalOutcome(a.Outcome, optionID)
	}
	return choiceOutcome(d, a, optionID)
}

// approvalOutcome is pickOutcome for an approval: approved, or declined
// and sent back.
func approvalOutcome(outcome, optionID string) (string, string, error) {
	if optionID != "" {
		return "", "", invalid("option", "an approval has no options")
	}
	switch outcome {
	case core.OutcomeApproved:
		return outcome, core.StatePicked, nil
	case core.OutcomeDeclined:
		return outcome, core.StateSentBack, nil
	}
	return "", "", &Error{Code: CodeInvalid, Field: "outcome", Message: "an approval is answered approved or declined",
		Allowed: []string{core.OutcomeApproved, core.OutcomeDeclined}}
}

// choiceOutcome is pickOutcome for a choice: an option as it is or with
// changes, or none and sent back.
func choiceOutcome(d core.Decision, a decisionPickArgs, optionID string) (string, string, error) {
	outcome := a.Outcome
	if outcome == "" && optionID != "" {
		outcome = core.OutcomeAsIs
		if strings.TrimSpace(a.Note) != "" {
			outcome = core.OutcomeWithChanges
		}
	}
	switch outcome {
	case core.OutcomeAsIs, core.OutcomeWithChanges:
		if optionID == "" {
			return "", "", &Error{Code: CodeInvalid, Field: "option", Message: "say which option: its position, id or label", Allowed: optionIDs(d)}
		}
		if outcome == core.OutcomeWithChanges && strings.TrimSpace(a.Note) == "" {
			return "", "", invalid("note", "\"with_changes\" needs a note saying what to change")
		}
		return outcome, core.StatePicked, nil
	case core.OutcomeNone:
		if optionID != "" {
			return "", "", invalid("option", "outcome \"none\" picks no option")
		}
		return outcome, core.StateSentBack, nil
	}
	return "", "", &Error{Code: CodeInvalid, Field: "outcome", Message: "a choice is answered with an option, or sent back",
		Allowed: []string{core.OutcomeAsIs, core.OutcomeWithChanges, core.OutcomeNone}}
}

type decisionUnclearArgs struct {
	ID   string `json:"id" quadit:"required"`
	Note string `json:"note" quadit:"required,handler"` // what is unclear, in one line
}

// decisionUnclear is the asker saying the answer does not settle the
// question. The decision opens again and goes back to whoever answered.
func decisionUnclear(c *cx, a decisionUnclearArgs) error {
	before := c.tx.Seq()
	d, t, err := c.decisionTask(a.ID)
	if err != nil {
		return err
	}
	if err := notMerge(d); err != nil {
		return err
	}
	if d.CreatedBy != c.actor.UserID {
		return forbidden("only the one who asked can say the answer is unclear")
	}
	if d.State == core.StateOpen || d.State == core.StateNotNeeded {
		return conflictErr("this decision has no answer to find unclear")
	}
	if p, is := proposals[d.Action]; is {
		return p.fixed
	}
	if strings.TrimSpace(a.Note) == "" {
		return invalid("note", "say in one line what is unclear")
	}
	answerer := d.DecidedBy
	seq := c.tx.NextSeq()
	if _, err := c.tx.Update(c.ctx, "decisions", map[string]any{"state": core.StateOpen, "unclear_note": a.Note, "asked_id": answerer,
		"picked_option_id": "", "outcome": "", "outcome_note": "", "decided_by": "", "decided_at": 0, "updated_at": c.at, "updated_seq": seq}, store.Eq("id", d.ID)); err != nil {
		return err
	}
	prev := core.Answer{PickedOptionID: d.PickedOptionID, Outcome: d.Outcome, OutcomeNote: d.OutcomeNote, DecidedBy: d.DecidedBy}
	d.State, d.UnclearNote, d.AskedID, d.PickedOptionID, d.Outcome, d.OutcomeNote, d.DecidedBy, d.DecidedAt, d.UpdatedSeq = core.StateOpen, a.Note, answerer, "", "", "", "", 0, seq
	if err := c.touchWork(t, seq); err != nil {
		return err
	}
	c.ref, c.key = d.ID, t.Key
	if err := c.emit(event{seq: seq, typ: "decision.unclear", entity: "decision", entityID: d.ID, place: t.place(), data: core.EventData{Row: d, Key: &t.Key, Previous: &prev}}); err != nil {
		return err
	}
	if err := c.notifyTask(answerer, core.NoteUnclear, t, about{entity: "decision", id: d.ID, text: a.Note}); err != nil {
		return err
	}
	if err := c.readWrittenOn(t.ThreadID, before); err != nil {
		return err
	}
	return c.waitOn(t, answerer, "unclear: "+snippet(a.Note, 80))
}

type decisionCloseArgs struct {
	ID   string `json:"id" quadit:"required"`
	Note string `json:"note"` // why it is no longer needed, in a line or two
}

// decisionClose settles a question that is no longer needed, open or sent
// back, and keeps it in the history: by the member who asked it, the
// member it is asked of, or an admin. A question closed already is closed; an answered one is refused.
// The asker is told when someone else closes it.
func decisionClose(c *cx, a decisionCloseArgs) error {
	before := c.tx.Seq()
	d, t, err := c.decisionTask(a.ID)
	if err != nil {
		return err
	}
	if err := notMerge(d); err != nil {
		return err
	}
	// Who may not write in the task's project learns nothing of the question.
	if err := c.mayWriteIn(t.ProjectID); err != nil {
		return err
	}
	if err := c.mayClose(d); err != nil {
		return err
	}
	switch d.State {
	case core.StateNotNeeded:
		c.ref, c.key = d.ID, t.Key
		return nil
	case core.StatePicked:
		return conflictErr("this decision was already answered; it stays as it was")
	}
	if err := c.proposalGone(d); err != nil {
		return err
	}
	waitedOn, waitNote := waitSetBy(d)
	if err := c.closeQuestion(&d, t, strings.TrimSpace(a.Note)); err != nil {
		return err
	}
	// The asker hears it from someone else. Only a note is words for
	// them (the item is addressed); without one it is news, and starts no
	// run of an agent's.
	if d.CreatedBy != c.actor.UserID {
		note := strings.TrimSpace(a.Note)
		text := "no longer needed"
		if note != "" {
			text += ": " + note
		}
		if err := c.notify(d.CreatedBy, core.NoteNotNeeded, taskNote(t, about{entity: "decision", id: d.ID, text: text}, note != "")); err != nil {
			return err
		}
	}
	if err := c.readWrittenOn(t.ThreadID, before); err != nil {
		return err
	}
	// The wait this question set goes with it; any other stays.
	if t.Task == nil || waitedOn == "" || t.Task.WaitingOnID != waitedOn || t.Task.WaitingOnNote != waitNote {
		return nil
	}
	return c.setWaitingOn(*t.Task, "", "")
}

// mayClose says whether the actor may close a question: the member who
// asked it, the member it is asked of, or an admin.
func (c *cx) mayClose(d core.Decision) error {
	if d.CreatedBy == c.actor.UserID || d.AskedID == c.actor.UserID || c.actor.Role.AtLeast(core.RoleAdmin) || c.system {
		return nil
	}
	return forbidden("only the one who asked, the one asked or an admin can close a question")
}

// closeQuestion settles the question d of task t as no longer needed, by
// the actor, with note (may be empty): it stays in the history, says who
// closed it and when (decided_by, decided_at), and the items that asked it
// of someone are read. It has no answer (outcome). A note replaces what an
// answer that sent it back said (outcome_note); with none, those words stay
// as the reason.
func (c *cx) closeQuestion(d *core.Decision, t Work, note string) error {
	seq := c.tx.NextSeq()
	if note != "" {
		d.OutcomeNote = note
	}
	set := map[string]any{"state": core.StateNotNeeded, "outcome": "", "outcome_note": d.OutcomeNote, "decided_by": c.actor.UserID, "decided_at": c.at,
		"unclear_note": "", "updated_at": c.at, "updated_seq": seq}
	if _, err := c.tx.Update(c.ctx, "decisions", set, store.Eq("id", d.ID)); err != nil {
		return err
	}
	d.State, d.Outcome, d.DecidedBy, d.DecidedAt, d.UnclearNote, d.UpdatedAt, d.UpdatedSeq = core.StateNotNeeded, "", c.actor.UserID, c.at, "", c.at, seq
	if err := c.touchWork(t, seq); err != nil {
		return err
	}
	c.ref, c.key = d.ID, t.Key
	if d.Kind == core.DecisionMerge {
		if err := fillMerge(c.ctx, c.tx, d); err != nil {
			return err
		}
	}
	if err := c.emit(event{seq: seq, typ: "decision.closed", entity: "decision", entityID: d.ID, place: t.place(), data: core.EventData{Row: *d, Key: &t.Key}}); err != nil {
		return err
	}
	return c.readQuestion(*d)
}

// settleQuestions closes as no longer needed the questions of task t in
// the states given whose asker is askedBy ("" for any).
func (c *cx) settleQuestions(t Work, states []string, askedBy string) error {
	// A merge decision is settled by its own acts and its tree's end (2.7).
	conds := []store.Cond{store.Eq("thread_id", t.ThreadID), store.In("state", states), store.Ne("kind", core.DecisionMerge), store.Live}
	if askedBy != "" {
		conds = append(conds, store.Eq("created_by", askedBy))
	}
	var hanging []core.Decision
	if err := c.tx.List(c.ctx, &hanging, store.Q{Where: conds, Order: "created_seq"}); err != nil {
		return err
	}
	ref, key := c.ref, c.key
	for i := range hanging {
		if proposals[hanging[i].Action].outlives {
			continue // the next proposal settles it
		}
		// Its event carries it whole, as an answer's does.
		if err := c.loadOptions(&hanging[i]); err != nil {
			return err
		}
		if err := c.proposalGone(hanging[i]); err != nil {
			return err
		}
		if err := c.closeQuestion(&hanging[i], t, ""); err != nil {
			return err
		}
	}
	c.ref, c.key = ref, key
	return nil
}

// settleClosedTask settles what hangs on a task that moved to a done or
// canceled status: its open and sent-back questions are no longer needed.
// (setStatus clears whom it waits on.)
func (c *cx) settleClosedTask(t core.Task) error {
	return c.settleQuestions(TaskWork(t), []string{core.StateOpen, core.StateSentBack}, "")
}

// settleSentBack settles the actor's questions on task or chat t whose answer was
// sent back to them, once they move on: they ask again, or post a result.
func (c *cx) settleSentBack(t Work) error {
	return c.settleQuestions(t, []string{core.StateSentBack}, c.actor.UserID)
}

func decisionDelete(c *cx, a idArgs) error {
	d, t, err := c.decisionTask(a.ID)
	if err != nil {
		return err
	}
	if err := notMerge(d); err != nil {
		return err
	}
	if d.CreatedBy != c.actor.UserID && !c.actor.Role.AtLeast(core.RoleAdmin) {
		return forbidden("only the one who asked, or an admin, can delete a decision")
	}
	if err := c.proposalGone(d); err != nil {
		return err
	}
	if err := c.tx.Unindex(c.ctx, d.ID); err != nil {
		return err
	}
	if err := c.trash(target{table: "decisions", entity: "decision", id: d.ID, place: t.place(), extra: core.EventData{Key: &t.Key}}); err != nil {
		return err
	}
	// Taken back, the question asks nothing of anyone any more.
	if err := c.readQuestion(d); err != nil {
		return err
	}
	return c.touchWork(t, c.tx.Seq())
}

// decisionRestore takes a decision back out of the trash, as it was.
func decisionRestore(c *cx, a idArgs) error {
	var d core.Decision
	if a.ID == "" {
		return invalid("id", "id is required")
	}
	if err := c.tx.Get(c.ctx, &d, store.Eq("id", a.ID)); err != nil {
		if e, ok := errors.AsType[*Error](missing(err, "decision", a.ID)); ok {
			e.Field = "id"
			return e
		}
		return err
	}
	// Out of reach is as not there, in the decision's words: nothing of
	// its task or chat is named.
	o, err := c.ownerInReach(d.ThreadID, "decision", a.ID)
	if err != nil {
		return err
	}
	if err := notMerge(d); err != nil {
		return err
	}
	t := o.work
	c.ref, c.key = d.ID, t.Key
	if d.DeletedAt == 0 {
		return nil // not in the trash: nothing to do
	}
	if t.DeletedAt != 0 {
		return conflictErr("%s is in the trash; restore the %s first", t.Key, t.Kind())
	}
	if d.CreatedBy != c.actor.UserID && !c.actor.Role.AtLeast(core.RoleAdmin) {
		return forbidden("only the one who asked, or an admin, can restore a decision")
	}
	seq := c.tx.NextSeq()
	if _, err := c.tx.Update(c.ctx, "decisions", map[string]any{"deleted_at": int64(0), "updated_seq": seq}, store.Eq("id", d.ID)); err != nil {
		return err
	}
	d.DeletedAt, d.UpdatedSeq = 0, seq
	if err := c.loadOptions(&d); err != nil {
		return err
	}
	if err := c.indexDecision(d, t); err != nil {
		return err
	}
	if err := c.touchWork(t, seq); err != nil {
		return err
	}
	// The whole decision goes out again: a copy that dropped it has it back.
	return c.emit(event{seq: seq, typ: "decision.restored", entity: "decision", entityID: d.ID, place: t.place(), data: core.EventData{Row: d, Key: &t.Key}})
}

func hasOption(d core.Decision, optionID string) bool {
	for _, o := range d.Options {
		if o.ID == optionID {
			return optionID != ""
		}
	}
	return false
}

func optionIDs(d core.Decision) []string {
	out := make([]string, len(d.Options))
	for i, o := range d.Options {
		out[i] = o.ID
	}
	return out
}

// decisionOnTask resolves "KEY" or "KEY#N" to a decision's id, KEY a
// task's or a chat's (C-3).
func (c *cx) decisionOnTask(ref string) (string, error) {
	key, nth, numbered := strings.Cut(ref, "#")
	var t Work
	if _, chat := core.ChatNumber(key); chat {
		ch, err := c.chat("id", key)
		if err != nil {
			return "", err
		}
		t = ChatWork(ch)
	} else {
		task, err := c.task("id", key)
		if err != nil {
			return "", err
		}
		t = TaskWork(task)
	}
	var ds []core.Decision
	if err := c.tx.List(c.ctx, &ds, store.Q{Where: []store.Cond{store.Eq("thread_id", t.ThreadID), store.Live}, Order: "created_at"}); err != nil {
		return "", err
	}
	if numbered {
		n, err := strconv.Atoi(nth)
		if err != nil || n < 1 || n > len(ds) {
			return "", invalid("id", "%s has %d decisions; %q is not one of them", t.Key, len(ds), ref)
		}
		return ds[n-1].ID, nil
	}
	var open []core.Decision
	for _, d := range ds {
		if d.State == core.StateOpen {
			open = append(open, d)
		}
	}
	switch {
	case len(open) == 1:
		return open[0].ID, nil
	case len(ds) == 1:
		return ds[0].ID, nil
	case len(ds) == 0:
		return "", invalid("id", "%s has no decisions", t.Key)
	}
	return "", invalid("id", "%s has %d decisions, %d of them open; say which with %s#1, %s#2, …", t.Key, len(ds), len(open), t.Key, t.Key)
}

// decisionText is what search finds a decision by besides its question:
// its details, and each option's label and description, a line each.
func decisionText(details string, options []core.Option) string {
	var b strings.Builder
	b.WriteString(details)
	for _, o := range options {
		b.WriteString("\n" + o.Label + " " + o.Description)
	}
	return b.String()
}
