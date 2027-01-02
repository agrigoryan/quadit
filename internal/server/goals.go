// An epic's goal as it is read: its promises, how far each is, by which
// tasks, and what the last check of the whole found (engine.GoalOf).

package server

import (
	"context"
	"fmt"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
)

// goalView is an epic's goal. Its promises are those agreed, or, before
// that (AgreedAt 0), those asked.
type goalView struct {
	LeftOut  string `json:"left_out,omitempty"`
	AgreedBy string `json:"agreed_by,omitempty"` // a handle
	AgreedAt int64  `json:"agreed_at,omitempty"`
	Review   string `json:"review,omitempty"` // whether its changes are reviewed, when that was said
	// Asked: a list, the first or a changed one, waits for a person;
	// SentBack: they asked for changes.
	Asked    bool          `json:"asked,omitempty"`
	SentBack bool          `json:"sent_back,omitempty"`
	Promises []promiseView `json:"promises"`
	// Checking: every promise is being checked again, on the task Check;
	// Check is else the last such task. CheckedAt is when that was asked,
	// Rounds how many checks in a row found something broken.
	Checking  bool   `json:"checking,omitempty"`
	Check     string `json:"check,omitempty"`
	CheckedAt int64  `json:"checked_at,omitempty"`
	Rounds    int    `json:"rounds,omitempty"`
	// OnRequest: Quadit checks it no more by itself (core.GoalRounds).
	OnRequest bool `json:"on_request,omitempty"`
}

type promiseView struct {
	core.GoalPromise
	State string `json:"state"` // one of core.PromiseStates
	// Tasks are the keys of the tasks that keep it.
	Tasks []string `json:"tasks,omitempty"`
	Note  string   `json:"note,omitempty"` // what the last check found
	// Files show it.
	Files []attachmentView `json:"files,omitempty"`
	// Last is what the last check found, though work for it began or was
	// merged since, which State, Note and Files go by.
	Last *promiseFound `json:"last,omitempty"`
}

// promiseFound is what a check found of a promise.
type promiseFound struct {
	State string           `json:"state"` // proven, broken or not_checked
	Note  string           `json:"note,omitempty"`
	Files []attachmentView `json:"files,omitempty"`
}

// goalView reads the goal of epic; nil when it has none.
func (who *viewer) goalView(ctx context.Context, epic core.Epic) (*goalView, error) {
	st, err := engine.GoalOf(ctx, who.db, epic, who.now().UnixMilli())
	if err != nil || st == nil {
		return nil, err
	}
	names, err := who.names(ctx)
	if err != nil {
		return nil, err
	}
	g := epic.Goal
	out := &goalView{LeftOut: g.LeftOut, AgreedAt: g.AgreedAt, Review: g.Review, Checking: st.Checking, Promises: []promiseView{}}
	if g.AgreedBy != "" {
		out.AgreedBy = names.handle(g.AgreedBy)
	}
	if g.Asked != nil {
		out.Asked, out.SentBack = !g.Asked.SentBack, g.Asked.SentBack
		if g.Holds() {
			out.LeftOut = g.Asked.LeftOut
		}
	}
	ids := []string{}
	if c := g.Check; c != nil {
		out.CheckedAt, out.Rounds = c.At, c.Round
		ids = append(ids, c.TaskID)
		out.OnRequest = c.Broken() && c.Round >= core.GoalRounds && !st.Checking
	}
	var shown []string
	for _, p := range st.Promises {
		ids = append(ids, p.Tasks...)
		if p.Last != nil && p.Last.MessageID != "" {
			shown = append(shown, p.Last.MessageID)
		}
	}
	tasks, err := store.ListIn[core.Task](ctx, who.db, "id", ids, store.Eq("project_id", epic.ProjectID), store.Live)
	if err != nil {
		return nil, err
	}
	keys := map[string]string{}
	for _, t := range tasks {
		keys[t.ID] = t.Key
	}
	if g.Check != nil {
		out.Check = keys[g.Check.TaskID]
	}
	files := map[string][]attachmentView{}
	if len(shown) > 0 && out.Check != "" { // the check's task is still in this project
		if files, _, err = who.attachments(ctx, store.In("message_id", shown)); err != nil {
			return nil, err
		}
	}
	for _, p := range st.Promises {
		v := promiseView{GoalPromise: p.GoalPromise, State: p.State}
		for _, id := range p.Tasks {
			if key := keys[id]; key != "" {
				v.Tasks = append(v.Tasks, key)
			}
		}
		if l := p.Last; l != nil {
			v.Last = &promiseFound{State: engine.FoundStates[l.Verdict], Note: l.Note, Files: files[l.MessageID]}
		}
		if p.Result != nil {
			v.Note, v.Files = v.Last.Note, v.Last.Files
		}
		out.Promises = append(out.Promises, v)
	}
	return out, nil
}

