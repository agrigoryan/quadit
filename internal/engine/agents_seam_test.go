package engine_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// seamWorld is a world whose agents are held by this process, through
// the seam.
type seamWorld struct {
	*world
	k    *clock
	host string
	h    *engine.Hold
	r    *engine.Runner
}

// held takes the hold for a new host and is past its quiet.
func held(t *testing.T, st store.Store, projects ...string) *seamWorld {
	t.Helper()
	w := newWorld(t, st)
	k := w.withClock()
	w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	w.agent("alpha")
	w.ready(projects...)
	sw := &seamWorld{world: w, k: k, host: id.New()}
	sw.take()
	return sw
}

// take takes the hold again, as a restart of the process does.
func (sw *seamWorld) take() {
	sw.t.Helper()
	if sw.h != nil {
		sw.h.Close()
	}
	h, err := sw.e.TakeHold(sw.ctx(), engine.HoldOptions{Host: sw.host})
	if err != nil {
		sw.t.Fatal(err)
	}
	sw.t.Cleanup(h.Close)
	sw.h, sw.r = h, sw.e.Runner(sw.ctx(), h)
}

func (sw *seamWorld) fence() seam.Fence { return seam.Fence(sw.h.Fence()) }

// grant grants the next run, failing when there is none.
func (sw *seamWorld) grant() *seam.Grant {
	sw.t.Helper()
	g, wait, err := sw.r.Grant(sw.fence(), id.New())
	if err != nil || g == nil {
		sw.t.Fatalf("grant: %v, wait %v", err, wait)
	}
	return g
}

// noGrant checks that nothing is granted, for reasons.
func (sw *seamWorld) noGrant(reasons ...string) {
	sw.t.Helper()
	g, wait, err := sw.r.Grant(sw.fence(), id.New())
	if err != nil || g != nil || strings.Join(wait.Reasons, ",") != strings.Join(reasons, ",") {
		sw.t.Fatalf("grant: want none for %v, got %v, %v, %v", reasons, g, wait, err)
	}
}

func (sw *seamWorld) pending() seam.Work {
	sw.t.Helper()
	work, err := sw.r.Pending(sw.fence())
	sw.ok("pending", err)
	return work
}

// TestOnlyARebindWaitsAQuiet: the install's first take admits at once;
// after a rebind nothing is granted for the quiet, and the wait says how
// much of it is left, so the runner asks again as it ends.
func TestOnlyARebindWaitsAQuiet(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the hero", "assignee": "@alpha"})
		sw.grant()

		sw.h.Close()
		there := id.New()
		h, err := sw.e.RebindHold(sw.ctx(), engine.HoldOptions{Host: there}, sw.host, sw.h.Fence())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(h.Close)
		sw.host, sw.h, sw.r = there, h, sw.e.Runner(sw.ctx(), h)
		sw.install("project_sources", map[string]any{"checked_binding": h.Binding()})
		left := func(want time.Duration) {
			t.Helper()
			g, wait, err := sw.r.Grant(sw.fence(), id.New())
			if err != nil || g != nil || strings.Join(wait.Reasons, ",") != core.WaitsQuiet || wait.After != want {
				t.Fatalf("grant in the quiet: %v, %+v, %v; want quiet, %v left", g, wait, err, want)
			}
		}
		left(engine.HoldQuiet)
		sw.k.pass(20 * time.Second)
		left(engine.HoldQuiet - 20*time.Second)
		sw.k.pass(engine.HoldQuiet - 20*time.Second)
		sw.grant()
	})
}

// TestTheRunnerIsWokenWhenAGrantMayFollow: the engine's writes for the
// runner that free what kept a grant (a claim reaped, a quarantine found
// gone, a request answered, a source checked) wake it, so the grant does
// not wait for its next round; a refused one does not.
func TestTheRunnerIsWokenWhenAGrantMayFollow(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		woken := 0
		sw.r.Wake = func() { woken++ }
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		g := sw.grant()
		sw.ok("reaped", sw.r.Reaped(sw.fence(), g.Ref.ClaimID))
		if woken != 1 {
			t.Fatalf("woken by a reap: %d", woken)
		}
		sw.ok("unquarantined", sw.r.Unquarantined(sw.fence(), "g1"))
		if woken != 2 {
			t.Fatalf("woken by a quarantine gone: %d", woken)
		}
		if err := sw.r.Answer(sw.fence(), id.New(), seam.Answer{State: seam.AnswerDone}); err == nil {
			t.Fatal("an answer to no request")
		}
		if err := sw.r.Reaped(sw.fence()+1, g.Ref.ClaimID); err == nil {
			t.Fatal("a reap at another fence")
		}
		if woken != 2 {
			t.Fatalf("woken by refused calls: %d", woken)
		}
	})
}

