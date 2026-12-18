package sqlstore

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// installRows writes, with the statements of the design's cases, a
// workspace of one project with a worktree source, two tasks with a tree
// each, a second project with an in-place source, a run claimed at binding
// 1 and one requested, and the rows of the host. The hold is taken first,
// by host1 (fence 1, binding 1).
func installRows(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	if err := s.Atomic(ctx, func(db store.DB) error {
		if err := db.Install().EnsureInstallRows(ctx, true, 1); err != nil {
			return err
		}
		_, took, err := db.Install().HoldTake(ctx, host1, func() int64 { return 1 })
		if err == nil && !took {
			err = errors.New("the first take took nothing")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	p := &parents{}
	stmts := `INSERT INTO workspaces VALUES ($a1, NULL);
INSERT INTO workspaces VALUES ($a2, NULL);
INSERT INTO workspace_agents (workspace_id, allowed, enabled) VALUES ($a1, TRUE, TRUE);
INSERT INTO workspace_agents (workspace_id, allowed, enabled) VALUES ($a2, TRUE, TRUE);
INSERT INTO users VALUES ($b1);
INSERT INTO users VALUES ($b2);
INSERT INTO projects VALUES ($c1, $a1);
INSERT INTO projects VALUES ($c2, $a1);
INSERT INTO projects VALUES ($c9, $a2);
INSERT INTO threads VALUES ($d1, $a1, $c1, 'task');
INSERT INTO threads VALUES ($d4, $a1, $c1, 'task');
INSERT INTO tasks VALUES ($e1, $a1, $d1, $c1);
INSERT INTO tasks VALUES ($e2, $a1, $d4, $c1);
INSERT INTO project_sources (id, workspace_id, project_id, path, mode, base, merge_policy, push_policy, set_by, set_at, updated_seq) VALUES ($301, $a1, $c1, '/Users/x/devel/game', 'worktree', 'main', 'auto', 'after_merge', $b1, 1, 1);
INSERT INTO project_sources (id, workspace_id, project_id, path, mode, set_by, set_at, updated_seq) VALUES ($302, $a1, $c2, '/Users/x/notes', 'in_place', $b1, 1, 1);
INSERT INTO project_sources (id, workspace_id, project_id, path, mode, set_by, set_at, updated_seq) VALUES ($309, $a2, $c9, '/Users/x/devel/game-two', 'in_place', $b1, 1, 1);
UPDATE project_sources SET state = 'ready', canonical = '/Users/x/devel/game', common_dir = '/Users/x/devel/game/.git', base_ref = 'refs/heads/main', identity = 'dev:1:ino:2', common_id = 'dev:1:ino:3', checked_binding = 1, seen_seq = 1, obs_seq = 1, checked_at = 2 WHERE id = $301;
UPDATE project_sources SET state = 'ready', canonical = '/Users/x/notes', identity = 'dev:1:ino:4', checked_binding = 1, seen_seq = 1, obs_seq = 1, checked_at = 2 WHERE id = $302;
UPDATE project_sources SET state = 'ready', canonical = '/Users/x/devel/game-two', identity = 'dev:1:ino:5', checked_binding = 1, seen_seq = 1, obs_seq = 1, checked_at = 2 WHERE id = $309;
INSERT INTO worktrees (id, workspace_id, project_id, source_id, source_rev, binding, task_id, generation, agent_id, branch, base, created_at, updated_seq) VALUES ($701, $a1, $c1, $301, 1, 1, $e1, 1, $b2, 'quadit/G-1-3f2a9c1b7e04', 'main', 100, 1);
INSERT INTO worktrees (id, workspace_id, project_id, source_id, source_rev, binding, task_id, generation, agent_id, branch, base, created_at, updated_seq, slot) VALUES ($702, $a1, $c1, $301, 1, 1, $e2, 1, $b2, 'quadit/G-2-0c4d1e2f3a5b', 'main', 105, 1, 2);
INSERT INTO agent_sessions (id, workspace_id, thread_id, agent_id, created_at, updated_seq) VALUES ($501, $a1, $d1, $b2, 1, 1);
INSERT INTO agent_sessions (id, workspace_id, thread_id, agent_id, created_at, updated_seq) VALUES ($503, $a1, $d4, $b2, 1, 1);
INSERT INTO runs (id, workspace_id, session_id, thread_id, agent_id, project_id, state, requested_at, updated_seq) VALUES ($601, $a1, $501, $d1, $b2, $c1, 'requested', 1, 1);
INSERT INTO runs (id, workspace_id, session_id, thread_id, agent_id, project_id, state, requested_at, updated_seq) VALUES ($602, $a1, $503, $d4, $b2, $c1, 'requested', 1, 1);
UPDATE runs SET state = 'claimed', claim_id = $611, fence = 1, binding = 1, claimed_at = 100, account_id = (SELECT account_id FROM host_logins WHERE program = 'claude'), login_seq = 1 WHERE id = $601;
INSERT INTO run_sources (run_id, claim_id, workspace_id, source_id, project_id, rev, role, worktree_id) VALUES ($601, $611, $a1, $301, $c1, 1, 'own', $701);
UPDATE worktrees SET disk = 'making' WHERE id = $701;
UPDATE worktrees SET disk = 'unknown' WHERE id = $702;
INSERT INTO quarantines (id, binding, record, words, since) VALUES ($211, 1, 'g-7.json', 'a process still holds the group', 20);
INSERT INTO quarantine_places (quarantine_id, n, path, worktree_id) VALUES ($211, 1, '/data/agents/work/702', $702);
INSERT INTO quarantines (id, binding, record, words, since, everything) VALUES ($212, 1, 'g-8.json', 'unreadable', 21, TRUE);
INSERT INTO quarantines (id, binding, record, words, since, everything) VALUES ($214, 2, 'g-10.json', 'unreadable', 23, TRUE);
INSERT INTO quarantines (id, binding, record, words, since, cleared_at, cleared_why, cleared_by) VALUES ($213, 1, 'g-9.json', 'gone', 22, 30, 'gone', NULL);
INSERT INTO host_requests (id, kind, args, asked_by, binding, asked_at) VALUES ($201, 'probe', '{}', $b1, 1, 20);
INSERT INTO host_requests (id, kind, args, asked_by, workspace_id, project_id, binding, asked_at) VALUES ($205, 'source_set', '{"path": "/x"}', $b1, $a1, $c2, 1, 21);
INSERT INTO host_requests (id, kind, args, asked_by, workspace_id, project_id, binding, asked_at) VALUES ($206, 'source_clear', '{}', $b1, $a1, $c1, 2, 22);`
	stmts = quotedPath.ReplaceAllStringFunc(stmts, func(q string) string { return "'" + osPath(q[1:len(q)-1]) + "'" })
	if err := runWriterCase(ctx, s.db, s.d, p, writerCase{ok: true, name: "install rows", steps: stepsOf(stmts)}); err != nil {
		t.Fatal(err)
	}
}

// stepsOf is a case's statements, one to a line, ids as the cases write them.
// quotedPath is a folder's path quoted in installRows' statements.
var quotedPath = regexp.MustCompile(`'/Users/[^']*'`)

// osPath is the Unix path p in this system's form: on Windows under the
// drive C:, with backslashes.
func osPath(p string) string {
	if runtime.GOOS == "windows" {
		return "C:" + filepath.FromSlash(p)
	}
	return p
}

func stepsOf(stmts string) []writerStep {
	var steps []writerStep
	for line := range strings.Lines(stmts) {
		line = caseID.ReplaceAllStringFunc(strings.TrimSpace(line), func(m string) string { return caseUUID(m[1:]) })
		steps = append(steps, writerStep{sql: line, rows: -1})
	}
	return steps
}

// The hosts' ids: the UUIDs of <data>/agents/host.
var host1, host2 = u("1e1"), u("1e2")

// u is the UUID of a cases' id.
func u(hex string) string { return strings.Trim(caseUUID(hex), "'") }

func TestTheHoldIsTakenOnceByOneHostAndRebound(t *testing.T) {
	eachDB(t, func(t *testing.T, s *Store) {
		ctx := context.Background()
		in := s.Install()
		if _, err := in.HoldRead(ctx, false); !errors.As(err, new(*store.NotFoundError)) {
			t.Fatalf("a hold before the first start: %v", err)
		}
		for range 2 {
			if err := s.Atomic(ctx, func(db store.DB) error { return db.Install().EnsureInstallRows(ctx, false, 5) }); err != nil {
				t.Fatal(err)
			}
		}
		var n int
		if err := s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM programs) + (SELECT COUNT(*) FROM accounts) + (SELECT COUNT(*) FROM host_logins)
			+ (SELECT COUNT(*) FROM agent_settings WHERE NOT enabled)`).Scan(&n); err != nil || n != 3*len(core.Programs)+1 {
			t.Fatalf("first-start rows, made twice: %d, %v", n, err)
		}
		take := func(host string, now int64) (core.AgentHold, bool) {
			t.Helper()
			var hold core.AgentHold
			var took bool
			if err := s.Atomic(ctx, func(db store.DB) (err error) {
				hold, took, err = db.Install().HoldTake(ctx, host, func() int64 { return now })
				return err
			}); err != nil {
				t.Fatal(err)
			}
			return hold, took
		}
		// The install's first binding has no quiet: bound_at 0.
		if h, took := take(host1, 10); !took || h != (core.AgentHold{HostID: host1, Fence: 1, Binding: 1, TakenAt: 10}) {
			t.Fatalf("the first take: %+v %v", h, took)
		}
		opened := func(fence int64) {
			t.Helper()
			if err := s.Atomic(ctx, func(db store.DB) error { return db.Install().HoldOpened(ctx, fence) }); err != nil {
				t.Fatal(err)
			}
		}
		opened(1)
		if h, took := take(host2, 11); took || h.HostID != host1 || h.Fence != 1 {
			t.Fatalf("another host's take: %+v %v", h, took)
		}
		// A restart: the pass opens again, still no quiet.
		if h, took := take(host1, 12); !took || h != (core.AgentHold{HostID: host1, Fence: 2, Binding: 1, TakenAt: 12, OpenedFence: 1}) {
			t.Fatalf("a take again on the same host: %+v %v", h, took)
		}
		if opened(1); true {
			if h, err := in.HoldRead(ctx, false); err != nil || h.OpenedFence != 1 {
				t.Fatalf("an open of a fence taken again since: %+v %v", h, err)
			}
		}
		opened(2)
		rebind := func(seenHost string, seenFence int64, host string, now int64) (core.AgentHold, bool) {
			t.Helper()
			var hold core.AgentHold
			var took bool
			if err := s.Atomic(ctx, func(db store.DB) (err error) {
				hold, took, err = db.Install().HoldRebind(ctx, seenHost, seenFence, host, func() int64 { return now })
				return err
			}); err != nil {
				t.Fatal(err)
			}
			return hold, took
		}
		if h, took := rebind(host1, 1, host2, 13); took || h.Fence != 2 {
			t.Fatalf("a rebind of a hold seen before it moved: %+v %v", h, took)
		}
		if h, took := rebind(host1, 2, host2, 14); !took || h != (core.AgentHold{HostID: host2, Fence: 3, Binding: 2, TakenAt: 14, BoundAt: 14, OpenedFence: 2}) {
			t.Fatalf("the rebind: %+v %v", h, took)
		}
		if h, took := take(host1, 15); took || h.HostID != host2 {
			t.Fatalf("the old holder's take after the rebind: %+v %v", h, took)
		}
		if h, err := in.HoldRead(ctx, false); err != nil || h.Fence != 3 {
			t.Fatalf("read: %+v %v", h, err)
		}
		if err := s.Atomic(ctx, func(db store.DB) error {
			h, err := db.Install().HoldRead(ctx, true)
			if err == nil && h.Binding != 2 {
				err = errors.New("read in a write, shared")
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	})
}

// TestARebindsQuietCountsFromItsBinding (S20): a rebind that waits for the
// hold's row behind another write reads its time once it has the row, so
// the wait takes none of its quiet.
func TestARebindsQuietCountsFromItsBinding(t *testing.T) {
	eachDB(t, func(t *testing.T, s *Store) {
		ctx := context.Background()
		var now atomic.Int64
		now.Store(10)
		clock := func() int64 { return now.Load() }
		if err := s.Atomic(ctx, func(db store.DB) error {
			if err := db.Install().EnsureInstallRows(ctx, false, 1); err != nil {
				return err
			}
			_, _, err := db.Install().HoldTake(ctx, host1, clock)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		locked, release := make(chan struct{}), make(chan struct{})
		blocker := make(chan error, 1)
		go func() {
			blocker <- s.Atomic(ctx, func(db store.DB) error {
				if _, err := db.Install().HoldRead(ctx, true); err != nil {
					return err
				}
				if _, err := db.Install().(install).r.exec(ctx, `UPDATE agent_hold SET taken_at = taken_at WHERE id = 1`); err != nil {
					return err
				}
				close(locked)
				<-release
				return nil
			})
		}()
		<-locked
		rebound := make(chan core.AgentHold, 1)
		go func() {
			var h core.AgentHold
			err := s.Atomic(ctx, func(db store.DB) (err error) {
				h, _, err = db.Install().HoldRebind(ctx, host1, 1, host2, clock)
				return err
			})
			if err != nil {
				t.Error(err)
			}
			rebound <- h
		}()
		time.Sleep(100 * time.Millisecond) // the rebind waits for the row
		now.Store(40)                      // a long wait, as long as a quiet
		close(release)
		if err := <-blocker; err != nil {
			t.Fatal(err)
		}
		if h := <-rebound; h.Binding != 2 || h.BoundAt != 40 || h.TakenAt != 40 {
			t.Fatalf("the rebind's times: %+v", h)
		}
	})
}

func TestTheInstallReadsOfTheAgents(t *testing.T) {
	eachDB(t, func(t *testing.T, s *Store) {
		ctx := context.Background()
		installRows(t, s)
		in := s.Install()

		if n, err := in.Occupancy(ctx, 1); err != nil || n != 1 {
			t.Errorf("occupancy of binding 1: %d, %v", n, err)
		}
		if n, err := in.Occupancy(ctx, 2); err != nil || n != 0 {
			t.Errorf("occupancy of binding 2: %d, %v", n, err)
		}

		folded := func(ids ...string) []string {
			if foldPaths {
				return ids
			}
			return nil
		}
		overlap := func(canonical, commonID, except string) []string {
			t.Helper()
			srcs, err := in.SourceOverlap(ctx, canonical, commonID, except)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, s := range srcs {
				ids = append(ids, s.ID)
			}
			return ids
		}
		for _, c := range []struct {
			canonical, commonID, except string
			want                        []string
		}{
			{"/Users/x/devel/game", "", "", []string{u("301")}},
			{"/Users/x/devel/game", "", u("301"), nil},
			{"/Users/x/devel", "", "", []string{u("301"), u("309")}},             // it holds both, in any workspace
			{"/Users/x/devel/game/sub", "", "", []string{u("301")}},              // held by one
			{"/Users/x/devel/gam", "", "", nil},                                  // a prefix of text, not of components
			{"/Users/x/devel/gam_", "", "", nil},                                 // no pattern
			{"/Users/y/elsewhere", "dev:1:ino:3", "", []string{u("301")}},        // one repository
			{"/", "", u("301"), []string{u("302"), u("309")}},                    // the root holds every one
			{"/Users/x/notes/../devel/game", "", "", []string{u("301")}},         // cleaned
			{"/Users/x/devel/game-two/a", "dev:9:ino:9", "", []string{u("309")}}, // its own repository named by no other
			{"/users/X/Devel/GAME/sub", "", "", folded(u("301"))},                // case-folded where folders are named so
		} {
			if got := overlap(osPath(c.canonical), c.commonID, c.except); !slices.Equal(got, c.want) {
				t.Errorf("overlap of %s %q except %q: %v, want %v", c.canonical, c.commonID, c.except, got, c.want)
			}
		}
		// A folder named in more than ASCII holds what is inside it (S23).
		if _, err := s.db.Exec(`UPDATE project_sources SET canonical = '` + osPath("/Users/é/child") + `' WHERE id = '` + u("309") + `'`); err != nil {
			t.Fatal(err)
		}
		if got := overlap(osPath("/Users/é"), "", ""); !slices.Equal(got, []string{u("309")}) {
			t.Errorf("overlap of /Users/é: %v", got)
		}
		if _, err := s.db.Exec(`UPDATE project_sources SET canonical = '` + osPath("/Users/x/devel/game-two") + `' WHERE id = '` + u("309") + `'`); err != nil {
			t.Fatal(err)
		}
		if _, err := in.SourceOverlap(ctx, "relative/path", "", ""); err == nil {
			t.Error("a relative path is no canonical one")
		}

		qs, err := in.OpenQuarantines(ctx, 1, []string{u("301")}, []string{u("702"), "not-an-id"})
		if err != nil || len(qs) != 2 || qs[0].ID != u("211") || qs[1].ID != u("212") || !qs[1].Everything {
			t.Errorf("quarantines of tree 702: %+v, %v", qs, err)
		}
		if qs, err := in.OpenQuarantines(ctx, 1, nil, []string{u("701")}); err != nil || len(qs) != 1 || qs[0].ID != u("212") {
			t.Errorf("quarantines of tree 701 (everything's only): %+v, %v", qs, err)
		}
		// Another binding's keep nothing of this one's, and the reverse.
		if qs, err := in.OpenQuarantines(ctx, 2, nil, []string{u("702")}); err != nil || len(qs) != 1 || qs[0].ID != u("214") {
			t.Errorf("binding 2's quarantines: %+v, %v", qs, err)
		}
		// What keeps a source from changing is its binding's alone: binding
		// 2's queued removal of tree 701 keeps nothing of binding 1's.
		if _, err := s.db.Exec(`INSERT INTO operations (id, workspace_id, kind, origin, source_id, worktree_id, task_id, binding, asked_by, request_id, intent, created_at, updated_seq)
			VALUES ('` + u("806") + `', '` + u("a1") + `', 'remove', 'person', '` + u("301") + `', '` + u("701") + `', '` + u("e1") + `', 2, '` + u("b1") + `', '` + u("906") + `', '` + strings.Repeat("e", 64) + `', 170, 1)`); err != nil {
			t.Fatal(err)
		}
		if use, err := in.InUse(ctx, 2, u("301"), []string{u("701")}); err != nil || use.Operations != 1 {
			t.Errorf("binding 2's use of source 301: %+v, %v", use, err)
		}
		if use, err := in.InUse(ctx, 1, u("301"), []string{u("701")}); err != nil || use.Operations != 0 {
			t.Errorf("binding 1's use of source 301 by binding 2's removal: %+v, %v", use, err)
		}
		if _, err := s.db.Exec(`DELETE FROM operations WHERE id = '` + u("806") + `'`); err != nil {
			t.Fatal(err)
		}
		if places, everything, err := in.QuarantinedPlaces(ctx, 1); err != nil || len(places) != 1 || !everything {
			t.Errorf("binding 1's places: %+v %v %v", places, everything, err)
		}
		if places, everything, err := in.QuarantinedPlaces(ctx, 3); err != nil || len(places) != 0 || everything {
			t.Errorf("binding 3's places: %+v %v %v", places, everything, err)
		}

		if r, open, err := in.OpenSourceRequest(ctx, u("c2"), 1); err != nil || !open || r.ID != u("205") || r.Kind != core.RequestSourceSet {
			t.Errorf("the open source request of project 2: %+v %v %v", r, open, err)
		}
		if _, open, err := in.OpenSourceRequest(ctx, u("c1"), 1); err != nil || open {
			t.Errorf("a request of another binding is dead: %v %v", open, err)
		}

		p, err := in.Pending(ctx, 1, store.Lapse{Fence: 1, Claimed: 50, Preparing: 50, Launched: 50})
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Ending) != 0 || len(p.Requests) != 2 || len(p.Sources) != 0 || len(p.Operations) != 0 || len(p.Cleanups) != 0 {
			t.Errorf("pending at binding 1, nothing lapsed: %+v", p)
		}
		if p, err := in.Pending(ctx, 1, store.Lapse{Fence: 2, Claimed: 50, Preparing: 50, Launched: 50}); err != nil || len(p.Ending) != 1 || p.Ending[0].ID != u("601") {
			t.Errorf("a claim of an earlier fence: %+v, %v", p.Ending, err)
		}
		if p, err := in.Pending(ctx, 1, store.Lapse{Fence: 1, Claimed: 101, Preparing: 50, Launched: 50}); err != nil || len(p.Ending) != 1 {
			t.Errorf("a claim not preparing in time: %+v, %v", p.Ending, err)
		}
		if p, err := in.Pending(ctx, 2, store.Lapse{Fence: 3}); err != nil || len(p.Sources) != 3 || len(p.Requests) != 1 {
			t.Errorf("binding 2 checks every source again: %+v, %v", p, err)
		}

		// 701 is making under a live claim: only 702, unknown, is read.
		if page, err := in.Recovery(ctx, 1, "", 1); err != nil || len(page.Operations) != 0 || len(page.Trees) != 1 || page.Trees[0].ID != u("702") ||
			page.Next != "" {
			t.Errorf("recovery: %+v, %v", page, err)
		}
	})
}

func TestTheRecoveryPassReadsRunningOperationsWithTheirSteps(t *testing.T) {
	eachDB(t, func(t *testing.T, s *Store) {
		ctx := context.Background()
		installRows(t, s)
		steps := stepsOf(`UPDATE runs SET state = 'done', reason = 'finished', ended_at = 110, reaped_at = 111 WHERE id = $601;
INSERT INTO operations (id, workspace_id, kind, origin, source_id, worktree_id, task_id, binding, asked_by, request_id, intent, created_at, updated_seq) VALUES ($804, $a1, 'remove', 'person', $301, $701, $e1, 1, $b1, $904, 'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd', 130, 1);
UPDATE operations SET state = 'running', started_at = 131 WHERE id = $804;
INSERT INTO operation_steps (operation_id, workspace_id, n, step, data, at) SELECT id, workspace_id, steps + 1, 'inspected', '{}', 132 FROM operations WHERE id = $804;
UPDATE operations SET step = 'inspected', steps = 1 WHERE id = $804;
INSERT INTO inventories (id, workspace_id, operation_id, worktree_id, binding, mode, digest, facts, at) VALUES ($8a1, $a1, $804, $701, 1, 'tree', 'sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', '{"dirty": 2}', 142);
INSERT INTO operation_steps (operation_id, workspace_id, n, step, data, at) SELECT id, workspace_id, steps + 1, 'moving:before', '{}', 143 FROM operations WHERE id = $804;
UPDATE operations SET step = 'moving:before', steps = 2 WHERE id = $804;`)
		if err := runWriterCase(ctx, s.db, s.d, &parents{}, writerCase{ok: true, steps: steps}); err != nil {
			t.Fatal(err)
		}
		page, err := s.Install().Recovery(ctx, 1, "", 10)
		if err != nil || len(page.Operations) != 1 || page.Next != "" {
			t.Fatalf("recovery: %+v, %v", page, err)
		}
		op := page.Operations[0]
		if op.Operation.ID != u("804") || len(op.Steps) != 2 || op.Steps[1].Step != "moving:before" || op.Inventory == nil || op.Inventory.ID != u("8a1") {
			t.Errorf("the running removal: %+v", op)
		}
		// 701 was making with its claim reaped; 702 is unknown: both are
		// observed once, read here a page at a time after the operation.
		var trees []string
		for cursor := ""; ; {
			page, err := s.Install().Recovery(ctx, 1, cursor, 1)
			if err != nil {
				t.Fatal(err)
			}
			for _, tree := range page.Trees {
				trees = append(trees, tree.ID)
			}
			if cursor = page.Next; cursor == "" {
				break
			}
		}
		if !slices.Equal(trees, []string{u("701"), u("702")}) {
			t.Errorf("trees: %v", trees)
		}
	})
}

// TestACleanUpIsDueOnAMergedTreeNotHeld: Pending lists a clean-up of a
// merged tree with something on disk, no claim on it not reaped and
// nothing open on it; a clean-up refused for risk holds it until a
// person's removal comes after, and that one's open removal holds it
// while it is open.
func TestACleanUpIsDueOnAMergedTreeNotHeld(t *testing.T) {
	eachDB(t, func(t *testing.T, s *Store) {
		ctx := context.Background()
		installRows(t, s)
		due := func(want ...string) {
			t.Helper()
			p, err := s.Install().Pending(ctx, 1, store.Lapse{Fence: 1})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, tree := range p.Cleanups {
				got = append(got, tree.ID)
			}
			if !slices.Equal(got, want) {
				t.Errorf("clean-ups: %v, want %v", got, want)
			}
		}
		run := func(stmts string) {
			t.Helper()
			if err := runWriterCase(ctx, s.db, s.d, &parents{}, writerCase{ok: true, steps: stepsOf(stmts)}); err != nil {
				t.Fatal(err)
			}
		}
		// 701 merged while its claim is not reaped; 702 merged, unknown: a
		// person looks at it first.
		run(`UPDATE worktrees SET disk = 'made', opened_at = 101 WHERE id = $701;
UPDATE worktrees SET end_state = 'merged', ended_at = 140 WHERE id = $701;
UPDATE worktrees SET opened_at = 102 WHERE id = $702;
UPDATE worktrees SET end_state = 'merged', ended_at = 141 WHERE id = $702;`)
		due()
		run(`UPDATE runs SET state = 'done', reason = 'finished', ended_at = 110, reaped_at = 111 WHERE id = $601;`)
		due(u("701"))
		run(`INSERT INTO operations (id, workspace_id, kind, origin, source_id, worktree_id, task_id, binding, request_id, intent, created_at, updated_seq) VALUES ($804, $a1, 'remove', 'system', $301, $701, $e1, 1, $904, 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', 150, 1);
UPDATE operations SET state = 'running', started_at = 150 WHERE id = $804;`)
		due()
		run(`UPDATE operations SET state = 'failed', outcome = 'needs_confirmation', ended_at = 151 WHERE id = $804;`)
		due()
		run(`INSERT INTO operations (id, workspace_id, kind, origin, source_id, worktree_id, task_id, binding, asked_by, request_id, intent, created_at, updated_seq) VALUES ($805, $a1, 'remove', 'person', $301, $701, $e1, 1, $b1, $905, 'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd', 160, 1);`)
		due()
		run(`UPDATE operations SET state = 'canceled', outcome = 'by_person', ended_by = $b1, ended_at = 161 WHERE id = $805;`)
		due(u("701"))
	})
}