// handleShowGoal answers an epic's goal, null for none.
func (s *Server) handleShowGoal(x *c) error {
	epic, err := x.epicByRef(x.ctx(), x.r.PathValue("ref"), x.r.URL.Query().Get("project"))
	if err != nil {
		return err
	}
	g, err := x.goalView(x.ctx(), epic)
	if err != nil {
		return err
	}
	return x.ok(map[string]any{"goal": g})
}

// promiseWords say how far a promise is.
var promiseWords = map[string]string{core.PromiseNotStarted: "not started", core.PromiseBuilding: "being built", core.PromiseInReview: "in review",
	core.PromiseBeingFixed: "being fixed", core.PromiseToCheck: "merged, checked with the whole goal", core.PromiseProven: "proven",
	core.PromiseBroken: "broken", core.PromiseNotChecked: "could not be checked"}

// text is the goal as `quadit epic` prints it.
func (g *goalView) text() string {
	var b strings.Builder
	b.WriteString("\n--- goal: ")
	switch {
	case g.AgreedAt != 0:
		fmt.Fprintf(&b, "approved by %s %s", g.AgreedBy, formatTime(g.AgreedAt))
	case g.SentBack:
		b.WriteString("not approved, changes were asked for: propose it again")
	default:
		b.WriteString("waits for a person to approve it; its tasks start after that")
	}
	if g.AgreedAt != 0 && g.Asked {
		b.WriteString("; a changed one waits for a person to approve it")
	} else if g.AgreedAt != 0 && g.SentBack {
		b.WriteString("; of a changed one, more changes were asked for")
	}
	b.WriteString("\n")
	for _, p := range g.Promises {
		fmt.Fprintf(&b, "P%d [%s] %s", p.N, promiseWords[p.State], oneLine(p.Text, 0))
		if p.Proof != "" {
			b.WriteString("  (proof: " + oneLine(p.Proof, 0) + ")")
		}
		if len(p.Tasks) > 0 {
			b.WriteString("  " + strings.Join(p.Tasks, ", "))
		} else if g.AgreedAt != 0 {
			b.WriteString("  no task yet")
		}
		b.WriteString("\n")
		if p.Note != "" {
			b.WriteString("   " + oneLine(p.Note, 1000) + "\n")
		}
		for _, f := range p.Files {
			fmt.Fprintf(&b, "   file: %s %s\n", f.Name, f.URL)
		}
	}
	if g.LeftOut != "" {
		b.WriteString("left out: " + oneLine(g.LeftOut, 0) + "\n")
	}
	switch {
	case g.Checking:
		fmt.Fprintf(&b, "being checked as a whole now, on %s\n", g.Check)
	case g.OnRequest:
		fmt.Fprintf(&b, "%d checks in a row found something broken: Quadit checks it again only when asked (quadit goal check NAME)\n", g.Rounds)
	}
	return b.String()
}

// taskPromises are the lines `quadit show` prints of the goal task t is
// for: the promises it keeps, or, for the goal's check, how to report on
// all of them; "" for none.
func (who *viewer) taskPromises(ctx context.Context, t core.Task) (string, error) {
	if t.EpicID == "" {
		return "", nil
	}
	var epic core.Epic
	there, err := store.Find(ctx, who.db, &epic, store.Eq("id", t.EpicID), store.Live)
	if err != nil || !there || epic.Goal == nil {
		return "", err
	}
	var b strings.Builder
	line := func(p core.GoalPromise) {
		fmt.Fprintf(&b, "P%d: %s", p.N, oneLine(p.Text, 0))
		if p.Proof != "" {
			b.WriteString("  (proof: " + oneLine(p.Proof, 0) + ")")
		}
		b.WriteString("\n")
	}
	g := epic.Goal
	if g.Check != nil && g.Check.TaskID == t.ID {
		fmt.Fprintf(&b, "--- check every promise of “%s” on what is merged now, as its person would use it; change nothing\n", oneLine(epic.Name, 0))
		for _, p := range g.Promises {
			line(p)
		}
		b.WriteString("Say of each: quadit goal check P1 pass|fail|unchecked \"what you did and saw\" file=PATH\n" +
			"(pass: it holds, seen by you now, not taken from a report; fail: how to see it break; unchecked: why you could not. " +
			"Add the picture or video its proof names.) When all are said, close this task: it has nothing to merge.\n")
		return b.String(), nil
	}
	var mine []core.GoalPromise
	for _, p := range g.Known() {
		for _, n := range t.Promises {
			if p.N == n {
				mine = append(mine, p)
			}
		}
	}
	if len(mine) == 0 {
		return "", nil
	}
	fmt.Fprintf(&b, "--- promises of “%s” this task is to keep\n", oneLine(epic.Name, 0))
	for _, p := range mine {
		line(p)
	}
	return b.String(), nil
}