// TestARunGoesThroughTheSeam: a run is granted after the quiet, with its
// source, items and token; it prepares, launches, is accepted, writes its
// transcript and its session's list, and ends; the scan lists it ending
// until it is reaped. A fence that is not the hold's is refused as
// seam.ErrFence by a method of each kind, and so is the fence of a hold
// taken again (the row's comparison: TestTheHoldsRowFencesALiveHandle).
func TestARunGoesThroughTheSeam(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		key := sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		// The install's first take: no quiet.
		g := sw.grant()
		if g.Task.Key != key || g.Ref.Fence != sw.fence() || g.Attempt != 1 || !auth.IsAPIToken(g.Token) || len(g.Items) != 1 ||
			len(g.Sources) != 1 || !g.Sources[0].Main || g.Sources[0].Project != "SVA" || g.Tree != nil || g.Session.Resume || g.Workspace != sw.ws.ID {
			t.Fatalf("the grant: %+v", g)
		}
		sw.noGrant()
		ref := g.Ref

		sw.ok("preparing", sw.r.Preparing(ref))
		sw.ok("launched", sw.r.Launched(ref))
		if _, err := sw.r.Accept(ref, seam.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true, SessionGen: g.Session.Generation + 1}); err == nil {
			t.Fatal("an accept naming a generation the grant did not give")
		}
		accept := seam.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true, SessionGen: g.Session.Generation}
		_, err := sw.r.Accept(ref, accept)
		sw.ok("accept", err)
		_, err = sw.r.Accept(ref, accept)
		sw.ok("the accept again", err)
		if r := sw.run(ref.Run); r.State != core.RunRunning || r.SessionGen != 0 || r.Generation != 1 {
			t.Fatalf("accepted: %s, session_gen %d, generation %d", r.State, r.SessionGen, r.Generation)
		}
		plan := &wire.SessionPlan{Tasks: []wire.PlanTask{{ID: "1", Subject: "Sketch", Status: "done"}}}
		sw.ok("items", sw.r.Items(ref, seam.ItemsWrite{Batch: id.New(), Items: []wire.RunItem{{Ordinal: g.NextOrdinal, Kind: wire.ItemText, State: wire.ItemOK,
			Body: "Drawing."}}, Plan: plan, SessionGen: g.Session.Generation}))
		// A list named for another generation is not the session's.
		other := &wire.SessionPlan{Tasks: []wire.PlanTask{{ID: "1", Subject: "Elsewhere", Status: "done"}}}
		sw.ok("items of another generation", sw.r.Items(ref, seam.ItemsWrite{Batch: id.New(), Items: []wire.RunItem{}, Plan: other, SessionGen: g.Session.Generation + 1}))
		end := seam.Ended{ID: id.New(), State: wire.StateDone, Final: "Drawn.", Files: []wire.FileChange{{Project: "SVA", Path: "boss.png", Added: 1}},
			Mark: &wire.SessionMark{MTime: 5, Size: 7}, SessionGen: g.Session.Generation}
		sw.ok("end", sw.r.End(ref, end))
		sw.ok("the end again", sw.r.End(ref, end))
		r := sw.run(ref.Run)
		if r.State != core.RunDone || len(r.Files) != 1 || r.Files[0].Project != "SVA" {
			t.Fatalf("ended: %+v", r)
		}
		var conv core.AgentSession
		sw.ok("the session", sw.db().Get(sw.ctx(), &conv, store.Eq("id", r.SessionID)))
		if conv.NativeSession != accept.ProgramSession || !strings.Contains(string(conv.Plan), "Sketch") || conv.FileMark == "" {
			t.Fatalf("the session: %+v", conv)
		}
		if work := sw.pending(); len(work.Ending) != 1 || work.Ending[0].Why != "ended" || work.Ending[0].ClaimID != ref.ClaimID {
			t.Fatalf("ending: %+v", work.Ending)
		}
		sw.ok("reaped", sw.r.Reaped(sw.fence(), ref.ClaimID))
		sw.ok("reaped again", sw.r.Reaped(sw.fence(), ref.ClaimID))
		if work := sw.pending(); len(work.Ending) != 0 || sw.run(ref.Run).ReapedAt == 0 {
			t.Fatalf("after the reap: %+v", work.Ending)
		}

		// A fence not the hold's, and the hold taken again.
		wrong := ref
		wrong.Fence++
		for name, call := range map[string]func() error{
			"preparing": func() error { return sw.r.Preparing(wrong) },
			"items":     func() error { return sw.r.Items(wrong, seam.ItemsWrite{Batch: id.New(), Items: []wire.RunItem{}}) },
			"end":       func() error { return sw.r.End(wrong, end) },
			"reaped":    func() error { return sw.r.Reaped(wrong.Fence, ref.ClaimID) },
			"grant":     func() error { _, _, err := sw.r.Grant(wrong.Fence, id.New()); return err },
			"pending":   func() error { _, err := sw.r.Pending(wrong.Fence); return err },
			"probe":     func() error { _, err := sw.r.ProbeBegin(wrong.Fence); return err },
			"settle":    func() error { return sw.r.Settle(wrong.Fence) },
		} {
			if err := call(); !errors.Is(err, seam.ErrFence) {
				t.Fatalf("another fence, %s: %v", name, err)
			}
		}
		old := sw.r
		sw.take()
		if err := old.Preparing(ref); !errors.Is(err, seam.ErrFence) {
			t.Fatalf("the old hold's runner: %v", err)
		}
		if _, err := old.Pending(ref.Fence); !errors.Is(err, seam.ErrFence) {
			t.Fatalf("the old hold's scan: %v", err)
		}
	})
}

