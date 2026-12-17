package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// transcriptOf is a run's items, in rev order, and its head.
func (w *world) transcriptOf(runID string) ([]core.RunItem, core.RunTranscript) {
	w.t.Helper()
	var items []core.RunItem
	if err := w.db().List(w.ctx(), &items, store.Q{Where: []store.Cond{store.Eq("run_id", runID)}, Order: "rev"}); err != nil {
		w.t.Fatal(err)
	}
	var head core.RunTranscript
	if _, err := store.Find(w.ctx(), w.db(), &head, store.Eq("run_id", runID)); err != nil {
		w.t.Fatal(err)
	}
	return items, head
}

// write writes a run's transcript under claim c of computer r.
func (w *world) write(r core.Runner, c *engine.Claim, tw engine.TranscriptWrite) (engine.TranscriptAnswer, error) {
	return w.e.WriteTranscript(w.ctx(), w.ws.ID, report(r, c), tw)
}

// refused checks that err is a refusal of field.
func refused(t *testing.T, what string, err error, field string) {
	t.Helper()
	var ee *engine.Error
	if !errors.As(err, &ee) || ee.Code != engine.CodeInvalid || ee.Field != field {
		t.Fatalf("%s: want %s refused, got %v", what, field, err)
	}
}

// TestATranscriptIsWrittenItemByItem: the computer holding a run writes
// its transcript; each item takes one rev, one written again takes a new
// one and replaces what was stored, usage and stage alone take one, and a
// write of nothing takes none. What is wrong in itself is refused, long
// text is cut and tokens are blanked. None of it reaches the workspace's
// feed: no event, no change record, no wake of those who wait on it.
func TestATranscriptIsWrittenItemByItem(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(comp)
		if c.NextOrdinal != 1 {
			t.Fatalf("a run with no transcript goes on at %d", c.NextOrdinal)
		}
		w.accept(comp, c)
		var commits, moves []string
		w.e.OnCommit = func(ws string, _ int64) { commits = append(commits, ws) }
		w.e.OnTranscript = func(runID string) { moves = append(moves, runID) }
		var before core.Workspace
		if err := st.Get(w.ctx(), &before, store.Eq("id", w.ws.ID)); err != nil {
			t.Fatal(err)
		}
		changesBefore, _ := w.db().Count(w.ctx(), "changes")

		t.Run("items take revs in the order sent", func(t *testing.T) {
			a, err := w.write(comp, c, engine.TranscriptWrite{Items: []core.RunItem{
				{Ordinal: 1, Kind: core.ItemText, State: core.ItemOK, Body: "Looking at the boss."},
				{Ordinal: 2, Kind: core.ItemTool, State: core.ItemRunning, Tool: "Bash", Title: "go test ./..."},
			}, Usage: &core.RunUsage{Model: "opus", InputTokens: 100}, Stage: core.StageWorking})
			if err != nil || a.Rev != 2 || a.Stop || a.Force {
				t.Fatalf("the first write: %+v, %v", a, err)
			}
			exit := 1
			if a, err = w.write(comp, c, engine.TranscriptWrite{Items: []core.RunItem{
				{Ordinal: 2, Kind: core.ItemTool, State: core.ItemFailed, Tool: "Bash", Title: "go test ./...", Body: "FAIL", Meta: &core.RunItemMeta{Exit: &exit}},
			}}); err != nil || a.Rev != 3 {
				t.Fatalf("an item written again: %+v, %v", a, err)
			}
			items, head := w.transcriptOf(c.Run.ID)
			if len(items) != 2 || items[0].Ordinal != 1 || items[0].Rev != 1 || items[1].Ordinal != 2 || items[1].Rev != 3 || items[1].State != core.ItemFailed ||
				items[1].Body != "FAIL" || items[1].Meta == nil || *items[1].Meta.Exit != 1 {
				t.Fatalf("the items: %+v", items)
			}
			if head.Rev != 3 || head.Stage != core.StageWorking || head.Usage == nil || head.Usage.InputTokens != 100 {
				t.Fatalf("the head: %+v", head)
			}
			// Usage alone takes a rev; nothing at all takes none, and answers.
			if a, err = w.write(comp, c, engine.TranscriptWrite{Usage: &core.RunUsage{InputTokens: 200, ContextTokens: 9000, ContextWindow: 200000}}); err != nil || a.Rev != 4 {
				t.Fatalf("usage alone: %+v, %v", a, err)
			}
			if a, err = w.write(comp, c, engine.TranscriptWrite{}); err != nil || a.Rev != 4 {
				t.Fatalf("nothing: %+v, %v", a, err)
			}
			if _, head = w.transcriptOf(c.Run.ID); head.Stage != core.StageWorking || head.Usage.InputTokens != 200 {
				t.Fatalf("a stage not sent was lost, or the usage not replaced: %+v", head)
			}
		})

		t.Run("subagents and their items", func(t *testing.T) {
			if _, err := w.write(comp, c, engine.TranscriptWrite{Items: []core.RunItem{
				{Ordinal: 4, Kind: core.ItemTool, State: core.ItemOK, Tool: "Read", Parent: 3},
				{Ordinal: 3, Kind: core.ItemSubagent, State: core.ItemRunning, Tool: "Task", Title: "Check the palette"},
			}}); err != nil {
				t.Fatalf("a subagent sent with its item, after it: %v", err)
			}
			if _, err := w.write(comp, c, engine.TranscriptWrite{Items: []core.RunItem{{Ordinal: 5, Kind: core.ItemText, State: core.ItemOK, Parent: 3}}}); err != nil {
				t.Fatalf("an item of a subagent stored before: %v", err)
			}
			_, err := w.write(comp, c, engine.TranscriptWrite{Items: []core.RunItem{{Ordinal: 6, Kind: core.ItemText, State: core.ItemOK, Parent: 1}}})
			refused(t, "a parent that is no subagent", err, "parent")
			_, err = w.write(comp, c, engine.TranscriptWrite{Items: []core.RunItem{{Ordinal: 6, Kind: core.ItemText, State: core.ItemOK, Parent: 99}}})
			refused(t, "a parent not there", err, "parent")
			_, err = w.write(comp, c, engine.TranscriptWrite{Items: []core.RunItem{{Ordinal: 1, Kind: core.ItemTool, State: core.ItemOK}}})
			refused(t, "an item's kind changed", err, "kind")
		})

		t.Run("what is wrong in itself is refused", func(t *testing.T) {
			many := make([]core.RunItem, 101)
			for i := range many {
				many[i] = core.RunItem{Ordinal: int64(10 + i), Kind: core.ItemText, State: core.ItemOK}
			}
			for _, bad := range []struct {
				what  string
				write engine.TranscriptWrite
				field string
			}{
				{"too many items", engine.TranscriptWrite{Items: many}, "items"},
				{"no ordinal", engine.TranscriptWrite{Items: []core.RunItem{{Kind: core.ItemText, State: core.ItemOK}}}, "ordinal"},
				{"an ordinal twice", engine.TranscriptWrite{Items: []core.RunItem{{Ordinal: 9, Kind: core.ItemText, State: core.ItemOK}, {Ordinal: 9, Kind: core.ItemText, State: core.ItemOK}}}, "ordinal"},
				{"an unknown kind", engine.TranscriptWrite{Items: []core.RunItem{{Ordinal: 9, Kind: "bogus", State: core.ItemOK}}}, "kind"},
				{"an unknown state", engine.TranscriptWrite{Items: []core.RunItem{{Ordinal: 9, Kind: core.ItemText, State: "done"}}}, "state"},
				{"a tool on text", engine.TranscriptWrite{Items: []core.RunItem{{Ordinal: 9, Kind: core.ItemText, State: core.ItemOK, Tool: "Bash"}}}, "tool"},
				{"a body past 64 KiB", engine.TranscriptWrite{Items: []core.RunItem{{Ordinal: 9, Kind: core.ItemText, State: core.ItemOK, Body: strings.Repeat("a", 64<<10+1)}}}, "body"},
				{"meta past 4 KiB", engine.TranscriptWrite{Items: []core.RunItem{{Ordinal: 9, Kind: core.ItemTool, State: core.ItemOK, Meta: &core.RunItemMeta{Path: strings.Repeat("a", 4<<10)}}}}, "meta"},
				{"an unknown stage", engine.TranscriptWrite{Stage: "thinking"}, "stage"},
			} {
				_, err := w.write(comp, c, bad.write)
				refused(t, bad.what, err, bad.field)
			}
		})

		t.Run("tokens are blanked, text cut and times kept within bounds", func(t *testing.T) {
			token, _ := auth.NewAPIToken()
			now := w.e.Now()
			if _, err := w.write(comp, c, engine.TranscriptWrite{Items: []core.RunItem{{Ordinal: 20, Kind: core.ItemTool, State: core.ItemOK, Tool: "Bash",
				Title: strings.Repeat("t", 300), Body: "export QUADIT_TOKEN=" + token, Meta: &core.RunItemMeta{Path: token},
				StartedAt: now + 2*time.Hour.Milliseconds(), EndedAt: -5}}}); err != nil {
				t.Fatal(err)
			}
			items, _ := w.transcriptOf(c.Run.ID)
			got := items[len(items)-1]
			if strings.Contains(got.Body+got.Meta.Path, token) || !strings.Contains(got.Body, auth.HiddenToken) {
				t.Fatalf("a token was kept: %+v", got)
			}
			if n := len([]rune(got.Title)); n != 200 {
				t.Fatalf("a title of %d characters", n)
			}
			if got.StartedAt < now || got.StartedAt > now+time.Minute.Milliseconds() || got.EndedAt < now {
				t.Fatalf("times out of bounds kept: %d, %d", got.StartedAt, got.EndedAt)
			}
		})

		t.Run("the workspace's feed hears nothing of it", func(t *testing.T) {
			var after core.Workspace
			if err := st.Get(w.ctx(), &after, store.Eq("id", w.ws.ID)); err != nil {
				t.Fatal(err)
			}
			changesAfter, _ := w.db().Count(w.ctx(), "changes")
			if after.Seq != before.Seq || changesAfter != changesBefore || len(commits) != 0 {
				t.Fatalf("a transcript reached the workspace: feed %d to %d, changes %d to %d, %d commits told", before.Seq, after.Seq, changesBefore, changesAfter, len(commits))
			}
			if len(moves) == 0 || moves[0] != c.Run.ID {
				t.Fatalf("the run's followers were not told: %v", moves)
			}
		})
	})
}

