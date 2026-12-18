// What a computer offers a run, and why a requested run waits: offer.why
// is the one place that says which runs a computer takes, asked of each
// computer by a claim (runs_claim.go) and by the reads that say why a run
// waits (RunsWaitFor) or what would happen (runs_outlook.go).

package engine

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// offer is one computer as a claim or a read looks at it: whether it is
// online, its folders (of the projects its owner may write in now: a
// folder outlives the access it was added with), its accounts by program,
// how many runs it has open and where they work.
type offer struct {
	runner   core.Runner
	online   bool
	folders  map[string]string       // project id → the folder's label
	modes    map[string]string       // project id → the folder's mode
	bases    map[string]string       // project id → the folder's base
	accounts map[string]core.Account // program → its account here
	open     int
	// The places its open runs work in (W13): busy, the labels of the
	// folders a run works in in place; busyMain, of those a chat's run
	// works in the main checkout of; busyTasks, of those it works in in a
	// worktree, by label, the tasks.
	busy      map[string]bool
	busyMain  map[string]bool
	busyTasks map[string]map[core.ThreadID]bool // by folder, the threads of tasks at work there
}

// placeMode is where a run works in a folder of mode: a chat's in the
// folder of worktrees itself (core.PlaceMain), any other in the folder's
// mode.
func placeMode(chat bool, mode string) string {
	mode = cmp.Or(mode, core.FolderInPlace)
	if chat && mode == core.FolderWorktree {
		return core.PlaceMain
	}
	return mode
}

// placeBusy says whether another run works where run would work on this
// computer (W13): in place, a folder takes one run at a time; in a
// worktree folder, one task does, any number of tasks side by side. A run
// in place in a folder keeps any other there from it, whatever its mode.
//
// A chat's run in the main checkout of a worktree folder holds the
// folder's own lock, as a run in place does: it waits for another run
// there, a chat's or one in place, and for nothing else; tasks go on in
// their worktrees beside it.
func (o offer) placeBusy(run core.Run, chat bool) bool {
	label := o.folders[run.ProjectID]
	if o.busy[label] || o.busyMain[label] && o.modes[run.ProjectID] != core.FolderWorktree {
		return true
	}
	switch {
	case placeMode(chat, o.modes[run.ProjectID]) == core.PlaceMain:
		return o.busyMain[label]
	case o.modes[run.ProjectID] == core.FolderWorktree:
		return o.busyTasks[label][run.ThreadID]
	}
	return len(o.busyTasks[label]) > 0
}

// why is what keeps the computer of o from taking run, whose agent and
// conversation are l and whose standing st says, at now; "" when nothing
// does. It is the one place that says which runs a computer takes: what
// keeps every computer from the run (standing.why) first, then this
// computer's reasons, in the order of core.WaitsReasons. A run that
// continues another is no business of any computer but the one its
// session is on.
func (o offer) why(run core.Run, l look, st standing, now int64) string {
	if why := st.why(run); why != "" {
		return why
	}
	program := l.agent.Program
	signedIn, found := false, false
	for _, p := range o.runner.Programs {
		if p.Program == program {
			found, signedIn = true, p.SignedIn
		}
	}
	switch {
	case run.ContinuesRun != "" && l.conv.RunnerID != o.runner.ID:
		return core.WaitsNoComputer
	case o.folders[run.ProjectID] == "":
		return core.WaitsNoFolder
	case !found:
		return core.WaitsNotInstalled
	case !signedIn:
		return core.WaitsNotSignedIn
	case o.runner.Paused:
		return core.WaitsPaused
	case o.accounts[program].HeldUntil > now:
		return core.WaitsAccountHeld
	case o.open >= o.runner.Parallel:
		return core.WaitsBusy
	case o.placeBusy(run, l.chat):
		return core.WaitsFolderBusy
	// Last: offline is said only of a computer that would take the run as
	// soon as it is online.
	case !o.online:
		return core.WaitsOffline
	}
	return ""
}

