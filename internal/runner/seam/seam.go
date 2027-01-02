// Package seam is the in-process interface between the runner and the
// engine (the runner note's §3, printed from runners-v3.2-seam.md): the
// runner calls Engine; the engine and the server's code call Host. Every
// Engine method is its own transaction, takes the fence, and is never
// called inside another or from a store callback. No transaction waits on
// a host lock, runs git or reads a file: the runner reads its facts first,
// and the method compares them by value.
//
// The package holds the types and the two interfaces only: the engine
// implements Engine (internal/engine), the runner implements Host.
//
// Changes since the agreed list (runners-v3.2-seam.md), each the
// coordinator's ruling:
//
//	runner: changed Grant (Attempt) because the prompt says a run handed out again (ruling b)
//	runner: changed GrantSession (Plan, Mark), ItemsWrite (Plan) and Ended (Plan, Mark) because a session's list and mark live on its row, written only while the run's session_gen is the row's (ruling a)
//	runner: changed GrantSource (Merge, Push) because a chat's prompt says its project's merge and push policy (ruling c)
//	runner: added Engine.Unprepared because a lock found busy before Launched is no failure: the run goes back to requested with that wait reason, through the give-up path at Reaped (ruling d)
//	runner: kept Ended's head, ahead, behind, dirty, pushed and merged (each has a reader in endTree, outcomes and the pages), now read from the tree's inventory and its base branch (place.TreeAtEnd) because ReadTree is gone; its files keep their project (ruling e)
//	runner: changed QueuedOp, DueTree, TreeToSee and RunningOp to carry their source's place (OpSource) and the tree's branch, and QueuedOp a merge's or a confirming removal's own facts, because the dispatcher takes its locks before Start and acts with nothing else to read them from
//	runner: changed SourceRef to carry the recorded place (path, mode, base) because a check of a due source has no other way to learn where it is
//	runner: added Work.Messages, Engine.Give and Engine.Taken because an agent hears its person while it works
//	runner: added the request arguments and answer bodies (requests.go) because Request.Args and Answer.Body are JSON and both sides must read them alike
package seam

