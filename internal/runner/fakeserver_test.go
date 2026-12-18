package runner

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// fakeServer is the server's side of the protocol, as a little state
// machine: runs requested, claimed, running and ended; claims that lapse;
// reports refused once a run is no longer the claim's. It keeps what it
// was told, for the tests to read.
type fakeServer struct {
	mu       sync.Mutex
	changed  chan struct{} // closed and made again on every change
	computer wire.Computer
	queue    []*fakeRun // requested, oldest first
	runs     map[string]*fakeRun
	calls    []string // every call, in order: "claim", "end <run>", …
	regs     []wire.Registration
	away     bool // every call fails as if the server could not be reached
	gone     bool // the computer was removed
	// anyFolder hands out a run whatever runs already work in its folder:
	// the runner's own lock is what keeps them apart then.
	anyFolder bool
	// refuse makes the next call of a kind refused as no longer this
	// computer's ("accept", "end", …).
	refuse map[string]bool
	// refuseHard makes the next call of a kind refused outright with the
	// status given (400, 404, 410…), as the real routes answer it.
	refuseHard map[string]int
	// refuseItem makes every write holding an item it says of refused
	// (400), as the real routes refuse a write for one bad item; refused
	// are the writes refused so.
	refuseItem func(wire.RunItem) bool
	refused    [][]wire.RunItem
	// itemLoses makes refuseItem's refusal a claim lost (409).
	itemLoses bool
	// awayFor makes every call of a kind fail as if the server could not
	// be reached, while set.
	awayFor map[string]bool
	// goneFor are the kinds of call answered as to a computer removed.
	goneFor map[string]bool
	// said, when set, is what the test's runner said and logged: given
	// with a wait that failed.
	said func() string
	// failAs makes every call of a kind answered with that status (503,
	// 502…), a failure that passes, while set.
	failAs map[string]int
	// loseAnswer makes the next report of a kind taken, then its answer
	// lost on the way back ("accept", "items", "end").
	loseAnswer map[string]bool
	// claimID, when set, is the claim id every claim carries.
	claimID string
	// token, when not "", is the run token every claim gets ("-": none);
	// else each gets a new one of Quadit's form.
	token string
	// atOnce makes a claim with nothing to hand out answer at once, as a
	// server that does not wait.
	atOnce bool
	// now is the server's clock: the runner's own, when a test moves it.
	now func() time.Time
	// lease is how long a claim holds without a renewal, as the claim and
	// each renewal say (0: 45 s); acceptWithin, how long after the claim
	// the accept may come (0: 10 minutes). Both are counted by now, as the
	// real server counts them by its own clock.
	lease, acceptWithin time.Duration
	// again are claims handed out once more as they are, the next claims
	// first: a server that hands out the same claim twice.
	again []wire.Claim
	// renewGate, when set, holds each renewal's answer, taken, until it
	// is closed: an answer slow on its way back.
	renewGate chan struct{}
	// endGate, when set, holds each end as it comes, before anything,
	// until it is closed: a delivery that hangs.
	endGate chan struct{}
	// grantLate, when set, runs as a claim is granted, before its time is
	// taken: a claim granted late in its long wait (a test moves the
	// clock there).
	grantLate func()
	// onCall, when set, is told each call as it comes, the fake's lock
	// held: what a test checks at that very moment.
	onCall func(name string)
	// applied are the reports taken, by id: what each was (reportPrint).
	applied map[string]string
	// sweeps are the worktree reports taken, in order; closed the tasks
	// (by id) the server calls closed; branches, each task's worktree
	// branch on this computer as the accepts told it (by key), which a
	// claim then carries; siblings, what every claim names.
	sweeps   []wire.WorktreesReport
	closed   map[string]bool
	branches map[string]string
	bases    map[string]string // the base each task's worktree was made from, as its accept told it
	siblings []wire.Sibling
}

type fakeRun struct {
	claim wire.Claim
	// claimedAt and leaseFrom are the server's: when the claim was given,
	// and when it was last given or renewed.
	claimedAt, leaseFrom time.Time
	state                string // requested, claimed, running, done, failed, stopped
	stop, force          bool
	stopAt, forceAt      time.Time // by the server's clock
	accepted             *wire.Accepted
	accepts              int
	// placed is whether the test said the claim's place itself; else the
	// server places it on every claim, as the folder is then.
	placed bool
	// items are the transcript as stored, by ordinal; writes every write
	// taken, in order; stages every stage told, in order; usage the last.
	items  map[int]wire.RunItem
	writes []wire.ItemsWrite
	stages []string
	usage  *wire.Usage
	end    *wire.Ended
	ends   int
	// writesAfterStop counts the writes taken after a stop was asked.
	writesAfterStop int
}

