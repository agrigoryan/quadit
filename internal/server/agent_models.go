// The models and the reasoning levels agents work with: what each agent is
// set to and what its program offers (/agents/models), and what was chosen
// for one task, in words.

package server

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// agentRunsOn is what one agent works with unless a task says otherwise.
type agentRunsOn struct {
	Handle  string `json:"handle"`
	Name    string `json:"name"`
	Program string `json:"program"`
	// Model and Effort are what it is set to, "" for the program's default.
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

// programOffers is what one program offers.
type programOffers struct {
	Program string       `json:"program"`
	Models  []core.Model `json:"models"`
}

// programModels are the models each program offers, by program.
func (who *viewer) programModels(ctx context.Context) (map[string][]core.Model, error) {
	var programs []core.Program
	if err := who.db.List(ctx, &programs, store.Q{Order: "program"}); err != nil {
		return nil, err
	}
	out := map[string][]core.Model{}
	for _, p := range programs {
		out[p.Program] = p.Models
	}
	return out, nil
}

// handleListAgentModels lists what the agents work with, and could.
func (s *Server) handleListAgentModels(x *c) error {
	names, err := x.names(x.ctx())
	if err != nil {
		return err
	}
	models, err := x.programModels(x.ctx())
	if err != nil {
		return err
	}
	agents, programs := []agentRunsOn{}, []programOffers{}
	for _, m := range names.members {
		if m.Kind != core.KindAgent || m.Program == "" || m.RemovedAt != 0 || m.SuspendedAt != 0 {
			continue
		}
		agents = append(agents, agentRunsOn{Handle: "@" + m.Handle, Name: m.Name, Program: m.Program, Model: m.Model, Effort: m.Effort})
		if !slices.ContainsFunc(programs, func(p programOffers) bool { return p.Program == m.Program }) {
			programs = append(programs, programOffers{m.Program, append([]core.Model{}, models[m.Program]...)})
		}
	}
	slices.SortFunc(agents, func(a, b agentRunsOn) int { return cmp.Compare(a.Handle, b.Handle) })
	slices.SortFunc(programs, func(a, b programOffers) int { return cmp.Compare(a.Program, b.Program) })
	if x.wantText() {
		return x.text(modelsText(agents, programs))
	}
	return x.ok(map[string]any{"agents": agents, "programs": programs})
}

// modelsText is them as text: a line for each agent, then each program's
// models by the id a task takes.
func modelsText(agents []agentRunsOn, programs []programOffers) string {
	if len(agents) == 0 {
		return "no agents"
	}
	var b strings.Builder
	for _, a := range agents {
		fmt.Fprintf(&b, "%s  %s  model: %s  effort: %s\n", a.Handle, a.Program, cmp.Or(a.Model, "default"), cmp.Or(a.Effort, "default"))
	}
	for _, p := range programs {
		fmt.Fprintf(&b, "\n%s, model=ID with the effort= each takes, the lightest first:\n", p.Program)
		if len(p.Models) == 0 {
			b.WriteString("  not known yet: leave the model out\n")
		}
		for _, m := range p.Models {
			fmt.Fprintf(&b, "  %s", m.ID)
			if m.Name != m.ID {
				fmt.Fprintf(&b, " (%s)", m.Name)
			}
			if m.Default {
				b.WriteString(", its default")
			}
			if m.Older {
				b.WriteString(", older")
			}
			b.WriteString(": " + cmp.Or(strings.Join(m.Levels, " "), "no levels") + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// chosenText is a model and a level chosen for some work, "" for neither.
func chosenText(model, effort string) string {
	var said []string
	if model != "" {
		said = append(said, "model "+model)
	}
	if effort != "" {
		said = append(said, "effort "+effort)
	}
	return strings.Join(said, ", ")
}

// worksWithText is what was chosen for t's agent to work with, who chose
// it, and what comes of it where that differs; "" when nothing was.
func (who *viewer) worksWithText(ctx context.Context, t core.Task, names *nameLookup) (string, error) {
	chosen := chosenText(t.Model, t.Effort)
	if chosen == "" {
		return "", nil
	}
	out := chosen + ", chosen by " + names.handle(t.ModelBy)
	agent := names.members[t.AssigneeID]
	if agent.Program == "" {
		return out, nil
	}
	models, err := who.programModels(ctx)
	if err != nil {
		return "", err
	}
	model, effort := core.Works(models[agent.Program], agent, core.ModelChoice{Model: t.Model, Effort: t.Effort})
	if t.Model != "" && model != t.Model {
		out += "; " + names.handle(agent.UserID) + " has no such model, so works with its own"
	}
	if t.Effort != "" && effort != t.Effort {
		if effort == "" {
			out += "; that model has no such level, so works at its own"
		} else {
			out += "; that model has no such level, so works at " + effort
		}
	}
	return out, nil
}