// TestATreeIsMadeGivenUpBusyAndGrantedAgain: a task in a worktree source
// is granted a new tree; a branch git has already is renamed; a busy lock
// before the launch gives the claim up, its reap gives the run back with a
// backoff, and the next grant goes on in the same tree once made. A claim
// of an earlier fence is given up by Settle. Capacity counts unreaped
// claims.
func TestATreeIsMadeGivenUpBusyAndGrantedAgain(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sw.worktrees(host{}, "SVA")
		sw.install("project_sources", map[string]any{"checked_binding": sw.h.Binding()}, store.Eq("project_id", sw.projectID("SVA")))
		key := sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		sw.k.pass(engine.HoldQuiet + time.Second)

		g := sw.grant()
		tr := g.Tree
		if tr == nil || tr.Disk != seam.DiskNone || tr.Slot != 1 || !place.OurBranch(key, tr.Branch) || tr.Base != "main" {
			t.Fatalf("the tree: %+v", tr)
		}
		ref := g.Ref
		sw.ok("preparing", sw.r.Preparing(ref))
		branch, err := sw.r.BranchTaken(ref, tr.ID, tr.Branch)
		sw.ok("branch taken", err)
		if branch == tr.Branch || !place.OurBranch(key, branch) {
			t.Fatalf("the new branch: %s", branch)
		}
		sw.ok("making", sw.r.WorktreeStep(ref, tr.ID, seam.DiskNone, seam.DiskMaking, seam.TreeFacts{Branch: branch, BaseOID: "abc"}))
		sw.ok("made", sw.r.WorktreeStep(ref, tr.ID, seam.DiskMaking, seam.DiskMade, seam.TreeFacts{Branch: branch, BaseOID: "abc"}))
		sw.ok("setup", sw.r.WorktreeStep(ref, tr.ID, seam.DiskMade, seam.DiskMade, seam.TreeFacts{Setup: seam.SetupDone}))
		if _, ok := seam.AsRefused(sw.r.WorktreeStep(ref, tr.ID, seam.DiskNone, seam.DiskMaking, seam.TreeFacts{})); !ok {
			t.Fatal("a step from a disk the tree is not at")
		}

		sw.ok("unprepared", sw.r.Unprepared(ref, core.WaitsTreeBusy))
		if work := sw.pending(); len(work.Ending) != 1 || work.Ending[0].Why != "give_up" {
			t.Fatalf("given up: %+v", work.Ending)
		}
		sw.ok("reaped", sw.r.Reaped(sw.fence(), ref.ClaimID))
		r := sw.run(ref.Run)
		if r.State != core.RunRequested || r.NotBefore == 0 || r.BusyReason != core.WaitsTreeBusy || r.Attempt != 1 || r.ClaimID != "" {
			t.Fatalf("back to requested: %+v", r)
		}
		sw.noGrant()
		sw.k.pass(6 * time.Second)
		again := sw.grant()
		if again.Ref.Run != ref.Run || again.Tree == nil || again.Tree.ID != tr.ID || again.Tree.Disk != seam.DiskMade || again.Tree.Branch != branch ||
			again.Tree.Setup != seam.SetupDone {
			t.Fatalf("granted again: %+v", again.Tree)
		}
		if r := sw.run(ref.Run); r.NotBefore != 0 || r.BusyReason != "" {
			t.Fatalf("the backoff after the grant: %+v", r)
		}
		facts := seam.WorktreeFacts{Places: place.Present, Folder: place.Present, Removed: place.Absent, AdminDir: place.Present,
			Registration: place.Present, Branch: place.Present, HeadOnBranch: place.Present, OutElsewhere: place.Absent}
		if _, err := sw.r.Observed(sw.fence(), tr.ID, again.Tree.Version, facts, id.New()); err == nil {
			t.Fatal("a tree observed by one that does not own it")
		}
		disk, err := sw.r.Observed(sw.fence(), tr.ID, again.Tree.Version, facts, again.Ref.ClaimID)
		if err != nil || disk != seam.DiskMade {
			t.Fatalf("observed: %s, %v", disk, err)
		}
		if _, err := sw.r.Observed(sw.fence(), tr.ID, again.Tree.Version, facts, again.Ref.ClaimID); err == nil {
			t.Fatal("stale facts were written")
		}

		// Parallel 1: a second task waits busy while the claim is unreaped.
		sw.install("agent_settings", map[string]any{"parallel": 1}, store.Eq("id", 1))
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the hero", "assignee": "@alpha"})
		sw.noGrant(core.WaitsBusy)

		// A restart: the claim of the earlier fence, never launched, is
		// given up, and goes back to requested at its reap.
		sw.take()
		sw.ok("settle", sw.r.Settle(sw.fence()))
		if r := sw.run(ref.Run); r.ClaimEnd != core.ClaimGiveUp {
			t.Fatalf("settled: %+v", r)
		}
		sw.ok("reaped", sw.r.Reaped(sw.fence(), again.Ref.ClaimID))
		if r := sw.run(ref.Run); r.State != core.RunRequested || r.Attempt != 2 {
			t.Fatalf("after the settle's reap: %+v", r)
		}
		sw.ok("abandon of no claim", sw.r.Abandon(sw.fence(), id.New()))
	})
}

