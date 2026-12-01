package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestTheServerNamesTheScaleOfAProjectThatEstimates: turning estimates on
// without a scale starts on Fibonacci, at creation too; a project that
// estimated before scales (none named) keeps any whole number, now named;
// a scale named is kept; one unknown is refused with the names.
func TestTheServerNamesTheScaleOfAProjectThatEstimates(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		settings := func(projectID string) core.ProjectSettings {
			t.Helper()
			if s := w.project(projectID).Settings; s != nil {
				return *s
			}
			return core.ProjectSettings{}
		}

		made := w.do(w.owner.ID, "project.create", M{"key": "NEW", "name": "Made estimating", "settings": M{"estimates": true}}).Ref
		if got := settings(made).EstimateScale; got != core.ScaleFibonacci {
			t.Errorf("a project made estimating is on %q", got)
		}

		turned := w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"}).Ref
		w.do(w.owner.ID, "project.update", M{"id": "SVA", "settings": M{"cycles": true}})
		if got := settings(turned).EstimateScale; got != "" {
			t.Errorf("a project that does not estimate was given the scale %q", got)
		}
		w.do(w.owner.ID, "project.update", M{"id": "SVA", "settings": M{"estimates": true}})
		if got := settings(turned).EstimateScale; got != core.ScaleFibonacci {
			t.Errorf("turning estimates on starts on %q", got)
		}

		// A project that estimated before there were scales.
		older := w.do(w.owner.ID, "project.create", M{"key": "OLD", "name": "Older"}).Ref
		if _, err := w.db().Update(context.Background(), "projects", map[string]any{"settings": `{"estimates":true}`}, store.Eq("id", older)); err != nil {
			t.Fatal(err)
		}
		w.do(w.owner.ID, "project.update", M{"id": "OLD", "settings": M{"estimates": true, "cycles": true}})
		if got := settings(older).EstimateScale; got != core.ScalePoints {
			t.Errorf("a project that estimated before scales is now on %q", got)
		}

		w.do(w.owner.ID, "project.update", M{"id": "OLD", "settings": M{"estimates": true, "estimate_scale": "TShirt"}})
		if got := settings(older).EstimateScale; got != core.ScaleTShirt {
			t.Errorf("a scale named is stored as %q", got)
		}
		e := w.refused(engine.CodeInvalid, w.owner.ID, "project.update", M{"id": "OLD", "settings": M{"estimates": true, "estimate_scale": "fibonaci"}})
		if e.Field != "settings" || !slices.Equal(e.Allowed, core.EstimateScales) || e.Nearest != core.ScaleFibonacci {
			t.Errorf("an unknown scale: %+v", e)
		}
	})
}

// TestEstimateOptionsAreKeptWhileEstimatesAreOff: turning estimates off
// keeps the scale and its options as sent, and turning them on again with
// them brings them back.
func TestEstimateOptionsAreKeptWhileEstimatesAreOff(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		options := M{"estimate_scale": "linear", "estimate_extended": true, "estimate_zero": true, "estimate_ignore_unestimated": true}
		with := func(estimates bool) M {
			s := M{"estimates": estimates}
			maps.Copy(s, options)
			return s
		}
		pid := w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien", "settings": with(true)}).Ref
		w.do(w.owner.ID, "project.update", M{"id": "SVA", "settings": with(false)})
		want := core.ProjectSettings{EstimateScale: core.ScaleLinear, EstimateExtended: true, EstimateZero: true, EstimateIgnoreUnestimated: true}
		if got := *w.project(pid).Settings; got != want {
			t.Fatalf("estimates off keep %+v, want %+v", got, want)
		}
		w.do(w.owner.ID, "project.update", M{"id": "SVA", "settings": with(true)})
		want.Estimates = true
		if got := *w.project(pid).Settings; got != want {
			t.Fatalf("estimates on again have %+v, want %+v", got, want)
		}
	})
}