// TestATranscriptIsTakenWhileTheClaimHolds: a transcript is written only
// under the claim that holds the run; after a stop it is still taken, as
// long as a renewal is, and its answer says stop; once the run ended
// nothing more is taken. A run claimed again goes on after what its earlier
// claim wrote.
func TestATranscriptIsTakenWhileTheClaimHolds(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp, other := w.computer(w.owner.ID, "SVA"), w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		text := func(n int64) engine.TranscriptWrite {
			return engine.TranscriptWrite{Items: []core.RunItem{{Ordinal: n, Kind: core.ItemText, State: core.ItemOK, Body: "words"}}}
		}

		// A claim that lapsed before its program took the prompt: the run is
		// claimed again, and its transcript goes on.
		c := w.claim(comp)
		for n := range int64(3) {
			if _, err := w.write(comp, c, text(c.NextOrdinal+n)); err != nil {
				t.Fatal(err)
			}
		}
		k.pass(time.Minute)
		_, err := w.write(comp, c, text(4))
		claimLost(t, err)
		w.expire()
		w.online(other)
		again := w.claim(other)
		if again.Run.ID != c.Run.ID || again.NextOrdinal != 4 {
			t.Fatalf("claimed again: %s, next ordinal %d", seen(again), again.NextOrdinal)
		}
		_, err = w.write(comp, c, text(4))
		claimLost(t, err)
		w.accept(other, again)

		// After a stop: taken, and told.
		w.do(w.owner.ID, "run.stop", M{"id": again.Run.ID})
		a, err := w.write(other, again, text(4))
		if err != nil || !a.Stop || a.Force || a.Rev != 4 {
			t.Fatalf("a write after a stop: %+v, %v", a, err)
		}
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(other, again), engine.RunEnd{State: core.RunStopped, Final: "Stopped halfway."}); err != nil {
			t.Fatal(err)
		}
		_, err = w.write(other, again, text(5))
		claimLost(t, err)
		if items, _ := w.transcriptOf(again.Run.ID); len(items) != 4 {
			t.Fatalf("the transcript after the end: %+v", items)
		}
		if r := w.run(again.Run.ID); r.Summary != "Stopped halfway." || !confirmed(r, true) || r.Forced {
			t.Fatalf("a stopped run's end: %+v", r)
		}
		_ = key
	})
}

