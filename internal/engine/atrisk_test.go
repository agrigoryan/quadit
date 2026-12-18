package engine

import (
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
)

// TestWhatARemovalPutsAtRiskIsCountedByItsMode: each of the runner's
// modes keeps its facts in its own shape; each is counted (commits once
// however many places hold them).
func TestWhatARemovalPutsAtRiskIsCountedByItsMode(t *testing.T) {
	for _, c := range []struct {
		mode, facts string
		want        atRisk
	}{
		{"tree", `{"at_risk":["a","b"],"refs":[{"name":"refs/heads/quadit/SVA-1"},{"name":"refs/worktree/x"}],"staged":["s.go"],` +
			`"conflicts":["s.go"],"working":[{"fact":{"path":"w.go"}}],"untracked":[{"path":"u.txt"}],"admin":[{"path":"hooks/x"}],"branch":{"name":"refs/heads/quadit/SVA-1"}}`,
			atRisk{Commits: 2, Changed: 2, Untracked: 1, Refs: 1}},
		{"folder", `{"folder":{"entries":[{"path":"a"},{"path":"b"},{"path":"c"}]},"branch":{"branch":{"name":"refs/heads/quadit/SVA-1"},"at_risk":["a"]}}`,
			atRisk{Commits: 1, Untracked: 3}},
		{"folder", `{"folder":{"entries":[{"path":"a"}]},"branch":null}`, atRisk{Untracked: 1}},
		{"admin_dir", `{"admin":{"entries":[{"path":"HEAD"}],"at_risk":["a","b"],"refs":[{"name":"refs/bisect/bad"}]},` +
			`"branch":{"branch":{"name":"refs/heads/quadit/SVA-1"},"at_risk":["b","c"]}}`,
			atRisk{Commits: 3, Refs: 1}},
		{"branch", `{"branch":{"name":"refs/heads/quadit/SVA-1"},"at_risk":["a","b"]}`, atRisk{Commits: 2}},
	} {
		inv := &core.Inventory{Mode: c.mode, Facts: []byte(`{"record":{"mode":"` + c.mode + `"},"facts":` + c.facts + `}`)}
		if got := atRiskOf(inv); got == nil || *got != c.want {
			t.Errorf("%s %s: %+v, want %+v", c.mode, c.facts, got, c.want)
		}
	}
}