func newFakeServer() *fakeServer {
	return &fakeServer{changed: make(chan struct{}), runs: map[string]*fakeRun{}, refuse: map[string]bool{}, refuseHard: map[string]int{}, failAs: map[string]int{}, applied: map[string]string{}, closed: map[string]bool{}, branches: map[string]string{}, bases: map[string]string{}, awayFor: map[string]bool{}, goneFor: map[string]bool{}, loseAnswer: map[string]bool{},
		computer: wire.Computer{ID: "computer-1", Name: "Test Mac", Parallel: 2}, now: time.Now}
}

// changeLocked wakes whoever waits for a change.
func (f *fakeServer) changeLocked() {
	close(f.changed)
	f.changed = make(chan struct{})
}

// request queues a run as the server would make it.
func (f *fakeServer) request(c wire.Claim) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c.Run.ID == "" {
		c.Run.ID = id.New()
	}
	r := &fakeRun{claim: c, state: "requested", items: map[int]wire.RunItem{}, placed: c.Place.Mode != ""}
	f.runs[c.Run.ID] = r
	f.queue = append(f.queue, r)
	f.changeLocked()
	return c.Run.ID
}

// claimed puts a run straight in the claimed state, as one a runner took
// before it stopped.
func (f *fakeServer) claimed(c wire.Claim) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	f.runs[c.Run.ID] = &fakeRun{claim: c, state: "claimed", claimedAt: now, leaseFrom: now, items: map[int]wire.RunItem{}, placed: c.Place.Mode != ""}
}

func (f *fakeServer) set(change func(f *fakeServer)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
	f.changeLocked()
}

// lapse lets a run's claim lapse, as the server's clock does when the
// renewals stop: back to requested, the claim no longer good.
//
// As the real clock (engine.ExpireRuns), only a run its program has not
// taken on (not accepted) goes back to requested: an accepted one is never
// handed out again, and a test that lapses one models what cannot happen
// (its next claim's accept would be refused, as the run's second).
func (f *fakeServer) lapse(run string) {
	f.set(func(f *fakeServer) {
		r := f.runs[run]
		if r.accepted != nil {
			panic("lapse of run " + run + ": it was accepted, and the server hands out again only a run not taken on")
		}
		r.state = "requested"
		r.claim.Run.ClaimID = ""
	})
}

// askStop is a person's stop, as the real route makes it: a run not yet
// accepted ends stopped at once (its claim lost); a running one is told by
// its watch and its transcript's writes.
func (f *fakeServer) askStop(run string) {
	f.set(func(f *fakeServer) {
		r := f.runs[run]
		r.stop, r.stopAt = true, f.now()
		if r.state == "requested" || r.state == "claimed" {
			r.state = wire.StateStopped
		}
	})
}

// askForce is a person's force stop of a running run, with or without a
// stop asked before.
func (f *fakeServer) askForce(run string) {
	f.set(func(f *fakeServer) {
		r := f.runs[run]
		if !r.stop {
			r.stop, r.stopAt = true, f.now()
		}
		r.force, r.forceAt = true, f.now()
	})
}

func (f *fakeServer) endByServer(run string) {
	f.set(func(f *fakeServer) { f.runs[run].state = wire.StateFailed })
}

func (f *fakeServer) call(name string) error {
	f.calls = append(f.calls, name)
	if f.onCall != nil {
		f.onCall(name)
	}
	if f.away {
		return errors.New("connection refused")
	}
	if f.gone {
		return answered(401, "computer_gone", "this computer was removed")
	}
	kind, _, _ := strings.Cut(name, " ")
	if f.awayFor[kind] {
		return errors.New("connection refused")
	}
	if f.goneFor[kind] {
		return answered(401, "computer_gone", "this computer was removed")
	}
	if status := f.failAs[kind]; status != 0 {
		return answered(status, "", "the server is unwell")
	}
	if f.refuse[kind] {
		delete(f.refuse, kind)
		return answered(409, "claim_lost", "this run is no longer this claim's; drop it")
	}
	if status := f.refuseHard[kind]; status != 0 {
		delete(f.refuseHard, kind)
		return answered(status, "", "refused outright")
	}
	return nil
}

