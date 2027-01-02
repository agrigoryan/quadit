// Whether a run may start now, where it would, and why not: starts.of is
// the one rule, over facts read together (readStarts). The grant
// (agents_grant.go) starts what it lets start, and the reads say what it
// says: why a requested run waits (RunsWaitFor) and what would happen
// (runs_outlook.go).

package engine

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// gate is what the install's agents need for any work: a run, an
// operation, a clean-up.
type gate struct {
	settings core.AgentSettings // zero: never set, so off
	paused   bool               // by an admin, or by the app's quit
	holder   string             // the host that holds the agents, "" none
	binding  int64              // the hold's (0 while no machine holds the agents)
	quiet    bool               // the holder admits nothing yet: its recovery pass, or the quiet after its bind
}

// readGate reads the gate as the hold's row says it.
func (e *Engine) readGate(ctx context.Context, db store.DB, now int64) (gate, error) {
	var g gate
	if _, err := store.Find(ctx, db, &g.settings, store.Eq("id", 1)); err != nil {
		return g, err
	}
	g.paused = g.settings.Paused || e.QuitPaused != nil && e.QuitPaused()
	hold, err := heldBy(ctx, db.Install())
	if err != nil {
		return g, err
	}
	g.holder, g.binding = hold.HostID, hold.Binding
	g.quiet = hold.OpenedFence != hold.Fence || now < hold.BoundAt+HoldQuiet.Milliseconds()
	return g, nil
}

// shut is what keeps the agents from any work short of a pause, "" for
// nothing: a pause is said after what a person must set up first (starts.of).
func (g gate) shut() string {
	switch {
	case !g.settings.Enabled:
		return core.WaitsAgentsOff
	case g.holder == "":
		return core.WaitsAgentsElsewhere
	case g.quiet:
		return core.WaitsQuiet
	}
	return ""
}

// why is what keeps the agents from any work, "" for nothing.
func (g gate) why() string {
	if why := g.shut(); why != "" || !g.paused {
		return why
	}
	return core.WaitsPaused
}

// workspaceWhy is what keeps the agents from any work of the workspace
// whose row wa is (zero: none).
func workspaceWhy(wa core.WorkspaceAgents) string {
	switch {
	case !wa.Allowed:
		return core.WaitsWorkspaceNotAllowed
	case !wa.Enabled:
		return core.WaitsWorkspaceOff
	}
	return ""
}

// offer is what the install offers the runs of one workspace.
type offer struct {
	gate
	wsAgents     core.WorkspaceAgents
	programs     map[string]core.Program
	logins       map[string]core.HostLogin
	accounts     map[string]core.Account       // host_login accounts by program
	accountsByID map[string]core.Account       // live accounts visible to this workspace, by id
	keyed        map[string]bool               // of those, the api_key ones whose key can be read
	sources      map[string]core.ProjectSource // project id → its live source
	changing     map[string]bool               // the projects whose source has an open source_* request
	trees        map[string]core.Worktree      // by task, of the runs read for: its live tree, else its latest
	ops          map[string][]core.Operation   // the open operations, by source
	// quarantined are the sources and trees an open quarantine keeps;
	// everything, one keeps them all.
	quarantined map[string]bool
	everything  bool
	open        int // the claims not reaped yet, install-wide
	wsOpen      int // those of this workspace
	work        occupancy
}

// occupancy is where the workspace's claims of this binding work (3.14).
// One keeps its place until it is reaped, whatever state its run is in:
// until then its program may still be there.
type occupancy struct {
	threads map[core.ThreadID]bool // the threads they are of
	own     map[string]bool        // the sources they work in
	main    map[string]bool        // of those, where a chat's claim works in the main checkout
	inPlace map[string]bool        // and where a task's claim works in place (from before a switch to worktrees, it keeps any other out)
}

// full is that the install, or the workspace under a limit of its own,
// runs as many runs at once as it takes.
func (o offer) full() (install, workspace bool) {
	most := o.settings.AtOnce()
	limit := o.wsAgents.Limit(most)
	return o.open >= most, limit < most && o.wsOpen >= limit
}