import (
	"context"
	"errors"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// Engine is what the runner calls (rows 1–26).
type Engine interface {
	// Grant is the fair scan and the grant. Not replayed. Capacity: this
	// binding's unreaped claims, the incoming one included, ≤ parallel.
	Grant(fence Fence, claimID string) (*Grant, Wait, error)
	// Abandon settles a Grant of unknown result, if that claim exists.
	// Nothing was launched. An open claim (launched_at IS NULL, not
	// ended) goes back to requested and ends reaped in the same write; a
	// claim whose run has already ended keeps its end and gets reaped_at.
	Abandon(fence Fence, claimID string) error
	// Preparing is said before the preparation's first act.
	Preparing(ref ClaimRef) error
	// WorktreeStep is the owning claim's writer: disk none → making
	// (before worktree add -b), making → made, and the setup state.
	WorktreeStep(ref ClaimRef, tree string, from, to Disk, facts TreeFacts) error
	// BranchTaken is a git name collision, proven before creation, by the
	// owning claim, from none or making: the tree goes (back) to none,
	// keeps its id and gets a new branch name. Names are unique per
	// source incarnation; across incarnations git's refusal to overwrite
	// is the guard.
	BranchTaken(ref ClaimRef, tree, name string) (string, error)
	// History is a read as of the grant's sequence: a page of at most
	// maxBytes (the runner's remaining prompt budget, capped at
	// MaxHistoryPage). The cursor advances only once the page is in the
	// prompt.
	History(ref ClaimRef, cursor string, maxBytes int) (HistoryPage, error)
	// Unprepared says a claim could not take its locks before Launched
	// (reason: source_busy or tree_busy): no failure. The claim is marked
	// to give up with that wait reason, and at its Reaped (launched_at IS
	// NULL) its run goes back to requested, offered again after the
	// engine's backoff. Never after Launched: the locks are held from
	// before it.
	Unprepared(ref ClaimRef, reason string) error
	// Launched is said before the gate opens, against the current claim,
	// standing and stop. The gate opens only on success.
	Launched(ref ClaimRef) error
	// Accept answers with session_gen. Superseded: the run (launched)
	// ends failed interrupted with the claim kept until Reaped, then
	// ErrSuperseded. It never goes back to requested.
	Accept(ref ClaimRef, a Accepted) (Accepted, error)
	// Items writes a batch of the transcript (agent_hold FOR SHARE
	// before the transcript's lock).
	Items(ref ClaimRef, w ItemsWrite) error
	// Give hands the run, while it works, what its person wrote since its
	// grant and nothing carries yet, oldest first, as many as fit: none
	// when nothing waits. They are marked given in the same write, before
	// the program is told them, and not handed to this run again: one
	// given and never Taken waits for the next run, whose prompt says that
	// it may have been read.
	Give(ref ClaimRef) ([]Item, error)
	// Taken says the program took items given while it worked: they are
	// the run's. A replay is harmless.
	Taken(ref ClaimRef, items []string) error
	// Quiet says since when (unix ms) nothing came of the run's agent,
	// which was asked to look at what it waits for and did not answer; 0,
	// that it was heard from again. A replay is harmless.
	Quiet(ref ClaimRef, since int64) error
	// End is idempotent by report id.
	End(ref ClaimRef, e Ended) error
	// Reaped is said only when the claim's groups are verified empty and
	// their .hold files free, and after the pass's Settle has committed.
	// It sets reaped_at; a give_up run never launched goes back to
	// requested, a launched one has already ended. A replay is harmless.
	Reaped(fence Fence, claimID string) error
	// Pending is a read: open host_requests of this binding; unreaped
	// claims that must end; queued operations; clean-ups due; sources due
	// for a check.
	Pending(fence Fence) (Work, error)
	// Settle is the recovery pass's engine step, after the reap: the
	// restart rules for runs of earlier fences of this binding (not
	// launched: give_up; launched: failed interrupted; claims kept for
	// Reaped); in a new binding's first pass, after its 30 s quiet, the
	// old binding's unreaped claims ended; requests taken under an
	// earlier fence answered refused interrupted.
	Settle(fence Fence) error
	// Take takes a request: compare-and-set of taken_fence.
	Take(fence Fence, request string) error
	// Answer answers a request, by compare-and-set. A source_* answer is
	// the completing write; quarantine_clear closes the quarantine on
	// both proofs; tree_inspect follows its Observed; op_close closes the operation
	// and, when the read tip contains the head, ends the tree merged.
	Answer(fence Fence, request string, a Answer) error
	// SourceBegin is an observation number for a check of an existing
	// source. It takes no request: Take alone does.
	SourceBegin(fence Fence, source string) (SourceRef, error)
	// SourceChecked is the check's result.
	SourceChecked(ref SourceRef, f SourceFacts) error
	// ProbeBegin is an observation number for a program probe.
	ProbeBegin(fence Fence) (ProbeRef, error)
	// Programs is the probe's result.
	Programs(ref ProbeRef, found []Found) error
	// Models is what a program listed when it was asked for its models,
	// and whether it was signed in then: signed out, a program lists fewer,
	// so that list is kept only where there is none.
	Models(fence Fence, program string, models []core.Model, signedIn bool) error
	// PlanRead is what a program said of its plan's limits when it was
	// asked in setup, nil when it did not say: then the last ones stay.
	// Passed over once another setup is in force: its sign-in may be
	// another.
	PlanRead(fence Fence, program, setup string, limits []core.PlanLimit) error
	// Observed is the fixed function of a tree's facts: made, none/gone
	// (with lost), or unknown. Refused on a foreign row, and on a row
	// owned by any claim or operation but owner.
	Observed(fence Fence, tree string, version int64, facts WorktreeFacts, owner string) (Disk, error)
	// Arrived says that the work of tree, merged, is in branch (Arrival).
	Arrived(fence Fence, tree, branch string) error
	// Start starts a queued operation, or a clean-up made here with the
	// runner's fresh id. The guards are checked here.
	Start(fence Fence, op OpStart) error
	// Step is a step record of the operation's one attempt, cumulative.
	// Guards and authority are re-checked before every :before.
	Step(fence Fence, op string, from, to StepName, facts StepFacts) error
	// Finish is the one finalizer; the tree's disk and end are written
	// with it. The last durable step decides; at exactly two boundaries
	// (after merging:before, after pushing:before) it takes the evidence
	// in o.Recovered instead of the later step, stored under recovered.
	Finish(fence Fence, op string, o Outcome) error
	// Quarantine writes a group that could not be reaped.
	Quarantine(fence Fence, q QuarantineRow) error
	// Unquarantined: a group found gone by itself, with both proofs (the
	// group empty and its .hold free), no one asking (why = gone). A
	// person's clear answers through Answer. The record and .hold are
	// removed after the commit.
	Unquarantined(fence Fence, record string) error
	// Recovery is a paged read for the recovery pass only: this binding's
	// running operations with their step records and inventory; trees
	// making with no live claim, and unknown with no unresolved
	// operation.
	Recovery(fence Fence, cursor string) (RecoveryPage, error)
}

// Host is what the engine and the server's code call; neither acts on the
// host through it.
type Host interface {
	// Wake says something changed. Non-blocking: the runner reads Pending
	// and tries a grant.
	Wake()
	// Await is a held call's wait on the dispatcher's result in memory. A
	// duplicate call joins the same wait. It acts on nothing.
	Await(ctx context.Context, op string) (Outcome, error)
}

// Fence is the hold's fence the runner was given when it took the hold.
type Fence int64

// ClaimRef names a claim: (run, claim_id, fence, session_gen).
type ClaimRef struct {
	Run        string `json:"run"`
	ClaimID    string `json:"claim_id"`
	Fence      Fence  `json:"fence"`
	SessionGen int    `json:"session_gen"`
}

// The errors every method may answer.
var (
	// ErrFence is a fence that is no longer the hold's: this process is
	// no longer the holder, and the runner fail-stops.
	ErrFence = errors.New("the fence is not the hold's")
	// ErrSuperseded is an Accept on a claim superseded meanwhile.
	ErrSuperseded = errors.New("the claim was superseded")
)

// Refused is a write the engine refused by a rule, with its reason (a
// guard, a foreign row, a row owned by another).
type Refused struct {
	Reason string
	Words  string
}

func (r *Refused) Error() string {
	if r.Words == "" {
		return "refused: " + r.Reason
	}
	return "refused (" + r.Reason + "): " + r.Words
}

// AsRefused is err's refusal, when it is one.
func AsRefused(err error) (*Refused, bool) {
	var r *Refused
	ok := errors.As(err, &r)
	return r, ok
}

// MaxHistoryPage caps a History page.
const MaxHistoryPage = 1 << 20

// Wait is why no grant was made, and how long until one may be.
type Wait struct {
	Reasons []string      `json:"reasons"`
	After   time.Duration `json:"after"`
}

// Grant is a run granted to this host, with everything it needs to start.
type Grant struct {
	Ref          ClaimRef        `json:"ref"`
	Token        string          `json:"-"`         // the run token: masked, never written
	Workspace    string          `json:"workspace"` // the workspace's id (QUADIT_WORKSPACE)
	Agent        GrantAgent      `json:"agent"`
	Task         wire.ClaimOwner `json:"task,omitzero"`
	Chat         wire.ClaimOwner `json:"chat,omitzero"`
	AskedBy      string          `json:"asked_by"`
	Session      GrantSession    `json:"session"`
	Attempt      int             `json:"attempt"` // the run's attempt: 1 the first time it is handed out
	Interrupted  bool            `json:"interrupted"`
	ContinuesRun string          `json:"continues_run,omitempty"`
	NextOrdinal  int             `json:"next_ordinal"`
	Items        []wire.Item     `json:"items"`
	ItemsLeft    int             `json:"items_left"`
	Container    *GrantContainer `json:"container,omitempty"`
	Work         []wire.WorkItem `json:"work"`
	WorkMore     int             `json:"work_more"`
	// History is what a session that starts is told of a chat, and Since what
	// one that goes on is (Session.Resume): what was said since it was last
	// given anything.
	History  GrantHistory   `json:"history,omitzero"`
	Since    GrantHistory   `json:"since,omitzero"`
	Sources  []GrantSource  `json:"sources"`
	Tree     *GrantTree     `json:"tree,omitempty"` // a task's worktree
	Siblings []wire.Sibling `json:"siblings,omitempty"`
	// Review is set for a run that reviews the task's change.
	Review *GrantReview `json:"review,omitempty"`
	// Improve is set for a run on an improvement that goes on, and for a
	// review of what one made.
	Improve *GrantImprove    `json:"improve,omitempty"`
	Limits  map[string]int64 `json:"limits,omitempty"`
}

// GrantReview is the review a run carries out: the commit it is of, who
// made it, and which review of the change it is, from 1.
type GrantReview struct {
	Head    string `json:"head"`
	Builder string `json:"builder"`
	Round   int    `json:"round"`
	// Since is the commit an earlier review of the change was of, "" for
	// none, and Found what it said must be fixed, "" when it passed.
	Since string `json:"since,omitempty"`
	Found string `json:"found,omitempty"`
}

// GrantImprove is the improvement a run works on, or whose change it
// reviews, with every try of it so far, in order.
type GrantImprove struct {
	Of    core.Improvement `json:"of"`
	Tries []core.Try       `json:"tries"`
	// Aside says the run's agent is not the one that improves it: somebody
	// asked it something on the task, and it makes no try.
	Aside bool `json:"aside,omitempty"`
}

// TryNow is the try the run is to make, nil when it makes none.
func (g *GrantImprove) TryNow() *core.Try {
	if now := core.TryUnderWay(g.Tries); now != nil && now.State == core.TryChanging && !g.Aside && g.Of.State == core.ImproveRunning {
		return now
	}
	return nil
}

// GrantHistory is a part of a chat's messages, up to the grant: the cursor
// of its first History page, "" for none, and whether older messages, that
// it would tell of too, are left out.
type GrantHistory struct {
	Cursor string `json:"cursor,omitempty"`
	Older  bool   `json:"older,omitempty"`
}

// GrantAgent is the agent the run is of.
type GrantAgent struct {
	Handle       string `json:"handle"`
	Name         string `json:"name"`
	Program      string `json:"program"`
	Model        string `json:"model"`
	Effort       string `json:"effort"`
	Instructions string `json:"instructions"`
	Home         string `json:"home"`                 // explicit home override, if any
	Setup        string `json:"setup"`                // whose settings its program works with (core.Setups)
	AccountID    string `json:"account_id,omitempty"` // non-empty for an api_key account (<data>/agents/homes/<id>)
	APIKey       string `json:"-"`                    // api_key account secret: masked, never written or serialized
}

// GrantSession is the agent's session the run goes on in.
type GrantSession struct {
	NativeSession string `json:"native_session"`
	Generation    int    `json:"generation"`
	Resume        bool   `json:"resume"`
	// Lost: the agent had a session here it does not go on in, and not since
	// a person reset the context, who wants it to know nothing of before.
	Lost bool `json:"lost"`
	// Turned: the agent last worked here with another program, so what it
	// did then is in no session of this one's.
	Turned bool `json:"turned,omitempty"`
	// Plan and Mark are the session's row: its to-do list and its file as
	// its last run left them.
	Plan *wire.SessionPlan `json:"plan,omitempty"`
	Mark *wire.SessionMark `json:"mark,omitempty"`
}

// GrantSource is a source the run may work in, with its pinned
// identities.
type GrantSource struct {
	ID       string `json:"id"`
	Project  string `json:"project"`
	Path     string `json:"path"`
	FolderID string `json:"folder_id"`
	CommonID string `json:"common_id,omitempty"`
	Common   string `json:"common,omitempty"`
	Base     string `json:"base,omitempty"`
	Mode     string `json:"mode"` // worktree or in_place
	Main     bool   `json:"main"` // the run's own source; else attached
	// Merge and Push are its project's policy (C8b): auto or ask;
	// after_merge or never.
	Merge       string `json:"merge,omitempty"`
	Push        string `json:"push,omitempty"`
	Goals       bool   `json:"goals,omitempty"`     // its project agrees on goals first (ProjectSettings.Goals)
	Subfolder   string `json:"subfolder,omitempty"` // relative subfolder for a git source, if any
	AuthToken   string `json:"-"`                   // decrypted secret for git source fetch: masked, never serialized
	AuthMissing bool   `json:"-"`                   // true when a configured git secret could not be loaded
}

// GrantContainer carries container-mode launch settings when agent_settings.isolation == "container".
type GrantContainer struct {
	Image string `json:"image"`
}

// GrantTree is a task's worktree as the grant gives it.
type GrantTree struct {
	ID        string `json:"id"`
	Source    string `json:"source"`
	Branch    string `json:"branch"`
	Base      string `json:"base"`
	BaseOID   string `json:"base_oid,omitempty"`
	Disk      Disk   `json:"disk"`
	Version   int64  `json:"version"`
	Setup     string `json:"setup,omitempty"`     // the setup column: "", running, done or failed
	Isolation string `json:"isolation,omitempty"` // host or container (--shared clone)
	Slot      int    `json:"slot"`                // the tree's slot among its source's live trees (QUADIT_SLOT)
}

// The setup column's values (§5.3): a setup running or failed runs again
// before the next program.
const (
	SetupRunning = "running"
	SetupDone    = "done"
	SetupFailed  = "failed"
)

// HistoryPage is a page of a chat's history.
type HistoryPage struct {
	Items []wire.Item `json:"items"`
	Next  string      `json:"next"` // the cursor after this page; "" at the end
}

// Accepted is a run's accept, as wire has it.
type Accepted = wire.Accepted

// Item is one item of an agent's inbox, as wire has it.
type Item = wire.Item

// ItemsWrite is a batch of a run's transcript, as wire has it.
type ItemsWrite = wire.ItemsWrite

// Ended is how a run ended, as wire has it.
type Ended = wire.Ended

// Found is a program a probe found, as wire has it.
type Found = wire.ProgramFound

// WorktreeFacts are a tree's facts, as place reads them.
type WorktreeFacts = place.WorktreeFacts

// Disk is a worktree's disk column.
type Disk string

// The values of disk.
const (
	DiskNone    Disk = "none"
	DiskMaking  Disk = "making"
	DiskMade    Disk = "made"
	DiskGone    Disk = "gone"
	DiskUnknown Disk = "unknown"
)

// TreeFacts are what the owning claim writes with a WorktreeStep.
type TreeFacts struct {
	Branch  string `json:"branch,omitempty"`
	BaseOID string `json:"base_oid,omitempty"`
	Setup   string `json:"setup,omitempty"`
}

// Work is what Pending lists.
type Work struct {
	Requests   []Request   `json:"requests"`
	Plans      []string    `json:"plans,omitempty"` // the programs to ask how much of their plan is used
	Ending     []Ending    `json:"ending"`
	Messages   []string    `json:"messages,omitempty"` // the claims whose agent works and has messages waiting (Give)
	Operations []QueuedOp  `json:"operations"`
	Cleanups   []DueTree   `json:"cleanups"`
	Sources    []string    `json:"sources"` // due for a check
	Trees      []TreeToSee `json:"trees,omitempty"`
	Arrivals   []Arrival   `json:"arrivals,omitempty"`
}

// Request is an open host_requests row of this binding.
type Request struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Args        []byte `json:"args"` // JSON, validated per kind
	AskedBy     string `json:"asked_by"`
	TakenFence  Fence  `json:"taken_fence"`
	AuthToken   string `json:"-"` // decrypted secret for cloning a git source: masked, never serialized
	AuthMissing bool   `json:"-"` // true when a configured git secret could not be loaded
}