// TestAnInstallOlderThanAProgramRunsIt: an install that first ran agents
// before Quadit knew Antigravity has no row of it, and says it is not
// installed. The next start of the server adds it, the probe's find is
// kept, and the run that waited goes, nothing asked again.
func TestAnInstallOlderThanAProgramRunsIt(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		of := store.Eq("program", core.ProgramAntigravity)
		for _, table := range []string{"host_logins", "accounts", "programs"} {
			if _, err := sw.db().Delete(sw.ctx(), table, of); err != nil {
				t.Fatal(err)
			}
		}
		sw.do(sw.owner.ID, "agent.create", M{"program": core.ProgramAntigravity, "name": "Gemini", "handle": "gemini"})
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@gemini"})
		probe := func() {
			t.Helper()
			ref, err := sw.r.ProbeBegin(sw.fence())
			sw.ok("probe", err)
			sw.ok("programs", sw.r.Programs(ref, []seam.Found{{Program: core.ProgramAntigravity, Version: "1.6.5", SignedIn: true, SignIn: core.SignInSubscription, Path: "/bin/agy"}}))
		}
		probe()
		sw.noGrant()
		var waiting []core.Run
		sw.ok("runs", sw.db().List(sw.ctx(), &waiting, store.Q{}))
		waits, err := sw.e.RunsWaitFor(sw.ctx(), sw.db(), waiting, sw.k.now().UnixMilli())
		if err != nil || len(waiting) != 1 || waits[waiting[0].ID].Reason != core.WaitsNotInstalled {
			t.Fatalf("the runs %+v wait for %+v, %v", waiting, waits, err)
		}

		sw.take()
		probe()
		if g := sw.grant(); g.Agent.Program != core.ProgramAntigravity || g.Ref.Run != waiting[0].ID {
			t.Fatalf("granted run %s of %q, want the one that waited", g.Ref.Run, g.Agent.Program)
		}
		sw.take() // the rows are there: nothing is added twice
		if n, err := sw.st.Count(sw.ctx(), "host_logins", of); err != nil || n != 1 {
			t.Fatalf("%d sign-ins of it, %v", n, err)
		}
	})
}

// TestAnotherSetupAsksWhoIsSignedInAgain: whose settings the programs work
// with is the install admin's to choose; another choice forgets who was
// signed in, has the host look, and passes over what was begun before it,
// so nothing starts until the program is seen signed in there.
func TestAnotherSetupAsksWhoIsSignedInAgain(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sw.k.pass(engine.HoldQuiet + time.Second)
		look := func(signedIn bool) seam.ProbeRef {
			t.Helper()
			ref, err := sw.r.ProbeBegin(sw.fence())
			sw.ok("probe", err)
			sw.ok("programs", sw.r.Programs(ref, []seam.Found{{Program: core.ProgramClaude, Version: "2.0", SignedIn: signedIn, Path: "/bin/claude"}}))
			return ref
		}
		probes := func() int {
			t.Helper()
			asked, err := sw.st.Install().Requests(sw.ctx(), 20)
			sw.ok("requests", err)
			return len(slices.DeleteFunc(asked, func(q core.HostRequest) bool { return q.Kind != core.RequestProbe }))
		}
		if ref := look(true); ref.Setup != core.SetupClean {
			t.Fatalf("a new install's setup is %q", ref.Setup)
		}
		before, err := sw.r.ProbeBegin(sw.fence())
		sw.ok("probe", err)
		clean, personal, wrong := core.SetupClean, core.SetupPersonal, "mine"
		sw.ok("the same", sw.e.SetAgents(sw.ctx(), sw.owner.ID, engine.AgentsChange{Setup: &clean}))
		if n := probes(); n != 0 {
			t.Fatalf("looked at %d times for the same setup", n)
		}
		if err := sw.e.SetAgents(sw.ctx(), sw.owner.ID, engine.AgentsChange{Setup: &wrong}); err == nil {
			t.Fatal("a setup not known was taken")
		}
		sw.ok("another", sw.e.SetAgents(sw.ctx(), sw.owner.ID, engine.AgentsChange{Setup: &personal}))
		if n := probes(); n != 1 {
			t.Fatalf("asked the host %d times to look", n)
		}
		read, err := sw.e.ReadAgents(sw.ctx(), "", true, true)
		sw.ok("read", err)
		if slices.ContainsFunc(read.Logins, func(l engine.LoginView) bool { return l.SignedIn || !l.Looking }) {
			t.Fatalf("while it looks: %+v", read.Logins)
		}
		sw.ok("the one begun before", sw.r.Programs(before, []seam.Found{{Program: core.ProgramClaude, Version: "2.0", SignedIn: true, Path: "/bin/claude"}}))
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		sw.noGrant()
		if ref := look(true); ref.Setup != core.SetupPersonal {
			t.Fatalf("probed in %q", ref.Setup)
		}
		if g := sw.grant(); g.Agent.Setup != core.SetupPersonal {
			t.Fatalf("granted in %q", g.Agent.Setup)
		}
	})
}