// TestAForceStopKillsAtOnce: a person asks a run killed at once, before or
// after asking it to stop. Its computer hears it (the transcript's answer
// says force) and has forceWithin to end it, which confirms the stop;
// past that the claim is lost and the clock ends it, stopped but not
// confirmed. A run not yet under way ends at once; asking twice does
// nothing more.
func TestAForceStopKillsAtOnce(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		next := func() *engine.Claim {
			t.Helper()
			w.do(w.owner.ID, "comment.create", M{"task": key, "body": "@alpha again"})
			w.online(comp)
			return w.claim(comp)
		}

		t.Run("a running run, confirmed", func(t *testing.T) {
			c := w.claim(comp)
			w.accept(comp, c)
			w.do(w.owner.ID, "run.stop", M{"id": c.Run.ID, "force": true})
			w.do(w.owner.ID, "run.stop", M{"id": c.Run.ID, "force": true})
			a, err := w.write(comp, c, engine.TranscriptWrite{Stage: core.StageWorking})
			if err != nil || !a.Stop || !a.Force {
				t.Fatalf("the answer after a force: %+v, %v", a, err)
			}
			k.pass(20 * time.Second)
			if err := w.e.EndRun(w.ctx(), w.ws.ID, report(comp, c), engine.RunEnd{State: core.RunStopped}); err != nil {
				t.Fatal(err)
			}
			if r := w.run(c.Run.ID); r.State != core.RunStopped || !r.Forced || !confirmed(r, true) || r.StopRequestedBy != w.owner.ID {
				t.Fatalf("a forced run its computer ended: %+v", r)
			}
		})

		t.Run("after a stop, not confirmed", func(t *testing.T) {
			c := next()
			w.accept(comp, c)
			w.do(w.owner.ID, "run.stop", M{"id": c.Run.ID})
			for range 2 {
				k.pass(30 * time.Second)
				w.renew(comp, c)
			}
			if r := w.run(c.Run.ID); r.Forced {
				t.Fatalf("a plain stop is forced: %+v", r)
			}
			w.do(w.owner.ID, "run.stop", M{"id": c.Run.ID, "force": true})
			// The 30 seconds count from the force, not from the stop.
			k.pass(25 * time.Second)
			w.renew(comp, c)
			w.expire()
			if r := w.run(c.Run.ID); !r.Open() {
				t.Fatalf("ended before 30 seconds after the force: %+v", r)
			}
			k.pass(10 * time.Second)
			_, err := w.write(comp, c, engine.TranscriptWrite{Stage: core.StageWorking})
			claimLost(t, err)
			w.expire()
			if r := w.run(c.Run.ID); r.State != core.RunStopped || !r.Forced || !confirmed(r, false) {
				t.Fatalf("a forced run its computer never ended: %+v", r)
			}
		})

		t.Run("a claimed run ends at once", func(t *testing.T) {
			c := next()
			w.do(w.owner.ID, "run.stop", M{"id": c.Run.ID, "force": true})
			if r := w.run(c.Run.ID); r.State != core.RunStopped || !r.Forced || !confirmed(r, false) {
				t.Fatalf("a claimed run forced: %+v", r)
			}
		})

		t.Run("a requested run is stopped plainly", func(t *testing.T) {
			w.do(w.owner.ID, "comment.create", M{"task": key, "body": "@alpha once more"})
			r := w.openRun(alpha)
			w.do(w.owner.ID, "run.stop", M{"id": r.ID, "force": true})
			if r = w.run(r.ID); r.State != core.RunStopped || r.Forced || !confirmed(r, false) {
				t.Fatalf("a requested run forced: %+v", r)
			}
		})
	})
}

