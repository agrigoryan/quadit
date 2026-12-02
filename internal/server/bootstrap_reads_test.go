package server_test

import (
	"fmt"
	"testing"

	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestTheStartingCopyReadsInBulk: the starting copy of a member kept to
// some projects reads the tasks it may see at once, not one by one for
// every row that hangs on a task; and its second part reads only the
// kinds of row it brings.
func TestTheStartingCopyReadsInBulk(t *testing.T) {
	st := newFaultyStore(testdb.SQLite(t))
	s := newSite(t, st)
	bea, beaID := s.invitedPerson(t)
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
	for i := 1; i <= 30; i++ {
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": fmt.Sprintf("Task %d", i), "assignee": beaID})
		s.change(t, s.owner, "", "task.create", M{"project": "OPS", "title": fmt.Sprintf("Op %d", i)})
		s.change(t, s.owner, "", "relation.add", M{"task": fmt.Sprintf("SVA-%d", i), "type": "relates", "other": fmt.Sprintf("OPS-%d", i)})
		s.change(t, s.owner, "", "watch.set", M{"subject": fmt.Sprintf("SVA-%d", i), "user": beaID})
	}
	s.change(t, s.owner, "", "member.update", M{"id": beaID, "scope": M{"projects": []string{"SVA"}}})

	passing := make(chan struct{})
	close(passing) // the reads go through; they are only counted
	oneByOne := st.faults.arm(fault{op: "get", table: "tasks", hold: passing})
	var copied struct{ Relations []map[string]any }
	s.call(t, bea, "", "GET", w+"/bootstrap", nil, 200, &copied)
	if n := oneByOne(); n > 2 {
		t.Errorf("the tasks were read one by one: %d reads", n)
	}
	if len(copied.Relations) != 30 {
		t.Errorf("%d relations in the copy, want the 30 of the tasks it may see", len(copied.Relations))
	}

	projects := st.faults.arm(fault{op: "list", table: "projects", hold: passing})
	s.call(t, bea, "", "GET", w+"/bootstrap?part=rest", nil, 200, nil)
	if n := projects(); n != 0 {
		t.Errorf("the second part read the projects, which it does not bring")
	}
}