// TestTheHolderReportsWhatItFinds: a probe's programs are written under
// its observation and an older one's are not; a group that could not be
// reaped is quarantined once, keeps its source from grants, and goes when
// found gone; an accept after its session moved on is superseded, the
// run ended interrupted.
func TestTheHolderReportsWhatItFinds(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sw.k.pass(engine.HoldQuiet + time.Second)

		older, err := sw.r.ProbeBegin(sw.fence())
		sw.ok("probe", err)
		newer, err := sw.r.ProbeBegin(sw.fence())
		sw.ok("probe", err)
		sw.ok("programs", sw.r.Programs(newer, []seam.Found{{Program: core.ProgramClaude, Version: "2.0", SignedIn: true, Path: "/bin/claude", SignInCommand: "/bin/claude auth login"}}))
		sw.ok("older programs", sw.r.Programs(older, []seam.Found{{Program: core.ProgramClaude, Version: "1.5", SignedIn: true}}))
		var p core.Program
		sw.ok("program", sw.st.Get(sw.ctx(), &p, store.Eq("program", core.ProgramClaude)))
		if p.Version != "2.0" || !p.Found || p.SignInCommand != "/bin/claude auth login" {
			t.Fatalf("the program: %+v", p)
		}

		var src core.ProjectSource
		sw.ok("source", sw.db().Get(sw.ctx(), &src, store.Eq("project_id", sw.projectID("SVA"))))
		sw.install("project_sources", map[string]any{"checked_binding": sw.h.Binding()}, store.Eq("id", src.ID))
		q := seam.QuarantineRow{Why: "not_gone", Record: system.GroupRecord{ID: "g1", Locks: []system.HeldLock{{Path: "/src/SVA/.lock",
			Place: system.Place{Source: src.ID}}}}}
		sw.ok("quarantine", sw.r.Quarantine(sw.fence(), q))
		sw.ok("quarantine again", sw.r.Quarantine(sw.fence(), q))
		if n, err := sw.st.Count(sw.ctx(), "quarantine_places"); err == nil && n != 1 {
			t.Fatalf("places: %d", n)
		}
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		sw.noGrant()
		sw.ok("unquarantined", sw.r.Unquarantined(sw.fence(), "g1"))
		g := sw.grant()

		// The session moved on (a person reset it) between the launch and
		// the accept.
		sw.ok("preparing", sw.r.Preparing(g.Ref))
		sw.ok("launched", sw.r.Launched(g.Ref))
		sw.install("agent_sessions", map[string]any{"generation": 5}, store.Eq("id", sw.run(g.Ref.Run).SessionID))
		if _, err := sw.r.Accept(g.Ref, seam.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true}); !errors.Is(err, seam.ErrSuperseded) {
			t.Fatalf("a superseded accept: %v", err)
		}
		if r := sw.run(g.Ref.Run); r.State != core.RunFailed || r.Reason != core.RunInterrupted {
			t.Fatalf("superseded: %s %s", r.State, r.Reason)
		}
	})
}

// TestTheModelsAProgramLists: the holder's list is kept whole, an empty one
// or one read signed out never replaces it, and a run gets its agent's
// reasoning level as far as the agent's model takes it.
func TestTheModelsAProgramLists(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sw.k.pass(engine.HoldQuiet + time.Second)
		names := func() string {
			t.Helper()
			view, err := sw.e.ReadAgents(sw.ctx(), "", true, true)
			sw.ok("agents", err)
			var out []string
			for _, p := range view.Programs {
				for _, m := range p.Models {
					out = append(out, p.Program+"/"+m.ID)
				}
			}
			return strings.Join(out, " ")
		}
		few := []core.Model{{ID: "small", Name: "Small", Default: true}}
		all := []core.Model{{ID: "big", Name: "Big", Default: true, Levels: []string{"low", "medium", "high"}}, {ID: "small", Name: "Small"}}
		sw.ok("signed out, the first list", sw.r.Models(sw.fence(), core.ProgramClaude, few, false))
		if got := names(); got != "claude/small" {
			t.Fatalf("models %q", got)
		}
		sw.ok("signed in", sw.r.Models(sw.fence(), core.ProgramClaude, all, true))
		sw.ok("signed out", sw.r.Models(sw.fence(), core.ProgramClaude, few, false))
		sw.ok("none", sw.r.Models(sw.fence(), core.ProgramClaude, nil, true))
		if got := names(); got != "claude/big claude/small" {
			t.Fatalf("models %q", got)
		}
		if err := sw.r.Models(sw.fence()-1, core.ProgramClaude, few, true); err == nil {
			t.Fatal("a server that no longer holds the agents wrote a list")
		}

		sw.do(sw.owner.ID, "agent.update", M{"id": "@alpha", "program": core.ProgramClaude, "model": "", "effort": "max"})
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		if g := sw.grant(); g.Agent.Effort != "high" || g.Agent.Model != "" {
			t.Fatalf("the run gets %q at %q", g.Agent.Model, g.Agent.Effort)
		}
	})
}

// TestATreeKeepsItsSlot: each new tree of a source takes the lowest slot
// no live tree of it holds, and keeps it while trees before it end.
func TestATreeKeepsItsSlot(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sw.worktrees(host{}, "SVA")
		sw.install("project_sources", map[string]any{"checked_binding": sw.h.Binding()}, store.Eq("project_id", sw.projectID("SVA")))
		for _, handle := range []string{"beta", "gamma", "delta"} {
			sw.agent(handle)
		}
		sw.ready("SVA")
		sw.install("agent_settings", map[string]any{"parallel": 4}, store.Eq("id", 1))
		for _, handle := range []string{"alpha", "beta", "gamma"} {
			sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw for " + handle, "assignee": "@" + handle})
		}
		sw.k.pass(engine.HoldQuiet + time.Second)
		var trees []*seam.GrantTree
		for range 3 {
			trees = append(trees, sw.grant().Tree)
		}
		for i, tr := range trees {
			if tr == nil || tr.Slot != i+1 {
				t.Fatalf("tree %d: %+v", i+1, tr)
			}
		}
		sw.install("worktrees", map[string]any{"end_state": core.TreeAbandoned, "ended_at": 1}, store.Eq("id", trees[0].ID))
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw for delta", "assignee": "@delta"})
		if tr := sw.grant().Tree; tr == nil || tr.Slot != 1 {
			t.Fatalf("the fourth tree: %+v", tr)
		}
		var third core.Worktree
		sw.ok("the third tree", sw.db().Get(sw.ctx(), &third, store.Eq("id", trees[2].ID)))
		if third.Slot != 3 {
			t.Fatalf("the third tree's slot: %d", third.Slot)
		}
	})
}