// TestAnAgentOfAnAdminNamesAndDressesAProject: an agent whose responsible
// person is an admin changes a project's name, icon (a custom emoji too),
// color, description and lead, as itself; its key, settings, archiving
// and anything else stay with admins. An agent of a plain member, of a
// suspended admin, or with a read-only credential changes nothing, nor one
// that cannot reach the project; people are held to their role as before.
func TestAnAgentOfAnAdminNamesAndDressesAProject(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		pid := w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"}).Ref
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		coder := w.agent("coder") // the owner answers for it
		w.do(coder, "emoji.create", M{"name": "acme-logo", "file": w.uploaded(coder, "acme.png", "image/png", 10)})

		t.Run("its name, icon and description, as itself", func(t *testing.T) {
			res := w.do(coder, "project.update", M{"id": "SVA", "name": "Samurai", "icon": ":acme-logo:", "description": "The game", "color": "#ff0000", "lead": "@coder"})
			p := w.project(pid)
			if p.Name != "Samurai" || !strings.HasPrefix(p.Icon, core.CustomEmojiIcon) || p.Description != "The game" || p.Color != "#ff0000" || p.LeadID != coder {
				t.Errorf("the project is %+v", p)
			}
			if len(res.Events) == 0 || res.Events[0].ActorID != coder {
				t.Errorf("the events are %+v", res.Events)
			}
			w.do(coder, "project.update", M{"id": "SVA", "icon": "🦁"})
			if got := w.project(pid).Icon; got != "🦁" {
				t.Errorf("an emoji icon is kept as %q", got)
			}
		})
		t.Run("nothing else", func(t *testing.T) {
			for _, args := range []M{
				{"id": "SVA", "key": "SAM"},
				{"id": "SVA", "name": "Both", "settings": M{"cycles": true}},
				{"id": "SVA", "archived": true},
				{"id": "SVA", "rank": "a"},
				{"id": "SVA", "KEY": "SAM"},
			} {
				e := w.refused(engine.CodeForbidden, coder, "project.update", args)
				if !strings.Contains(e.Message, "name, icon, color, description, lead") {
					t.Errorf("%v is refused with %q", args, e.Message)
				}
			}
			w.refused(engine.CodeForbidden, coder, "project.delete", M{"id": "SVA"})
			w.refused(engine.CodeForbidden, coder, "project.create", M{"key": "NEW", "name": "New"})
			if p := w.project(pid); p.Key != "SVA" || p.Name != "Samurai" || p.ArchivedAt != 0 {
				t.Errorf("the project is %+v", p)
			}
		})
		t.Run("not with a read-only credential, nor in a project it cannot reach", func(t *testing.T) {
			raw, _ := json.Marshal(M{"id": "SVA", "name": "Read only"})
			if _, err := w.e.Apply(context.Background(), w.ws.ID, engine.Actor{UserID: coder, ReadOnly: true}, engine.Change{ID: id.New(), Type: "project.update", Args: raw}); err == nil {
				t.Error("a read-only credential renamed the project")
			}
			w.do(w.owner.ID, "agent.update", M{"id": "@coder", "scope": M{"projects": []string{"OPS"}}})
			w.refused(engine.CodeForbidden, coder, "project.update", M{"id": "SVA", "name": "Out of reach"})
			w.do(coder, "project.update", M{"id": "OPS", "name": "Ops"})
			w.do(w.owner.ID, "agent.update", M{"id": "@coder", "scope": nil})
		})
		t.Run("not when its person is a plain member", func(t *testing.T) {
			w.person("bob")
			helper := w.do(w.owner.ID, "agent.create", M{"name": "Helper", "handle": "helper", "responsible": "@bob"}).Ref
			w.refused(engine.CodeForbidden, helper, "project.update", M{"id": "SVA", "name": "Bob's"})
		})
		t.Run("not when its person is suspended or an admin no more", func(t *testing.T) {
			w.person("ann")
			w.do(w.owner.ID, "member.update", M{"id": "@ann", "role": "admin"})
			scribe := w.do(w.owner.ID, "agent.create", M{"name": "Scribe", "handle": "scribe", "responsible": "@ann"}).Ref
			w.do(scribe, "project.update", M{"id": "SVA", "description": "Ann's"})
			w.do(w.owner.ID, "member.update", M{"id": "@ann", "suspended": true})
			w.refused(engine.CodeForbidden, scribe, "project.update", M{"id": "SVA", "description": "Suspended"})
			w.do(w.owner.ID, "member.update", M{"id": "@ann", "suspended": false, "role": "member"})
			w.refused(engine.CodeForbidden, scribe, "project.update", M{"id": "SVA", "description": "Demoted"})
			w.do(w.owner.ID, "member.update", M{"id": "@ann", "role": "admin"})
			w.do(w.owner.ID, "member.remove", M{"id": "@ann"})
			w.refused(engine.CodeForbidden, scribe, "project.update", M{"id": "SVA", "description": "Gone"})
			if got := w.project(pid).Description; got != "Ann's" {
				t.Errorf("the description is %q", got)
			}
		})
		t.Run("not when its person's account is deleted", func(t *testing.T) {
			dee := w.person("dee")
			w.do(w.owner.ID, "member.update", M{"id": "@dee", "role": "admin"})
			clerk := w.do(w.owner.ID, "agent.create", M{"name": "Clerk", "handle": "clerk", "responsible": "@dee"}).Ref
			if _, err := st.Update(context.Background(), "users", map[string]any{"deleted_at": 1}, store.Eq("id", dee)); err != nil {
				t.Fatal(err)
			}
			w.refused(engine.CodeForbidden, clerk, "project.update", M{"id": "SVA", "description": "Deleted"})
		})
		t.Run("never for a helper made for a task", func(t *testing.T) {
			w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Boss"})
			helper := w.do(coder, "agent.create", M{"name": "Inker", "handle": "inker", "task": "SVA-1"}).Ref
			w.refused(engine.CodeForbidden, helper, "project.update", M{"id": "SVA", "name": "Inked"})
		})
		t.Run("people as before", func(t *testing.T) {
			w.refused(engine.CodeForbidden, w.person("cat"), "project.update", M{"id": "SVA", "name": "Cat's"})
			w.do(w.owner.ID, "project.update", M{"id": "SVA", "key": "SAM", "settings": M{"cycles": true}})
			if p := w.project(pid); p.Key != "SAM" {
				t.Errorf("the owner's new key is %q", p.Key)
			}
		})
	})
}