// placeMode is where a run works in a source of mode: a chat's in the
// main checkout of a source of worktrees (core.PlaceMain), any other in
// the source's mode.
func placeMode(chat bool, mode string) string {
	if mode == "" {
		mode = core.FolderInPlace
	}
	if chat && mode == core.FolderWorktree {
		return core.PlaceMain
	}
	return mode
}

// accountFor resolves the account agent works with program on and whether it
// is ready to run. An account of its own is for its own program: an api_key
// one does not require the host login to be signed in. Any other is the
// program's host_login.
func (o offer) accountFor(agent core.Member, program string) (core.Account, bool) {
	if agent.AccountID != "" && program == agent.Program {
		acc, ok := o.accountsByID[agent.AccountID]
		if !ok || acc.Program != program {
			return core.Account{}, false
		}
		if acc.Kind == core.AccountAPIKey {
			return acc, o.keyed[acc.ID]
		}
		return acc, o.logins[program].SignedIn
	}
	acc := o.accounts[program]
	return acc, o.logins[program].SignedIn && acc.ID != ""
}

// able says whether agent could work with program here: it is there, and
// signed in.
func (o offer) able(agent core.Member, program string) bool {
	acc, ready := o.accountFor(agent, program)
	if o.settings.Isolation == core.IsolationContainer {
		return ready && acc.Kind == core.AccountAPIKey
	}
	return ready && o.programs[program].Found
}

// worksWith is what a run of agent's works with at now, chosen for it what
// chosen says (core.Works): while its program is at its usage limit, the one
// the workspace has go on then (WorkspaceAgents.AtLimit), if that could.
func (o offer) worksWith(agent core.Member, chosen []core.ModelChoice, now int64) core.ModelChoice {
	models := make(map[string][]core.Model, len(o.programs))
	for name, p := range o.programs {
		models[name] = p.Models
	}
	works := core.Works(models, agent, chosen...)
	held := func(program string) bool {
		acc, _ := o.accountFor(agent, program)
		return acc.HeldUntil > now
	}
	to := o.wsAgents.AtLimit[works.Program]
	if to == "" || !held(works.Program) || held(to) || !o.able(agent, to) {
		return works
	}
	return core.Works(models, agent, append([]core.ModelChoice{{Program: to}}, chosen...)...)
}

// startPlace is where a run would work: its project's source and how it
// works there, both zero for a person's own chat; and in a worktree, its
// task's live tree, nil when one is to be made, after abandon, a foreign
// one never made.
type startPlace struct {
	src     core.ProjectSource
	mode    string
	tree    *core.Worktree
	abandon *core.Worktree
}

// placeOf is where run would work, or what keeps it from there (3.14): a
// chat has one reply at a time, whichever agents were asked there; in
// place, a source takes one run at a time; in a worktree source, one task
// does, any number of tasks side by side; a run in place keeps any other
// from the source, whatever its mode; a chat's run in the main checkout of
// a worktree source waits for another there, and for a merge into it. An
// open quarantine keeps its tree and its source.
func (o offer) placeOf(run core.Run, chat bool, taskID string) (startPlace, string) {
	if chat && o.work.threads[run.ThreadID] {
		return startPlace{}, core.WaitsChatBusy
	}
	if chat && run.ProjectID == "" {
		if o.everything {
			return startPlace{}, core.WaitsSourceBusy
		}
		return startPlace{}, ""
	}
	src := o.sources[run.ProjectID]
	pl := startPlace{src: src, mode: placeMode(chat, src.Mode)}
	if o.work.inPlace[src.ID] {
		return pl, core.WaitsSourceBusy
	}
	busy := core.WaitsSourceBusy
	switch pl.mode {
	case core.FolderWorktree:
		busy = core.WaitsTreeBusy
		if o.work.threads[run.ThreadID] {
			return pl, busy
		}
		if why := o.treeOf(&pl, taskID); why != "" {
			return pl, why
		}
	case core.PlaceMain:
		if o.work.main[src.ID] {
			return pl, busy
		}
		for _, op := range o.ops[src.ID] {
			if why := mainWait(op, o.binding); why != "" {
				return pl, why
			}
		}
	default:
		if o.work.threads[run.ThreadID] || o.work.own[src.ID] {
			return pl, busy
		}
	}
	if o.everything || o.quarantined[src.ID] {
		return pl, busy
	}
	return pl, ""
}