// answered is what the HTTP server makes of an answer of the real
// routes': the fake fails as the real client would.
func answered(status int, reason, message string) error {
	return wire.Judge(status, fmt.Sprintf("%d %s", status, http.StatusText(status)), reason, message)
}

// runOf is the run a report names, refused when its claim is not the
// run's current one or the run ended.
func (f *fakeServer) runOf(run, claim string) (*fakeRun, error) {
	r, ok := f.runs[run]
	if !ok {
		return nil, answered(404, "", "run not found")
	}
	if r.claim.Run.ClaimID == "" || r.claim.Run.ClaimID != claim {
		return nil, answered(409, "claim_lost", "this run is no longer this claim's; drop it")
	}
	if r.state != "claimed" && r.state != "running" {
		return r, answered(409, "claim_lost", "the run ended")
	}
	// A stop not confirmed within two minutes, a force stop within 30
	// seconds, is the server's to make.
	if r.stop && f.now().Sub(r.stopAt) > 2*time.Minute || r.force && f.now().Sub(r.forceAt) > 30*time.Second {
		return nil, answered(409, "claim_lost", "this run is no longer this claim's; drop it")
	}
	// The claim's time, by the server's clock: past its lease, or past the
	// accept's time while not accepted, it no longer holds.
	if now := f.now(); now.Sub(r.leaseFrom) > f.leaseOf() || r.state == "claimed" && now.Sub(r.claimedAt) > f.acceptOf() {
		return nil, answered(409, "claim_lost", "the claim's time is past")
	}
	return r, nil
}

func (f *fakeServer) Register(_ context.Context, reg wire.Registration) (wire.Computer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("register"); err != nil {
		return wire.Computer{}, err
	}
	f.regs = append(f.regs, reg)
	if reg.Name != "" {
		f.computer.Name = reg.Name
	}
	return f.computer, nil
}

func (f *fakeServer) SetFolder(_ context.Context, project string, spec wire.FolderSpec) (wire.Folder, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := strings.TrimPrefix(project, "p-") // by its id (p-KEY) or its key
	if err := f.call("folder " + key); err != nil {
		return wire.Folder{}, err
	}
	if spec.Mode != wire.ModeInPlace && spec.Mode != wire.ModeWorktree {
		return wire.Folder{}, answered(400, "", "mode: in_place or worktree")
	}
	if spec.Mode == wire.ModeInPlace && (spec.Merge != "" || spec.Push != "") {
		return wire.Folder{}, answered(400, "", "merge and push: worktree mode only")
	}
	folder := wire.Folder{ProjectID: "p-" + key, ProjectKey: key, Label: spec.Label, Mode: spec.Mode, Base: spec.Base, Merge: spec.Merge, Push: spec.Push}
	f.computer.Folders = append(slices.DeleteFunc(f.computer.Folders, func(x wire.Folder) bool { return x.ProjectKey == key }), folder)
	return folder, nil
}

func (f *fakeServer) Remove(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.call("remove")
}

func (f *fakeServer) RemoveFolder(_ context.Context, project string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("unfolder " + project); err != nil {
		return err
	}
	f.computer.Folders = slices.DeleteFunc(f.computer.Folders, func(x wire.Folder) bool { return x.ProjectID == project || x.ProjectKey == project })
	return nil
}