// readOffers reads what each computer offers.
func (r runReads) readOffers(runners []core.Runner) ([]offer, error) {
	if len(runners) == 0 {
		return nil, nil
	}
	ids, owners := make([]string, len(runners)), make([]string, len(runners))
	for i, runner := range runners {
		ids[i], owners[i] = runner.ID, runner.OwnerID
	}
	folders, err := store.ListIn[core.RunnerFolder](r.ctx, r.db, "runner_id", ids)
	if err != nil {
		return nil, err
	}
	accounts, err := store.ListIn[core.Account](r.ctx, r.db, "runner_id", ids)
	if err != nil {
		return nil, err
	}
	open, err := store.ListIn[core.RunHead](r.ctx, r.db, "runner_id", ids, store.In("state", []string{core.RunClaimed, core.RunRunning}))
	if err != nil {
		return nil, err
	}
	members, err := store.ListIn[core.Member](r.ctx, r.db, "user_id", owners, store.Null("removed_at"), store.Null("suspended_at"))
	if err != nil {
		return nil, err
	}
	// Each computer's own, by its id.
	ownerOf := make(map[string]core.Member, len(members))
	for _, m := range members {
		ownerOf[m.UserID] = m
	}
	foldersOf, accountsOf, openOf := map[string][]core.RunnerFolder{}, map[string][]core.Account{}, map[string][]core.RunHead{}
	for _, f := range folders {
		foldersOf[f.RunnerID] = append(foldersOf[f.RunnerID], f)
	}
	for _, a := range accounts {
		accountsOf[a.RunnerID] = append(accountsOf[a.RunnerID], a)
	}
	for _, run := range open {
		openOf[run.RunnerID] = append(openOf[run.RunnerID], run)
	}
	out := make([]offer, len(runners))
	for i, runner := range runners {
		o := offer{runner: runner, online: RunnerOnline(runner.SeenAt, r.at), folders: map[string]string{}, modes: map[string]string{}, bases: map[string]string{},
			accounts: map[string]core.Account{}, busy: map[string]bool{}, busyMain: map[string]bool{}, busyTasks: map[string]map[core.ThreadID]bool{}}
		if owner, stands := ownerOf[runner.OwnerID]; stands {
			for _, f := range foldersOf[runner.ID] {
				if mayWorkIn(owner, f.ProjectID) {
					o.folders[f.ProjectID], o.modes[f.ProjectID], o.bases[f.ProjectID] = f.Label, cmp.Or(f.Mode, core.FolderInPlace), f.Base
				}
			}
		}
		for _, a := range accountsOf[runner.ID] {
			o.accounts[a.Program] = a
		}
		for _, run := range openOf[runner.ID] {
			o.open++
			switch core.ModeOf(run.Place) {
			case core.PlaceMain:
				o.busyMain[run.FolderLabel] = true
				continue
			case core.FolderWorktree:
			default:
				o.busy[run.FolderLabel] = true
				continue
			}
			if o.busyTasks[run.FolderLabel] == nil {
				o.busyTasks[run.FolderLabel] = map[core.ThreadID]bool{}
			}
			o.busyTasks[run.FolderLabel][run.ThreadID] = true
		}
		out[i] = o
	}
	return out, nil
}

// mayWorkIn reports whether a member may write in a project now: their
// role and their membership's reach.
func mayWorkIn(m core.Member, projectID string) bool {
	if !m.Role.AtLeast(core.RoleMember) || m.Scope != nil && m.Scope.ReadOnly {
		return false
	}
	return m.Scope.MayRead(projectID)
}

// runnerOnlineWithin is how recently a computer must have called to be
// online. It calls far more often while it runs or waits for a run.
const runnerOnlineWithin = 60_000 // ms

// RunnerOnline reports whether a computer last seen at seenAt is online at
// now (both ms). Every read that says so asks this.
func RunnerOnline(seenAt, now int64) bool {
	return seenAt != 0 && now-seenAt < runnerOnlineWithin
}