// treeOf finds the task's tree for pl (3.2 step 8), or what keeps a run
// from it: a live tree of another binding or source (one never made is
// abandoned instead), one not known to be as made, one an operation or a
// quarantine keeps, or a lost one no one accepted.
func (o offer) treeOf(pl *startPlace, taskID string) string {
	tree, there := o.trees[taskID]
	foreign := tree.Binding != o.binding || tree.SourceID != pl.src.ID
	switch {
	case !there:
	case !tree.Live():
		if tree.EndState == core.TreeLost && tree.EndedBy == "" {
			return core.WaitsTreeLost
		}
	case foreign && tree.Disk == core.DiskNone:
		pl.abandon = &tree
	case foreign:
		return core.WaitsTreeForeign
	case tree.Disk != core.DiskNone && tree.Disk != core.DiskMade,
		tree.Disk == core.DiskMade && cmp.Or(tree.Isolation, core.IsolationHost) != cmp.Or(o.settings.Isolation, core.IsolationHost):
		return core.WaitsTreeUnknown
	case o.quarantined[tree.ID],
		slices.ContainsFunc(o.ops[tree.SourceID], func(op core.Operation) bool { return op.WorktreeID == tree.ID }):
		return core.WaitsTreeBusy
	default:
		pl.tree = &tree
	}
	return ""
}

// starts are the facts that say, of each of some requested runs of a
// workspace, whether it may start: what the install offers, each run's
// agent and session, its standing, and whether anything still asks it.
type starts struct {
	offer
	now    int64
	looks  map[string]look // by run
	st     standing
	asking map[string]bool // by run
}

// readStarts reads the facts about runs, in a few reads however many.
func (e *Engine) readStarts(r runReads, runs []core.Run) (starts, error) {
	s := starts{now: r.at}
	var err error
	if s.st, err = r.readStanding(runs); err != nil {
		return s, err
	}
	if err = r.readBlocks(&s.st, runs); err != nil {
		return s, err
	}
	if err = r.readGoals(&s.st); err != nil {
		return s, err
	}
	if s.asking, err = r.asksStillAll(runs); err != nil {
		return s, err
	}
	if s.offer, err = e.readOffer(r, slices.Collect(maps.Values(s.st.tasks))); err != nil {
		return s, err
	}
	if s.looks, err = r.readLooks(runs, s.st.tasks); err != nil {
		return s, err
	}
	s.settle()
	return s, nil
}

// settle says what each run works with, by what the install offers now.
func (s starts) settle() {
	for id, l := range s.looks {
		l.works = s.worksWith(l.agent, l.chosen, s.now)
		s.looks[id] = l
	}
}

// of says where run would start now, or, its reason not "", what keeps it
// from starting: what keeps it whatever the install offers, then the
// install's reasons, in the order of core.WaitsReasons, then its place's.
func (s starts) of(run core.Run) (startPlace, WaitsFor) {
	if w := s.st.waitsOn(run); w.Reason != "" {
		return startPlace{}, w
	}
	if !s.asking[run.ID] {
		return startPlace{}, WaitsFor{Reason: core.WaitsNoLongerAsked}
	}
	l := s.looks[run.ID]
	if w := s.waitsOnInstall(run, l); w.Reason != "" {
		return startPlace{}, w
	}
	if run.NotBefore > s.now {
		return startPlace{}, WaitsFor{Reason: run.BusyReason} // the lock it met is tried again then
	}
	pl, why := s.placeOf(run, l.chat, s.st.tasks[run.ThreadID].ID)
	return pl, WaitsFor{Reason: why}
}

