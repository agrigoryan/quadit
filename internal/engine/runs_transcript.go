// A run's transcript, as the computer that holds the run writes it: what
// its program did, item by item, each written again as it goes on, and
// the usage and the stage the computer tells. It stands beside the
// workspace's feed: a write takes no workspace lock, makes no event and no
// change record, and wakes no one who waits on the workspace. Each write
// takes the run's next revs instead (core.RunTranscript.Rev), so that a
// reader asks for what came after the rev it has, and once it commits the
// run's followers are woken (OnTranscript here, store.Listener on the
// other servers).

package engine

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// What one write of a transcript may hold: at most transcriptItemsMost
// items, each tool name cut to itemToolMost characters and title to
// itemTitleMost, a body of at most itemBodyMost bytes and facts (meta) of
// at most itemMetaMost; more is refused, as the computer cuts what it
// sends.
const (
	transcriptItemsMost = 100
	itemToolMost        = 64
	itemTitleMost       = 200
	itemBodyMost        = 64 << 10
	itemMetaMost        = 4 << 10
)

// TranscriptWrite is one write of a run's transcript by its computer:
// items, each replacing whatever is stored at its ordinal, and the usage
// and the stage, each replacing the stored one when given.
type TranscriptWrite struct {
	Items []core.RunItem `json:"items"`
	Usage *core.RunUsage `json:"usage"`
	Stage string         `json:"stage"`
}

// TranscriptAnswer is what the computer is told after a write: the run's
// rev, and whether a person asked the run to stop (Stop) and to be killed
// at once (Force).
type TranscriptAnswer struct {
	Rev   int64 `json:"rev"`
	Stop  bool  `json:"stop"`
	Force bool  `json:"force"`
}

// WriteTranscript writes w to the transcript of the run rep names, which
// must be held under rep's claim (held): one that is not is refused
// claimLost, and so is every write once the run ended. It is taken after a
// stop was asked for as long as a renewal is (ClaimHolds), so that the
// program's last words are kept. Each item takes one rev, in the order
// sent, and a write of usage or stage alone takes one; a write of nothing
// takes none and only answers. rep.ID is not needed (a write sent again
// writes the same), nor rep.Stands: the request was checked as it came,
// and a computer removed ends its runs, after which nothing is written.
func (e *Engine) WriteTranscript(ctx context.Context, workspaceID string, rep Report, w TranscriptWrite) (TranscriptAnswer, error) {
	now := e.now().UnixMilli()
	if err := w.check(now); err != nil {
		return TranscriptAnswer{}, err
	}
	takes := int64(len(w.Items))
	if takes == 0 && (w.Usage != nil || w.Stage != "") {
		takes = 1
	}
	var answer TranscriptAnswer
	err := e.st.WriteTranscript(ctx, workspaceID, rep.RunID, func(db store.DB) (bool, error) {
		run, err := heldIn(ctx, db, rep, now)
		if err != nil {
			return false, err
		}
		if takes == 0 {
			var head core.RunTranscript
			_, err := store.Find(ctx, db, &head, store.Eq("run_id", run.ID))
			answer = TranscriptAnswer{Rev: head.Rev, Stop: run.StopRequestedAt != 0, Force: run.Forced}
			return false, err
		}
		rev, err := db.Incr(ctx, "run_transcripts", "rev", takes, store.Eq("run_id", run.ID))
		if err != nil {
			return false, err
		}
		// Read again under the transcript's row lock, which a run's end
		// takes too (closeTranscript): an end that came in the meantime is
		// seen, and nothing is written after the run ended.
		if run, err = heldIn(ctx, db, rep, now); err != nil {
			return false, err
		}
		answer = TranscriptAnswer{Rev: rev, Stop: run.StopRequestedAt != 0, Force: run.Forced}
		if err := checkKinds(ctx, db, run.ID, w.Items); err != nil {
			return false, err
		}
		for i, item := range w.Items {
			item.RunID, item.Rev = run.ID, rev-takes+1+int64(i)
			if err := db.Upsert(ctx, item, "run_id", "ordinal"); err != nil {
				return false, err
			}
		}
		set := map[string]any{"updated_at": now}
		if w.Usage != nil {
			set["usage"] = w.Usage
		}
		if w.Stage != "" {
			set["stage"] = w.Stage
		}
		_, err = db.Update(ctx, "run_transcripts", set, store.Eq("run_id", run.ID))
		return true, err
	})
	if err == nil && takes > 0 && e.OnTranscript != nil {
		e.OnTranscript(rep.RunID)
	}
	return answer, err
}

