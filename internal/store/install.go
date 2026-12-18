package store

import (
	"context"

	"github.com/agrigoryan/quadit/internal/core"
)

// Install is the typed view of a transaction on the install's rows of the
// agents (the design note's 3.13): outside any workspace's scoping, with no
// generic predicate. Every engine method the runner calls is one
// transaction, never nested; on Postgres it takes its row locks in one
// order: the workspace row, then agent_hold (share), then install rows,
// then workspace rows. The hold's own take and rebind lock agent_hold
// alone. A DB gives it with Install(), whatever workspace it is bound to.
type Install interface {
	// EnsureInstallRows makes, when absent, the rows of the first start:
	// the programs, a host-login account and its sign-in row per program,
	// the agents' settings (on or off as enabled says), and the hold,
	// never taken. Rows already there are left as they are.
	EnsureInstallRows(ctx context.Context, enabled bool, now int64) error
	// HoldRead reads the hold; share takes it FOR SHARE on Postgres, as
	// every fenced write does before it compares the fence.
	HoldRead(ctx context.Context, share bool) (core.AgentHold, error)
	// HoldTake is the take of host (3.1): a hold never taken is taken and
	// bound (fence and binding + 1, taken_at and bound_at now); a hold of
	// host already is taken again (fence + 1, taken_at now). The hold is
	// locked FOR UPDATE first. Another host's hold is not taken: false,
	// and the hold as it is.
	HoldTake(ctx context.Context, host string, now int64) (core.AgentHold, bool, error)
	// HoldRebind is "run agents here" (3.1): the hold of seenHost at
	// seenFence becomes host's, fence and binding + 1, taken_at and
	// bound_at now. A hold that moved since it was seen is not rebound:
	// false, and the hold as it is.
	HoldRebind(ctx context.Context, seenHost string, seenFence int64, host string, now int64) (core.AgentHold, bool, error)
	// LockAccount reads an account FOR UPDATE: the usage-limit hold is
	// serialized on its row.
	LockAccount(ctx context.Context, id string) (core.Account, error)
	// Occupancy counts the binding's unreaped claims, install-wide: what
	// capacity is held to (3.14).
	Occupancy(ctx context.Context, binding int64) (int, error)
	// SourceOverlap lists the live sources of every workspace that are not
	// except and whose canonical path is canonical, or one of the two
	// holds the other (by whole components), or whose common_id is
	// commonID (when that is not empty).
	SourceOverlap(ctx context.Context, canonical, commonID, except string) ([]core.ProjectSource, error)
	// OpenQuarantines lists the open quarantines that keep one of the
	// sources or trees, and every open one of everything.
	OpenQuarantines(ctx context.Context, sources, trees []string) ([]core.Quarantine, error)
	// OpenSourceRequest is the open source_* request of a project under
	// binding, if one is open (one at most).
	OpenSourceRequest(ctx context.Context, projectID string, binding int64) (core.HostRequest, bool, error)
	// Pending is the holder's scan (3.11), install-wide, of the binding.
	Pending(ctx context.Context, binding int64, lapse Lapse) (Pending, error)
	// ForgetWorkspace deletes the host requests that name a workspace,
	// in its purge.
	ForgetWorkspace(ctx context.Context, workspaceID string) error
	// Recovery is a page of the recovery pass's read (3.1 step 4), after
	// cursor ("" the first): the binding's running operations with their
	// steps and inventory, then its trees left making with no live claim,
	// or unknown with no unresolved operation.
	Recovery(ctx context.Context, binding int64, cursor string, limit int) (RecoveryPage, error)
	// Quarantine writes q with its places unless a quarantine of the same
	// binding and record is open: false then, and nothing written.
	Quarantine(ctx context.Context, q core.Quarantine, places []core.QuarantinePlace) (bool, error)
	// Unquarantine closes the open quarantine of binding's record, why
	// (QuarantineGone, QuarantineCleared) by by ("" the holder).
	Unquarantine(ctx context.Context, binding int64, record, why, by string, now int64) error
	// InterruptRequests refuses, reason interrupted, the binding's open
	// requests taken under a fence below fence (Settle, 3.1).
	InterruptRequests(ctx context.Context, binding, fence, now int64) error
}

// HoldLock is the lock of the agents' hold, once taken. Ping asks its
// connection whether it is still there (an error: the lock may be gone);
// Close ends the connection and with it the lock.
type HoldLock interface {
	Ping(ctx context.Context) error
	Close() error
}

// Lapse is when an unreaped claim has lapsed (3.1): its fence is below
// Fence; or it was claimed before Claimed and is not preparing; or it
// began preparing before Preparing and was not launched; or it was
// launched before Launched and its program did not take the prompt.
type Lapse struct {
	Fence                        int64
	Claimed, Preparing, Launched int64
}

// Pending is what the holder's scan finds of its binding.
type Pending struct {
	// Ending are the unreaped claims that must end: the run ended, a stop
	// asked, given up, or lapsed.
	Ending []core.Run
	// Requests are the open host requests.
	Requests []core.HostRequest
	// Sources are the live sources, of workspaces not trashed, whose check
	// is due: never checked under this binding, or asked again since.
	Sources []core.ProjectSource
	// Operations are the queued operations, oldest first.
	Operations []core.Operation
	// Cleanups are the trees whose clean-up is due: ended merged, made,
	// nothing that owns them (no unreaped claim, no open operation), and
	// not held by a system removal refused for risk with no person's
	// removal after it.
	Cleanups []core.Worktree
}

// RecoveryPage is a page of Recovery.
type RecoveryPage struct {
	Operations []Recovering
	Trees      []core.Worktree
	Next       string // the cursor of the next page; "" after the last
}

// Recovering is a running operation as the recovery pass reads it: its
// steps in order, and its inventory if its inspection wrote one.
type Recovering struct {
	Operation core.Operation
	Steps     []core.OperationStep
	Inventory *core.Inventory
}