// WaitsFor is why a requested run waits: the reason (one of core.Waits*),
// or "" when a computer can take it at its next call (which one does is
// the claim's: whichever calls first); blocked, the key of the task that
// blocks its task, why it does (Cause, one of core.BlockedCauses) and for
// a closed one the computer whose worktree or run of it is waited for (its
// name, and its id in ComputerID); the
// computer closest to taking it, until when its account is held
// (account_held), and, offline, each of the person's computers that would
// take it were it online, with when it was last seen. The blocking task's
// key, and the computer a blocked run waits for, are for that task's
// project's readers alone: a read shows them only to them (TaskProject).
type WaitsFor struct {
	Reason      string         `json:"reason"`
	Task        string         `json:"task,omitempty"`
	Cause       string         `json:"cause,omitempty"`
	Computer    string         `json:"computer,omitempty"`
	ComputerID  string         `json:"computer_id,omitempty"`
	Until       int64          `json:"until,omitempty"`
	Offline     []ComputerSeen `json:"offline,omitempty"`
	taskProject string
	// mode is the folder's mode on the computer that would take it, when
	// one would now (Reason ""): the outlook says where it would start.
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
		w.Task, w.Cause, w.Computer, w.ComputerID, w.taskProject = b.key, b.cause, b.computer, b.computerID, b.projectID
	}
	return w
}

// ComputerSeen is a computer by its name, with when it last called (0 for
// never).
type ComputerSeen struct {
	Name   string `json:"name"`
	SeenAt int64  `json:"seen_at,omitempty"`
}

// waitsFor says, for run (its agent and conversation l, its standing st,
// whether anything still asks it), what keeps each of offers from taking
// it, and gives the one closest to taking it: what keeps every computer
// from it comes before any computer. A run nothing asks any more is ended
// by the claim that finds it, or by the clock: no computer takes it.
func waitsFor(offers []offer, run core.Run, l look, st standing, asking bool, now int64) WaitsFor {
	if w := st.waitsOn(run); w.Reason != "" {
		return w
	}
	if !asking {
		return WaitsFor{Reason: core.WaitsNoLongerAsked}
	}
	best, rank := WaitsFor{Reason: core.WaitsNoComputer}, slices.Index(core.WaitsReasons, core.WaitsNoComputer)
	var offline []ComputerSeen
	for _, o := range offers {
		why := o.why(run, l, st, now)
		if why == core.WaitsOffline {
			offline = append(offline, ComputerSeen{Name: o.runner.Name, SeenAt: o.runner.SeenAt})
		}
		r := len(core.WaitsReasons)
		if why != "" {
			r = slices.Index(core.WaitsReasons, why)
		}
		// Of two held accounts, the one held the shorter is the closer.
		sooner := why == core.WaitsAccountHeld && r == rank && o.accounts[l.agent.Program].HeldUntil < best.Until
		if r < rank || r == rank && !sooner {
			continue
		}
		rank, best = r, WaitsFor{Reason: why, Computer: o.runner.Name}
		if why == "" {
			best.mode = placeMode(l.chat, o.modes[run.ProjectID])
		}
		if why == core.WaitsAccountHeld {
			best.Until = o.accounts[l.agent.Program].HeldUntil
		}
	}
	switch best.Reason {
	case core.WaitsOffline:
		best.Offline = offline
	case core.WaitsNoFolder:
		// No computer of the person's could take it: none is named.
		best.Computer = ""
	}
	return best
}

// RunsWaitFor says, of each requested run given, why no computer of its
// person's has taken it yet at now (ms), by run id. Only a run still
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
	var owners []string
	for _, run := range requested {
		owners = append(owners, run.AskedBy)
	}
	byOwner, err := r.offersOf(owners)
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
		out[run.ID] = waitsFor(byOwner[run.AskedBy], run, looks[run.ID], st, asking[run.ID], r.at)
	}
	return out, nil
}

// offersOf reads the live computers of the people given (a chunk of
// distinct people at a time), by person, each person's in the order they
// were made.
func (r runReads) offersOf(people []string) (map[string][]offer, error) {
	runners, err := store.ListIn[core.Runner](r.ctx, r.db, "owner_id", people, store.Null("removed_at"))
	if err != nil {
		return nil, err
	}
	slices.SortFunc(runners, func(a, b core.Runner) int {
		return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	offers, err := r.readOffers(runners)
	if err != nil {
		return nil, err
	}
	out := map[string][]offer{}
	for _, o := range offers {
		out[o.runner.OwnerID] = append(out[o.runner.OwnerID], o)
	}
	return out, nil
}