// TestTheHoldsRowFencesALiveHandle (S19, S33): a handle still live in its
// process whose row has moved on, by its fence (another take) or by its
// binding alone (a restore, which keeps host and fence), is refused by the row at its next write, a
// workspace's, the install's or a transcript's, and by its scan, each as
// seam.ErrFence, and is lost by it.
func TestTheHoldsRowFencesALiveHandle(t *testing.T) {
	t.Parallel()
	writes := []struct {
		name  string
		write func(sw *seamWorld, ref seam.ClaimRef) error
	}{
		{"a workspace's", func(sw *seamWorld, ref seam.ClaimRef) error {
			return sw.r.End(ref, seam.Ended{ID: id.New(), State: wire.StateDone, Final: "Drawn."})
		}},
		{"the install's", func(sw *seamWorld, ref seam.ClaimRef) error {
			_, err := sw.r.ProbeBegin(ref.Fence)
			return err
		}},
		{"a transcript's", func(sw *seamWorld, ref seam.ClaimRef) error {
			return sw.r.Items(ref, seam.ItemsWrite{Batch: id.New(), Items: []wire.RunItem{{Ordinal: 1, Kind: wire.ItemText, State: wire.ItemOK, Body: "Drawing."}}})
		}},
		{"the scan's", func(sw *seamWorld, ref seam.ClaimRef) error {
			_, err := sw.r.Pending(ref.Fence)
			return err
		}},
	}
	for _, moved := range []string{"fence", "binding"} {
		for _, w := range writes {
			testdb.Each(t, func(t *testing.T, st store.Store) {
				sw := held(t, st, "SVA")
				sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
				g := sw.grant()
				sw.ok("preparing", sw.r.Preparing(g.Ref))
				sw.ok("launched", sw.r.Launched(g.Ref))
				_, err := sw.r.Accept(g.Ref, seam.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true, SessionGen: g.Session.Generation})
				sw.ok("accept", err)
				// The row moves on; the handle does not know.
				// (a take of the same host in another process; a restore)
				if moved == "fence" {
					err = sw.st.Atomic(sw.ctx(), func(db store.DB) error {
						_, _, err := db.Install().HoldTake(sw.ctx(), sw.host, func() int64 { return sw.e.Now() })
						return err
					})
				} else {
					err = sw.st.Restore(sw.ctx(), func(l store.Loader) error { return l.BindPastLoaded(sw.ctx(), sw.e.Now()) })
				}
				sw.ok("the row moved on", err)
				if row, err := sw.st.Install().HoldRead(sw.ctx(), false); err != nil || row.HostID != sw.host ||
					(row.Fence == sw.h.Fence()) == (moved == "fence") || (row.Binding == sw.h.Binding()) == (moved == "binding") {
					t.Fatalf("the row: %+v %v", row, err)
				}
				if sw.h.Why() != nil {
					t.Fatal("the handle lost before it wrote")
				}
				if err := w.write(sw, g.Ref); !errors.Is(err, seam.ErrFence) {
					t.Fatalf("%s moved, %s write: %v", moved, w.name, err)
				}
				if sw.h.Why() == nil {
					t.Fatalf("%s moved, %s write: the handle is not lost", moved, w.name)
				}
			})
		}
	}
}

