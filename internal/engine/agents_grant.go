// The grant (design note v3.2, 3.2 and 3.14): the fair scan over the
// install's workspaces, and in one workspace's fenced write the oldest run
// nothing keeps from the agents, claimed with its place (its source, its
// task's worktree), its run_sources rows and what it carries.

package engine

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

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

// workspaceAdmission is what keeps one workspace's runs and operations from
// starting: the install admin has not allowed it, or its admins turned
// agents off. db is bound to the workspace.
func (r *Runner) workspaceAdmission(db store.DB) (seam.Wait, bool, core.WorkspaceAgents, error) {
	var wa core.WorkspaceAgents
	there, err := store.Find(r.ctx, db, &wa)
	if err != nil {
		return seam.Wait{}, false, wa, err
	}
	if !there || !wa.Allowed {
		return seam.Wait{Reasons: []string{core.WaitsWorkspaceNotAllowed}}, true, wa, nil
	}
	if !wa.Enabled {
		return seam.Wait{Reasons: []string{core.WaitsWorkspaceOff}}, true, wa, nil
	}
	return seam.Wait{}, false, wa, nil
}

// installWait is what keeps the install's agents from any grant (3.2):
// what keeps them from any work (admission), or as many claims as they
// take at once. db is read outside the write, and again in it.
func (r *Runner) installWait(db store.DB) (seam.Wait, bool, error) {
	w, waits, s, err := r.admission(db)
	if err != nil || waits {
		return w, waits, err
	}
	occupied, err := db.Install().Occupancy(r.ctx, r.h.Binding())
	if err != nil {
		return seam.Wait{}, false, err
	}
	if occupied+1 > s.Parallel {
		return seam.Wait{Reasons: []string{core.WaitsBusy}}, true, nil
	}
	return seam.Wait{}, false, nil
}

