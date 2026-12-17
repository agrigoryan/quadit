package server_test

import (
	"testing"

	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAWorktreeFolderMergesAndPushes: a worktree folder's computer tells
// whether a chat's agent merges by itself or asks (merge: auto | ask) and
// whether it then pushes (push: after_merge | never); missing or empty
// they are auto and after_merge, the defaults. A folder in place has
// neither, and any other value is refused. The folder shows them where
// it is listed and in the answer.
func TestAWorktreeFolderMergesAndPushes(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Game"})
		var laptop madeComputer
		s.call(t, s.owner, "", "POST", w+"/runners", M{"name": "Laptop"}, 201, &laptop)
		s.call(t, nil, laptop.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 200, nil)
		type folder struct{ Mode, Merge, Push string }
		put := func(body M) folder {
			t.Helper()
			var out struct{ Folder folder }
			s.call(t, nil, laptop.Token, "PUT", w+"/runner/folders/SVA", body, 200, &out)
			listed := s.computers(t, s.owner, "")["Laptop"].Folders
			if len(listed) != 1 || listed[0].Merge != out.Folder.Merge || listed[0].Push != out.Folder.Push {
				t.Fatalf("listed %+v, answered %+v", listed, out.Folder)
			}
			return out.Folder
		}
		if got := put(M{"label": "~/game", "mode": "worktree"}); got != (folder{"worktree", "auto", "after_merge"}) {
			t.Fatalf("by default: %+v", got)
		}
		if got := put(M{"label": "~/game", "mode": "worktree", "merge": "", "push": ""}); got != (folder{"worktree", "auto", "after_merge"}) {
			t.Fatalf("empty: %+v", got)
		}
		if got := put(M{"label": "~/game", "mode": "worktree", "merge": "ask", "push": "never"}); got != (folder{"worktree", "ask", "never"}) {
			t.Fatalf("asked and never: %+v", got)
		}
		if got := put(M{"label": "~/game", "mode": "worktree", "push": "never"}); got != (folder{"worktree", "auto", "never"}) {
			t.Fatalf("pushing only: %+v", got)
		}
		if got := put(M{"label": "~/game", "mode": "in_place"}); got != (folder{"in_place", "", ""}) {
			t.Fatalf("in place: %+v", got)
		}
		for _, bad := range []M{
			{"label": "~/game", "mode": "worktree", "merge": "always"},
			{"label": "~/game", "mode": "worktree", "push": "force"},
			{"label": "~/game", "mode": "in_place", "merge": "auto"},
			{"label": "~/game", "mode": "in_place", "push": "never"},
		} {
			s.call(t, nil, laptop.Token, "PUT", w+"/runner/folders/SVA", bad, 400, nil)
		}
	})
}