// The kinds of request.
const (
	RequestSourceSet       = "source_set"
	RequestSourceClear     = "source_clear"
	RequestSourceRepin     = "source_repin"
	RequestProbe           = "probe"
	RequestQuarantineClear = "quarantine_clear"
	RequestLeftovers       = "leftovers"
	RequestTreeInspect     = "tree_inspect"
	RequestOpClose         = "op_close"
	RequestSignIn          = "sign_in"
)

// Ending is an unreaped claim of this binding that must end.
type Ending struct {
	Run     string `json:"run"`
	ClaimID string `json:"claim_id"`
	Why     string `json:"why"`   // ended, stop or give_up
	Force   bool   `json:"force"` // stopped at once
}

// QueuedOp is a queued operation the dispatcher does not own yet, with
// everything it acts on: its locks are taken before Start.
type QueuedOp struct {
	ID      string   `json:"id"`
	Kind    OpKind   `json:"kind"`
	Tree    string   `json:"tree"`
	Slot    int      `json:"slot"`    // the tree's (GrantTree.Slot)
	Version int64    `json:"version"` // the tree row's
	Source  OpSource `json:"source"`
	Branch  string   `json:"branch"`             // the tree's branch
	BaseOID string   `json:"base_oid,omitempty"` // the commit the tree was cut from
	// Made says the tree was once made: a branch alone of an allocation
	// never made is always at risk (H21).
	Made      bool   `json:"made"`
	Isolation string `json:"isolation,omitempty"` // host or container (--shared clone)
	// Merge is a merge's own facts; Confirms the inventory a confirming
	// removal names.
	Merge    *MergeAsked      `json:"merge,omitempty"`
	Confirms *InventoryRecord `json:"confirms,omitempty"`
	// Measure is a measurement's.
	Measure *MeasureAsked `json:"measure,omitempty"`
}