// confirmed says a run that ended stopped says want of whether its computer
// reported that end itself.
func confirmed(r core.Run, want bool) bool { return r.StopConfirmed != nil && *r.StopConfirmed == want }

// TestARunsEndKeepsWhatItsComputerSaid: the end's model, usage and files
// are kept on the run, at most 200 files with the rest counted, and the
// last message is the summary whatever the end. Counts that cannot be are
// refused: below 0, past 2^53 (or files_more past its column), a cost
// below 0; and a list of more than 200 files is refused as it is decoded.
func TestARunsEndKeepsWhatItsComputerSaid(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(comp)
		w.accept(comp, c)
		files := make([]core.RunFile, 201)
		for i := range files {
			files[i] = core.RunFile{Path: "art/" + strings.Repeat("x", i%7) + ".png", Added: i, Removed: 1}
		}
		end := func(e engine.RunEnd) error {
			e.State, e.Reason, e.Final, e.Model = core.RunFailed, core.RunProgramError, "It broke here.", "opus"
			return w.e.EndRun(w.ctx(), w.ws.ID, report(comp, c), e)
		}
		usage := &core.RunUsage{Model: "opus", InputTokens: 10, OutputTokens: 5, CostUSD: 0.25, Turns: 2}
		for _, bad := range []struct {
			what  string
			end   engine.RunEnd
			field string
		}{
			{"201 files", engine.RunEnd{Files: files}, "files"},
			{"files_more below 0", engine.RunEnd{FilesMore: -1}, "files_more"},
			{"files_more past its column", engine.RunEnd{FilesMore: 1 << 31}, "files_more"},
			{"lines past 2^53", engine.RunEnd{Files: []core.RunFile{{Path: "a", Added: 1<<53 + 1}}}, "files"},
			{"tokens below 0", engine.RunEnd{Usage: &core.RunUsage{InputTokens: -1}}, "usage"},
			{"turns past 2^53", engine.RunEnd{Usage: &core.RunUsage{Turns: 1<<53 + 1}}, "usage"},
			{"a cost below 0", engine.RunEnd{Usage: &core.RunUsage{CostUSD: -0.01}}, "usage"},
		} {
			refused(t, bad.what, end(bad.end), bad.field)
		}
		var decoded engine.RunEnd
		raw, _ := json.Marshal(M{"files": files})
		if err := json.Unmarshal(raw, &decoded); err == nil {
			t.Fatalf("201 files were decoded: %d", len(decoded.Files))
		}
		err := end(engine.RunEnd{Usage: usage, Files: files[:200], FilesMore: 10})
		if err != nil {
			t.Fatal(err)
		}
		r := w.run(c.Run.ID)
		if r.Model != "opus" || r.Usage == nil || r.Usage.CostUSD != 0.25 || len(r.Files) != 200 || r.FilesMore != 10 || r.Files[199].Added != 199 ||
			r.Summary != "It broke here." || r.StopConfirmed != nil {
			t.Fatalf("the run as it ended: model %q, usage %+v, %d files and %d more, summary %q", r.Model, r.Usage, len(r.Files), r.FilesMore, r.Summary)
		}
	})
}