func (f *fakeServer) Claim(ctx context.Context, wait time.Duration) (*wire.Claim, error) {
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		f.mu.Lock()
		if err := f.call("claim"); err != nil {
			f.mu.Unlock()
			return nil, err
		}
		if len(f.again) > 0 {
			c := f.again[0]
			f.again = f.again[1:]
			f.mu.Unlock()
			return &c, nil
		}
		if r := f.nextLocked(); r != nil {
			if f.grantLate != nil {
				f.grantLate()
			}
			r.state = "claimed"
			r.claim.Run.Attempt++
			r.claim.Run.ClaimID = id.New()
			if f.claimID != "" {
				r.claim.Run.ClaimID = f.claimID
			}
			r.claim.Token, _ = auth.NewAPIToken()
			switch f.token {
			case "":
			case "-":
				r.claim.Token = ""
			default:
				r.claim.Token = f.token
			}
			now := f.now()
			r.claimedAt, r.leaseFrom = now, now
			r.claim.Run.ClaimedUntil = now.Add(f.leaseOf()).UnixMilli()
			r.claim.NextOrdinal = 1
			for ordinal := range r.items {
				r.claim.NextOrdinal = max(r.claim.NextOrdinal, ordinal+1)
			}
			r.claim.Run.LeaseMS, r.claim.Run.AcceptMS = f.leaseOf().Milliseconds(), f.acceptOf().Milliseconds()
			// As the real server: the place is the folder's as it is at
			// each claim, a chat on a folder of worktree mode in its main
			// checkout.
			if folder, ok := f.folderLocked(r.claim.Owner().ProjectID); ok && !r.placed {
				r.claim.Place = wire.ClaimPlace{Mode: f.modeLocked(r), Base: folder.Base}
				if r.claim.Place.Mode != wire.ModeWorktree {
					r.claim.Place.Base = ""
				}
			}
			if r.claim.Place.Mode == wire.ModeWorktree {
				r.claim.Place.Branch, r.claim.Place.Siblings = f.branches[r.claim.Owner().Key], f.siblings
				// As the real server: the base of a worktree it knows is the one that worktree was made from.
				if base := f.bases[r.claim.Owner().Key]; base != "" {
					r.claim.Place.Base = base
				}
			}
			f.changeLocked()
			c := r.claim
			f.mu.Unlock()
			return &c, nil
		}
		changed, atOnce := f.changed, f.atOnce
		f.mu.Unlock()
		if atOnce {
			return nil, nil
		}
		select {
		case <-changed:
		case <-deadline.C:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// nextLocked is the next run to hand out: requested, and in a folder no
// open run works in (unless anyFolder).
func (f *fakeServer) nextLocked() *fakeRun {
	if f.computer.Paused {
		return nil
	}
	for _, r := range f.queue {
		if r.state != "requested" {
			continue
		}
		// One run a place: a folder in place, a task's worktree, the main
		// checkout of a folder of worktree mode (its chats).
		// The other runs are compared by the folder and the place their
		// claims gave them, which the folder's mode now need not be.
		mode := f.modeLocked(r)
		busy := false
		for _, other := range f.runs {
			if f.anyFolder || other.state != "claimed" && other.state != "running" || other == r {
				continue
			}
			sameFolder := other.claim.Owner().ProjectKey == r.claim.Owner().ProjectKey || other.claim.FolderLabel != "" && other.claim.FolderLabel == r.claim.FolderLabel
			theirs := other.claim.Place.Mode
			switch {
			// A chat of no project takes no folder's turn: it waits only
			// for a run of its own chat (C18d).
			case r.claim.Anywhere() || other.claim.Anywhere():
				busy = busy || other.claim.Owner().Key == r.claim.Owner().Key
			case !sameFolder:
			case other.claim.Owner().Key == r.claim.Owner().Key,
				mode == wire.ModeInPlace || theirs == wire.ModeInPlace || theirs == "",
				mode == wire.ModeMain && theirs == wire.ModeMain:
				busy = true
			}
		}
		if !busy {
			return r
		}
	}
	return nil
}

func (f *fakeServer) Renew(_ context.Context, run, claim string) (time.Duration, error) {
	f.mu.Lock()
	if err := f.call("renew " + run); err != nil {
		f.mu.Unlock()
		return 0, err
	}
	r, err := f.runOf(run, claim)
	if err != nil {
		f.mu.Unlock()
		return 0, err
	}
	r.leaseFrom = f.now()
	lease, gate := f.leaseOf(), f.renewGate
	f.changeLocked()
	f.mu.Unlock()
	if gate != nil {
		<-gate
	}
	return lease, nil
}

func (f *fakeServer) leaseOf() time.Duration  { return cmp.Or(f.lease, 45*time.Second) }
func (f *fakeServer) acceptOf() time.Duration { return cmp.Or(f.acceptWithin, 10*time.Minute) }

func (f *fakeServer) Watch(ctx context.Context, run, claim string, wait time.Duration) (wire.Watched, error) {
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		f.mu.Lock()
		if err := f.call("watch " + run); err != nil {
			f.mu.Unlock()
			return wire.Watched{}, err
		}
		r, err := f.runOf(run, claim)
		// What is answered is read while the lock is held.
		if r != nil && err != nil {
			w := wire.Watched{State: r.state, Stop: r.stop, Force: r.force, Ended: true}
			if r.stop {
				f.calls = append(f.calls, "stop answered "+run)
			}
			f.mu.Unlock()
			return w, nil
		}
		if err != nil {
			f.mu.Unlock()
			return wire.Watched{}, err
		}
		if r.stop {
			w := wire.Watched{State: r.state, Stop: true, Force: r.force}
			f.calls = append(f.calls, "stop answered "+run)
			f.mu.Unlock()
			return w, nil
		}
		changed := f.changed
		f.mu.Unlock()
		select {
		case <-changed:
		case <-deadline.C:
			return wire.Watched{}, nil
		case <-ctx.Done():
			return wire.Watched{}, ctx.Err()
		}
	}
}

func (f *fakeServer) Accept(_ context.Context, run, claim string, a wire.Accepted) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("accept " + run); err != nil {
		return err
	}
	if done, err := f.appliedLocked(a.ID, "accept", run, claim, a); done {
		return err
	}
	r, err := f.runOf(run, claim)
	if err != nil {
		return err
	}
	// As the real routes: an accept names the program's session, and a run
	// is accepted once (another accept finds it running, no longer
	// claimed).
	if !id.Valid(a.ProgramSession) {
		return answered(400, "", "program_session is the program's own session id: a lower-case UUID")
	}
	if r.accepted != nil {
		return answered(409, "claim_lost", "this run is no longer this claim's: it ended, was stopped, or its claim lapsed; drop it")
	}
	// As the real route: the accepted place is the claim's, a worktree's
	// with its branch.
	switch mode := r.claim.Place.Mode; {
	case mode == wire.ModeWorktree && (a.Place == nil || a.Place.Mode != wire.ModeWorktree || a.Place.Branch == "" || a.Place.Path == ""),
		mode == wire.ModeMain && (a.Place == nil || *a.Place != wire.Place{Mode: wire.ModeMain}),
		mode != wire.ModeWorktree && mode != wire.ModeMain && a.Place != nil:
		return answered(400, "", fmt.Sprintf("place: the claim's is %q, the accept's %+v", mode, a.Place))
	}
	r.accepts++
	if a.Place != nil && a.Place.Branch != "" {
		f.branches[r.claim.Owner().Key], f.bases[r.claim.Owner().Key] = a.Place.Branch, a.Place.Base
	}
	f.applyLocked(a.ID, "accept", run, claim, a)
	r.accepted, r.state = &a, "running"
	f.changeLocked()
	return f.answerLocked("accept")
}