// OpSource is the source an operation, a clean-up or an observation acts
// in, as its row records it, with its pinned identities.
type OpSource struct {
	ID          string `json:"id"`
	Path        string `json:"path"` // the toplevel: the base checkout
	FolderID    string `json:"folder_id"`
	Common      string `json:"common,omitempty"`
	CommonID    string `json:"common_id,omitempty"`
	Base        string `json:"base,omitempty"` // the base branch
	Push        string `json:"push,omitempty"` // its project's push policy: after_merge or never
	AuthToken   string `json:"-"`              // decrypted secret for git fetch/push: masked, never serialized
	AuthMissing bool   `json:"-"`              // true when a configured git secret could not be loaded
}

// MergeAsked is what a merge merges, and who asked it.
type MergeAsked struct {
	Key  string `json:"key"`  // the task's key, for the merge's message
	Head string `json:"head"` // the head it merges
	Ask  bool   `json:"ask"`  // --ask: the checks and the preview only
	// Chat is the claim of the chat whose held call asked it, while that
	// chat holds turn(main): the merge then takes its own references on
	// turn(main) and presence(main) beside the chat's. "" otherwise.
	Chat    string         `json:"chat,omitempty"`
	Earlier []EarlierMerge `json:"earlier,omitempty"` // the done merges of the same checkout and base
}

