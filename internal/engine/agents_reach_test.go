package engine_test

import (
	"encoding/json"
	"testing"

	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAMergeIsAskedOnlyWithinReach (A1): a person's credential narrowed
// to another project merges nothing of this one, and learns nothing of its
// trees: a task with none, or merged already, is refused all the same.
func TestAMergeIsAskedOnlyWithinReach(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ms := mergeWorld(t, st)
		ms.do(ms.owner.ID, "project.create", M{"key": "GAL", "name": "Galaxy"})
		raw, _ := json.Marshal(M{"task": ms.key, "request_id": id.New()})
		narrowed := engine.Actor{UserID: ms.owner.ID, Projects: []string{ms.projectID("GAL")}}
		_, err := ms.e.Apply(ms.ctx(), ms.ws.ID, narrowed, engine.Change{ID: id.New(), Type: "task.merge", Args: raw})
		if !isCode(err, engine.CodeForbidden) {
			t.Fatalf("a merge outside the credential's projects: %v", err)
		}
		ms.do(ms.owner.ID, "task.create", M{"project": "SVA", "title": "Treeless"})
		raw, _ = json.Marshal(M{"task": "SVA-2", "request_id": id.New()})
		if _, err := ms.e.Apply(ms.ctx(), ms.ws.ID, narrowed, engine.Change{ID: id.New(), Type: "task.merge", Args: raw}); !isCode(err, engine.CodeForbidden) {
			t.Fatalf("a merge of a treeless task outside the credential's projects: %v", err)
		}
		if n, err := ms.db().Count(ms.ctx(), "operations"); err != nil || n != 0 {
			t.Fatalf("operations: %d %v", n, err)
		}
	})
}
