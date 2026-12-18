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
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"slices"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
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

// ordinalMost is the highest ordinal an item may have: far more than a run
// makes, with room for the next one a claim is told (nextOrdinal), and
// exact wherever a number is read as a float (a browser, an archive).
const ordinalMost = 10_000_000

// countMost is the most any count a computer tells may be (tokens, lines,
// milliseconds): the largest integer read exactly as a float, as a browser
// and an archive read numbers.
const countMost = 1 << 53

// RunItems is a write's items, decoded one at a time and refused at the
// first past transcriptItemsMost, so that a long list of small items is
// not decoded whole before it is refused.
type RunItems []core.RunItem

// UnmarshalJSON decodes the list, stopping at the first one too many.
func (items *RunItems) UnmarshalJSON(raw []byte) error {
	list, err := decodeAtMost[core.RunItem](raw, transcriptItemsMost, "items", "at most %d items at once")
	*items = list
	return err
}

// decodeAtMost decodes a JSON list of at most most values, refusing (as
// field, with message) the first past it before decoding it.
func decodeAtMost[T any](raw []byte, most int, field, message string) ([]T, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil {
		return nil, err
	} else if tok == nil {
		return nil, nil
	} else if tok != json.Delim('[') {
		return nil, invalid(field, "%s is a list", field)
	}
	var out []T
	for dec.More() {
		if len(out) == most {
			return nil, invalid(field, message, most)
		}
		var v T
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	_, err := dec.Token()
	return out, err
}

// TranscriptWrite is one write of a run's transcript by its computer:
// items, each replacing whatever is stored at its ordinal, and the usage
// and the stage, each replacing the stored one when given.
type TranscriptWrite struct {
	Items RunItems       `json:"items"`
	Usage *core.RunUsage `json:"usage"`
	Stage string         `json:"stage"`
}

// transcriptHooks are what a transcript's write does beside the items:
// fence, first in its transaction (the hold FOR SHARE before the
// transcript's lock); held, once the run is read standing (its claim's
// fence, and writes of its own: the session's list). Either may be nil.
type transcriptHooks struct {
	fence func(db store.DB) error
	held  func(db store.DB, run core.Run) error
	// write says the hooks write though the write takes no revs.
	write bool
}

// writeTranscript writes w to the transcript of the run rep names, which
// must be held under rep's claim and may go on (standing): one that is not
// is refused claimLost, a run not there too, and every write once the run
// ended. It is taken after a stop was asked for as long as the claim
// holds (ClaimHolds), so that the program's last words are kept. Each item
// takes one rev, in the order sent, and a write of usage or stage alone
// takes one; a write of nothing takes none and only checks. hooks are
// what the write does beside.
func (e *Engine) writeTranscript(ctx context.Context, workspaceID string, rep Report, w TranscriptWrite, hooks transcriptHooks) error {
	if err := w.check(e.now().UnixMilli()); err != nil {
		return err
	}
	takes := int64(len(w.Items))
	if takes == 0 && (w.Usage != nil || w.Stage != "") {
		takes = 1
	}
	var took int64 // the revs taken
	err := e.st.WriteTranscript(ctx, workspaceID, rep.RunID, func(db store.DB) (bool, error) {
		if hooks.fence != nil {
			if err := hooks.fence(db); err != nil {
				return false, err
			}
		}
		if takes == 0 && !hooks.write {
			_, err := e.standing(ctx, db, rep, e.now().UnixMilli())
			return false, err
		}
		// A run not there makes no head (and the run's reference refuses
		// one): its write is a claim lost, as another computer's is.
		if !id.Valid(rep.RunID) {
			return false, claimLost()
		}
		if n, err := db.Count(ctx, "runs", store.Eq("id", rep.RunID)); err != nil || n == 0 {
			return false, cmp.Or(err, error(claimLost()))
		}
		// The transcript's row lock first (its rev, not moved yet), which a
		// run's end and its un-claim take too (closeTranscript): what is
		// read after it, the time included, is as it stands when this write
		// commits, and an end or an un-claim that came in the meantime is
		// seen.
		if _, err := db.Incr(ctx, "run_transcripts", "rev", 0, store.Eq("run_id", rep.RunID)); err != nil {
			return false, err
		}
		now := e.now().UnixMilli()
		run, err := e.standing(ctx, db, rep, now)
		if err != nil {
			return false, err
		}
		if hooks.held != nil {
			if err := hooks.held(db, run); err != nil {
				return false, err
			}
		}
		if takes == 0 {
			return false, nil
		}
		// A write sent again (a retry after a commit not known, or an older
		// one after a newer) takes no rev for what is stored already.
		fresh, err := freshWrite(ctx, db, run.ID, w)
		if err != nil {
			return false, err
		}
		w, takes = fresh, int64(len(fresh.Items))
		if takes == 0 && (w.Usage != nil || w.Stage != "") {
			takes = 1
		}
		if took = takes; takes == 0 {
			return false, nil
		}
		rev, err := db.Incr(ctx, "run_transcripts", "rev", takes, store.Eq("run_id", rep.RunID))
		if err != nil {
			return false, err
		}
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
	if err == nil && took > 0 && e.OnTranscript != nil {
		e.OnTranscript(rep.RunID)
	}
	return err
}

// freshWrite is w less what the run's transcript holds already: an item
// as it is stored, or one stored ended that w has still running (an older
// write sent after a newer); the usage and the stage when they are the
// stored ones.
func freshWrite(ctx context.Context, db store.DB, runID string, w TranscriptWrite) (TranscriptWrite, error) {
	var tr core.RunTranscript
	if err := db.Get(ctx, &tr, store.Eq("run_id", runID)); err != nil {
		return w, err
	}
	if w.Usage != nil && tr.Usage != nil && reflect.DeepEqual(*w.Usage, *tr.Usage) {
		w.Usage = nil
	}
	if w.Stage == tr.Stage {
		w.Stage = ""
	}
	if len(w.Items) == 0 {
		return w, nil
	}
	low, high := w.Items[0].Ordinal, w.Items[0].Ordinal
	for _, item := range w.Items {
		low, high = min(low, item.Ordinal), max(high, item.Ordinal)
	}
	var stored []core.RunItem
	if err := db.List(ctx, &stored, store.Where(store.Eq("run_id", runID), store.Gte("ordinal", low), store.Lte("ordinal", high))); err != nil {
		return w, err
	}
	at := make(map[int64]core.RunItem, len(stored))
	for _, item := range stored {
		item.WorkspaceID, item.RunID, item.Rev = "", "", 0
		at[item.Ordinal] = item
	}
	items := make(RunItems, 0, len(w.Items))
	for _, item := range w.Items {
		was, there := at[item.Ordinal]
		item.WorkspaceID, item.RunID, item.Rev = "", "", 0
		switch {
		case there && reflect.DeepEqual(item, was):
		case there && was.State != core.ItemRunning && item.State == core.ItemRunning:
		default:
			items = append(items, item)
		}
	}
	w.Items = items
	return w, nil
}

// standing is what a transcript's write checks of a run's report, read
// through db at now and locking nothing: the run is held under its claim
// (heldIn; one not there is a claim lost), and it may go on, unless a stop
// was asked (mustGoOn).
func (e *Engine) standing(ctx context.Context, db store.DB, rep Report, now int64) (core.Run, error) {
	run, err := heldIn(ctx, db, rep, now)
	if ee, refused := errors.AsType[*Error](err); refused && ee.Code == CodeNotFound {
		return run, claimLost()
	}
	if err != nil || run.StopRequestedAt != 0 {
		return run, err
	}
	st, err := runReads{ctx: ctx, db: db, at: now}.readStanding([]core.Run{run})
	if err == nil && !st.goOn(run) {
		return run, claimLost()
	}
	return run, err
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
	if err := checkUsage(w.Usage); err != nil {
		return err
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
	case item.Ordinal < 1 || item.Ordinal > ordinalMost:
		return invalid("ordinal", "an item's ordinal is 1 to %d, in the order things began", ordinalMost)
	case !slices.Contains(core.RunItemKinds, item.Kind):
		return oneOf("kind", "kind of item", item.Kind, core.RunItemKinds)
	case !slices.Contains(core.RunItemStates, item.State):
		return oneOf("state", "state of an item", item.State, core.RunItemStates)
	case item.Parent < 0 || item.Parent >= item.Ordinal:
		return invalid("parent", "parent is the ordinal of the subagent item this happened inside, which began before it, or none")
	case item.Tool != "" && item.Kind != core.ItemTool && item.Kind != core.ItemSubagent:
		return invalid("tool", "only a tool or subagent item names a tool")
	case len(item.Body) > itemBodyMost:
		return invalid("body", "an item's body is at most %d KiB: send its end", itemBodyMost>>10)
	}
	item.Tool = cutRunes(auth.BlankTokens(item.Tool), itemToolMost)
	item.Title = cutRunes(auth.BlankTokens(item.Title), itemTitleMost)
	item.Body = auth.BlankTokens(item.Body)
	if m := item.Meta; m != nil {
		if !counts(int64(m.Added), int64(m.Removed), m.MS, m.Before, m.After) || m.Exit != nil && (*m.Exit < math.MinInt32 || *m.Exit > math.MaxInt32) {
			return invalid("meta", "an item's counts are 0 to 2^53, and an exit code fits 32 bits")
		}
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

// checkUsage refuses usage that cannot be what a program spent: a count
// below 0 or past countMost, a cost not a finite amount of 0 or more. Its
// model is blanked of tokens and cut.
func checkUsage(u *core.RunUsage) error {
	if u == nil {
		return nil
	}
	if !counts(u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens, u.ContextTokens, u.ContextWindow, int64(u.Turns)) {
		return invalid("usage", "usage's counts are 0 to 2^53")
	}
	if math.IsNaN(u.CostUSD) || math.IsInf(u.CostUSD, 0) || u.CostUSD < 0 || u.CostUSD > countMost {
		return invalid("usage", "cost_usd is an amount of 0 or more")
	}
	u.Model = cutRunes(auth.BlankTokens(u.Model), itemTitleMost)
	return nil
}

// counts says whether every n is a count a computer may tell: 0 to
// countMost.
func counts(ns ...int64) bool {
	for _, n := range ns {
		if n < 0 || n > countMost {
			return false
		}
	}
	return true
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
// that ends the run or takes it from its claim (unclaim), so that a
// transcript write under way finishes first, and one that comes after
// reads the run ended or claimed no more (writeTranscript). It makes the
// transcript's head when the run has none yet: a first write racing the
// end then waits for it too.
func (c *cx) closeTranscript(runID string) error {
	_, err := c.tx.Incr(c.ctx, "run_transcripts", "rev", 0, store.Eq("run_id", runID))
	return err
}