// MeasureAsked is what a measurement measures, and what becomes of it. Each
// version is measured in a folder apart, at its very commit, prepared as a
// worktree is; the tree itself is saved first and put in order at the end.
type MeasureAsked struct {
	Key string `json:"key"` // the task's key, as its worktree's setup is told it
	// Keep is the name its commit is kept under, whatever becomes of it
	// (refs/quadit/tries/<Keep>).
	Keep string `json:"keep"`
	// Head is the version measured, "" for what the tree holds now. What it
	// holds is committed first either way, with Message, and kept under Keep.
	Head    string `json:"head,omitempty"`
	Message string `json:"message"`
	// Beside is the version it is measured in turns with, "" for none.
	Beside string `json:"beside,omitempty"`
	// Start is the version it was approved on, "" before: the files added
	// up to it belong to how it is measured, and are the same for every one.
	Start string `json:"start,omitempty"`
	// Try says what it is judged by: the tree is then left on Head when it is
	// better, on Beside when it is not. Without it, each version is measured
	// Times times, and the tree is left on Head.
	Try   *TryAsked `json:"try,omitempty"`
	Times int       `json:"times,omitempty"`
	// Script measures: it works in the version's folder, writes its number to
	// the file QUADIT_MEASURED names, and fails when something that must stay
	// true is not. It runs at most WithinMS.
	Script   string `json:"script"`
	WithinMS int64  `json:"within_ms"`
	// Found is what an attempt cut short had measured of Head already: only
	// the tree is still to be put in order.
	Found *Measurement `json:"found,omitempty"`
	// Container is what the script runs in, nil for the computer itself.
	Container *GrantContainer `json:"container,omitempty"`
}