// appliedLocked is what the real routes make of a report whose id was
// taken already: the same report (its computer's, run's, claim's and
// arguments) is answered done, whatever became of the claim since;
// another under that id is refused.
func (f *fakeServer) appliedLocked(reportID, kind, run, claim string, args any) (bool, error) {
	prev, ok := f.applied[reportID]
	switch {
	case !ok:
		return false, nil
	case prev != reportPrint(f.computer.ID, kind, run, claim, args):
		return true, answered(409, "", "report id "+reportID+" was already used for a different report; use a new id")
	}
	return true, nil
}

// applyLocked keeps a report taken, by its id.
func (f *fakeServer) applyLocked(reportID, kind, run, claim string, args any) {
	f.applied[reportID] = reportPrint(f.computer.ID, kind, run, claim, args)
}

func reportPrint(computer, kind, run, claim string, args any) string {
	raw, _ := json.Marshal(args)
	return computer + " " + kind + " " + run + " " + claim + " " + string(raw)
}

// answerLocked is a report's answer once it was taken: lost on the way
// back when the test asked so.
func (f *fakeServer) answerLocked(kind string) error {
	if f.loseAnswer[kind] {
		delete(f.loseAnswer, kind)
		return errors.New("connection reset: the answer was lost")
	}
	return nil
}

