package server_test

import (
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// improves makes the task with key an improvement that ended, so that the
// clock does nothing on it: of its two tries the first was kept. It was started at at.
func improves(t *testing.T, st store.Store, key string, at int64) (core.Improvement, []core.Try) {
	t.Helper()
	ws := siteWorkspaceID(t, st)
	var task core.Task
	if err := st.In(ws).Get(t.Context(), &task, store.Eq("key", key)); err != nil {
		t.Fatal(err)
	}
	target := 200.0
	imp := core.Improvement{ID: id.New(), WorkspaceID: ws, TaskID: task.ID, PersonID: task.CreatedBy, State: core.ImproveEnded, EndedFor: core.ImproveByPerson,
		Measure: &core.Measure{What: "Time to draw " + key, Unit: "ms", Better: core.LowerIsBetter, Script: "#!/bin/sh\necho 400 > \"$QUADIT_MEASURED\"\n", Always: []string{"It looks the same"}},
		Limits:  core.ImproveLimits{Target: &target, Tries: 30, Minutes: 480}, StartHead: strings.Repeat("1", 40), Start: []float64{400, 410, 390, 400, 405},
		CreatedAt: at, StartedAt: at + 1, EndedAt: at + 5, UpdatedSeq: 1}
	tries := []core.Try{
		{ID: id.New(), N: 1, State: core.TryKept, Idea: "Draw the sky once", Lesson: "The sky was half of it", Head: strings.Repeat("2", 40), Values: []float64{310}, BestValues: []float64{402}, EndedAt: at + 3},
		{ID: id.New(), N: 2, State: core.TryCutOff, Idea: "Smaller clouds", EndedAt: at + 4},
	}
	imp.BestTryID = tries[0].ID
	if err := st.Write(t.Context(), ws, func(tx store.Tx) error {
		if err := tx.Insert(t.Context(), imp); err != nil {
			return err
		}
		for i := range tries {
			try := &tries[i]
			try.WorkspaceID, try.ImprovementID, try.TaskID, try.AgentID, try.CreatedAt, try.UpdatedSeq = ws, imp.ID, task.ID, task.CreatedBy, at+int64(i)+2, 1
			if err := tx.Insert(t.Context(), *try); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return imp, tries
}

func TestAnImprovementIsReadAsItsAgentReadsIt(t *testing.T) {
	st := testdb.SQLite(t)
	s := newSite(t, st)
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	key := s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw faster"})["key"].(string)
	improves(t, st, key, time.Now().UnixMilli())
	_, text := s.send(t, s.owner, "", "GET", w+"/improvements/"+key+"?format=text")
	for _, want := range []string{"Draw faster  [ended]  400 ms -> 310 ms  2 tries, 1 kept", "ends: at 200 ms, or after 30 tries or 480 minutes of work", "stays true: It looks the same",
		"1  kept  310 ms (the best before it: 402 ms)", "learned: The sky was half of it", "2  cut off  Smaller clouds", "echo 400"} {
		if !strings.Contains(text, want) {
			t.Errorf("it does not say %q:\n%s", want, text)
		}
	}
	s.change(t, s.owner, "", "task.delete", M{"id": key})
	if _, text := s.send(t, s.owner, "", "GET", w+"/improvements?format=text"); text != "no improvements\n" {
		t.Errorf("one in the trash is listed: %s", text)
	}
}
