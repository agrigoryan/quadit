// The grant (design note v3.2, 3.2 and 3.14): the fair scan over the
// install's workspaces, and in one workspace's fenced write the oldest run
// nothing keeps from the agents, claimed with its place (its source, its
// task's worktree), its run_sources rows and what it carries.

package engine

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
	"github.com/agrigoryan/quadit/internal/store"
)

// The scan's sizes (3.2, E20): workspaces read 50 at a time, at most 20
// candidates of a workspace per page, at most 200 candidates per call.
const (
	grantSpacesPage = 50
	grantPage       = 20
	grantCallMost   = 200
)

// grantScan is where the scan is: the last workspace looked at, and in
// each workspace the last candidate looked at. When a call exhausts
// grantCallMost, resume marks where to continue across running-count groups
// on the next call so blocked lower-running workspaces cannot starve
// higher-running ones. Memory only: a restart starts over.
type grantScan struct {
	cursor        string
	at            map[string]keyset
	resume        bool
	resumeRunning int
	resumeWS      string
}

// keyset is a requested run's place in its workspace's queue.
type keyset struct {
	at int64
	id string
}

// Grant is the fair scan and the grant (3.2): nil and why when nothing is
// granted.
func (r *Runner) Grant(fence seam.Fence, claimID string) (*seam.Grant, seam.Wait, error) {
	if err := r.fenced(fence); err != nil {
		return nil, seam.Wait{}, err
	}
	if !id.Valid(claimID) {
		return nil, seam.Wait{}, refused("bad_args", "a claim id is a lower-case UUID")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	// The runner asks for grants only once its recovery pass ended: the
	// reads say quiet until this hold says so.
	if err := r.h.Open(r.ctx); err != nil {
		return nil, seam.Wait{}, seamErr(err)
	}
	if w, waits, err := r.installWait(r.e.st.In("")); err != nil || waits {
		return nil, w, seamErr(err)
	}
	queues, err := r.e.st.Install().GrantWorkspaces(r.ctx, r.h.Binding())
	if err != nil {
		return nil, seam.Wait{}, err
	}
	looked := 0
	for _, q := range fairOrder(queues, r.scan) {
		g, w, n, err := r.grantIn(q.WorkspaceID, claimID)
		if err == nil && w == nil {
			r.scan.cursor = q.WorkspaceID
		}
		if err != nil || g != nil || w != nil {
			if g != nil {
				r.scan.resume = false
			}
			if w == nil {
				w = &seam.Wait{}
			}
			return g, *w, seamErr(err)
		}
		if looked += n; looked >= grantCallMost {
			r.scan.resume = true
			r.scan.resumeRunning = q.Running
			r.scan.resumeWS = q.WorkspaceID
			return nil, seam.Wait{}, nil
		}
	}
	r.scan.resume = false
	return nil, seam.Wait{}, nil
}

// fairOrder orders workspaces with queued runs by fewest runs under way
// first (queues is already sorted by Running ASC, WorkspaceID ASC); within
// each Running tie group, workspaces after cursor come first so contended
// slots alternate rather than letting one workspace's queue starve another.
// When scan.resume is set (the previous call exhausted grantCallMost),
// scanning continues after (resumeRunning, resumeWS) across groups before
// wrapping back to lower-running groups.
func fairOrder(queues []store.WorkspaceQueue, scan grantScan) []store.WorkspaceQueue {
	out := make([]store.WorkspaceQueue, 0, len(queues))
	var tail []store.WorkspaceQueue
	for i := 0; i < len(queues); {
		j := i + 1
		for j < len(queues) && queues[j].Running == queues[i].Running {
			j++
		}
		group := queues[i:j]
		if scan.resume {
			switch {
			case group[0].Running < scan.resumeRunning:
				tail = append(tail, group...)
			case group[0].Running == scan.resumeRunning:
				split := 0
				for split < len(group) && group[split].WorkspaceID <= scan.resumeWS {
					split++
				}
				out = append(out, group[split:]...)
				tail = append(tail, group[:split]...)
			default:
				out = append(out, group...)
			}
			i = j
			continue
		}
		split := 0
		if scan.cursor != "" {
			for split < len(group) && group[split].WorkspaceID <= scan.cursor {
				split++
			}
		}
		out = append(out, group[split:]...)
		out = append(out, group[:split]...)
		i = j
	}
	return append(out, tail...)
}

// workspaceAdmission is what keeps one workspace's operations from
// starting. db is bound to the workspace.
func (r *Runner) workspaceAdmission(db store.DB) (seam.Wait, bool, error) {
	var wa core.WorkspaceAgents
	if _, err := store.Find(r.ctx, db, &wa); err != nil {
		return seam.Wait{}, false, err
	}
	if why := workspaceWhy(wa); why != "" {
		return seam.Wait{Reasons: []string{why}}, true, nil
	}
	return seam.Wait{}, false, nil
}

// installWait is what keeps the install's agents from any grant (3.2):
// what keeps them from any work, or as many claims as they take at once.
// It is asked before any workspace is looked at; a grant asks again, in
// its write (grantIn).
func (r *Runner) installWait(db store.DB) (seam.Wait, bool, error) {
	g, err := r.gate(db)
	if err != nil {
		return seam.Wait{}, false, err
	}
	o := offer{gate: g}
	if o.open, err = db.Install().Occupancy(r.ctx, r.h.Binding()); err != nil {
		return seam.Wait{}, false, err
	}
	w, waits := r.waitOf(o)
	return w, waits, nil
}

// admission is what keeps the install's agents from any work, a grant, an
// operation's start or a clean-up's (3.2, S9).
func (r *Runner) admission(db store.DB) (seam.Wait, bool, error) {
	g, err := r.gate(db)
	if err != nil {
		return seam.Wait{}, false, err
	}
	w, waits := r.gateWait(g)
	return w, waits, nil
}

// gate is the agents' gate as this holder knows it (known).
func (r *Runner) gate(db store.DB) (gate, error) {
	if r.h.Why() != nil {
		return gate{}, fmt.Errorf("%w: %w", seam.ErrFence, r.h.Why())
	}
	now := r.e.now()
	g, err := r.e.readGate(r.ctx, db, now.UnixMilli())
	r.known(&g, now)
	return g, err
}

// known sets of g what the holder knows of its own hold: when it admits
// work, which its row says to others once its first grant is asked for
// (Hold.Open).
func (r *Runner) known(g *gate, now time.Time) { g.quiet = !r.h.Admitting(now) }

// gateWait is a closed gate as the runner is told it.
func (r *Runner) gateWait(g gate) (seam.Wait, bool) {
	why := g.why()
	w := seam.Wait{Reasons: []string{why}}
	if why == core.WaitsQuiet {
		w.After = r.h.quietLeft(r.e.now()) // asked again as the quiet ends, not a whole quiet later
	}
	return w, why != ""
}

// waitOf is what keeps o's install from any grant, as the runner is told
// it: a closed gate, or as many claims as it takes at once.
func (r *Runner) waitOf(o offer) (seam.Wait, bool) {
	if w, waits := r.gateWait(o.gate); waits {
		return w, true
	}
	if full, _ := o.full(); full {
		return seam.Wait{Reasons: []string{core.WaitsBusy}}, true
	}
	return seam.Wait{}, false
}

// candidates are up to grantPage requested runs of the workspace db is
// bound to, after pos in its queue.
func (r *Runner) candidates(db store.DB, pos keyset) ([]core.Run, error) {
	// A real keyset: the rest of pos's own time past its id, then the
	// times after it, however many runs share one time.
	var heads []core.RunHead
	if pos != (keyset{}) {
		if err := db.List(r.ctx, &heads, store.Q{Where: []store.Cond{store.Eq("state", core.RunRequested), store.Eq("requested_at", pos.at),
			store.Gt("id", pos.id)}, Order: "id", Limit: grantPage}); err != nil {
			return nil, err
		}
	}
	if len(heads) < grantPage {
		var later []core.RunHead
		if err := db.List(r.ctx, &later, store.Q{Where: []store.Cond{store.Eq("state", core.RunRequested), store.Gt("requested_at", pos.at)},
			Order: "requested_at,id", Limit: grantPage - len(heads)}); err != nil {
			return nil, err
		}
		heads = append(heads, later...)
	}
	out := make([]core.Run, 0, len(heads))
	for _, h := range heads {
		out = append(out, h.Run())
	}
	return out, nil
}

// grantIn looks at a page of the workspace's queue in one fenced write:
// the grant made, or the wait that ends the scan (busy), and how many
// candidates it looked at. A workspace whose queue is empty past its
// position is looked at from its start.
func (r *Runner) grantIn(workspaceID, claimID string) (*seam.Grant, *seam.Wait, int, error) {
	pos := r.scan.at[workspaceID]
	runs, err := r.candidates(r.e.st.In(workspaceID), pos)
	if err != nil {
		return nil, nil, 0, err
	}
	if len(runs) == 0 && pos != (keyset{}) {
		pos = keyset{}
		if runs, err = r.candidates(r.e.st.In(workspaceID), pos); err != nil {
			return nil, nil, 0, err
		}
	}
	if len(runs) == 0 {
		delete(r.scan.at, workspaceID)
		return nil, nil, 0, nil
	}
	var g *seam.Grant
	var wait *seam.Wait
	looked, last := 0, pos
	err = r.write(workspaceID, "run.grant", func(c *cx) error {
		g, wait, looked, last = nil, nil, 0, pos
		runs, err := r.candidates(c.tx, pos)
		if err != nil {
			return err
		}
		facts, err := r.e.readStarts(c.reads(), runs)
		if err != nil {
			return err
		}
		r.known(&facts.gate, r.e.now())
		if w, waits := r.waitOf(facts.offer); waits {
			wait = &w
			return nil
		}
		// The whole workspace waits: its queue keeps its place.
		if _, full := facts.full(); full || workspaceWhy(facts.wsAgents) != "" {
			return nil
		}
		for _, run := range runs {
			looked, last = looked+1, keyset{at: run.RequestedAt, id: run.ID}
			if g, err = r.tryGrant(c, run, facts, claimID); err != nil || g != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, 0, err
	}
	if g == nil && wait == nil || g != nil {
		r.scan.at[workspaceID] = last
	}
	return g, wait, looked, nil
}

// attachedSource is a ready workspace source attached to a projectless
// chat's grant (C18c).
type attachedSource struct {
	src        core.ProjectSource
	projectKey string
}

// grantPlace is where a granted run works: where it starts, the id of the
// tree to make when it has none, the sources attached to a projectless
// chat, and the folder its session is made in, by which it is resumed.
type grantPlace struct {
	startPlace
	newTree  string
	attached []attachedSource
	folder   string
}

// tryGrant grants run when nothing keeps it from starting (starts.of);
// nil when something does, or when nothing asks for it any more: it ends
// without starting.
func (r *Runner) tryGrant(c *cx, run core.Run, facts starts, claimID string) (*seam.Grant, error) {
	l := facts.looks[run.ID]
	start, w := facts.of(run)
	switch w.Reason {
	case "":
	case core.WaitsNoLongerAsked:
		c.actor = l.agent
		_, err := c.end(&run, []string{core.RunRequested}, ending{state: core.RunNotStarted, reason: core.RunNoLongerAsked})
		return nil, err
	default:
		return nil, nil
	}
	// The account, read again under its lock: a run's end may have held it
	// meanwhile.
	account, _ := facts.accountFor(l.agent)
	account, err := c.tx.Install().LockAccount(c.ctx, account.ID)
	if err != nil || account.HeldUntil > c.at || account.RemovedAt != 0 {
		return nil, err
	}
	pl := grantPlace{startPlace: start}
	switch {
	case start.mode == "":
		pl.folder = "chat:" + string(run.ThreadID)
		if pl.attached, err = r.attachedSources(c, run, facts); err != nil {
			return nil, err
		}
	case start.mode != core.FolderWorktree:
		pl.folder = "source:" + start.src.ID
	case start.tree != nil:
		pl.folder = "tree:" + start.tree.ID
	default:
		pl.newTree = id.New()
		pl.folder = "tree:" + pl.newTree
	}
	// A continuation that cannot go on in its session here starts afresh,
	// as an ordinary request with what it carried.
	if run.ContinuesRun != "" && !resumable(l.conv, pl.folder, l.agent.Program, r.h.Binding()) {
		c.actor = l.agent
		if err := c.afresh(&run); err != nil {
			return nil, err
		}
		if err := c.tx.Get(c.ctx, &l.conv, store.Eq("id", run.SessionID)); err != nil {
			return nil, err
		}
	}
	return r.grantRun(c, &run, l, facts.offer, account, pl, claimID)
}

// attachedSources picks the workspace's ready sources a projectless chat
// run may read and write (C18c, H26): ready under this binding, live
// project, reachable for writing by both the agent and the asker, and
// free of open source requests, unresolved merges, or quarantines.
func (r *Runner) attachedSources(c *cx, run core.Run, facts starts) ([]attachedSource, error) {
	if facts.settings.Isolation == core.IsolationContainer {
		return nil, nil
	}
	l, asker := facts.looks[run.ID], facts.st.members[run.AskedBy]
	if l.agent.Scope != nil && l.agent.Scope.ReadOnly {
		return nil, nil
	}
	var projIDs []string
	var candidates []core.ProjectSource
	for _, s := range facts.sources {
		if s.State != core.SourceReady || s.CheckedBinding != facts.binding {
			continue
		}
		if facts.changing[s.ProjectID] || facts.quarantined[s.ID] {
			continue
		}
		if slices.ContainsFunc(facts.ops[s.ID], func(op core.Operation) bool {
			return op.Kind == core.OpMerge && op.State == core.OpUnresolved
		}) {
			continue
		}
		if !l.agent.Scope.MayRead(s.ProjectID) || !mayWorkIn(asker, s.ProjectID) {
			continue
		}
		candidates = append(candidates, s)
		projIDs = append(projIDs, s.ProjectID)
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	projects, err := store.ListIn[core.Project](c.ctx, c.tx, "id", projIDs, store.Live, store.Null("archived_at"))
	if err != nil {
		return nil, err
	}
	keyOf := map[string]string{}
	for _, p := range projects {
		keyOf[p.ID] = p.Key
	}
	var out []attachedSource
	for _, s := range candidates {
		if key := keyOf[s.ProjectID]; key != "" {
			out = append(out, attachedSource{src: s, projectKey: key})
		}
	}
	slices.SortFunc(out, func(a, b attachedSource) int { return cmp.Compare(a.projectKey, b.projectKey) })
	return out, nil
}

// branchFor is a new tree's branch (2.5, F33): quadit/<key>-<12 hex>, the
// hex the random end of the tree's id.
func branchFor(key, treeID string) string {
	hex := strings.ReplaceAll(treeID, "-", "")
	return "quadit/" + key + "-" + hex[len(hex)-12:]
}

// grantRun claims run (3.2 steps 5 to 10): what it carries, the session
// given up when it cannot be resumed here, the sign-in observation, the
// claim, its tree and run_sources, its token; nil when nothing it carries
// still asks, and it ended.
func (r *Runner) grantRun(c *cx, run *core.Run, l look, o offer, account core.Account, pl grantPlace, claimID string) (*seam.Grant, error) {
	program, fence, binding := l.agent.Program, r.h.Fence(), r.h.Binding()
	c.actor = l.agent
	t, err := c.work(run.ThreadID)
	if err != nil {
		return nil, err
	}
	cr, still, err := c.carryFor(run, l, t)
	if err != nil || !still {
		return nil, err
	}
	// Invalidations first: a session that cannot be resumed here is given
	// up, and the claim goes on from the generation after.
	if !resumable(l.conv, pl.folder, program, binding) {
		if err := c.giveUpSession(store.Eq("id", l.conv.ID)); err != nil {
			return nil, err
		}
		if err := c.tx.Get(c.ctx, &l.conv, store.Eq("id", run.SessionID)); err != nil {
			return nil, err
		}
	}
	var loginSeq int64
	var apiKey string
	if account.Kind == core.AccountAPIKey {
		apiKey, loginSeq, err = r.e.takeAccountKey(c.ctx, c.tx, account.ID)
		if err != nil {
			return nil, err
		}
	} else {
		login := o.logins[program]
		if n, err := c.tx.Update(c.ctx, "host_logins", map[string]any{"obs_seq": login.ObsSeq + 1}, store.Eq("account_id", login.AccountID),
			store.Eq("obs_seq", login.ObsSeq)); err != nil || n == 0 {
			return nil, cmpErr(err, conflictErr("the program's sign-in was observed meanwhile: grant again"))
		}
		loginSeq = login.ObsSeq + 1
	}
	tree, err := r.grantTree(c, *run, t, pl, cmp.Or(o.settings.Isolation, core.IsolationHost))
	if err != nil {
		return nil, err
	}
	var place *core.RunPlace
	if pl.mode != "" {
		place = &core.RunPlace{Mode: pl.mode}
		if tree != nil {
			place.Branch, place.Base = tree.Branch, tree.Base
		}
	}
	p := newPatch()
	p.put("state", run.State, core.RunClaimed)
	p.put("claimed_at", run.ClaimedAt, c.at)
	p.set["claim_id"], p.set["fence"], p.set["binding"] = claimID, fence, binding
	p.set["account_id"], p.set["login_seq"], p.set["session_gen"] = account.ID, loginSeq, l.conv.Generation
	if run.NotBefore != 0 {
		p.set["not_before"], p.set["busy_reason"] = nil, nil
	}
	p.put("program", run.Program, program)
	p.put("place", run.Place, place)
	if moved, err := c.move(run, []string{core.RunRequested}, p); err != nil || !moved {
		return nil, cmpErr(err, conflictErr("the run was taken meanwhile"))
	}
	if pl.src.ID != "" {
		own := core.RunSource{RunID: run.ID, ClaimID: claimID, WorkspaceID: run.WorkspaceID, SourceID: pl.src.ID, ProjectID: pl.src.ProjectID,
			Rev: pl.src.Rev, Role: core.SourceOwn}
		if tree != nil {
			own.WorktreeID = tree.ID
		}
		if err := c.tx.Insert(c.ctx, own); err != nil {
			return nil, err
		}
	}
	for _, a := range pl.attached {
		att := core.RunSource{RunID: run.ID, ClaimID: claimID, WorkspaceID: run.WorkspaceID, SourceID: a.src.ID, ProjectID: a.src.ProjectID,
			Rev: a.src.Rev, Role: core.SourceAttached}
		if err := c.tx.Insert(c.ctx, att); err != nil {
			return nil, err
		}
	}
	token, err := c.runToken(*run)
	if err != nil {
		return nil, err
	}
	facts, err := c.grantFacts(*run, l, t)
	if err != nil {
		return nil, err
	}
	if account.Kind == core.AccountAPIKey {
		facts.agent.AccountID = account.ID
		facts.agent.APIKey = apiKey
	}
	var container *seam.GrantContainer
	if o.settings.Isolation == core.IsolationContainer {
		img := cmp.Or(account.ContainerImage, o.settings.ContainerImage)
		if account.Kind != core.AccountAPIKey || img == "" {
			return nil, conflictErr("container isolation requires an api_key account and a container image")
		}
		container = &seam.GrantContainer{Image: img}
	}
	resume := resumable(l.conv, pl.folder, program, binding)
	g := &seam.Grant{
		Ref:          seam.ClaimRef{Run: run.ID, ClaimID: claimID, Fence: seam.Fence(fence), SessionGen: run.SessionGen},
		Token:        token,
		Workspace:    run.WorkspaceID,
		Agent:        facts.agent,
		AskedBy:      facts.askedBy,
		Session:      seam.GrantSession{Generation: l.conv.Generation, Resume: resume},
		Attempt:      run.Attempt,
		Interrupted:  facts.interrupted,
		ContinuesRun: run.ContinuesRun,
		NextOrdinal:  int(facts.nextOrdinal),
		ItemsLeft:    cr.left,
		Container:    container,
		Work:         []wire.WorkItem{},
	}
	if resume {
		g.Session.NativeSession = l.conv.NativeSession
	}
	if g.Session.Plan, g.Session.Mark, err = sessionRow(l.conv); err != nil {
		return nil, err
	}
	if g.Items, err = wireItems(cr.items); err != nil {
		return nil, err
	}
	if t.IsChat() {
		g.Chat = facts.owner
	} else {
		g.Task = facts.owner
	}
	if pl.src.ID != "" {
		gs, err := c.grantSource(pl.src, facts.owner.ProjectKey, true)
		if err != nil {
			return nil, err
		}
		g.Sources = []seam.GrantSource{gs}
	}
	for _, a := range pl.attached {
		gs, err := c.grantSource(a.src, a.projectKey, false)
		if err != nil {
			return nil, err
		}
		g.Sources = append(g.Sources, gs)
	}
	if tree != nil {
		g.Tree = grantTreeOf(*tree)
		siblings, err := c.siblings(*run, t.ID)
		if err != nil {
			return nil, err
		}
		for _, s := range siblings {
			g.Siblings = append(g.Siblings, wire.Sibling(s))
		}
	}
	if t.IsChat() {
		work, more, err := c.workInProgress(*run, *t.Chat)
		if err != nil {
			return nil, err
		}
		for _, w := range work {
			g.Work = append(g.Work, wire.WorkItem(w))
		}
		g.WorkMore = more
		if !resume {
			if g.History, err = c.historyCursor(*t.Chat, cr.handed()); err != nil {
				return nil, err
			}
		}
	}
	return g, nil
}

// grantTree makes the grant's tree: a foreign one never made abandoned
// first, a new one made (disk none, nothing on disk yet), or the live one.
func (r *Runner) grantTree(c *cx, run core.Run, t Work, pl grantPlace, isolation string) (*core.Worktree, error) {
	if pl.abandon != nil {
		if _, err := c.setTree(pl.abandon.ID, map[string]any{"end_state": core.TreeAbandoned, "ended_at": c.at,
			"end_words": "never made under this binding"}, store.Eq("end_state", ""), store.Eq("disk", core.DiskNone)); err != nil {
			return nil, err
		}
	}
	if pl.newTree == "" {
		if pl.tree != nil && pl.tree.Disk == core.DiskNone && cmp.Or(pl.tree.Isolation, core.IsolationHost) != isolation {
			if _, err := c.setTree(pl.tree.ID, map[string]any{"isolation": isolation}, store.Eq("disk", core.DiskNone)); err != nil {
				return nil, err
			}
			pl.tree.Isolation = isolation
		}
		return pl.tree, nil
	}
	var last []core.Worktree
	if err := c.tx.List(c.ctx, &last, store.Q{Where: []store.Cond{store.Eq("task_id", t.ID)}, Order: "-generation", Limit: 1}); err != nil {
		return nil, err
	}
	generation := 0
	if len(last) == 1 {
		generation = last[0].Generation
	}
	slot, err := c.freeSlot(pl.src.ID)
	if err != nil {
		return nil, err
	}
	tree := core.Worktree{ID: pl.newTree, WorkspaceID: run.WorkspaceID, ProjectID: pl.src.ProjectID, SourceID: pl.src.ID, SourceRev: pl.src.Rev,
		Binding: r.h.Binding(), TaskID: t.ID, Generation: generation + 1, Slot: slot, AgentID: run.AgentID, Branch: branchFor(t.Key, pl.newTree),
		Base: cmp.Or(pl.src.Base, pl.src.BaseRef, "main"), Setup: core.SetupNone, Isolation: cmp.Or(isolation, core.IsolationHost), Disk: core.DiskNone, CreatedAt: c.at, UpdatedSeq: c.tx.NextSeq()}
	if err := ClaimID(c.ctx, c.tx, run.WorkspaceID, "worktree", tree.ID); err != nil {
		return nil, err
	}
	if err := c.tx.Insert(c.ctx, tree); err != nil {
		return nil, err
	}
	return &tree, c.treeChanged(tree.ID, true)
}

// freeSlot is the lowest slot no live tree of the source holds.
func (c *cx) freeSlot(sourceID string) (int, error) {
	var live []core.Worktree
	if err := c.tx.List(c.ctx, &live, store.Q{Where: []store.Cond{store.Eq("source_id", sourceID), store.Eq("end_state", "")}}); err != nil {
		return 0, err
	}
	taken := map[int]bool{}
	for _, w := range live {
		taken[w.Slot] = true
	}
	slot := 1
	for taken[slot] {
		slot++
	}
	return slot, nil
}

// grantTreeOf is the tree as a grant gives it.
func grantTreeOf(tree core.Worktree) *seam.GrantTree {
	setup := tree.Setup
	if setup == core.SetupNone {
		setup = ""
	}
	return &seam.GrantTree{ID: tree.ID, Source: tree.SourceID, Branch: tree.Branch, Base: tree.Base, BaseOID: tree.BaseOID, Disk: seam.Disk(tree.Disk),
		Version: tree.UpdatedSeq, Setup: setup, Isolation: cmp.Or(tree.Isolation, core.IsolationHost), Slot: tree.Slot}
}

// grantSource is a source as a grant gives it.
func (c *cx) grantSource(s core.ProjectSource, projectKey string, main bool) (seam.GrantSource, error) {
	gs := seam.GrantSource{ID: s.ID, Project: projectKey, Path: s.Path, FolderID: s.Identity, CommonID: s.CommonID, Common: s.CommonDir,
		Base: s.Base, Mode: cmp.Or(s.Mode, core.FolderInPlace), Main: main, Merge: s.MergePolicy, Push: s.PushPolicy}
	if s.Kind == core.SourceKindGit {
		var sg core.SourceGit
		if ok, err := store.Find(c.ctx, c.tx, &sg, store.Eq("source_id", s.ID)); err != nil {
			return gs, err
		} else if ok {
			gs.Subfolder = sg.Subfolder
			if sg.SecretID != "" {
				var sec core.Secret
				if found, err := store.Find(c.ctx, c.tx, &sec, store.Eq("id", sg.SecretID), store.Live); err != nil {
					return gs, err
				} else if !found || !secretHostAllowed(sec, sg.URL) {
					gs.AuthMissing = true
				} else if tok, err := c.e.openSecret(sec.Value); err != nil || tok == "" {
					gs.AuthMissing = true
				} else {
					gs.AuthToken = tok
				}
			}
		}
	}
	return gs, nil
}

// sessionRow is the session's list and mark as its row keeps them.
func sessionRow(conv core.AgentSession) (*wire.SessionPlan, *wire.SessionMark, error) {
	var plan *wire.SessionPlan
	var mark *wire.SessionMark
	if len(conv.Plan) > 0 && string(conv.Plan) != "null" {
		plan = &wire.SessionPlan{}
		if err := json.Unmarshal(conv.Plan, plan); err != nil {
			return nil, nil, fmt.Errorf("session %s's list: %w", conv.ID, err)
		}
	}
	if conv.FileMark != "" {
		mark = &wire.SessionMark{}
		if err := json.Unmarshal([]byte(conv.FileMark), mark); err != nil {
			return nil, nil, fmt.Errorf("session %s's mark: %w", conv.ID, err)
		}
	}
	return plan, mark, nil
}

// wireItems are a claim's items as the seam carries them.
func wireItems(items []ClaimItem) ([]wire.Item, error) {
	out := make([]wire.Item, len(items))
	for i, it := range items {
		out[i] = wire.Item{ID: it.ID, Seq: it.Seq, Type: it.Type, Author: it.Author, Text: it.Text, Decision: it.Decision, Given: it.Given}
		if it.Outcome != nil {
			raw, err := json.Marshal(it.Outcome)
			if err != nil {
				return nil, err
			}
			out[i].Outcome = &wire.Outcome{}
			if err := json.Unmarshal(raw, out[i].Outcome); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// historyCursor is where a fresh session's history begins (4.6): the
// latest claimHistoryMost of the chat's messages not handed as items, as
// of now; "" when there is none. A cursor is maxSeq.seq.id: the pages
// read the messages up to maxSeq from (seq, id) on.
func (c *cx) historyCursor(chat core.Chat, handed []core.Notification) (string, error) {
	inItems := handedMessages(handed)
	var comments []core.Message
	if err := c.tx.List(c.ctx, &comments, store.Q{Where: []store.Cond{store.Eq("thread_id", chat.ThreadID), store.Null("decision_id"), store.Live},
		Order: "-created_seq,id", Limit: claimHistoryMost + len(inItems)}); err != nil {
		return "", err
	}
	comments = slices.DeleteFunc(comments, func(cm core.Message) bool { return inItems[cm.ID] })
	if len(comments) == 0 {
		return "", nil
	}
	oldest := comments[min(len(comments), claimHistoryMost)-1]
	return historyAt(c.tx.Seq(), oldest.CreatedSeq, oldest.ID), nil
}

// handedMessages are the messages items are about.
func handedMessages(items []core.Notification) map[string]bool {
	out := map[string]bool{}
	for _, n := range items {
		if n.EntityType == "message" {
			out[n.EntityID] = true
		}
	}
	return out
}

func historyAt(maxSeq, seq int64, msgID string) string {
	return fmt.Sprintf("%d.%d.%s", maxSeq, seq, msgID)
}

// historyRead is how many messages a History page reads at once.
const historyRead = 100

// History is a page of a chat's history as of its grant (4.6), oldest
// first, of at most maxBytes (one message at least).
func (r *Runner) History(ref seam.ClaimRef, cursor string, maxBytes int) (seam.HistoryPage, error) {
	page := seam.HistoryPage{Items: []wire.Item{}}
	if err := r.fenced(ref.Fence); err != nil {
		return page, err
	}
	parts := strings.SplitN(cursor, ".", 3)
	if len(parts) != 3 || !id.Valid(parts[2]) {
		return page, refused("bad_args", "not a history cursor")
	}
	maxSeq, err1 := strconv.ParseInt(parts[0], 10, 64)
	from, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil {
		return page, refused("bad_args", "not a history cursor")
	}
	run, there, err := r.runBy(store.Eq("id", ref.Run))
	switch {
	case err != nil:
		return page, err
	case !there || run.ClaimID != ref.ClaimID || run.Fence != int64(ref.Fence) || run.ReapedAt != 0:
		return page, claimLostRefused()
	}
	db := r.e.st.In(run.WorkspaceID)
	var chat core.Chat
	if there, err := store.Find(r.ctx, db, &chat, store.Eq("thread_id", run.ThreadID)); err != nil || !there {
		return page, err
	}
	var items []core.Notification
	if err := db.List(r.ctx, &items, store.Where(store.Eq("run_id", run.ID))); err != nil {
		return page, err
	}
	inItems := handedMessages(items)
	var comments []core.Message
	if err := db.List(r.ctx, &comments, store.Q{Where: []store.Cond{store.Eq("thread_id", chat.ThreadID), store.Null("decision_id"), store.Live,
		store.Gte("created_seq", from), store.Lte("created_seq", maxSeq)}, Order: "created_seq,id", Limit: historyRead + 1}); err != nil {
		return page, err
	}
	comments = slices.DeleteFunc(comments, func(cm core.Message) bool { return cm.CreatedSeq == from && cm.ID < parts[2] })
	more := len(comments) > historyRead
	var authors []string
	for _, cm := range comments {
		authors = append(authors, cm.AuthorID)
	}
	members, err := store.ListIn[core.Member](r.ctx, db, "user_id", authors)
	if err != nil {
		return page, err
	}
	handleOf := map[string]string{}
	for _, m := range members {
		handleOf[m.UserID] = "@" + m.Handle
	}
	size := 0
	for i, cm := range comments {
		if i == historyRead {
			break
		}
		if inItems[cm.ID] {
			continue
		}
		item := wire.Item{ID: cm.ID, Seq: cm.CreatedSeq, Type: noteTypeOf(cm), Author: handleOf[cm.AuthorID], Text: handedText(auth.BlankTokens(cm.Body), chat.Key())}
		if size += len(item.Text) + len(item.Author) + 64; size > maxBytes && len(page.Items) > 0 {
			page.Next = historyAt(maxSeq, cm.CreatedSeq, cm.ID)
			return page, nil
		}
		page.Items = append(page.Items, item)
	}
	if more {
		next := comments[historyRead]
		page.Next = historyAt(maxSeq, next.CreatedSeq, next.ID)
	}
	return page, nil
}