// TryAsked is what a try is judged by.
type TryAsked struct {
	Better core.Better `json:"better"`
	Best   float64     `json:"best"`  // what the best version is said to measure
	Start  []float64   `json:"start"` // what the start measured
}

// Measurement is what was measured of one version, and of the one beside it.
type Measurement struct {
	Values []float64 `json:"values,omitempty"`
	Beside []float64 `json:"beside,omitempty"`
	// Broken is why it gave no number, in the script's last words; "" when it
	// gave one. Same says it is the version beside it, unchanged: not measured.
	Broken string `json:"broken,omitempty"`
	Same   bool   `json:"same,omitempty"`
	// SlowestMS is how long the slowest measurement took.
	SlowestMS int64 `json:"slowest_ms,omitempty"`
}

// EarlierMerge is a done merge of the same checkout and base, as C9
// records it: what a push may publish of it.
type EarlierMerge struct {
	BaseCommit  string `json:"base_commit"`  // where the task's branch began
	Before      string `json:"before"`       // the base tip before it
	Head        string `json:"head"`         // the task's head it merged
	Result      string `json:"result"`       // the base tip it made
	MergeCommit bool   `json:"merge_commit"` // Result is its own merge commit
}

// DueTree is a tree whose clean-up is due (end merged, something on disk,
// no owner).
type DueTree struct {
	Tree      string   `json:"tree"`
	Version   int64    `json:"version"`
	Source    OpSource `json:"source"`
	Branch    string   `json:"branch"`
	Isolation string   `json:"isolation,omitempty"`
}

// Arrival is work merged into one branch that a task waits to see in
// another: the holder looks whether Branch holds Head, and says so once it
// does (Arrived). The source's base is its project's branch, which a Branch
// that is not there yet is made from.
type Arrival struct {
	Tree   string   `json:"tree"`
	Source OpSource `json:"source"`
	Head   string   `json:"head"`
	Branch string   `json:"branch"`
}

// TreeToSee is a tree the holder observes.
type TreeToSee struct {
	Tree      string   `json:"tree"`
	Version   int64    `json:"version"`
	Disk      Disk     `json:"disk"`
	Source    OpSource `json:"source"`
	Branch    string   `json:"branch"`
	Isolation string   `json:"isolation,omitempty"`
}

// RecoveryPage is a page of Recovery.
type RecoveryPage struct {
	Operations []RunningOp `json:"operations"`
	Trees      []TreeToSee `json:"trees"`
	Next       string      `json:"next,omitempty"` // "": the last page
}

// RunningOp is an operation of this binding left running, as the pass
// classifies it.
type RunningOp struct {
	ID     string       `json:"id"`
	Kind   OpKind       `json:"kind"`
	Tree   string       `json:"tree"`
	Source OpSource     `json:"source"`
	Steps  []StepRecord `json:"steps"` // in order; the inventory rides on inspected
}

// StepRecord is one step written.
type StepRecord struct {
	Name  StepName  `json:"name"`
	Facts StepFacts `json:"facts"`
}

// Recovered is the evidence a read proved an operation's end by, at the
// two boundaries with no later step to show it: after merging:before,
// the merge commit read at the base tip; after pushing:before, the
// remote tip that names the result or a descendant.
type Recovered struct {
	Merged    *MergeResult `json:"merged,omitempty"`
	RemoteTip string       `json:"remote_tip,omitempty"`
}

// Answer is the holder's answer to a request.
type Answer struct {
	State  string `json:"state"` // done or refused
	Reason string `json:"reason,omitempty"`
	Body   []byte `json:"body,omitempty"` // JSON, per kind
}

// SourceRef is an observation of a source.
type SourceRef struct {
	Fence       Fence  `json:"fence"`
	Source      string `json:"source"`
	Kind        string `json:"kind,omitempty"` // "local" or "git"
	Observation int64  `json:"observation"`
	// Path, Mode and Base are the place recorded, which is checked.
	Path string `json:"path"`
	Mode string `json:"mode"`
	Base string `json:"base,omitempty"`
	// AskedSeq is the source's revision the check answers, as granted or
	// as taken with the request: SourceChecked gives it back as it came,
	// so an answer to an older asking does not overwrite a newer one.
	AskedSeq int64 `json:"asked_seq"`
}