// Items writes a run's transcript as the real route does: an upsert of
// items by ordinal, kept while the claim holds (a stop asked or not), its
// answer saying whether a stop was asked.
func (f *fakeServer) Items(_ context.Context, run, claim string, w wire.ItemsWrite) (wire.ItemsTaken, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("items " + run); err != nil {
		return wire.ItemsTaken{}, err
	}
	r, err := f.runOf(run, claim)
	if err != nil {
		return wire.ItemsTaken{}, err
	}
	if len(w.Items) > wire.MaxItemsWrite || w.Items == nil {
		return wire.ItemsTaken{}, answered(400, "", "items: 0 to 100, never null")
	}
	subagents := map[int]bool{}
	for ordinal, it := range r.items {
		subagents[ordinal] = it.Kind == wire.ItemSubagent
	}
	for _, it := range w.Items {
		if old, ok := r.items[it.Ordinal]; ok && old.Kind != it.Kind {
			return wire.ItemsTaken{}, answered(400, "", "an item's kind may not change")
		}
		subagents[it.Ordinal] = it.Kind == wire.ItemSubagent
	}
	for _, it := range w.Items {
		if f.refuseItem != nil && f.refuseItem(it) {
			f.refused = append(f.refused, w.Items)
			if f.itemLoses {
				return wire.ItemsTaken{}, answered(409, "claim_lost", "this run is no longer this claim's; drop it")
			}
			return wire.ItemsTaken{}, answered(400, "", fmt.Sprintf("item %d is refused", it.Ordinal))
		}
	}
	for _, it := range w.Items {
		switch {
		case it.Ordinal < 1 || it.Ordinal > 10_000_000 || !slices.Contains([]string{wire.ItemText, wire.ItemTool, wire.ItemSubagent, wire.ItemThinking, wire.ItemNotice, wire.ItemPlan}, it.Kind) ||
			!slices.Contains([]string{wire.ItemRunning, wire.ItemOK, wire.ItemFailed}, it.State):
			return wire.ItemsTaken{}, answered(400, "", fmt.Sprintf("item %d is not of the form", it.Ordinal))
		case it.Parent != 0 && (!subagents[it.Parent] || it.Parent >= it.Ordinal):
			return wire.ItemsTaken{}, answered(400, "", fmt.Sprintf("item %d's parent is no subagent made before it", it.Ordinal))
		case len(it.Body) > 64<<10 || len([]rune(it.Title)) > wire.MaxTitle:
			return wire.ItemsTaken{}, answered(413, "", fmt.Sprintf("item %d is too large", it.Ordinal))
		}
	}
	if w.Stage != "" && !slices.Contains([]string{wire.StagePreparing, wire.StageResuming, wire.StageStarting, wire.StageWorking}, w.Stage) {
		return wire.ItemsTaken{}, answered(400, "", "no such stage")
	}
	for _, it := range w.Items {
		r.items[it.Ordinal] = it
	}
	if w.Stage != "" {
		r.stages = append(r.stages, w.Stage)
	}
	if w.Usage != nil {
		r.usage = w.Usage
	}
	r.writes = append(r.writes, w)
	if r.stop {
		r.writesAfterStop++
	}
	f.changeLocked()
	return wire.ItemsTaken{Stop: r.stop, Force: r.force}, f.answerLocked("items")
}

// transcript is a run's items as stored, in ordinal order.
func (f *fakeServer) transcript(run string) []wire.RunItem {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []wire.RunItem
	for _, ordinal := range slices.Sorted(maps.Keys(f.runs[run].items)) {
		out = append(out, f.runs[run].items[ordinal])
	}
	return out
}

func (f *fakeServer) End(ctx context.Context, run, claim string, e wire.Ended) error {
	f.mu.Lock()
	if gate := f.endGate; gate != nil {
		f.calls = append(f.calls, "end held "+run)
		f.changeLocked()
		f.mu.Unlock()
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
		f.mu.Lock()
	}
	defer f.mu.Unlock()
	if err := f.call("end " + run); err != nil {
		return err
	}
	if done, err := f.appliedLocked(e.ID, "end", run, claim, e); done {
		return err
	}
	r, err := f.runOf(run, claim)
	if err != nil {
		return err
	}
	switch {
	case len(e.Files) > place.MaxFiles || e.FilesMore < 0:
		return answered(400, "", "files: at most 200, the rest counted in files_more")
	case r.stop && e.State == wire.StateDone:
		return answered(409, "stop_requested", "this run was asked to stop: stop the program and end the run stopped")
	case e.State == wire.StateDone && r.accepted == nil:
		return answered(400, "", "a run is done only once its program took the prompt (accept)")
	case e.State == wire.StateStopped && !r.stop:
		return answered(400, "", "a run is stopped only when a person asked it to stop; one that ended otherwise failed, with its reason")
	case e.State == wire.StateFailed && !slices.Contains([]string{wire.ReasonStartFailed, wire.ReasonProgramError, wire.ReasonIdle, "time_limit", wire.ReasonInterrupted, wire.ReasonUsageLimit, wire.ReasonNotSignedIn}, e.Reason),
		e.State != wire.StateDone && e.State != wire.StateStopped && e.State != wire.StateFailed:
		return answered(400, "", fmt.Sprintf("unknown reason a run failed %q", e.Reason))
	}
	f.applyLocked(e.ID, "end", run, claim, e)
	r.end, r.state = &e, e.State
	r.ends++
	f.changeLocked()
	return f.answerLocked("end")
}