// waitsOnInstall is what of the install, short of its place, keeps run,
// whose agent and session are l, from starting.
func (s starts) waitsOnInstall(run core.Run, l look) WaitsFor {
	program := l.works.Program
	ownFolder := l.chat && run.ProjectID == ""
	src, sourced := s.sources[run.ProjectID]
	acc, ready := s.accountFor(l.agent, program)
	contained := s.settings.Isolation == core.IsolationContainer
	full, wsFull := s.full()
	why := func(reason string) WaitsFor { return WaitsFor{Reason: reason, Program: program} }
	switch {
	case !ownFolder && !sourced:
		return why(core.WaitsNoSource)
	case !ownFolder && (src.State != core.SourceReady || s.binding != 0 && src.CheckedBinding != s.binding):
		return why(core.WaitsSourceNotReady)
	case !ownFolder && contained && src.Mode == core.FolderInPlace:
		return why(core.WaitsSourceNotReady)
	case !ownFolder && s.changing[run.ProjectID]:
		return why(core.WaitsSourceChanging)
	case s.shut() != "":
		return why(s.shut())
	case !contained && !s.programs[program].Found:
		return why(core.WaitsNotInstalled)
	case contained && acc.Kind != core.AccountAPIKey:
		return why(core.WaitsNeedsAPIKeyAccount)
	case !ready && acc.Kind == core.AccountAPIKey:
		return why(core.WaitsNoAccountKey)
	case !ready:
		return why(core.WaitsNotSignedIn)
	case contained && cmp.Or(acc.ContainerImage, s.settings.ContainerImage) == "":
		return why(core.WaitsNoContainerImage)
	case s.paused:
		return why(core.WaitsPaused)
	case workspaceWhy(s.wsAgents) != "":
		return why(workspaceWhy(s.wsAgents))
	case acc.HeldUntil > s.now:
		return WaitsFor{Reason: core.WaitsAccountHeld, Program: program, Until: acc.HeldUntil, GoesOnWith: s.goesOnWith(l)}
	case wsFull:
		return WaitsFor{Reason: core.WaitsWorkspaceBusy, Busy: &Busy{Running: s.wsOpen, Parallel: s.wsAgents.Limit(s.settings.AtOnce())}}
	case full:
		return WaitsFor{Reason: core.WaitsBusy, Busy: &Busy{Running: s.open, Parallel: s.settings.AtOnce()}}
	}
	return WaitsFor{}
}

// goesOnWith are the programs a run whose agent is l's could go on with
// now, were one chosen for its task or its chat; none where such a choice
// says nothing of it (chosenIn).
func (s starts) goesOnWith(l look) []string {
	n := len(l.chosen)
	if n == 0 || slices.ContainsFunc(l.chosen[:n-1], func(nearer core.ModelChoice) bool { return nearer.Program != "" }) {
		return nil
	}
	var on []string
	for _, program := range core.Programs {
		acc, _ := s.accountFor(l.agent, program)
		if program != l.works.Program && acc.HeldUntil <= s.now && s.able(l.agent, program) {
			on = append(on, program)
		}
	}
	return on
}