// TestAProjectOutOfReachIsNotUpdatedNorNamed: an update that would change
// nothing is refused all the same in a project the credential does not
// reach, and a key that matches nothing suggests only the keys it reaches.
func TestAProjectOutOfReachIsNotUpdatedNorNamed(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		ops := w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"}).Ref
		limited := engine.Actor{UserID: w.owner.ID, Projects: []string{ops}}
		send := func(args M) error {
			raw, _ := json.Marshal(args)
			_, err := w.e.Apply(context.Background(), w.ws.ID, limited, engine.Change{ID: id.New(), Type: "project.update", Args: raw})
			return err
		}
		var e *engine.Error
		if err := send(M{"id": "SVA", "name": "Samurai vs Alien"}); !errors.As(err, &e) || e.Code != engine.CodeForbidden {
			t.Errorf("a no-op update out of reach: %v", err)
		}
		if err := send(M{"id": "SVX", "name": "x"}); !errors.As(err, &e) || e.Code != engine.CodeNotFound || slices.Contains(e.Allowed, "SVA") || !slices.Contains(e.Allowed, "OPS") {
			t.Errorf("a key that matches nothing: %v %+v", err, e)
		}
	})
}

// TestAProjectsLeadMayReadIt: a member limited to other projects is not
// made a project's lead, when it is made or later; one who reaches it is.
func TestAProjectsLeadMayReadIt(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		w.person("dan")
		w.do(w.owner.ID, "member.update", M{"id": "@dan", "scope": M{"projects": []string{"OPS"}}})
		if e := w.refused(engine.CodeInvalid, w.owner.ID, "project.update", M{"id": "SVA", "lead": "@dan"}); e.Field != "lead" {
			t.Errorf("a lead who cannot read the project: %+v", e)
		}
		w.refused(engine.CodeInvalid, w.owner.ID, "project.create", M{"key": "NEW", "name": "New", "lead": "@dan"})
		w.do(w.owner.ID, "project.update", M{"id": "OPS", "lead": "@dan"})
	})
}