// modeLocked is the place a run works in: the one its claim says, else the
// one the folder's mode and its task's kind make.
func (f *fakeServer) modeLocked(r *fakeRun) string {
	if r.placed {
		return r.claim.Place.Mode
	}
	folder, _ := f.folderLocked(r.claim.Owner().ProjectID)
	return placeFor(cmp.Or(folder.Mode, wire.ModeInPlace), r.claim.IsChat())
}

// folderLocked is the computer's folder for a project, by its id or key.
func (f *fakeServer) folderLocked(project string) (wire.Folder, bool) {
	for _, folder := range f.computer.Folders {
		if folder.ProjectID == project || folder.ProjectKey == project {
			return folder, true
		}
	}
	return wire.Folder{}, false
}

// Worktrees takes a sweep's report as the real route does: at most 500
// held, one entry a task (a task named twice is refused), and answers
// which of the tasks held are closed.
func (f *fakeServer) Worktrees(_ context.Context, w wire.WorktreesReport) (wire.WorktreesAnswer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.call("worktrees"); err != nil {
		return wire.WorktreesAnswer{}, err
	}
	if len(w.Held) > wire.MaxHeldReport {
		return wire.WorktreesAnswer{}, answered(400, "", "held: at most 500")
	}
	f.sweeps = append(f.sweeps, w)
	answer := wire.WorktreesAnswer{Closed: []string{}}
	seen := map[string]bool{}
	for _, h := range w.Held {
		switch {
		case seen[h.Task]:
			answer.Refused = append(answer.Refused, wire.RefusedHeld{Task: h.Task, Why: "named twice"})
		case f.closed[h.Task]:
			answer.Closed = append(answer.Closed, h.Task)
		}
		seen[h.Task] = true
	}
	f.changeLocked()
	return answer, nil
}

// run is a run as the server holds it now.
func (f *fakeServer) run(id string) fakeRun {
	f.mu.Lock()
	defer f.mu.Unlock()
	return *f.runs[id]
}

// waitFor waits until ok holds of the server, for ten seconds at most.
func (f *fakeServer) waitFor(t *testing.T, what string, ok func(f *fakeServer) bool) {
	t.Helper()
	f.waitWithin(t, 10*time.Second, what, ok)
}

// waitWithin is waitFor, d at most: for what a restart and git take
// before it, on a computer busy with the other tests.
func (f *fakeServer) waitWithin(t *testing.T, d time.Duration, what string, ok func(f *fakeServer) bool) {
	t.Helper()
	deadline := time.NewTimer(d)
	defer deadline.Stop()
	for {
		f.mu.Lock()
		done := ok(f)
		changed := f.changed
		f.mu.Unlock()
		if done {
			return
		}
		select {
		case <-changed:
		case <-time.After(20 * time.Millisecond): // a change of the runner's own files, not the server's
		case <-deadline.C:
			said := ""
			if f.said != nil {
				said = f.said()
			}
			t.Fatalf("no %s%s", what, said)
		}
	}
}

// waitStopped waits for a run to be stopped on the server: by its end
// report, or at once, when the stop came before its accept.
func (f *fakeServer) waitStopped(t *testing.T, run string) {
	t.Helper()
	f.waitFor(t, "run "+run+" stopped", func(f *fakeServer) bool { return f.runs[run].state == wire.StateStopped })
}

// waitEnd waits for a run's end report and gives it.
func (f *fakeServer) waitEnd(t *testing.T, run string) wire.Ended {
	t.Helper()
	f.waitFor(t, "end of run "+run, func(f *fakeServer) bool { return f.runs[run].end != nil })
	return *f.run(run).end
}

func (f *fakeServer) callsSoFar() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}