// SourceFacts are a source check's result (§8).
type SourceFacts struct {
	Path       []string `json:"path"` // canonical, by components
	FolderID   string   `json:"folder_id"`
	Toplevel   string   `json:"toplevel,omitempty"`
	Common     string   `json:"common,omitempty"`
	CommonID   string   `json:"common_id,omitempty"`
	BaseRef    string   `json:"base_ref,omitempty"`
	BaseOID    string   `json:"base_oid,omitempty"`
	HeadBranch string   `json:"head_branch,omitempty"`
	// DefaultBranch is the base a source that names none takes (worktree
	// mode): origin's default branch when origin says one
	// (refs/remotes/origin/HEAD), else the branch the checkout is on, else
	// main.
	DefaultBranch string `json:"default_branch,omitempty"`
	// MergeIdentity is whose a merge commit Quadit makes there is
	// (worktree mode, C19an): "repository", git's own identity for it, or
	// "quadit", Quadit <quadit@localhost>, when git has none; "" when it
	// could not be read.
	MergeIdentity string `json:"merge_identity,omitempty"`
	State         string `json:"state"` // ready, missing, not_a_folder, …
	Words         string `json:"words,omitempty"`
}

// ProbeRef is an observation of the programs.
type ProbeRef struct {
	Fence       Fence `json:"fence"`
	Observation int64 `json:"observation"`
	// Setup is the setup the programs are to be probed in (core.Setups):
	// what was found in another is not this one's.
	Setup string `json:"setup"`
}

// OpKind is what an operation is.
type OpKind string

// The kinds of operation.
const (
	OpMerge   OpKind = "merge"
	OpRemoval OpKind = "removal"
	OpCleanup OpKind = "cleanup" // a removal with origin system
	OpMeasure OpKind = "measure"
)

// OpStart starts an operation: a queued one by its id, or a clean-up
// made here with a fresh id.
type OpStart struct {
	ID      string `json:"id"`
	Kind    OpKind `json:"kind"`
	Tree    string `json:"tree"`
	Version int64  `json:"version,omitempty"` // the tree's row version it was listed at: a clean-up's is held to it
}

// StepName is a step of an operation's one attempt.
type StepName string

// The steps. A step ending in :before is written before its act.
const (
	StepNone StepName = ""
	// Removal.
	StepInspected      StepName = "inspected"
	StepMovingBefore   StepName = "moving:before"
	StepMoved          StepName = "moved"
	StepVerified       StepName = "verified"
	StepRemovingBefore StepName = "removing:before"
	StepFolderRemoved  StepName = "folder_removed"
	StepDeletingBefore StepName = "deleting_branch:before"
	StepBranchDeleted  StepName = "branch_deleted"
	// Merge.
	StepChecked       StepName = "checked"
	StepMergingBefore StepName = "merging:before"
	StepMerged        StepName = "merged"
	StepPushingBefore StepName = "pushing:before"
	StepPushed        StepName = "pushed"
	// Measuring. None is an act that cannot be done again: one cut short is
	// asked again with what it found.
	StepSaved    StepName = "saved"
	StepMeasured StepName = "measured"
)

// IsIntent is whether the step is written before an irreversible act.
func (s StepName) IsIntent() bool {
	return len(s) > len(":before") && s[len(s)-len(":before"):] == ":before"
}

// StepFacts are what a step records; each step fills its own.
type StepFacts struct {
	Inventory *InventoryRecord `json:"inventory,omitempty"` // inspected
	Verified  *Identities      `json:"verified,omitempty"`  // verified: the second digest and identities
	Branch    *BranchAt        `json:"branch,omitempty"`    // deleting_branch:before
	Checked   *MergeChecked    `json:"checked,omitempty"`   // checked
	Merged    *MergeResult     `json:"merged,omitempty"`    // merged
	Push      *PushIntent      `json:"push,omitempty"`      // pushing:before
	Pushed    *PushResult      `json:"pushed,omitempty"`    // pushed
	Saved     string           `json:"saved,omitempty"`     // saved: the commit measured
	Measured  *Measurement     `json:"measured,omitempty"`  // measured
}

// InventoryRecord is a removal's inventory as the engine writes it once
// (inventories): its id, mode, digest, identities and facts. Branch is
// the branch's short name (quadit/KEY-…), as BranchAt's: on the seam a
// branch is named so everywhere, full refs only inside Facts.
type InventoryRecord struct {
	ID       string `json:"id"`
	Mode     string `json:"mode"` // tree, folder, admin_dir or branch
	Digest   string `json:"digest"`
	FolderID string `json:"folder_id,omitempty"`
	AdminID  string `json:"admin_id,omitempty"`
	Branch   string `json:"branch,omitempty"`
	OID      string `json:"oid,omitempty"`
	AtRisk   bool   `json:"at_risk"`
	Facts    []byte `json:"facts"` // JSON: the mode's inventory
}

// Identities are a digest and the two physical identities.
type Identities struct {
	Digest   string `json:"digest"`
	FolderID string `json:"folder_id,omitempty"`
	AdminID  string `json:"admin_id,omitempty"`
}

// BranchAt is a branch at an oid, by its short name (no refs/heads/).
type BranchAt struct {
	Branch string `json:"branch"`
	OID    string `json:"oid"`
}

// MergeChecked is a merge's checked step.
type MergeChecked struct {
	BaseBefore  string `json:"base_before"`
	Head        string `json:"head"`
	PreviewTree string `json:"preview_tree"`
}