// TestAClaimLivesOnlyAsItMay (S15–S18): Abandon settles a claim never
// launched, not a launched one, which only its reap does; a claim that
// lapsed is not renewed by a late Preparing or Launched, while a replay
// of one in time is still done; a superseded Accept sent again is
// superseded again, and its id with another generation is refused; a
// transcript's write sent again takes no rev and tells nobody, and an
// older one does not undo a newer.
func TestAClaimLivesOnlyAsItMay(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		told := 0
		sw.e.OnTranscript = func(string) { told++ }
		n := 0
		next := func() *seam.Grant {
			t.Helper()
			n++
			sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": fmt.Sprintf("Draw boss %d", n), "assignee": "@alpha"})
			return sw.grant()
		}
		claim := func() *seam.Grant {
			t.Helper()
			g := next()
			sw.ok("preparing", sw.r.Preparing(g.Ref))
			sw.ok("preparing again", sw.r.Preparing(g.Ref))
			sw.ok("launched", sw.r.Launched(g.Ref))
			sw.ok("launched again", sw.r.Launched(g.Ref))
			return g
		}

		// S15: a launched claim is not abandoned.
		g := claim()
		if no, _ := seam.AsRefused(sw.r.Abandon(sw.fence(), g.Ref.ClaimID)); no == nil || no.Reason != "launched" {
			t.Fatalf("a launched claim abandoned: %+v", no)
		}
		if r := sw.run(g.Ref.Run); r.State != core.RunClaimed || r.ReapedAt != 0 {
			t.Fatalf("after the abandon: %+v", r)
		}

		// S17: the accept, superseded once its claim lapsed, is so again.
		sw.k.pass(10*time.Minute + time.Second)
		accept := seam.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true, SessionGen: g.Session.Generation}
		for range 2 {
			if _, err := sw.r.Accept(g.Ref, accept); !errors.Is(err, seam.ErrSuperseded) {
				t.Fatalf("a superseded accept: %v", err)
			}
		}
		other := accept
		other.SessionGen++
		if _, err := sw.r.Accept(g.Ref, other); err == nil || errors.Is(err, seam.ErrSuperseded) {
			t.Fatalf("its id for another generation: %v", err)
		}
		sw.ok("reaped", sw.r.Reaped(sw.fence(), g.Ref.ClaimID))

		// S16: a claim that lapsed is not prepared nor launched late.
		g = next()
		sw.k.pass(time.Minute + time.Second)
		if err := sw.r.Preparing(g.Ref); err == nil {
			t.Fatal("a lapsed claim prepared")
		}
		if r := sw.run(g.Ref.Run); r.PreparingAt != 0 {
			t.Fatalf("prepared late: %+v", r)
		}
		sw.ok("reaped", sw.r.Reaped(sw.fence(), g.Ref.ClaimID))
		g = next()
		sw.ok("preparing", sw.r.Preparing(g.Ref))
		sw.k.pass(15*time.Minute + time.Second)
		if err := sw.r.Launched(g.Ref); err == nil {
			t.Fatal("a lapsed claim launched")
		}
		if r := sw.run(g.Ref.Run); r.LaunchedAt != 0 {
			t.Fatalf("launched late: %+v", r)
		}
		sw.ok("reaped", sw.r.Reaped(sw.fence(), g.Ref.ClaimID))

		// S18: a transcript's write sent again.
		g = claim()
		_, err := sw.r.Accept(g.Ref, seam.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true, SessionGen: g.Session.Generation})
		sw.ok("accept", err)
		rev := func() int64 {
			t.Helper()
			var tr core.RunTranscript
			sw.ok("the transcript", sw.db().Get(sw.ctx(), &tr, store.Eq("run_id", g.Ref.Run)))
			return tr.Rev
		}
		item := func(batch, state string) seam.ItemsWrite {
			return seam.ItemsWrite{Batch: batch, Items: []wire.RunItem{{Ordinal: g.NextOrdinal, Kind: wire.ItemTool, State: state, Tool: "Bash", Title: "ls"}},
				Stage: wire.StageWorking, SessionGen: g.Session.Generation}
		}
		running, ended := id.New(), id.New()
		sw.ok("running", sw.r.Items(g.Ref, item(running, wire.ItemRunning)))
		sw.ok("ended", sw.r.Items(g.Ref, item(ended, wire.ItemOK)))
		was, before := rev(), told
		// Sent again under its id, a write is taken once; its id with other
		// contents is refused; one with no id too.
		sw.ok("ended again", sw.r.Items(g.Ref, item(ended, wire.ItemOK)))
		if rev() != was || told != before {
			t.Fatalf("a write sent again: rev %d → %d, told %d → %d", was, rev(), before, told)
		}
		for name, w := range map[string]seam.ItemsWrite{"its id with other contents": item(ended, wire.ItemRunning), "no id": item("", wire.ItemOK)} {
			if no, ok := seam.AsRefused(sw.r.Items(g.Ref, w)); !ok || no.Reason != "bad_args" {
				t.Fatalf("%s: %v", name, no)
			}
		}
		var stored core.RunItem
		sw.ok("the item", sw.db().Get(sw.ctx(), &stored, store.Eq("run_id", g.Ref.Run), store.Eq("ordinal", g.NextOrdinal)))
		if stored.State != core.ItemOK || stored.Rev != was || rev() != was {
			t.Fatalf("the item after writes refused: %+v", stored)
		}
		// It keeps the last batches alone.
		for range core.TranscriptBatchesKept {
			sw.ok("another", sw.r.Items(g.Ref, item(id.New(), wire.ItemOK)))
		}
		var tr core.RunTranscript
		sw.ok("the transcript", sw.db().Get(sw.ctx(), &tr, store.Eq("run_id", g.Ref.Run)))
		if len(tr.Batches) != core.TranscriptBatchesKept || slices.ContainsFunc(tr.Batches, func(b core.TranscriptBatch) bool { return b.ID == ended }) {
			t.Fatalf("the batches kept: %+v", tr.Batches)
		}
	})
}

// rebindHere moves the hold to a new host, with no quiet (Settle waits
// it by the real clock), its sources checked under the new binding.
func (sw *seamWorld) rebindHere() {
	sw.t.Helper()
	old := sw.h
	old.Close()
	sw.host = id.New()
	h, err := sw.e.RebindHold(sw.ctx(), engine.HoldOptions{Host: sw.host, Quiet: -1}, old.Host(), old.Fence())
	sw.ok("rebind", err)
	sw.t.Cleanup(h.Close)
	sw.h, sw.r = h, sw.e.Runner(sw.ctx(), h)
	sw.install("project_sources", map[string]any{"checked_binding": h.Binding()})
}