// within runs fn, failing the test when it has not returned in d.
func within(t *testing.T, d time.Duration, what string, fn func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	case <-time.After(d):
		t.Fatalf("%s waited %s", what, d)
	}
}

// TestATranscriptAndTheWorkspaceDoNotWaitForEachOther: on Postgres, where
// writers run at once, a transcript's write commits while a write of the
// workspace holds its lock, and a write of the workspace commits while a
// transcript's write is under way: neither waits for the other.
func TestATranscriptAndTheWorkspaceDoNotWaitForEachOther(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		if st.Dialect() != "postgres" {
			t.Skip("SQLite has one writer: every write waits its turn")
		}
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(comp)
		w.accept(comp, c)
		text := func(n int64) engine.TranscriptWrite {
			return engine.TranscriptWrite{Items: []core.RunItem{{Ordinal: n, Kind: core.ItemText, State: core.ItemOK, Body: "words"}}}
		}
		if _, err := w.write(comp, c, text(1)); err != nil {
			t.Fatal(err)
		}

		// The workspace's lock held, and the run's row changed as the
		// engine changes it (no key of it): an item is written meanwhile.
		// Each hold is let go of at the latest as the test ends, failed or
		// not, before the database is closed.
		hold := func() (held chan struct{}, release func(), wait <-chan struct{}) {
			held, let := make(chan struct{}), make(chan struct{})
			release = sync.OnceFunc(func() { close(let) })
			t.Cleanup(release)
			return held, release, let
		}
		held, release, let := hold()
		finished := make(chan error, 1)
		go func() {
			finished <- st.Write(w.ctx(), w.ws.ID, func(tx store.Tx) error {
				if _, err := tx.Update(w.ctx(), "runs", map[string]any{"changes": 5, "claimed_until": w.e.Now() + time.Minute.Milliseconds()}, store.Eq("id", c.Run.ID)); err != nil {
					close(held)
					return err
				}
				close(held)
				<-let
				return nil
			})
		}()
		<-held
		within(t, 5*time.Second, "a transcript's write beside a workspace's write", func() error {
			_, err := w.write(comp, c, text(2))
			return err
		})
		release()
		if err := <-finished; err != nil {
			t.Fatal(err)
		}

		// A transcript's write under way, its items written: a change of the
		// workspace is made meanwhile.
		held, release, let = hold()
		go func() {
			finished <- st.WriteTranscript(w.ctx(), w.ws.ID, c.Run.ID, func(db store.DB) (bool, error) {
				if _, err := db.Incr(w.ctx(), "run_transcripts", "rev", 1, store.Eq("run_id", c.Run.ID)); err != nil {
					return false, err
				}
				err := db.Upsert(w.ctx(), core.RunItem{RunID: c.Run.ID, Ordinal: 3, Rev: 3, Kind: core.ItemText, State: core.ItemOK}, "run_id", "ordinal")
				close(held)
				<-let
				return true, err
			})
		}()
		<-held
		within(t, 5*time.Second, "a change beside a transcript's write", func() error {
			_, err := w.try(w.owner.ID, "comment.create", M{"task": key, "body": "meanwhile"})
			return err
		})
		release()
		if err := <-finished; err != nil {
			t.Fatal(err)
		}
	})
}

