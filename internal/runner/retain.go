// What is kept until its groups are proven gone (§2.3, H9): a claim's
// reservation and place, an operation's locks, or the records an earlier
// holder left. Nothing of it is let go, removed or Reaped before both
// proofs hold for every group of its owner and the engine's writes
// committed; each round tries again. A record that cannot be read keeps
// everything (it may be anyone's).

package runner

import (
	"context"
	"errors"

	"github.com/agrigoryan/quadit/internal/runfiles"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

// retained is one thing kept: the groups of its owner, and what is let
// go once they are proven gone.
type retained struct {
	key     string               // claim/<id>, op/<id>, or rec/<owner>
	owns    func(string) bool    // whether a record's owner is its
	claimID string               // a claim's: Reaped before anything is let go
	release func()               // its locks let go; nil: none held here
	known   []system.GroupRecord // records it had, should the listing miss them

	awaitEnding bool            // its end may not have committed: settled only once Pending lists it as ending
	closeAll    bool            // an earlier holder's: every record's quarantine is closed (it may have one)
	quarantined map[string]bool // the records quarantined here, whose quarantine is closed once gone
	said        []any           // what the server's log says of it once reaped (a claim's)
}

// errRecordsUnreadable is a group record, or the folder of them, that
// cannot be read: nothing is proven of anyone's groups.
var errRecordsUnreadable = errors.New("a group record cannot be read")

// recordsOf are the records whose owner owns names, with known; any
// record that cannot be read fails it all (errRecordsUnreadable).
func (r *Runner) recordsOf(owns func(string) bool, known []system.GroupRecord) ([]system.GroupRecord, error) {
	entries, holdsAlone, err := r.groups.List()
	if err != nil {
		return nil, errors.Join(errRecordsUnreadable, err)
	}
	_ = holdsAlone
	byID := map[string]system.GroupRecord{}
	for _, rec := range known {
		byID[rec.ID] = rec
	}
	for _, e := range entries {
		if e.Err != nil {
			return nil, errors.Join(errRecordsUnreadable, e.Err)
		}
		if owns(e.Record.Owner) {
			byID[e.Record.ID] = e.Record
		}
	}
	out := make([]system.GroupRecord, 0, len(byID))
	for _, rec := range byID {
		out = append(out, rec)
	}
	return out, nil
}

// recordsReadable is whether every group record reads: when one does
// not, nothing is admitted and nothing is reaped.
func (r *Runner) recordsReadable() bool {
	entries, _, err := r.groups.List()
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Err != nil {
			return false
		}
	}
	return true
}

// retain keeps k until its groups are proven gone: each round tries.
func (r *Runner) retain(k *retained) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.retainedSet[k.key] = k
	if k.claimID != "" {
		if _, here := r.reserved[k.claimID]; !here {
			r.reserved[k.claimID] = nil // it keeps its place among the reservations
		}
	}
}

// retainedNow is what is kept, by key.
func (r *Runner) retainedNow() []*retained {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*retained, 0, len(r.retainedSet))
	for _, k := range r.retainedSet {
		out = append(out, k)
	}
	return out
}

// settle tries to let k go: every group of its owner proven gone (one
// not: quarantined, and k stays), each record's quarantine closed, a
// claim Reaped; only once all of that committed are the records removed,
// the locks let go and the reservation dropped. It says whether k went.
func (r *Runner) settle(ctx context.Context, k *retained) bool {
	recs, err := r.recordsOf(k.owns, k.known)
	if err != nil {
		r.log.Error("the group records cannot be read: nothing is reaped or let go", "of", k.key, "err", err)
		return false
	}
	var left []system.GroupRecord
	for _, rec := range recs {
		if r.groupGone(rec) != nil {
			left = append(left, rec)
		}
	}
	if len(left) > 0 {
		r.mu.Lock()
		if k.quarantined == nil {
			k.quarantined = map[string]bool{}
		}
		var fresh []system.GroupRecord
		for _, rec := range left {
			if !k.quarantined[rec.ID] {
				fresh = append(fresh, rec)
			}
			k.quarantined[rec.ID] = true
		}
		r.mu.Unlock()
		for _, rec := range fresh { // once a record: a round tries it again, unsaid
			r.log.Warn("a group not proven gone is quarantined: its place stays held", "record", rec.ID, "kind", rec.Kind, "owner", rec.Owner,
				"why", r.groupGone(rec))
			r.tallied(func(t *passTally) { t.quarantined.Add(1) })
		}
		for _, rec := range left {
			err := r.retry(ctx, "quarantine", func() error {
				return r.eng.Quarantine(r.d.Fence, seam.QuarantineRow{Record: rec, Why: "not_gone"})
			})
			if err != nil && !r.holdLost() {
				r.log.Warn("a group not gone was not quarantined: its place stays held here", "record", rec.ID, "err", err)
			}
		}
		return false
	}
	if r.holdLost() {
		return false
	}
	// What a run's agent saved to look at: nothing of the run is left to read it.
	for _, rec := range recs {
		if run := runOfOwner(rec.Owner); run != "" {
			if err := runfiles.Remove(run); err != nil {
				r.log.Warn("the files a run looked at were not removed", "run", run, "err", err)
			}
		}
	}
	for _, rec := range recs {
		r.mu.Lock()
		closing := k.closeAll || k.quarantined[rec.ID]
		r.mu.Unlock()
		if !closing {
			continue
		}
		if err := r.retry(ctx, "unquarantined", func() error { return r.eng.Unquarantined(r.d.Fence, rec.ID) }); err != nil {
			return false
		}
	}
	if k.claimID != "" {
		if err := r.retry(ctx, "reaped", func() error { return r.eng.Reaped(r.d.Fence, k.claimID) }); err != nil {
			if !r.holdLost() {
				r.log.Warn("a claim's reap was not written: it stays", "claim", k.claimID, "err", err)
			}
			return false
		}
		said := k.said
		if said == nil {
			said = []any{"claim", k.claimID} // an earlier holder's: its run is the engine's
		}
		r.log.Info("a run's claim is reaped", said...)
		r.tallied(func(t *passTally) { t.claims.Add(1) })
	}
	for _, rec := range recs {
		if err := r.groups.Remove(rec.ID); err != nil {
			r.log.Warn("a group record proven gone was not removed", "record", rec.ID, "err", err)
		}
	}
	if k.release != nil {
		k.release()
	}
	r.mu.Lock()
	delete(r.retainedSet, k.key)
	r.mu.Unlock()
	if k.claimID != "" {
		r.unreserve(k.claimID)
	}
	return true
}

// ownedByClaim is a claim's owners: run/<run>/<claim>.
func ownedByClaim(claimID string) func(string) bool {
	return func(owner string) bool { return claimOfOwner(owner) == claimID }
}

// ownedBy is one owner exactly.
func ownedBy(owner string) func(string) bool {
	return func(o string) bool { return o == owner }
}