// check refuses a write that is wrong in itself, and makes each item as it
// is kept: its strings blanked of tokens (auth.BlankTokens) and cut, its
// times held within bounds by now.
func (w *TranscriptWrite) check(now int64) error {
	if len(w.Items) > transcriptItemsMost {
		return invalid("items", "at most %d items at once", transcriptItemsMost)
	}
	if w.Stage != "" && !slices.Contains(core.RunStages, w.Stage) {
		return oneOf("stage", "stage", w.Stage, core.RunStages)
	}
	if w.Usage != nil {
		w.Usage.Model = cutRunes(auth.BlankTokens(w.Usage.Model), itemTitleMost)
	}
	seen := map[int64]bool{}
	for i := range w.Items {
		if err := checkItem(&w.Items[i], now); err != nil {
			return withIndex(i, err)
		}
		if seen[w.Items[i].Ordinal] {
			return withIndex(i, invalid("ordinal", "ordinal %d is sent twice", w.Items[i].Ordinal))
		}
		seen[w.Items[i].Ordinal] = true
	}
	return nil
}

// checkItem refuses an item that is wrong in itself, and makes it as it is
// kept (check).
func checkItem(item *core.RunItem, now int64) *Error {
	switch {
	case item.Ordinal < 1:
		return invalid("ordinal", "an item's ordinal is 1 or more, in the order things began")
	case !slices.Contains(core.RunItemKinds, item.Kind):
		return oneOf("kind", "kind of item", item.Kind, core.RunItemKinds)
	case !slices.Contains(core.RunItemStates, item.State):
		return oneOf("state", "state of an item", item.State, core.RunItemStates)
	case item.Parent < 0 || item.Parent == item.Ordinal:
		return invalid("parent", "parent is the ordinal of the subagent item this happened inside, or none")
	case item.Tool != "" && item.Kind != core.ItemTool && item.Kind != core.ItemSubagent:
		return invalid("tool", "only a tool or subagent item names a tool")
	case len(item.Body) > itemBodyMost:
		return invalid("body", "an item's body is at most %d KiB: send its end", itemBodyMost>>10)
	}
	item.Tool = cutRunes(auth.BlankTokens(item.Tool), itemToolMost)
	item.Title = cutRunes(auth.BlankTokens(item.Title), itemTitleMost)
	item.Body = auth.BlankTokens(item.Body)
	if item.Meta != nil {
		item.Meta.Path = auth.BlankTokens(item.Meta.Path)
		raw, err := json.Marshal(item.Meta)
		if err != nil {
			return invalid("meta", "%v", err)
		}
		if len(raw) > itemMetaMost {
			return invalid("meta", "an item's meta is at most %d KiB", itemMetaMost>>10)
		}
	}
	// Times as the computer says: never before the epoch or later than a
	// little past now (its clock may be off); else now.
	for _, at := range []*int64{&item.StartedAt, &item.EndedAt} {
		if *at < 0 || *at > now+reportedAhead.Milliseconds() {
			*at = now
		}
	}
	return nil
}

// checkKinds refuses items that would change the kind of the item stored
// at their ordinal, or name as parent anything but a subagent item of the
// run, stored or among them.
func checkKinds(ctx context.Context, db store.DB, runID string, items []core.RunItem) error {
	if len(items) == 0 {
		return nil
	}
	kinds := map[int64]string{}
	var named []store.Cond
	for _, item := range items {
		named = append(named, store.Eq("ordinal", item.Ordinal))
		if item.Parent != 0 {
			named = append(named, store.Eq("ordinal", item.Parent))
		}
	}
	var stored []core.RunItemHead
	if err := db.List(ctx, &stored, store.Where(store.Eq("run_id", runID), store.Either(named...))); err != nil {
		return err
	}
	for _, h := range stored {
		kinds[h.Ordinal] = h.Kind
	}
	for i, item := range items {
		if was, ok := kinds[item.Ordinal]; ok && was != item.Kind {
			return withIndex(i, invalid("kind", "item %d is a %s item: an item's kind does not change", item.Ordinal, was))
		}
	}
	for _, item := range items {
		kinds[item.Ordinal] = item.Kind
	}
	for i, item := range items {
		if item.Parent != 0 && kinds[item.Parent] != core.ItemSubagent {
			return withIndex(i, invalid("parent", "parent %d is not a subagent item of this run", item.Parent))
		}
	}
	return nil
}

// nextOrdinal is the ordinal a computer claiming run runID writes its
// first item at: 1 for a run with none, else one past the highest stored,
// so that a run claimed again goes on after what an earlier claim wrote.
func nextOrdinal(ctx context.Context, db store.DB, runID string) (int64, error) {
	var last []core.RunItemHead
	if err := db.List(ctx, &last, store.Q{Where: []store.Cond{store.Eq("run_id", runID)}, Order: "-ordinal", Limit: 1}); err != nil {
		return 0, err
	}
	if len(last) == 0 {
		return 1, nil
	}
	return last[0].Ordinal + 1, nil
}

// closeTranscript takes the row lock of a run's transcript in the write
// that ends the run, so that a transcript write under way finishes first,
// and one that comes after reads the run ended (WriteTranscript). It makes
// the transcript's head when the run has none yet: a first write racing
// the end then waits for it too.
func (c *cx) closeTranscript(runID string) error {
	_, err := c.tx.Incr(c.ctx, "run_transcripts", "rev", 0, store.Eq("run_id", runID))
	return err
}