// passingStore passes time on as a transcript's write begins: what was
// true when the write was sent may no longer be by the time it holds its
// lock.
type passingStore struct {
	store.Store
	pass func()
}

func (s *passingStore) WriteTranscript(ctx context.Context, workspaceID, runID string, fn func(store.DB) (bool, error)) error {
	return s.Store.WriteTranscript(ctx, workspaceID, runID, func(db store.DB) (bool, error) {
		s.pass()
		return fn(db)
	})
}

// TestATranscriptIsTakenAsARenewalIs: a transcript's write is held to what
// a renewal is, as things stand once the write holds the transcript's
// lock: a claim whose time passed meanwhile is lost; a run whose agent
// lost the project, or whose person may no longer ask, may not go on; a
// run not there, or another computer's, is a claim lost alike. A stop
// asked keeps it taken, as a renewal is.
func TestATranscriptIsTakenAsARenewalIs(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		k := &clock{at: time.Now()}
		passing := &passingStore{Store: st, pass: func() {}}
		w := newWorld(t, passing)
		w.e.SetClock(k.now)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		w.agent("alpha")
		mia := w.person("mia")
		comp, other := w.computer(w.owner.ID, "SVA"), w.computer(w.owner.ID, "SVA")
		text := func(n int64) engine.TranscriptWrite {
			return engine.TranscriptWrite{Items: []core.RunItem{{Ordinal: n, Kind: core.ItemText, State: core.ItemOK, Body: "words"}}}
		}
		// Each run on a computer of its own: one whose claim lapsed still
		// holds its folder until the clock comes.
		start := func(asker string) *engine.Claim {
			t.Helper()
			comp = w.computer(asker, "SVA") // the computers of the person a run is for take it
			w.do(asker, "task.create", M{"project": "SVA", "title": "Work " + id.New()[:6], "assignee": "@alpha"})
			c := w.claim(comp)
			w.accept(comp, c)
			return c
		}

		c := start(w.owner.ID)
		// Not there, or another's: the same refusal.
		_, err := w.e.WriteTranscript(w.ctx(), w.ws.ID, engine.Report{RunID: id.New(), ClaimID: c.Run.ClaimID, RunnerID: comp.ID}, text(1))
		claimLost(t, err)
		_, err = w.e.WriteTranscript(w.ctx(), w.ws.ID, engine.Report{RunID: "not-a-run", ClaimID: c.Run.ClaimID, RunnerID: comp.ID}, text(1))
		claimLost(t, err)
		_, err = w.e.WriteTranscript(w.ctx(), w.ws.ID, engine.Report{RunID: c.Run.ID, ClaimID: c.Run.ClaimID, RunnerID: other.ID}, text(1))
		claimLost(t, err)

		// The claim's time passes as the write waits for its lock.
		passing.pass = func() { k.pass(engine.ClaimLease + time.Second) }
		_, err = w.write(comp, c, text(1))
		if err == nil {
			t.Fatal("a write whose claim lapsed while it waited was taken")
		}
		claimLost(t, err)
		passing.pass = func() {}

		// The agent loses the project.
		c = start(w.owner.ID)
		w.do(w.owner.ID, "agent.update", M{"id": "@alpha", "scope": M{"projects": []string{"OPS"}}})
		_, err = w.write(comp, c, text(1))
		claimLost(t, err)
		w.do(w.owner.ID, "agent.update", M{"id": "@alpha", "scope": nil})
		w.expire()

		// The person the run is for is suspended; once a stop was asked it
		// is taken again, as a renewal is.
		c = start(mia)
		w.do(w.owner.ID, "member.update", M{"id": "@mia", "suspended": true})
		_, err = w.write(comp, c, text(1))
		claimLost(t, err)
		w.do(w.owner.ID, "run.stop", M{"id": c.Run.ID})
		if a, err := w.write(comp, c, text(1)); err != nil || !a.Stop {
			t.Fatalf("a write after a stop, its person suspended: %+v, %v", a, err)
		}
	})
}