// readOffer reads what the install offers the runs of the workspace r's
// db is bound to, the trees of works' tasks among it.
func (e *Engine) readOffer(r runReads, works []Work) (offer, error) {
	o := offer{programs: map[string]core.Program{}, logins: map[string]core.HostLogin{}, sources: map[string]core.ProjectSource{},
		changing: map[string]bool{}, trees: map[string]core.Worktree{}, ops: map[string][]core.Operation{}, quarantined: map[string]bool{}}
	var err error
	if o.gate, err = e.readGate(r.ctx, r.db, r.at); err != nil {
		return o, err
	}
	if _, err := store.Find(r.ctx, r.db, &o.wsAgents); err != nil {
		return o, err
	}
	var programs []core.Program
	if err := r.db.List(r.ctx, &programs, store.Q{}); err != nil {
		return o, err
	}
	for _, p := range programs {
		o.programs[p.Program] = p
	}
	var logins []core.HostLogin
	if err := r.db.List(r.ctx, &logins, store.Q{}); err != nil {
		return o, err
	}
	for _, l := range logins {
		o.logins[l.Program] = l
	}
	if err := e.readAccounts(r, &o); err != nil {
		return o, err
	}
	var sources []core.ProjectSource
	if err := r.db.List(r.ctx, &sources, store.Where(store.Null("retired_at"))); err != nil {
		return o, err
	}
	in := r.db.Install()
	for _, s := range sources {
		o.sources[s.ProjectID] = s
		if _, o.changing[s.ProjectID], err = in.OpenSourceRequest(r.ctx, s.ProjectID, o.binding); err != nil {
			return o, err
		}
	}
	taskIDs := make([]string, 0, len(works))
	for _, w := range works {
		if w.Task != nil {
			taskIDs = append(taskIDs, w.ID)
		}
	}
	trees, err := store.ListIn[core.Worktree](r.ctx, r.db, "task_id", taskIDs)
	if err != nil {
		return o, err
	}
	for _, t := range trees {
		if was, ok := o.trees[t.TaskID]; !ok || t.Live() || !was.Live() && t.Generation > was.Generation {
			o.trees[t.TaskID] = t
		}
	}
	var ops []core.Operation
	if err := r.db.List(r.ctx, &ops, store.Where(store.In("state", core.OpenOpStates))); err != nil {
		return o, err
	}
	for _, op := range ops {
		o.ops[op.SourceID] = append(o.ops[op.SourceID], op)
	}
	places, everything, err := in.QuarantinedPlaces(r.ctx, o.binding)
	if err != nil {
		return o, err
	}
	o.everything = everything
	for _, p := range places {
		for _, id := range []string{p.SourceID, p.WorktreeID} {
			if id != "" {
				o.quarantined[id] = true
			}
		}
	}
	if o.open, err = in.Occupancy(r.ctx, o.binding); err != nil {
		return o, err
	}
	o.work, o.wsOpen, err = r.occupied(o.binding)
	return o, err
}

// readAccounts reads into o the accounts the workspace may use.
func (e *Engine) readAccounts(r runReads, o *offer) error {
	o.accounts, o.accountsByID, o.keyed = map[string]core.Account{}, map[string]core.Account{}, map[string]bool{}
	var accounts []core.Account
	if err := r.db.List(r.ctx, &accounts, store.Where(store.Null("removed_at"))); err != nil {
		return err
	}
	var withKey []string
	for _, a := range accounts {
		if a.WorkspaceID != "" && a.WorkspaceID != o.wsAgents.WorkspaceID {
			continue
		}
		o.accountsByID[a.ID] = a
		switch {
		case a.Kind == core.AccountAPIKey:
			withKey = append(withKey, a.ID)
		case a.Kind == core.AccountHostLogin && o.logins[a.Program].AccountID == a.ID:
			o.accounts[a.Program] = a
		}
	}
	keys, err := e.accountKeys(r.ctx, r.db, withKey)
	for id := range keys {
		o.keyed[id] = true
	}
	return err
}

// occupied is where the workspace's claims of binding not reaped yet work,
// and how many they are.
func (r runReads) occupied(binding int64) (occupancy, int, error) {
	occ := occupancy{threads: map[core.ThreadID]bool{}, own: map[string]bool{}, main: map[string]bool{}, inPlace: map[string]bool{}}
	var held []core.RunHead
	if err := r.db.List(r.ctx, &held, store.Where(store.Eq("binding", binding), store.NotNull("claimed_at"), store.Null("reaped_at"))); err != nil {
		return occ, 0, err
	}
	var ids []string
	var threads []core.ThreadID
	threadOf := map[string]core.ThreadID{}
	for _, h := range held {
		occ.threads[h.ThreadID] = true
		ids, threads, threadOf[h.ID] = append(ids, h.ID), append(threads, h.ThreadID), h.ThreadID
	}
	chats, err := store.ListIn[core.Chat](r.ctx, r.db, "thread_id", threads)
	if err != nil {
		return occ, 0, err
	}
	isChat := map[core.ThreadID]bool{}
	for _, ch := range chats {
		isChat[ch.ThreadID] = true
	}
	rows, err := store.ListIn[core.RunSource](r.ctx, r.db, "run_id", ids, store.Eq("role", core.SourceOwn))
	if err != nil {
		return occ, 0, err
	}
	for _, s := range rows {
		occ.own[s.SourceID] = true
		switch {
		case s.WorktreeID != "":
		case isChat[threadOf[s.RunID]]:
			occ.main[s.SourceID] = true
		default:
			occ.inPlace[s.SourceID] = true
		}
	}
	return occ, len(held), nil
}