// TestAnEarlierBindingsLeftoversKeepNothing (S21, S22, S26): after a
// rebind, a source request the old holder left open reads refused,
// agents_moved, and keeps no change of the source; its quarantine of
// everything keeps no grant, reads foreign, and its clear closes it at
// once; its queued merge reads canceled, agents_moved, and keeps no run
// out of the source's checkout, and one it had begun reads unresolved.
func TestAnEarlierBindingsLeftoversKeepNothing(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		s, _ := sw.source("SVA")
		asked := sw.asAdmin("project.source.set", M{"project": "SVA", "expect": M{"id": s.ID, "rev": s.Rev}, "path": testdb.OSPath("/src/other"),
			"mode": "worktree"}).Ref
		sw.ok("quarantine", sw.r.Quarantine(sw.fence(), seam.QuarantineRow{Record: system.GroupRecord{ID: "g-1.json"}, Why: "unreadable"}))
		sw.rebindHere()

		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		g := sw.grant() // the old binding's quarantine of everything keeps none
		sw.ok("abandon", sw.r.Abandon(sw.fence(), g.Ref.ClaimID))
		a, err := sw.e.ReadAgents(sw.ctx(), sw.host, true, true)
		sw.ok("the agents", err)
		if len(a.Quarantine) != 1 || !a.Quarantine[0].Foreign {
			t.Fatalf("the quarantines: %+v", a.Quarantine)
		}
		if q, cleared, err := sw.e.AskClearQuarantine(sw.ctx(), sw.owner.ID, a.Quarantine[0].ID, false); err != nil || !cleared || q.ID != "" {
			t.Fatalf("the clear of a foreign quarantine: %+v %v %v", q, cleared, err)
		}
		if a, _ := sw.e.ReadAgents(sw.ctx(), sw.host, true, true); len(a.Quarantine) != 0 {
			t.Fatalf("cleared: %+v", a.Quarantine)
		}

		for _, read := range []func() (core.HostRequest, bool, error){
			func() (core.HostRequest, bool, error) { return sw.e.HostRequest(sw.ctx(), asked) },
			func() (core.HostRequest, bool, error) { return sw.e.ProjectRequest(sw.ctx(), sw.projectID("SVA")) },
		} {
			if q, there, err := read(); err != nil || !there || q.State != core.RequestRefused || q.Reason != engine.ReasonAgentsMoved {
				t.Fatalf("the old binding's request: %+v %v %v", q, there, err)
			}
		}
		if res := sw.asAdmin("project.source.set", M{"project": "SVA", "expect": M{"id": s.ID, "rev": s.Rev}, "path": testdb.OSPath("/src/other"),
			"mode": "worktree"}); res.Key != "request" || res.Ref == asked {
			t.Fatalf("a change asked again: %+v", res)
		}
	})
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ms := mergeWorld(t, st)
		res, err := ms.merge(false, id.New())
		ms.ok("merge", err)
		ms.rebindHere()
		f, there, err := ms.e.OperationFacts(ms.ctx(), ms.ws.ID, res.Ref)
		if err != nil || !there || !f.Stranded() {
			t.Fatalf("the old binding's merge: %+v %v %v", f.Op, there, err)
		}
		v := engine.ViewOperation(f, engine.OperationSight{})
		if v.State != core.OpCanceled || !strings.Contains(string(v.Result), engine.ReasonAgentsMoved) {
			t.Fatalf("its view: %s %s", v.State, v.Result)
		}
		// It keeps no run out of the source's checkout: a chat's run there
		// is granted.
		ms.agent("beta")
		ms.seamWorld.chat(ms.owner.ID, "@beta", "Sketch the arena")
		g := ms.grant()
		ms.ok("abandon", ms.r.Abandon(ms.fence(), g.Ref.ClaimID))
		// One the old holder had begun may have left the checkout half
		// merged: it reads unresolved, and keeps the checkout so.
		ms.install("operations", map[string]any{"state": core.OpRunning, "started_at": 1}, store.Eq("id", res.Ref))
		f, _, err = ms.e.OperationFacts(ms.ctx(), ms.ws.ID, res.Ref)
		ms.ok("the running merge", err)
		if v := engine.ViewOperation(f, engine.OperationSight{}); v.State != core.OpUnresolved {
			t.Fatalf("the old binding's running merge: %s", v.State)
		}
		ms.agent("gamma")
		ms.seamWorld.chat(ms.owner.ID, "@gamma", "Sketch the arena")
		ms.noGrant()
		var waiting []core.Run
		ms.ok("the waiting run", ms.db().List(ms.ctx(), &waiting, store.Where(store.Eq("state", core.RunRequested))))
		ms.k.pass(engine.HoldQuiet + time.Second)
		waits, err := ms.e.RunsWaitFor(ms.ctx(), ms.db(), waiting, ms.k.now().UnixMilli())
		ms.ok("their waits", err)
		for _, run := range waiting { // beta's, given up, and gamma's
			if waits[run.ID].Reason != core.WaitsMergeUnresolved {
				t.Fatalf("a run behind the old binding's running merge: %+v", waits)
			}
		}
	})
}

// TestEndWithMarkAndPlanBeforeAcceptedSucceeds reproduces the real-world
// usage-limit case: a fresh run (session_state = 'none') ends or writes items
// carrying a worktree file mark or plan before Accepted has moved the session
// to 'ok'. Neither write may violate the agent_sessions CHECK constraint.
func TestEndWithMarkAndPlanBeforeAcceptedSucceeds(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Hit usage limit", "assignee": "@alpha"})
		g := sw.grant()
		sw.ok("preparing", sw.r.Preparing(g.Ref))
		sw.ok("launched", sw.r.Launched(g.Ref))
		// Items with a plan before Accepted must not violate session_state CHECK.
		sw.ok("items", sw.r.Items(g.Ref, seam.ItemsWrite{
			Batch:      id.New(),
			SessionGen: g.Session.Generation,
			Plan:       &wire.SessionPlan{Tasks: []wire.PlanTask{{ID: "1", Subject: "Step 1", Status: "in_progress"}}},
		}))
		// End with Mark and Plan before Accepted (e.g., usage_limit on a fresh run) must succeed.
		sw.ok("end", sw.r.End(g.Ref, seam.Ended{
			ID:         id.New(),
			State:      wire.StateFailed,
			Reason:     "usage_limit",
			SessionGen: g.Session.Generation,
			Plan:       &wire.SessionPlan{Tasks: []wire.PlanTask{{ID: "1", Subject: "Step 1", Status: "in_progress"}}},
			Mark:       &wire.SessionMark{MTime: 1000, Size: 12},
		}))
		var run core.Run
		sw.ok("read run", sw.db().Get(sw.ctx(), &run, store.Eq("id", g.Ref.Run)))
		if run.State != core.RunFailed || run.Reason != "usage_limit" {
			t.Fatalf("expected failed/usage_limit, got %s/%s", run.State, run.Reason)
		}
	})
}