// TestTranscriptItemsAreBounded: ordinals 1 to 10,000,000, a parent that
// began before its item, a list of at most 100 items refused as it is
// decoded, and a refused value said back blanked of tokens.
func TestTranscriptItemsAreBounded(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(comp)
		w.accept(comp, c)
		items := func(items ...core.RunItem) engine.TranscriptWrite { return engine.TranscriptWrite{Items: items} }
		sub := func(n int64) core.RunItem {
			return core.RunItem{Ordinal: n, Kind: core.ItemSubagent, State: core.ItemRunning}
		}
		in := func(n, parent int64) core.RunItem {
			return core.RunItem{Ordinal: n, Kind: core.ItemText, State: core.ItemOK, Parent: parent}
		}
		if _, err := w.write(comp, c, items(sub(10_000_000), in(9_999_999, 0))); err != nil {
			t.Fatalf("the highest ordinal: %v", err)
		}
		_, err := w.write(comp, c, items(in(10_000_001, 0)))
		refused(t, "an ordinal past 10,000,000", err, "ordinal")
		_, err = w.write(comp, c, items(sub(5), in(4, 5)))
		refused(t, "a parent that began after its item", err, "parent")
		_, err = w.write(comp, c, items(sub(7), core.RunItem{Ordinal: 6, Kind: core.ItemSubagent, State: core.ItemOK, Parent: 7}))
		refused(t, "a subagent inside one that began after it", err, "parent")
		if _, err := w.write(comp, c, items(sub(20), in(21, 20))); err != nil {
			t.Fatalf("an item inside a subagent that began before it: %v", err)
		}

		var tw engine.TranscriptWrite
		raw := `{"items":[` + strings.TrimSuffix(strings.Repeat(`{},`, 101), ",") + `]}`
		err = json.Unmarshal([]byte(raw), &tw)
		refused(t, "101 items", err, "items")
		if tw.Items != nil {
			t.Fatalf("101 items were decoded: %d", len(tw.Items))
		}

		token, _ := auth.NewAPIToken()
		_, err = w.write(comp, c, items(core.RunItem{Ordinal: 30, Kind: token, State: core.ItemOK}))
		refused(t, "a token for a kind", err, "kind")
		if strings.Contains(err.Error(), token) {
			t.Fatalf("a refused value was said back with its token: %v", err)
		}
	})
}

// TestARemovedComputersStoppingRunEndsStopped: a computer removed while a
// run it holds was asked to stop ends the run as the clock would, stopped
// and not confirmed, not failed.
func TestARemovedComputersStoppingRunEndsStopped(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(comp)
		w.accept(comp, c)
		w.do(w.owner.ID, "run.stop", M{"id": c.Run.ID, "force": true})
		if err := st.Write(w.ctx(), w.ws.ID, func(tx store.Tx) error {
			return engine.EndComputerRuns(w.ctx(), tx, w.ws.ID, comp.ID, time.Now())
		}); err != nil {
			t.Fatal(err)
		}
		if r := w.run(c.Run.ID); r.State != core.RunStopped || !r.Forced || !confirmed(r, false) {
			t.Fatalf("a forced run whose computer was removed: %+v", r)
		}
	})
}