// admission is what keeps the install's agents from any work, a grant, an
// operation's start or a clean-up's (3.2, S9): agents off, paused by an
// admin or by the app's quit, the hold lost, or the quiet after a bind.
func (r *Runner) admission(db store.DB) (seam.Wait, bool, core.AgentSettings, error) {
	var s core.AgentSettings
	if _, err := store.Find(r.ctx, db, &s, store.Eq("id", 1)); err != nil {
		return seam.Wait{}, false, s, err
	}
	now := r.e.now()
	switch {
	case !s.Enabled:
		return seam.Wait{Reasons: []string{core.WaitsAgentsOff}}, true, s, nil
	case s.Paused || r.e.QuitPaused != nil && r.e.QuitPaused():
		return seam.Wait{Reasons: []string{core.WaitsPaused}}, true, s, nil
	case r.h.Why() != nil:
		return seam.Wait{}, false, s, fmt.Errorf("%w: %w", seam.ErrFence, r.h.Why())
	case !r.h.Admitting(now):
		// Asked again as the quiet ends, not a whole quiet later.
		return seam.Wait{Reasons: []string{core.WaitsQuiet}, After: r.h.quietLeft(now)}, true, s, nil
	}
	return seam.Wait{}, false, s, nil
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
		if w, waits, err := r.installWait(c.tx); err != nil || waits {
			if waits {
				wait = &w
			}
			return err
		}
		_, waits, wa, err := r.workspaceAdmission(c.tx)
		if err != nil || waits {
			return err
		}
		var settings core.AgentSettings
		if _, err := store.Find(c.ctx, c.tx, &settings, store.Eq("id", 1)); err != nil {
			return err
		}
		wsOpen, err := c.tx.Count(c.ctx, "runs", store.Eq("binding", r.h.Binding()), store.NotNull("claimed_at"), store.Null("reaped_at"))
		if err != nil {
			return err
		}
		if wsOpen+1 > wa.Limit(settings.Parallel) {
			return nil
		}
		runs, err := r.candidates(c.tx, pos)
		if err != nil {
			return err
		}
		pg, err := r.readPage(c, runs)
		if err != nil {
			return err
		}
		for _, run := range runs {
			looked, last = looked+1, keyset{at: run.RequestedAt, id: run.ID}
			if g, wait, err = r.tryGrant(c, run, pg, claimID); err != nil || g != nil || wait != nil {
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

// grantPageReads are what a page of candidates is judged by, read once in
// the write.
type grantPageReads struct {
	o      offer
	looks  map[string]look
	st     standing
	occ    occupancy
	openOp []core.Operation
}

// occupancy is the workspace's unreaped claims of this binding (3.14):
// the threads they are of, the sources they work in, the sources whose
// main checkout a chat's claim works in, and those a task's claim works in
// in place (from before a switch to worktrees, it keeps any other out).
type occupancy struct {
	threads map[core.ThreadID]bool
	own     map[string]bool
	main    map[string]bool
	inPlace map[string]bool
}

func (r *Runner) readPage(c *cx, runs []core.Run) (grantPageReads, error) {
	var pg grantPageReads
	var err error
	if pg.o, err = c.reads().readOffer(); err != nil {
		return pg, err
	}
	if pg.looks, err = c.reads().readLooks(runs); err != nil {
		return pg, err
	}
	if pg.st, err = c.reads().readStanding(runs); err != nil {
		return pg, err
	}
	if err := c.reads().readBlocks(&pg.st, runs); err != nil {
		return pg, err
	}
	pg.occ = occupancy{threads: map[core.ThreadID]bool{}, own: map[string]bool{}, main: map[string]bool{}, inPlace: map[string]bool{}}
	var held []core.RunHead
	if err := c.tx.List(c.ctx, &held, store.Where(store.Eq("binding", r.h.Binding()), store.NotNull("claimed_at"), store.Null("reaped_at"))); err != nil {
		return pg, err
	}
	var ids []string
	var threads []core.ThreadID
	threadOf := map[string]core.ThreadID{}
	for _, h := range held {
		pg.occ.threads[h.ThreadID] = true
		ids, threads, threadOf[h.ID] = append(ids, h.ID), append(threads, h.ThreadID), h.ThreadID
	}
	chats, err := store.ListIn[core.Chat](c.ctx, c.tx, "thread_id", threads)
	if err != nil {
		return pg, err
	}
	isChat := map[core.ThreadID]bool{}
	for _, ch := range chats {
		isChat[ch.ThreadID] = true
	}
	rows, err := store.ListIn[core.RunSource](c.ctx, c.tx, "run_id", ids, store.Eq("role", core.SourceOwn))
	if err != nil {
		return pg, err
	}
	for _, s := range rows {
		pg.occ.own[s.SourceID] = true
		switch {
		case s.WorktreeID != "":
		case isChat[threadOf[s.RunID]]:
			pg.occ.main[s.SourceID] = true
		default:
			pg.occ.inPlace[s.SourceID] = true
		}
	}
	err = c.tx.List(c.ctx, &pg.openOp, store.Where(store.In("state", core.OpenOpStates)))
	return pg, err
}

// attachedSource is a ready workspace source attached to a projectless
// chat's grant (C18c).
type attachedSource struct {
	src        core.ProjectSource
	projectKey string
}

// grantPlace is where a candidate would work: its source, its place's
// mode, its task's worktree (one to use, or a new one to make, a foreign
// one never made to abandon first), attached sources for a projectless
// chat, and the folder its session is made in, by which it is resumed.
type grantPlace struct {
	src      core.ProjectSource
	attached []attachedSource
	mode     string
	tree     *core.Worktree
	newTree  string // the id of the tree to make
	abandon  *core.Worktree
	folder   string
}

// tryGrant judges one candidate (3.2 step 3) and grants it when nothing
// keeps it: nil, nil when something does, or when it ended.
func (r *Runner) tryGrant(c *cx, run core.Run, pg grantPageReads, claimID string) (*seam.Grant, *seam.Wait, error) {
	l := pg.looks[run.ID]
	switch pg.st.why(run) {
	case "":
	case core.WaitsNoLongerAsked:
		// Terminal: no longer standing, it ends without starting.
		c.actor = l.agent
		_, err := c.end(&run, []string{core.RunRequested}, ending{state: core.RunNotStarted, reason: core.RunNoLongerAsked})
		return nil, nil, err
	default:
		return nil, nil, nil
	}
	if run.NotBefore > c.at {
		return nil, nil, nil
	}
	pl, why, err := r.placeOf(c, run, l, pg)
	if err != nil || why != "" {
		return nil, nil, err
	}
	program, binding := l.agent.Program, r.h.Binding()
	// A continuation that cannot go on in its session here starts afresh,
	// as an ordinary request with what it carried.
	if run.ContinuesRun != "" && !resumable(l.conv, pl.folder, program, binding) {
		c.actor = l.agent
		if err := c.afresh(&run); err != nil {
			return nil, nil, err
		}
		if err := c.tx.Get(c.ctx, &l.conv, store.Eq("id", run.SessionID)); err != nil {
			return nil, nil, err
		}
	}
	o := pg.o
	account, signedIn := o.accountFor(l.agent)
	containerMode := o.settings.Isolation == core.IsolationContainer
	switch {
	case !containerMode && !o.programs[program].Found:
		return nil, nil, nil
	case containerMode && account.Kind != core.AccountAPIKey:
		return nil, nil, nil
	case !signedIn || account.ID == "", account.HeldUntil > c.at:
		return nil, nil, nil
	case containerMode && cmp.Or(account.ContainerImage, o.settings.ContainerImage) == "":
		return nil, nil, nil
	}
	occupied, err := c.tx.Install().Occupancy(c.ctx, binding)
	if err != nil {
		return nil, nil, err
	}
	if occupied+1 > o.settings.Parallel {
		return nil, &seam.Wait{Reasons: []string{core.WaitsBusy}}, nil
	}
	if account, err = c.tx.Install().LockAccount(c.ctx, account.ID); err != nil {
		return nil, nil, err
	}
	if account.HeldUntil > c.at || account.RemovedAt != 0 {
		return nil, nil, nil
	}
	g, err := r.grantRun(c, &run, l, o, account, pl, claimID)
	if errors.Is(err, errAccountKeyUnreadable) {
		// Skip this candidate instead of failing the whole grant scan and
		// starving healthy runs or other workspaces.
		return nil, nil, nil
	}
	return g, nil, err
}

// placeOf is where run would work, or the wait that keeps it (3.14).
func (r *Runner) placeOf(c *cx, run core.Run, l look, pg grantPageReads) (grantPlace, string, error) {
	binding := r.h.Binding()
	if l.chat && run.ProjectID == "" {
		pl := grantPlace{folder: "chat:" + string(run.ThreadID)}
		if pg.occ.threads[run.ThreadID] || pg.o.everything {
			return pl, core.WaitsSourceBusy, nil
		}
		attached, err := r.attachedSources(c, run, l, pg, binding)
		if err != nil {
			return pl, "", err
		}
		pl.attached = attached
		return pl, "", nil
	}
	src, ok := pg.o.sources[run.ProjectID]
	switch {
	case !ok:
		return grantPlace{}, core.WaitsNoSource, nil
	case src.State != core.SourceReady || src.CheckedBinding != binding:
		return grantPlace{}, core.WaitsSourceNotReady, nil
	case pg.o.settings.Isolation == core.IsolationContainer && src.Mode == core.FolderInPlace:
		return grantPlace{}, core.WaitsSourceNotReady, nil
	}
	if _, open, err := c.tx.Install().OpenSourceRequest(c.ctx, run.ProjectID, binding); err != nil || open {
		return grantPlace{}, core.WaitsSourceChanging, err
	}
	pl := grantPlace{src: src, mode: placeMode(l.chat, src.Mode), folder: "source:" + src.ID}
	var trees []string
	busy := core.WaitsSourceBusy
	if pg.occ.inPlace[src.ID] {
		return pl, busy, nil
	}
	switch pl.mode {
	case core.FolderWorktree:
		busy = core.WaitsTreeBusy
		if pg.occ.threads[run.ThreadID] {
			return pl, busy, nil
		}
		why, err := r.treeOf(c, run, &pl, cmp.Or(pg.o.settings.Isolation, core.IsolationHost))
		if err != nil || why != "" {
			return pl, why, err
		}
		if pl.tree != nil {
			trees = append(trees, pl.tree.ID)
			if slices.ContainsFunc(pg.openOp, func(o core.Operation) bool { return o.WorktreeID == pl.tree.ID }) {
				return pl, busy, nil
			}
		}
	case core.PlaceMain:
		if pg.occ.main[src.ID] {
			return pl, busy, nil
		}
		for _, o := range pg.openOp {
			if why := mainWait(o, binding); o.SourceID == src.ID && why != "" {
				return pl, why, nil
			}
		}
	default:
		if pg.occ.threads[run.ThreadID] || pg.occ.own[src.ID] {
			return pl, busy, nil
		}
	}
	quarantined, err := c.tx.Install().OpenQuarantines(c.ctx, r.h.Binding(), []string{src.ID}, trees)
	if err != nil || len(quarantined) > 0 {
		return pl, busy, err
	}
	return pl, "", nil
}

// attachedSources picks the workspace's ready sources a projectless chat
// run may read and write (C18c, H26): ready under this binding, live
// project, reachable for writing by both the agent and the asker, and
// free of open source requests, unresolved merges, or quarantines.
func (r *Runner) attachedSources(c *cx, run core.Run, l look, pg grantPageReads, binding int64) ([]attachedSource, error) {
	if pg.o.settings.Isolation == core.IsolationContainer {
		return nil, nil
	}
	asker := pg.st.members[run.AskedBy]
	if l.agent.Scope != nil && l.agent.Scope.ReadOnly {
		return nil, nil
	}
	var projIDs []string
	var candidates []core.ProjectSource
	for _, s := range pg.o.sources {
		if s.State != core.SourceReady || s.CheckedBinding != binding {
			continue
		}
		if pg.o.changing[s.ProjectID] || pg.o.quarantined[s.ID] {
			continue
		}
		if slices.ContainsFunc(pg.o.ops[s.ID], func(op core.Operation) bool {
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

// treeOf is a task's worktree for a grant in a worktree source (3.2 step
// 8): its live tree of the current source and this binding, none or made;
// a foreign one never made is abandoned, any other foreign one, or one
// unknown or left making, waits; with none live, a loss not accepted
// waits, else a new tree is made.
func (r *Runner) treeOf(c *cx, run core.Run, pl *grantPlace, isolation string) (string, error) {
	t, err := c.work(run.ThreadID)
	if err != nil {
		return "", err
	}
	var trees []core.Worktree
	if err := c.tx.List(c.ctx, &trees, store.Q{Where: []store.Cond{store.Eq("task_id", t.ID)}, Order: "-generation,id"}); err != nil {
		return "", err
	}
	if i := slices.IndexFunc(trees, core.Worktree.Live); i >= 0 {
		live := trees[i]
		foreign := live.Binding != r.h.Binding() || live.SourceID != pl.src.ID
		switch {
		case foreign && live.Disk == core.DiskNone:
			pl.abandon = &live
		case foreign:
			return core.WaitsTreeForeign, nil
		case live.Disk != core.DiskNone && live.Disk != core.DiskMade:
			return core.WaitsTreeUnknown, nil
		case live.Disk == core.DiskMade && cmp.Or(live.Isolation, core.IsolationHost) != isolation:
			return core.WaitsTreeUnknown, nil
		default:
			pl.tree, pl.folder = &live, "tree:"+live.ID
			return "", nil
		}
	}
	for _, w := range trees {
		if w.Live() {
			continue
		}
		if w.EndState == core.TreeLost && w.EndedBy == "" {
			return core.WaitsTreeLost, nil
		}
		break
	}
	pl.newTree = id.New()
	pl.folder = "tree:" + pl.newTree
	return "", nil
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
		apiKey, loginSeq, err = r.e.resolveAccountKey(c.ctx, c.tx, account)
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
		WarmSession:  o.settings.WarmSessions && container == nil,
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
		out[i] = wire.Item{ID: it.ID, Seq: it.Seq, Type: it.Type, Author: it.Author, Text: it.Text, Decision: it.Decision}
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
