package engine_test

import (
	"context"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestOnlyAnAdminMakesAndChangesAgents: an admin of the workspace makes,
// changes, suspends and removes agents; a member does not, and no agent
// does, whatever its role.
func TestOnlyAnAdminMakesAndChangesAgents(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		bob := w.person("bob") // a member
		lead := w.do(w.owner.ID, "agent.create", M{"program": "claude", "name": "Lead", "handle": "lead", "role": "admin", "scope": M{"needs_approval": []string{}}}).Ref
		w.agent("coder")

		w.refused(engine.CodeForbidden, bob, "agent.create", M{"program": "claude", "name": "Ink", "handle": "ink"})
		w.refused(engine.CodeForbidden, bob, "agent.update", M{"id": "@coder", "name": "Ink"})
		for _, ch := range []struct {
			typ  string
			args M
		}{
			{"agent.create", M{"program": "claude", "name": "Ink", "handle": "ink"}},
			{"agent.update", M{"id": "@coder", "name": "Ink"}},
			{"agent.update", M{"id": "@lead", "name": "Boss"}},
			{"member.update", M{"id": "@coder", "suspended": true}},
			{"member.update", M{"id": "@lead", "role": "member"}},
			{"member.remove", M{"id": "@coder"}},
		} {
			if e := w.refused(engine.CodeForbidden, lead, ch.typ, ch.args); e.Message == "" {
				t.Errorf("an admin agent's %s: %+v", ch.typ, e)
			}
		}
		// An admin agent still changes the people of the workspace.
		w.do(lead, "member.update", M{"id": "@bob", "title": "Artist"})

		w.do(w.owner.ID, "agent.update", M{"id": "@coder", "name": "Ink"})
		w.do(w.owner.ID, "member.update", M{"id": "@coder", "suspended": true})
		w.do(w.owner.ID, "member.remove", M{"id": "@coder"})
	})
}

// TestAnAgentRunsAsAProgram: an agent is made with the program a computer
// starts for it, and optionally the model, the effort and the instructions
// it is given, each held to its form; an admin changes any of them later,
// and gives one to an agent made before agents had a program.
func TestAnAgentRunsAsAProgram(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		t.Run("made with a program", func(t *testing.T) {
			coder := w.do(w.owner.ID, "agent.create", M{"name": "Coder", "handle": "coder", "program": "codex", "model": "gpt-5.5-codex",
				"effort": "high", "instructions": "Write tests first."}).Ref
			m := w.member(coder)
			if m.Program != core.ProgramCodex || m.Model != "gpt-5.5-codex" || m.Effort != "high" || m.Instructions != "Write tests first." {
				t.Fatalf("the new agent runs as %q %q %q %q", m.Program, m.Model, m.Effort, m.Instructions)
			}
			plain := w.do(w.owner.ID, "agent.create", M{"name": "Plain", "handle": "plain", "program": "claude"}).Ref
			if m := w.member(plain); m.Program != core.ProgramClaude || m.Model != "" || m.Effort != "" || m.Instructions != "" {
				t.Fatalf("an agent made with a program alone runs as %+v", m)
			}
		})
		t.Run("each field held to its form", func(t *testing.T) {
			for _, bad := range []struct {
				field string
				args  M
			}{
				{"program", M{"name": "Ink", "handle": "ink"}},
				{"program", M{"name": "Ink", "handle": "ink", "program": "gemini"}},
				{"model", M{"name": "Ink", "handle": "ink", "program": "claude", "model": strings.Repeat("m", 101)}},
				{"model", M{"name": "Ink", "handle": "ink", "program": "claude", "model": "opus\nrm -rf"}},
				{"effort", M{"name": "Ink", "handle": "ink", "program": "claude", "effort": "High"}},
				{"effort", M{"name": "Ink", "handle": "ink", "program": "claude", "effort": strings.Repeat("e", 17)}},
				{"instructions", M{"name": "Ink", "handle": "ink", "program": "claude", "instructions": strings.Repeat("é", 8001)}},
				{"model", M{"name": "Ink", "handle": "ink", "program": "claude", "model": "--dangerously-skip-permissions"}},
				{"effort", M{"name": "Ink", "handle": "ink", "program": "claude", "effort": "-high"}},
				{"instructions", M{"name": "Ink", "handle": "ink", "program": "claude", "instructions": "Be brief.\x00"}},
				{"instructions", M{"name": "Ink", "handle": "ink", "program": "claude", "instructions": "Be \x1b[31mbrief"}},
			} {
				if e := w.refused(engine.CodeInvalid, w.owner.ID, "agent.create", bad.args); e.Field != bad.field {
					t.Errorf("%v is refused on %q, want %q: %v", bad.args, e.Field, bad.field, e)
				}
			}
			w.do(w.owner.ID, "agent.create", M{"name": "Long", "handle": "long", "program": "claude", "model": strings.Repeat("m", 100),
				"effort": strings.Repeat("e", 16), "instructions": strings.Repeat("é", 8000)})
			w.do(w.owner.ID, "agent.create", M{"name": "Lines", "handle": "lines", "program": "claude", "model": "opus-4",
				"instructions": "  - first\n\t- second\n"})
		})
		t.Run("changed by an admin", func(t *testing.T) {
			coder := w.agent("changed")
			w.do(w.owner.ID, "agent.update", M{"id": "@changed", "program": "codex", "model": "gpt-5.5", "effort": "low", "instructions": "Be brief."})
			if m := w.member(coder); m.Program != core.ProgramCodex || m.Model != "gpt-5.5" || m.Effort != "low" || m.Instructions != "Be brief." {
				t.Fatalf("after the update the agent runs as %+v", m)
			}
			w.do(w.owner.ID, "agent.update", M{"id": "@changed", "model": nil, "effort": "", "instructions": nil})
			if m := w.member(coder); m.Program != core.ProgramCodex || m.Model != "" || m.Effort != "" || m.Instructions != "" {
				t.Fatalf("after clearing the agent runs as %+v", m)
			}
			for _, args := range []M{
				{"id": "@changed", "program": ""},
				{"id": "@changed", "program": nil},
				{"id": "@changed", "program": "cursor"},
				{"id": "@changed", "effort": "max!"},
			} {
				w.refused(engine.CodeInvalid, w.owner.ID, "agent.update", args)
			}
		})
		t.Run("an agent from before gets one", func(t *testing.T) {
			old := w.agent("old")
			if _, err := w.db().Update(context.Background(), "members", map[string]any{"program": ""}, store.Eq("user_id", old)); err != nil {
				t.Fatal(err)
			}
			w.do(w.owner.ID, "agent.update", M{"id": "@old", "name": "Old"})
			if m := w.member(old); m.Program != "" || m.Name != "Old" {
				t.Fatalf("an agent with no program, renamed: %+v", m)
			}
			w.do(w.owner.ID, "agent.update", M{"id": "@old", "program": "claude"})
			if m := w.member(old); m.Program != core.ProgramClaude {
				t.Fatalf("the agent from before still runs as %q", m.Program)
			}
		})
	})
}