// mayWorkIn reports whether a member may write in a project now: their
// role and their membership's reach.
func mayWorkIn(m core.Member, projectID string) bool {
	if !m.Role.AtLeast(core.RoleMember) || m.Scope != nil && m.Scope.ReadOnly {
		return false
	}
	return m.Scope.MayRead(projectID)
}

// WaitsFor is why a requested run waits: the reason (one of core.Waits*),
// or "" when the agents can take it at their next claim; blocked, the key
// of the task that blocks its task and why it does (Cause, one of
// core.BlockedCauses); what of the install keeps it, the program it is to
// be made with; and until when that one's account is held (account_held).
// The blocking task's key is for that task's project's readers alone: a
// read shows it only to them (TaskProject).
type WaitsFor struct {
	Reason string `json:"reason"`
	Task   string `json:"task,omitempty"`
	Cause  string `json:"cause,omitempty"`
	// Apart is, for a cause elsewhere, where the work is and is to get.
	Apart *Apart `json:"apart,omitempty"`
	// Program is, for what the install keeps it for, the one it is to be
	// made with.
	Program string `json:"program,omitempty"`
	Until   int64  `json:"until,omitempty"`
	// GoesOnWith are, for account_held, the programs it would go on with at
	// once were one chosen for its task or its chat.
	GoesOnWith []string `json:"goes_on_with,omitempty"`
	// Busy is, for busy, how many runs are open and how many the agents
	// take at once.
	Busy        *Busy `json:"busy,omitempty"`
	taskProject string
}

// TaskProject is the project of the task Task names, "" for none.
func (w WaitsFor) TaskProject() string { return w.taskProject }

// waitsOn is what keeps every computer from run, by st (standing.why),
// with the blocking task when it is blocked.
func (st standing) waitsOn(run core.Run) WaitsFor {
	w := WaitsFor{Reason: st.why(run)}
	if w.Reason == core.WaitsBlocked {
		b := st.blocks[st.tasks[run.ThreadID].ID]
		w.Task, w.Cause, w.Apart, w.taskProject = b.key, b.cause, b.apart, b.projectID
	}
	return w
}

// Apart is work merged into the branch From that is not in Into yet.
type Apart struct {
	From string `json:"from"`
	Into string `json:"into"`
}

// Busy is a busy wait's counts.
type Busy struct {
	Running  int `json:"running"`
	Parallel int `json:"parallel"`
}

// RunsWaitFor says, of each requested run given, why the agents have not
// taken it yet at now (ms), by run id. Only a run still
// requested, and still of the project it was given in, when the reason is
// worked out gets one: one claimed, ended or moved since it was read is
// left out, never said to wait on what has changed. It reads the same in
// any number of runs: a few reads in all.
func (e *Engine) RunsWaitFor(ctx context.Context, db store.DB, runs []core.Run, now int64) (map[string]WaitsFor, error) {
	out := map[string]WaitsFor{}
	given := map[string]string{} // run id → its project as given
	for _, run := range runs {
		if run.State == core.RunRequested {
			given[run.ID] = run.ProjectID
		}
	}
	if len(given) == 0 {
		return out, nil
	}
	fresh, err := store.ListIn[core.Run](ctx, db, "id", slices.Collect(maps.Keys(given)), store.Eq("state", core.RunRequested))
	if err != nil {
		return nil, err
	}
	var requested []core.Run
	for _, run := range fresh {
		if run.ProjectID == given[run.ID] {
			requested = append(requested, run)
		}
	}
	if len(requested) == 0 {
		return out, nil
	}
	facts, err := e.readStarts(runReads{ctx: ctx, db: db, at: now}, requested)
	if err != nil {
		return nil, err
	}
	for _, run := range requested {
		_, out[run.ID] = facts.of(run)
	}
	return out, nil
}