// MergeResult is a merge's commit as read back.
type MergeResult struct {
	OID     string   `json:"oid"`
	Tree    string   `json:"tree"`
	Parents []string `json:"parents"`
	Trailer string   `json:"trailer"` // the Quadit-Operation trailer read back; "" missing
	// Commits is how many commits the merge brought into the base:
	// base_before..head, its own merge commit not counted; 0 unread.
	Commits int `json:"commits,omitempty"`
}

// PushIntent is a push's intent: where, the remote tip expected, and
// what is pushed.
type PushIntent struct {
	URL      string `json:"url"`
	Base     string `json:"base"`
	Expected string `json:"expected"`
	Result   string `json:"result"`
	Commits  int    `json:"commits"` // expected..result: what the push carries
}

// PushResult is a push done.
type PushResult struct {
	Already bool   `json:"already,omitempty"` // the remote held the result already
	Fetch   string `json:"fetch,omitempty"`   // the fetch after it failed: its words
}

// OpState is an operation's end state.
type OpState string

// The end states.
const (
	OpDone       OpState = "done"
	OpFailed     OpState = "failed"
	OpUnresolved OpState = "unresolved"
	OpCanceled   OpState = "canceled"
	OpClosed     OpState = "closed"
)

// The outcomes of a done merge, and of a done removal.
const (
	MergedPushed      = "merged_pushed"
	MergedNotPushed   = "merged_not_pushed"
	MergedPushUnknown = "merged_push_unknown"
	AlreadyIn         = "already_in"
	Asked             = "asked"
	Removed           = "removed"
)

// The outcomes of a done measurement: of a try, and of versions measured to
// be told.
const (
	MeasuredKept   = "kept"
	MeasuredUndone = "undone"
	MeasuredBroken = "broken"
	Measured       = "measured"
)

// The reasons of a failed operation the runner gives (a refusal from
// before the act carries its own reason).
const (
	ReasonInterrupted       = "interrupted"
	ReasonOutOfTime         = "out_of_time"
	ReasonMergeAborted      = "merge_aborted"
	ReasonNeedsConfirmation = "needs_confirmation"
	ReasonDigestChanged     = "digest_changed"
)

// Why a merge that merged did not push: a done merged_not_pushed's or
// merged_push_unknown's Reason, always given (the engine's
// core.NotPushedWhys, the same words).
const (
	NotPushedNever       = "push_never"        // the merge may not push (the source's push, or the merge asked)
	NotPushedNoRemote    = "no_remote"         // the repository has no origin, or its address cannot be read
	NotPushedBaseAhead   = "base_ahead"        // a push would publish commits no merge made (Outcome.BaseAhead)
	NotPushedRangeTooBig = "range_too_large"   // a push would publish more commits than can be checked
	NotPushedNoBase      = "origin_no_base"    // origin has no branch of the base's name
	NotPushedDestination = "destination"       // origin's settings send a push elsewhere than Quadit pushes to
	NotPushedOriginMoved = "origin_moved"      // origin's base is not in the result's history
	NotPushedUnreadable  = "origin_unreadable" // origin, or what a push would publish, could not be fetched or read
	NotPushedRefused     = "push_refused"      // origin, or a hook, refused the push
	NotPushedOutOfTime   = "out_of_time"       // the merge's time ran out before the push
	NotPushedInterrupted = "interrupted"       // the push was not tried: the holder stopped, or a step could not be written
	NotPushedUnknown     = "push_unknown"      // the push was made and is not proven
)

// Outcome is how an operation ended.
type Outcome struct {
	State   OpState `json:"state"`
	Outcome string  `json:"outcome,omitempty"` // a done operation's
	// Reason is a failed or unresolved one's, and a done merge's that did
	// not push (NotPushed…).
	Reason    string       `json:"reason,omitempty"`
	Words     string       `json:"words,omitempty"` // masked
	Inventory string       `json:"inventory,omitempty"`
	Merged    *MergeResult `json:"merged,omitempty"`
	// PushedCommits is how many commits a merged_pushed one's push carried
	// (0: origin held them already); nil when nothing was pushed.
	PushedCommits *int `json:"pushed_commits,omitempty"`
	// BaseAhead is how many commits no merge made a push would have
	// published (base_ahead).
	BaseAhead int        `json:"base_ahead,omitempty"`
	Paths     []string   `json:"paths,omitempty"` // a conflict's, a dirty checkout's
	Recovered *Recovered `json:"recovered,omitempty"`
	// Tree is the worktree as a measurement left it, nil when it could not
	// be read.
	Tree *wire.Tree `json:"tree,omitempty"`
	// WorkedMS is how long it took, the time the computer slept left out.
	WorkedMS int64 `json:"worked_ms,omitempty"`
}

// QuarantineRow is a group that could not be reaped, with the places it
// keeps.
type QuarantineRow struct {
	Record system.GroupRecord `json:"record"`
	Why    string             `json:"why"`
}
