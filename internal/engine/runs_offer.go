// What the install's agents offer a run, and why a requested run waits:
// offer.why is the one place that says which runs the agents take, asked
// by a claim (runs_claim.go) and by the reads that say why a run waits
// (RunsWaitFor) or what would happen (runs_outlook.go).
//
// Until the grant (design note v3.2, 3.2) reads the hold, the capacity
// install-wide and the sources' requests, the offer is read from one
// workspace: the install's settings, programs, sign-ins and accounts, the
// workspace's live sources, and its open claims.

package engine

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// offer is the install as a claim or a read looks at it: its agents'
// settings (zero: never set, so off), its programs, sign-ins and accounts
// by program, each project's live source, how many runs it has open and
// where they work.
type offer struct {
	settings     core.AgentSettings
	wsAgents     core.WorkspaceAgents
	programs     map[string]core.Program
	logins       map[string]core.HostLogin
	accounts     map[string]core.Account       // host_login accounts by program
	accountsByID map[string]core.Account       // live accounts visible to this workspace, by id
	apiKeys      map[string]core.AccountKey    // ready api_key rows, by account_id
	sources      map[string]core.ProjectSource // project id → its live source
	// binding is the hold's (0 while no machine holds the agents: no check
	// is of it yet); changing, the projects whose source has an open
	// source_* request under it.
	binding  int64
	changing map[string]bool
	// holder is the host that holds the agents ("" none) since boundAt.
	holder  string
	boundAt int64
	// opened: the holder ended its recovery pass (opened_fence is its
	// fence); until then nothing is admitted, and the reads say quiet.
	opened bool
	// trees are, by task, its live trees and its lost ones no one
	// accepted; ops, the open operations, by source.
	trees map[string][]core.Worktree
	ops   map[string][]core.Operation
	// quarantined are the sources and trees an open quarantine keeps;
	// everything, one keeps them all.
	quarantined map[string]bool
	everything  bool
	open        int // install-wide unreaped claims under binding
	wsOpen      int // this workspace's unreaped claims under binding
	// The places its open runs work in: busy, the sources a run works in
	// in place; busyMain, those a chat's run works in the main checkout
	// of; busyTasks, of those it works in in a worktree, by source, the
	// tasks.
	busy        map[string]bool
	busyMain    map[string]bool
	busyTasks   map[string]map[core.ThreadID]bool
	busyThreads map[core.ThreadID]bool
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

// placeBusy says why another run keeps run from where it would work: in
// place, a source takes one run at a time; in a worktree source, one task
// does, any number of tasks side by side. A run in place keeps any other
// from the source, whatever its mode. A chat's run in the main checkout of
// a worktree source holds the source's own place, as a run in place does:
// it waits for another run there, and for nothing else.
func (o offer) placeBusy(run core.Run, chat bool) string {
	if chat && run.ProjectID == "" {
		if o.busyThreads[run.ThreadID] {
			return core.WaitsSourceBusy
		}
		return ""
	}
	src := o.sources[run.ProjectID]
	if o.busy[src.ID] || o.busyMain[src.ID] && src.Mode != core.FolderWorktree {
		return core.WaitsSourceBusy
	}
	switch {
	case placeMode(chat, src.Mode) == core.PlaceMain:
		if o.busyMain[src.ID] {
			return core.WaitsSourceBusy
		}
	case src.Mode == core.FolderWorktree:
		if o.busyTasks[src.ID][run.ThreadID] {
			return core.WaitsTreeBusy
		}
	case len(o.busyTasks[src.ID]) > 0:
		return core.WaitsSourceBusy
	}
	return ""
}

// accountFor resolves the account an agent uses and whether it is ready to run.
// An explicit account_id uses that account (an api_key account does not require
// the host login to be signed in); otherwise it uses the program's host_login.
func (o offer) accountFor(agent core.Member) (core.Account, bool) {
	if agent.AccountID != "" {
		acc, ok := o.accountsByID[agent.AccountID]
		if !ok || acc.Program != agent.Program {
			return core.Account{}, false
		}
		if acc.Kind == core.AccountAPIKey {
			_, hasKey := o.apiKeys[acc.ID]
			return acc, hasKey
		}
		return acc, o.logins[agent.Program].SignedIn
	}
	acc := o.accounts[agent.Program]
	return acc, o.logins[agent.Program].SignedIn && acc.ID != ""
}

// why is what keeps the install's agents from taking run, whose agent and
// conversation are l and whose standing st says, at now; "" when nothing
// does. It is the one place that says which runs the agents take: what
// keeps them from the run whatever they offer (standing.why) first, then
// the install's reasons, in the order of core.WaitsReasons.
func (o offer) why(run core.Run, l look, st standing, now int64) string {
	if why := st.why(run); why != "" {
		return why
	}
	program := l.agent.Program
	projectless := l.chat && run.ProjectID == ""
	src, sourced := o.sources[run.ProjectID]
	acc, signedIn := o.accountFor(l.agent)
	containerMode := o.settings.Isolation == core.IsolationContainer
	switch {
	case !projectless && !sourced:
		return core.WaitsNoSource
	case !projectless && (src.State != core.SourceReady || o.binding != 0 && src.CheckedBinding != o.binding):
		return core.WaitsSourceNotReady
	case !projectless && containerMode && src.Mode == core.FolderInPlace:
		return core.WaitsSourceNotReady
	case !projectless && o.changing[run.ProjectID]:
		return core.WaitsSourceChanging
	case !o.settings.Enabled:
		return core.WaitsAgentsOff
	case o.holder == "":
		return core.WaitsAgentsElsewhere
	case !o.opened || now < o.boundAt+HoldQuiet.Milliseconds():
		return core.WaitsQuiet
	case !containerMode && !o.programs[program].Found:
		return core.WaitsNotInstalled
	case containerMode && acc.Kind != core.AccountAPIKey:
		return core.WaitsNeedsAPIKeyAccount
	case !signedIn:
		return core.WaitsNotSignedIn
	case containerMode && cmp.Or(acc.ContainerImage, o.settings.ContainerImage) == "":
		return core.WaitsNoContainerImage
	case o.settings.Paused:
		return core.WaitsPaused
	case !o.wsAgents.Allowed:
		return core.WaitsWorkspaceNotAllowed
	case !o.wsAgents.Enabled:
		return core.WaitsWorkspaceOff
	case acc.HeldUntil > now:
		return core.WaitsAccountHeld
	case o.wsAgents.Limit(o.settings.Parallel) < o.settings.Parallel && o.wsOpen >= o.wsAgents.Limit(o.settings.Parallel):
		return core.WaitsWorkspaceBusy
	case o.open >= o.settings.Parallel:
		return core.WaitsBusy
	}
	if why := o.placeBusy(run, l.chat); why != "" {
		return why
	}
	return o.treeWhy(run, l.chat, st)
}

// treeWhy says what of the agents' trees and operations keeps run from
// its place, as the grant finds it (placeOf, treeOf): in a worktree, a
// live tree of another binding or source, one not known to be as made,
// one an operation is open on, or a lost one no one accepted; in a main
// checkout, a merge into it open or unresolved; and anywhere, a quarantine
// that keeps the tree or the source.
func (o offer) treeWhy(run core.Run, chat bool, st standing) string {
	if chat && run.ProjectID == "" {
		if o.everything {
			return core.WaitsSourceBusy
		}
		return ""
	}
	src := o.sources[run.ProjectID]
	switch placeMode(chat, src.Mode) {
	case core.FolderWorktree:
		trees := o.trees[st.tasks[run.ThreadID].ID]
		if i := slices.IndexFunc(trees, core.Worktree.Live); i >= 0 {
			live := trees[i]
			foreign := live.Binding != o.binding || live.SourceID != src.ID
			switch {
			case foreign && live.Disk == core.DiskNone:
				// Abandoned by the grant, which makes a new one.
			case foreign:
				return core.WaitsTreeForeign
			case live.Disk != core.DiskNone && live.Disk != core.DiskMade:
				return core.WaitsTreeUnknown
			case live.Disk == core.DiskMade && cmp.Or(live.Isolation, core.IsolationHost) != cmp.Or(o.settings.Isolation, core.IsolationHost):
				return core.WaitsTreeUnknown
			case slices.ContainsFunc(o.ops[src.ID], func(op core.Operation) bool { return op.WorktreeID == live.ID }),
				o.quarantined[live.ID]:
				return core.WaitsTreeBusy
			}
		} else if len(trees) > 0 {
			return core.WaitsTreeLost
		}
		if o.everything || o.quarantined[src.ID] {
			return core.WaitsTreeBusy
		}
	case core.PlaceMain:
		for _, op := range o.ops[src.ID] {
			if why := mainWait(op, o.binding); why != "" {
				return why
			}
		}
	}
	if o.everything || o.quarantined[src.ID] {
		return core.WaitsSourceBusy // a quarantine keeps the source
	}
	return ""
}

// readOffer reads what the install offers the runs of this workspace.
func (r runReads) readOffer() (offer, error) {
	o := offer{programs: map[string]core.Program{}, logins: map[string]core.HostLogin{}, accounts: map[string]core.Account{},
		accountsByID: map[string]core.Account{}, apiKeys: map[string]core.AccountKey{},
		sources: map[string]core.ProjectSource{}, busy: map[string]bool{}, busyMain: map[string]bool{}, busyTasks: map[string]map[core.ThreadID]bool{},
		busyThreads: map[core.ThreadID]bool{}}
	if _, err := store.Find(r.ctx, r.db, &o.settings, store.Eq("id", 1)); err != nil {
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
	var accounts []core.Account
	if err := r.db.List(r.ctx, &accounts, store.Where(store.Null("removed_at"))); err != nil {
		return o, err
	}
	wsID := o.wsAgents.WorkspaceID
	var keyIDs []string
	for _, a := range accounts {
		if a.WorkspaceID != "" && a.WorkspaceID != wsID {
			continue
		}
		o.accountsByID[a.ID] = a
		if l := o.logins[a.Program]; a.Kind == core.AccountHostLogin && l.AccountID == a.ID {
			o.accounts[a.Program] = a
		}
		if a.Kind == core.AccountAPIKey {
			keyIDs = append(keyIDs, a.ID)
		}
	}
	if len(keyIDs) > 0 {
		var keys []core.AccountKey
		if err := r.db.List(r.ctx, &keys, store.Where(store.In("account_id", keyIDs))); err != nil {
			return o, err
		}
		var secretIDs []string
		for _, k := range keys {
			if k.SecretID != "" {
				secretIDs = append(secretIDs, k.SecretID)
			}
		}
		liveSecrets := map[string]bool{}
		if len(secretIDs) > 0 {
			var secs []core.Secret
			if err := r.db.List(r.ctx, &secs, store.Where(store.In("id", secretIDs), store.Live)); err != nil {
				return o, err
			}
			for _, sec := range secs {
				if sec.Value != "" {
					liveSecrets[sec.ID] = true
				}
			}
		}
		for _, k := range keys {
			if k.SecretID != "" {
				if liveSecrets[k.SecretID] {
					o.apiKeys[k.AccountID] = k
				}
			} else if k.Value != "" {
				o.apiKeys[k.AccountID] = k
			}
		}
	}
	var sources []core.ProjectSource
	if err := r.db.List(r.ctx, &sources, store.Where(store.Null("retired_at"))); err != nil {
		return o, err
	}
	hold, err := heldBy(r.ctx, r.db.Install())
	if err != nil {
		return o, err
	}
	o.changing = map[string]bool{}
	if hold.HostID != "" {
		o.binding, o.holder, o.boundAt, o.opened = hold.Binding, hold.HostID, hold.BoundAt, hold.OpenedFence == hold.Fence
	}
	// Each task's live trees and its lost ones no one accepted, the
	// latest first; and the open operations.
	var live, lost []core.Worktree
	if err := r.db.List(r.ctx, &live, store.Q{Where: []store.Cond{store.Eq("end_state", "")}, Order: "-generation,id"}); err != nil {
		return o, err
	}
	if err := r.db.List(r.ctx, &lost, store.Q{Where: []store.Cond{store.Eq("end_state", core.TreeLost), store.Null("ended_by")},
		Order: "-generation,id"}); err != nil {
		return o, err
	}
	o.trees = map[string][]core.Worktree{}
	for _, t := range append(live, lost...) {
		o.trees[t.TaskID] = append(o.trees[t.TaskID], t)
	}
	var ops []core.Operation
	if err := r.db.List(r.ctx, &ops, store.Where(store.In("state", core.OpenOpStates))); err != nil {
		return o, err
	}
	places, everything, err := r.db.Install().QuarantinedPlaces(r.ctx, o.binding)
	if err != nil {
		return o, err
	}
	o.quarantined, o.everything = map[string]bool{}, everything
	for _, p := range places {
		for _, id := range []string{p.SourceID, p.WorktreeID} {
			if id != "" {
				o.quarantined[id] = true
			}
		}
	}
	o.ops = map[string][]core.Operation{}
	for _, op := range ops {
		o.ops[op.SourceID] = append(o.ops[op.SourceID], op)
	}
	for _, s := range sources {
		o.sources[s.ProjectID] = s
		if _, open, err := r.db.Install().OpenSourceRequest(r.ctx, s.ProjectID, hold.Binding); err != nil {
			return o, err
		} else if open {
			o.changing[s.ProjectID] = true
		}
	}
	// Capacity counts: unreaped claims under this binding, install-wide
	// (open) and in this workspace (wsOpen), matching the grant's rules.
	if o.open, err = r.db.Install().Occupancy(r.ctx, hold.Binding); err != nil {
		return o, err
	}
	if o.wsOpen, err = r.db.Count(r.ctx, "runs", store.Eq("binding", hold.Binding), store.NotNull("claimed_at"), store.Null("reaped_at")); err != nil {
		return o, err
	}
	// The runs open under this binding: one an earlier binding claimed
	// keeps nothing, as the grant counts them (occupancy).
	var open []core.RunHead
	if err := r.db.List(r.ctx, &open, store.Where(store.In("state", []string{core.RunClaimed, core.RunRunning}), store.Eq("binding", hold.Binding))); err != nil {
		return o, err
	}
	for _, run := range open {
		o.busyThreads[run.ThreadID] = true
		if run.ProjectID == "" {
			continue
		}
		src := o.sources[run.ProjectID].ID
		switch core.ModeOf(run.Place) {
		case core.PlaceMain:
			o.busyMain[src] = true
			continue
		case core.FolderWorktree:
		default:
			o.busy[src] = true
			continue
		}
		if o.busyTasks[src] == nil {
			o.busyTasks[src] = map[core.ThreadID]bool{}
		}
		o.busyTasks[src][run.ThreadID] = true
	}
	return o, nil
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
// core.BlockedCauses); and until when its account is held (account_held).
// The blocking task's key is for that task's project's readers alone: a
// read shows it only to them (TaskProject).
type WaitsFor struct {
	Reason string `json:"reason"`
	Task   string `json:"task,omitempty"`
	Cause  string `json:"cause,omitempty"`
	Until  int64  `json:"until,omitempty"`
	// Busy is, for busy, how many runs are open and how many the agents
	// take at once.
	Busy        *Busy `json:"busy,omitempty"`
	taskProject string
	// mode is the source's mode, when the agents would take it now
	// (Reason ""): the outlook says where it would start.
	mode string
}

// TaskProject is the project of the task Task names, "" for none.
func (w WaitsFor) TaskProject() string { return w.taskProject }

// waitsOn is what keeps every computer from run, by st (standing.why),
// with the blocking task when it is blocked.
func (st standing) waitsOn(run core.Run) WaitsFor {
	w := WaitsFor{Reason: st.why(run)}
	if w.Reason == core.WaitsBlocked {
		b := st.blocks[st.tasks[run.ThreadID].ID]
		w.Task, w.Cause, w.taskProject = b.key, b.cause, b.projectID
	}
	return w
}

// waitsFor says, for run (its agent and conversation l, its standing st,
// whether anything still asks it), what keeps the agents of o from taking
// it: what keeps them from it whatever they offer comes first. A run
// nothing asks any more is ended by the claim that finds it, or by the
// clock.
func waitsFor(o offer, run core.Run, l look, st standing, asking bool, now int64) WaitsFor {
	if w := st.waitsOn(run); w.Reason != "" {
		return w
	}
	if !asking {
		return WaitsFor{Reason: core.WaitsNoLongerAsked}
	}
	w := WaitsFor{Reason: o.why(run, l, st, now)}
	switch w.Reason {
	case "":
		if !l.chat || run.ProjectID != "" {
			w.mode = placeMode(l.chat, o.sources[run.ProjectID].Mode)
		}
	case core.WaitsAccountHeld:
		acc, _ := o.accountFor(l.agent)
		w.Until = acc.HeldUntil
	case core.WaitsWorkspaceBusy:
		w.Busy = &Busy{Running: o.wsOpen, Parallel: o.wsAgents.Limit(o.settings.Parallel)}
	case core.WaitsBusy:
		w.Busy = &Busy{Running: o.open, Parallel: o.settings.Parallel}
	}
	return w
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
func RunsWaitFor(ctx context.Context, db store.DB, runs []core.Run, now int64) (map[string]WaitsFor, error) {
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
	r := runReads{ctx: ctx, db: db, at: now}
	o, err := r.readOffer()
	if err != nil {
		return nil, err
	}
	looks, err := r.readLooks(requested)
	if err != nil {
		return nil, err
	}
	st, err := r.readStanding(requested)
	if err != nil {
		return nil, err
	}
	if err := r.readBlocks(&st, requested); err != nil {
		return nil, err
	}
	// Whether anything still asks each, as the clock and the claim ask it.
	asking, err := r.asksStillAll(requested)
	if err != nil {
		return nil, err
	}
	for _, run := range requested {
		out[run.ID] = waitsFor(o, run, looks[run.ID], st, asking[run.ID], r.at)
	}
	return out, nil
}
