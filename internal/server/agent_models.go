// The programs, models and reasoning levels agents work with: what each
// agent is set to and what each program offers (/agents/models), and what
// was chosen for one task, in words.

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

// programOffers is what one program offers that work can be done with: one
// found on the server's computer, or that an agent is set to.
type programOffers struct {
	Program string       `json:"program"`
	Models  []core.Model `json:"models"`
}

// programs are the programs Quadit knows, by name.
func (who *viewer) programs(ctx context.Context) ([]core.Program, error) {
	var all []core.Program
	err := who.db.List(ctx, &all, store.Q{Order: "program"})
	return all, err
}

// handleListAgentModels lists what the agents work with, and could.
func (s *Server) handleListAgentModels(x *c) error {
	names, err := x.names(x.ctx())
	if err != nil {
		return err
	}
	there, err := x.programs(x.ctx())
	if err != nil {
		return err
	}
	agents, programs := []agentRunsOn{}, []programOffers{}
	for _, m := range names.members {
		if m.Kind != core.KindAgent || m.Program == "" || m.RemovedAt != 0 || m.SuspendedAt != 0 {
			continue
		}
		agents = append(agents, agentRunsOn{Handle: "@" + m.Handle, Name: m.Name, Program: m.Program, Model: m.Model, Effort: m.Effort})
	}
	for _, p := range there {
		if !p.Found && !slices.ContainsFunc(agents, func(a agentRunsOn) bool { return a.Program == p.Program }) {
			continue
		}
		programs = append(programs, programOffers{p.Program, append([]core.Model{}, p.Models...)})
	}
	slices.SortFunc(agents, func(a, b agentRunsOn) int { return cmp.Compare(a.Handle, b.Handle) })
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
		fmt.Fprintf(&b, "\nprogram=%s, model=ID with the effort= each takes, the lightest first:\n", p.Program)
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

// chosenText is what was chosen for some work, "" for nothing.
func chosenText(c core.ModelChoice) string {
	var said []string
	for _, part := range [][2]string{{"program", c.Program}, {"model", c.Model}, {"effort", c.Effort}} {
		if part[1] != "" {
			said = append(said, part[0]+" "+part[1])
		}
	}
	return strings.Join(said, ", ")
}

// worksWithText is what was chosen for t's agent to work with, who chose
// it, and what comes of it where that differs; "" when nothing was.
func (who *viewer) worksWithText(ctx context.Context, t core.Task, names *nameLookup) (string, error) {
	chosen := chosenText(t.Chosen())
	if chosen == "" {
		return "", nil
	}
	out := chosen + ", chosen by " + names.handle(t.ModelBy)
	agent := names.members[t.AssigneeID]
	if agent.Program == "" {
		return out, nil
	}
	there, err := who.programs(ctx)
	if err != nil {
		return "", err
	}
	models := map[string][]core.Model{}
	for _, p := range there {
		models[p.Program] = p.Models
	}
	works := core.Works(models, agent, t.Chosen())
	if t.Model != "" && works.Model != t.Model {
		out += "; " + works.Program + " has no such model, so it works with " + cmp.Or(works.Model, "its default")
	}
	if t.Effort != "" && works.Effort != t.Effort {
		if works.Effort == "" {
			out += "; that model has no such level, so works at its own"
		} else {
			out += "; that model has no such level, so works at " + works.Effort
		}
	}
	return out, nil
}