// TestAnUnclaimWaitsForATranscriptsWrite: on Postgres, a run taken back
// from its claim waits for a write of its transcript under way, so that
// the next claim's next_ordinal comes after what that write wrote.
func TestAnUnclaimWaitsForATranscriptsWrite(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		if st.Dialect() != "postgres" {
			t.Skip("SQLite has one writer: every write waits its turn")
		}
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(comp)
		held, let := make(chan struct{}), make(chan struct{})
		release := sync.OnceFunc(func() { close(let) })
		t.Cleanup(release)
		wrote := make(chan error, 1)
		go func() {
			wrote <- st.WriteTranscript(w.ctx(), w.ws.ID, c.Run.ID, func(db store.DB) (bool, error) {
				if _, err := db.Incr(w.ctx(), "run_transcripts", "rev", 1, store.Eq("run_id", c.Run.ID)); err != nil {
					close(held)
					return false, err
				}
				err := db.Upsert(w.ctx(), core.RunItem{RunID: c.Run.ID, Ordinal: 1, Rev: 1, Kind: core.ItemText, State: core.ItemOK}, "run_id", "ordinal")
				close(held)
				<-let
				return true, err
			})
		}()
		<-held
		k.pass(engine.ClaimLease + time.Second)
		expired := make(chan error, 1)
		go func() { expired <- w.e.ExpireRuns(w.ctx()) }()
		select {
		case err := <-expired:
			t.Fatalf("the un-claim did not wait for the transcript's write: %v", err)
		case <-time.After(500 * time.Millisecond):
		}
		release()
		if err := <-wrote; err != nil {
			t.Fatal(err)
		}
		if err := <-expired; err != nil {
			t.Fatal(err)
		}
		w.online(comp)
		if again := w.claim(comp); again.NextOrdinal != 2 {
			t.Fatalf("claimed again after the write: next ordinal %d", again.NextOrdinal)
		}
	})
}

// TestAComputersRemovalWaitsForATranscriptsWrite: on Postgres, the end of
// a run whose computer is removed waits for a write of its transcript under
// way, and ends it after: the item written is kept with the run's end.
func TestAComputersRemovalWaitsForATranscriptsWrite(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		if st.Dialect() != "postgres" {
			t.Skip("SQLite has one writer: every write waits its turn")
		}
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(comp)
		w.accept(comp, c)
		held, let := make(chan struct{}), make(chan struct{})
		release := sync.OnceFunc(func() { close(let) })
		t.Cleanup(release)
		wrote := make(chan error, 1)
		go func() {
			wrote <- st.WriteTranscript(w.ctx(), w.ws.ID, c.Run.ID, func(db store.DB) (bool, error) {
				if _, err := db.Incr(w.ctx(), "run_transcripts", "rev", 1, store.Eq("run_id", c.Run.ID)); err != nil {
					close(held)
					return false, err
				}
				err := db.Upsert(w.ctx(), core.RunItem{RunID: c.Run.ID, Ordinal: 1, Rev: 1, Kind: core.ItemText, State: core.ItemOK}, "run_id", "ordinal")
				close(held)
				<-let
				return true, err
			})
		}()
		<-held
		removed := make(chan error, 1)
		go func() {
			removed <- st.Write(w.ctx(), w.ws.ID, func(tx store.Tx) error {
				return engine.EndComputerRuns(w.ctx(), tx, w.ws.ID, comp.ID, time.Now())
			})
		}()
		select {
		case err := <-removed:
			t.Fatalf("the removal did not wait for the transcript's write: %v", err)
		case <-time.After(500 * time.Millisecond):
		}
		release()
		if err := <-wrote; err != nil {
			t.Fatal(err)
		}
		if err := <-removed; err != nil {
			t.Fatal(err)
		}
		if items, _ := w.transcriptOf(c.Run.ID); len(items) != 1 || w.run(c.Run.ID).Open() {
			t.Fatalf("after the removal: %d items, run %+v", len(items), w.run(c.Run.ID))
		}
	})
}
