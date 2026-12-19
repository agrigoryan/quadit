// Background upkeep: reindexing, purging the trash, announcing restores.

package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/md"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

// Reindex rebuilds a workspace's full-text index from its rows. It is run
// after a restore, since the index itself is not part of a backup. It goes
// a page of rows at a time, each page read and indexed in one write to the
// workspace: what a write indexes is there whole or not at all, and the
// writes of others wait no longer than a page. A comment or a decision is
// placed by its task, page or epic as the same write reads it, so one
// changed meanwhile (a page made private) is not placed as it was.
func (e *Engine) Reindex(ctx context.Context, workspaceID string) error {
	r := &reindex{ctx: ctx, st: e.st, workspaceID: workspaceID}
	for _, step := range []func() error{r.indexTasks, r.indexDocs, r.indexEpics, r.indexComments, r.indexDecisions} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

// reindex is one run of Reindex.
type reindex struct {
	ctx         context.Context
	st          store.Store
	workspaceID string
}

// reindexPage is how many rows one write reads and indexes.
const reindexPage = 1000

// reindexPages reads the live rows of T a page at a time, in the order of
// their ids, and hands each page to index in the write that read it.
func reindexPages[T any](r *reindex, idOf func(T) string, index func(tx store.Tx, page []T) error) error {
	after := ""
	for {
		var page []T
		err := r.st.Write(r.ctx, r.workspaceID, func(tx store.Tx) error {
			if err := tx.List(r.ctx, &page, store.Q{Where: []store.Cond{store.Live, store.Gt("id", after)}, Order: "id", Limit: reindexPage}); err != nil {
				return err
			}
			return index(tx, page)
		})
		if err != nil || len(page) < reindexPage {
			return err
		}
		after = idOf(page[len(page)-1])
	}
}

// liveByThread is the live rows of T on the threads given, by thread.
func liveByThread[T any](r *reindex, tx store.Tx, threads []core.ThreadID, threadOf func(T) core.ThreadID) (map[core.ThreadID]T, error) {
	out := map[core.ThreadID]T{}
	if len(threads) == 0 {
		return out, nil
	}
	var rows []T
	if err := tx.List(r.ctx, &rows, store.Where(store.In("thread_id", threads), store.Live)); err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[threadOf(row)] = row
	}
	return out, nil
}

// indexTasks indexes every task, the archived ones too.
func (r *reindex) indexTasks() error {
	f := store.TaskFilter{Archived: true, Limit: reindexPage}
	for {
		var page []core.Task
		err := r.st.Write(r.ctx, r.workspaceID, func(tx store.Tx) error {
			var err error
			if page, err = tx.Tasks(r.ctx, f); err != nil {
				return err
			}
			for _, t := range page {
				if err := tx.Index(r.ctx, store.SearchDoc{Kind: "task", EntityID: t.ID, ScopeType: "task", ScopeID: t.ID, ProjectID: t.ProjectID,
					Title: t.Key + " " + t.Title, Body: t.Description}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil || len(page) < reindexPage {
			return err
		}
		f.After = []any{page[len(page)-1].ID}
	}
}

// indexDocs indexes every live page by its text.
func (r *reindex) indexDocs() error {
	return reindexPages(r, func(d core.Doc) string { return d.ID }, func(tx store.Tx, docs []core.Doc) error {
		for _, doc := range docs {
			var blocks []core.Block
			if err := tx.List(r.ctx, &blocks, store.Q{Where: []store.Cond{store.Eq("doc_id", doc.ID), store.Live}, Order: "rank"}); err != nil {
				return err
			}
			var b strings.Builder
			writePlain(&b, BlockTree(blocks))
			if err := tx.Index(r.ctx, store.SearchDoc{Kind: "doc", EntityID: doc.ID, ScopeType: "doc", ScopeID: doc.ID, ProjectID: doc.ProjectID,
				AudienceID: doc.OwnerID, Title: doc.Title, Body: b.String()}); err != nil {
				return err
			}
		}
		return nil
	})
}

// writePlain writes the plain text of blocks and their children, a line
// each.
func writePlain(b *strings.Builder, blocks []md.Block) {
	for _, bl := range blocks {
		b.WriteString(md.Plain(bl) + "\n")
		writePlain(b, bl.Children)
	}
}

// indexComments indexes the comments on live tasks, pages and epics.
func (r *reindex) indexComments() error {
	return reindexPages(r, func(cm core.Message) string { return cm.ID }, func(tx store.Tx, comments []core.Message) error {
		var threads []core.ThreadID
		for _, cm := range comments {
			if !slices.Contains(threads, cm.ThreadID) {
				threads = append(threads, cm.ThreadID)
			}
		}
		// A chat is not searched for, nor what is said in it.
		tasks, err := liveByThread(r, tx, threads, func(t core.Task) core.ThreadID { return t.ThreadID })
		if err != nil {
			return err
		}
		docs, err := liveByThread(r, tx, threads, func(d core.Doc) core.ThreadID { return d.ThreadID })
		if err != nil {
			return err
		}
		epics, err := liveByThread(r, tx, threads, func(e core.Epic) core.ThreadID { return e.ThreadID })
		if err != nil {
			return err
		}
		for _, cm := range comments {
			var sd store.SearchDoc
			if t, ok := tasks[cm.ThreadID]; ok {
				sd = taskCommentEntry(t, cm)
			} else if d, ok := docs[cm.ThreadID]; ok {
				sd = docCommentEntry(d, cm)
			} else if e, ok := epics[cm.ThreadID]; ok {
				sd = epicCommentEntry(e, cm)
			} else {
				continue
			}
			if err := tx.Index(r.ctx, sd); err != nil {
				return err
			}
		}
		return nil
	})
}

// indexDecisions indexes the decisions on live tasks, reading the options
// of a page of them at once.
func (r *reindex) indexDecisions() error {
	return reindexPages(r, func(d core.Decision) string { return d.ID }, func(tx store.Tx, decisions []core.Decision) error {
		ids := make([]string, len(decisions))
		var threads []core.ThreadID
		for i, d := range decisions {
			ids[i] = d.ID
			threads = append(threads, d.ThreadID)
		}
		tasks, err := liveByThread(r, tx, threads, func(t core.Task) core.ThreadID { return t.ThreadID })
		if err != nil {
			return err
		}
		var opts []core.Option
		if err := tx.List(r.ctx, &opts, store.Q{Where: []store.Cond{store.In("decision_id", ids), store.Live}, Order: "rank"}); err != nil {
			return err
		}
		optsOf := map[string][]core.Option{}
		for _, o := range opts {
			optsOf[o.DecisionID] = append(optsOf[o.DecisionID], o)
		}
		for _, decision := range decisions {
			t, ok := tasks[decision.ThreadID]
			if !ok {
				continue // a chat's: not searched for
			}
			if err := tx.Index(r.ctx, store.SearchDoc{Kind: "decision", EntityID: decision.ID, ScopeType: "task", ScopeID: t.ID, ProjectID: t.ProjectID,
				Title: decision.Question, Body: decisionText(decision.Details, optsOf[decision.ID])}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *reindex) indexEpics() error {
	return reindexPages(r, func(ep core.Epic) string { return ep.ID }, func(tx store.Tx, epics []core.Epic) error {
		for _, ep := range epics {
			if err := tx.Index(r.ctx, store.SearchDoc{Kind: "epic", EntityID: ep.ID, ScopeType: "epic", ScopeID: ep.ID, ProjectID: ep.ProjectID, Title: ep.Name, Body: ep.Description}); err != nil {
				return err
			}
		}
		return nil
	})
}

// runRecordsKept is how long after its run ended the record of a
// computer's report on it (the replay of a report sent again) is kept: a
// report is sent again within seconds, and once the run has ended its
// claim is lost anyway. An open run's records are all kept.
const runRecordsKept = 24 * time.Hour

// pruneBatch is how many report records one look of PruneRunRecords takes.
const pruneBatch = 500

// PruneRunRecords removes what a run leaves once it has ended: its token,
// revoked when it ended, and the records of its reports, runRecordsKept
// after its end; and the worktrees ended longer ago than
// core.WorktreeRemovedKept whose task is purged, whose disk holds nothing
// (gone, never made, or abandoned) and that no operation names (design
// note v3.2, 2.9).
func (e *Engine) PruneRunRecords(ctx context.Context) error {
	cutoff := e.now().Add(-runRecordsKept).UnixMilli()
	if _, err := e.st.Delete(ctx, "api_tokens", store.Eq("kind", core.TokenRun), store.NotNull("revoked_at")); err != nil {
		return err
	}
	if err := e.pruneTrees(ctx); err != nil {
		return err
	}
	reports := []string{"run.accept", "run.end"}
	for skip := 0; ; {
		var recs []core.AppliedChange
		if err := e.st.List(ctx, &recs, store.Q{Where: []store.Cond{store.In("type", reports), store.Lt("created_at", cutoff)},
			Order: "created_at,id", Limit: pruneBatch, Offset: skip}); err != nil {
			return err
		}
		var refs []string
		for _, r := range recs {
			if !slices.Contains(refs, r.Ref) {
				refs = append(refs, r.Ref)
			}
		}
		var ended []core.Run
		if len(refs) > 0 {
			if err := e.st.List(ctx, &ended, store.Where(store.In("id", refs), store.In("state", core.EndedRunStates), store.Lt("ended_at", cutoff))); err != nil {
				return err
			}
		}
		gone := map[string]bool{}
		for _, r := range ended {
			gone[r.ID] = true
		}
		if len(gone) > 0 {
			if _, err := e.st.Delete(ctx, "changes", store.In("type", reports), store.In("ref", slices.Collect(maps.Keys(gone)))); err != nil {
				return err
			}
		}
		for _, r := range recs {
			if !gone[r.Ref] {
				skip++
			}
		}
		if len(recs) < pruneBatch {
			return nil
		}
	}
}

// pruneTrees removes the tree rows PruneRunRecords removes.
func (e *Engine) pruneTrees(ctx context.Context) error {
	kept := e.now().Add(-core.WorktreeRemovedKept).UnixMilli()
	for _, nothing := range []store.Cond{store.In("disk", []string{core.DiskGone, core.DiskNone}), store.Eq("end_state", core.TreeAbandoned)} {
		for after := ""; ; {
			var trees []core.Worktree
			if err := e.st.List(ctx, &trees, store.Q{Where: []store.Cond{store.Null("task_id"), store.Ne("end_state", ""), store.Lt("ended_at", kept), nothing,
				store.Gt("id", after)}, Order: "id", Limit: pruneBatch}); err != nil {
				return err
			}
			if len(trees) == 0 {
				break
			}
			after = trees[len(trees)-1].ID
			ids := make([]string, len(trees))
			for i, t := range trees {
				ids[i] = t.ID
			}
			var named []core.Operation
			if err := e.st.List(ctx, &named, store.Where(store.In("worktree_id", ids))); err != nil {
				return err
			}
			ids = slices.DeleteFunc(ids, func(id string) bool {
				return slices.ContainsFunc(named, func(op core.Operation) bool { return op.WorktreeID == id })
			})
			if len(ids) > 0 {
				if _, err := e.st.Delete(ctx, "worktrees", store.In("id", ids)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// PurgeTrash removes for good what has been in the trash longer than keep.
// It returns the storage keys of the files it removed, for the caller to
// delete from file storage. Each workspace is emptied in writes of its
// own, purgeBatch items to a write: one that fails is rolled back and
// reported, what the writes before it removed is returned, and the other
// workspaces are emptied all the same.
func (e *Engine) PurgeTrash(ctx context.Context, keep time.Duration) (purged int, blobKeys []string, err error) {
	cutoff := e.now().Add(-keep).UnixMilli()
	var wss []core.Workspace
	if err := e.st.List(ctx, &wss, store.Where(store.Live)); err != nil {
		return 0, nil, err
	}
	var failed []error
	for _, ws := range wss {
		n, keys, err := e.purgeTrashOf(ctx, ws.ID, cutoff)
		if err != nil {
			failed = append(failed, fmt.Errorf("emptying the trash of %s: %w", ws.Slug, err))
		}
		purged += n
		blobKeys = append(blobKeys, keys...)
	}
	return purged, blobKeys, errors.Join(failed...)
}

// purgeTrashOf empties one workspace's trash of what was trashed at or
// before cutoff, a write at a time, until a write finds less than a batch
// to remove. It returns what the writes that committed removed.
func (e *Engine) purgeTrashOf(ctx context.Context, workspaceID string, cutoff int64) (purged int, blobKeys []string, err error) {
	var owner core.Member
	ok, err := store.Find(ctx, e.st.In(workspaceID), &owner, store.Eq("role", string(core.RoleOwner)))
	if err != nil || !ok {
		return 0, nil, err
	}
	for {
		run := &purge{ctx: ctx, cutoff: cutoff, left: purgeBatch}
		err := e.System(ctx, workspaceID, owner.UserID, func(s *Sys) error {
			run.c = s.c
			for _, step := range []func() error{run.tasks, run.chats, run.docs, run.files} {
				if err := step(); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return purged, blobKeys, err
		}
		purged += run.purged
		blobKeys = append(blobKeys, run.blobKeys...)
		if run.left > 0 {
			return purged, blobKeys, nil
		}
	}
}

// purgeBatch is how many tasks, pages and files one write removes at most:
// a trash emptied after a long time, or after a large import was deleted,
// holds up the workspace's other writes no longer than a batch.
const purgeBatch = 100

// purge is one write of purgeTrashOf: the system write to the workspace
// being purged (c), what it has removed so far, and how many more it may.
type purge struct {
	ctx      context.Context
	c        *cx
	cutoff   int64 // what was trashed at or before this goes
	left     int
	purged   int
	blobKeys []string
}

// removed counts one task, page or file removed against the batch.
func (run *purge) removed() {
	run.purged++
	run.left--
}

// errBatchFull ends a step's walk over the trash when the batch is full.
var errBatchFull = errors.New("the batch is full")

// rowsOf names the rows of one table that belong to what is purged: those
// all of its conds select.
type rowsOf struct {
	table string
	conds []store.Cond
}

// rowsIn is the rows of table that all of conds select.
func rowsIn(table string, conds ...store.Cond) rowsOf { return rowsOf{table, conds} }

func (run *purge) delete(rows ...rowsOf) error {
	for _, r := range rows {
		if _, err := run.c.tx.Delete(run.ctx, r.table, r.conds...); err != nil {
			return err
		}
	}
	return nil
}

// unindex takes what is removed out of search: a task or page, and the
// comments and decisions on it, which trashing it left there.
func (run *purge) unindex(entityIDs []string) error {
	for _, id := range entityIDs {
		if err := run.c.tx.Unindex(run.ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// attachments removes the attachments that match and, as removing one
// does, puts in the trash each file nothing shows any more. The files step
// removes it from there once its time is up; until then an attachment of
// it that is itself in the trash can still bring it back.
func (run *purge) attachments(cond store.Cond) error {
	var ats []core.Attachment
	if err := run.c.tx.List(run.ctx, &ats, store.Where(cond)); err != nil {
		return err
	}
	if err := run.delete(rowsIn("attachments", cond)); err != nil {
		return err
	}
	for _, at := range ats {
		shown, err := run.c.fileUses(at.FileID)
		if err != nil {
			return err
		}
		if shown > 0 {
			continue
		}
		if _, err := run.c.tx.Update(run.ctx, "files", map[string]any{"deleted_at": run.c.at}, store.Eq("id", at.FileID), store.Live); err != nil {
			return err
		}
	}
	return nil
}

// tasks removes tasks trashed before the cutoff with everything on them,
// the hand-offs of each among it.
func (run *purge) tasks() error {
	err := run.tasksOf(store.TaskFilter{InTrash: true})
	if errors.Is(err, errBatchFull) {
		return nil
	}
	return err
}

// handoffs removes the hand-offs that match, and the inbox items they
// made, saying so on their chats.
func (run *purge) handoffs(cond store.Cond) error {
	tx := run.c.tx
	var rows []core.Handoff
	if err := tx.List(run.ctx, &rows, store.Where(cond)); err != nil {
		return err
	}
	for _, h := range rows {
		if err := run.delete(rowsIn("notifications", store.Eq("entity_id", h.ID)), rowsIn("handoffs", store.Eq("id", h.ID))); err != nil {
			return err
		}
		var chat core.Chat
		if found, err := store.Find(run.ctx, tx, &chat, store.Eq("thread_id", h.ThreadID)); err != nil || !found {
			if err != nil {
				return err
			}
			continue
		}
		if err := run.c.emitDeleted("handoff", h.ID, inChat(chat)); err != nil {
			return err
		}
	}
	return nil
}

// thread removes what is said on thread th: its runs (their tokens,
// transcripts and the records of their reports with them; what they
// wrote elsewhere stays, no longer of a run), sessions, decisions,
// messages, the files shown there, its inbox items and the hand-offs it
// is a chat's end of. Its owner and the thread row stay, for the caller.
// It returns the ids search held of what it said.
func (run *purge) thread(th core.ThreadID) ([]string, error) {
	tx := run.c.tx
	// A chat's merges stay with their source and let go of it: an approved
	// one of its decision and the chat together (G28), a run's of the run
	// and the chat; its approvals go (design note v3.2, 2.9).
	if _, err := tx.Update(run.ctx, "operation_merges", map[string]any{"chat_thread_id": nil, "decision_id": nil}, store.Eq("chat_thread_id", th),
		store.Eq("origin", core.OpByApproval)); err != nil {
		return nil, err
	}
	if err := run.delete(rowsIn("merge_approvals", store.Eq("thread_id", th))); err != nil {
		return nil, err
	}
	if _, err := tx.Update(run.ctx, "operation_merges", map[string]any{"chat_thread_id": nil, "run_id": nil}, store.Eq("chat_thread_id", th)); err != nil {
		return nil, err
	}
	var runs []core.Run
	if err := tx.List(run.ctx, &runs, store.Where(store.Eq("thread_id", th))); err != nil {
		return nil, err
	}
	if len(runs) > 0 {
		ids := make([]string, len(runs))
		for i, r := range runs {
			ids[i] = r.ID
		}
		if err := run.delete(rowsIn("api_tokens", store.In("run_id", ids)), rowsIn("changes", store.In("ref", ids)),
			rowsIn("run_items", store.In("run_id", ids)), rowsIn("run_transcripts", store.In("run_id", ids)), rowsIn("run_sources", store.In("run_id", ids))); err != nil {
			return nil, err
		}
		for _, col := range []struct{ table, col string }{{"messages", "run_id"}, {"handoffs", "run_id"}, {"notifications", "run_id"},
			{"runs", "continues_run"}, {"runs", "retry_of"}} {
			if _, err := tx.Update(run.ctx, col.table, map[string]any{col.col: nil}, store.In(col.col, ids), store.Ne("thread_id", th)); err != nil {
				return nil, err
			}
		}
	}
	var ds []core.Decision
	if err := tx.List(run.ctx, &ds, store.Where(store.Eq("thread_id", th))); err != nil {
		return nil, err
	}
	var messages []core.Message
	if err := tx.List(run.ctx, &messages, store.Where(store.Eq("thread_id", th))); err != nil {
		return nil, err
	}
	var said []string
	for _, d := range ds {
		said = append(said, d.ID)
	}
	for _, cm := range messages {
		said = append(said, cm.ID)
	}
	if err := run.attachments(store.Eq("thread_id", th)); err != nil {
		return nil, err
	}
	if err := run.handoffs(store.Eq("thread_id", th)); err != nil {
		return nil, err
	}
	if err := run.delete(rowsIn("notifications", store.Eq("thread_id", th)), rowsIn("messages", store.Eq("thread_id", th))); err != nil {
		return nil, err
	}
	// What elsewhere mentions a decision of the thread (decision:<id>)
	// mentions nothing any more. A message is not one a mention names.
	if len(ds) > 0 {
		decided := make([]string, len(ds))
		for i, d := range ds {
			decided[i] = d.ID
		}
		if err := run.delete(rowsIn("refs", store.Eq("to_type", "decision"), store.In("to_id", decided))); err != nil {
			return nil, err
		}
	}
	for _, d := range ds {
		if _, err := tx.Update(run.ctx, "decisions", map[string]any{"recommended_option_id": nil, "picked_option_id": nil}, store.Eq("id", d.ID)); err != nil {
			return nil, err
		}
		if err := run.delete(rowsIn("decision_options", store.Eq("decision_id", d.ID))); err != nil {
			return nil, err
		}
	}
	err := run.delete(rowsIn("decisions", store.Eq("thread_id", th)), rowsIn("runs", store.Eq("thread_id", th)), rowsIn("agent_sessions", store.Eq("thread_id", th)))
	return said, err
}

// tasksOf removes the tasks f selects, trashed before the cutoff.
func (run *purge) tasksOf(f store.TaskFilter) error {
	tx := run.c.tx
	return run.c.eachTask(f, func(t core.Task) error {
		if t.DeletedAt > run.cutoff {
			return nil
		}
		if run.left == 0 {
			return errBatchFull
		}
		said, err := run.thread(t.ThreadID)
		if err != nil {
			return err
		}
		if err := run.unindex(append(said, t.ID)); err != nil {
			return err
		}
		if _, err := tx.Update(run.ctx, "tasks", map[string]any{"parent_id": ""}, store.Eq("parent_id", t.ID)); err != nil {
			return err
		}
		if err := run.handoffs(store.Eq("task_id", t.ID)); err != nil {
			return err
		}
		// The merge decisions asked of its trees go with it (2.7).
		var trees []core.Worktree
		if err := tx.List(run.ctx, &trees, store.Where(store.Eq("task_id", t.ID))); err != nil {
			return err
		}
		var treeIDs []string
		for _, w := range trees {
			treeIDs = append(treeIDs, w.ID)
		}
		if len(treeIDs) > 0 {
			if err := run.c.closeMergeDecisions(store.In("worktree_id", treeIDs), "gone"); err != nil {
				return err
			}
		}
		// Its trees, all ended, and its operations, all ended, are kept
		// without it, with their source (design note v3.2, 2.9).
		for _, table := range []string{"worktrees", "operations"} {
			if _, err := tx.Update(run.ctx, table, map[string]any{"task_id": nil}, store.Eq("task_id", t.ID)); err != nil {
				return err
			}
		}
		if err := run.delete(rowsIn("task_labels", store.Eq("task_id", t.ID)), rowsIn("task_relations", store.Eq("task_id", t.ID)), rowsIn("task_relations", store.Eq("related_task_id", t.ID)),
			rowsIn("task_links", store.Eq("task_id", t.ID)), rowsIn("watchers", store.Eq("subject_type", core.ThreadTask), store.Eq("subject_id", t.ID)),
			rowsIn("refs", store.Eq("from_scope_type", core.ThreadTask), store.Eq("from_scope_id", t.ID)), rowsIn("refs", store.Eq("to_type", core.ThreadTask), store.Eq("to_id", t.ID)),
			rowsIn("tasks", store.Eq("id", t.ID)),
			rowsIn("threads", store.Eq("id", t.ThreadID))); err != nil {
			return err
		}
		if err := run.c.emit(event{seq: run.c.tx.NextSeq(), typ: "task.deleted", entity: "task", entityID: t.ID, place: inTask(t),
			data: core.EventData{ID: t.ID, Gone: true, ThreadID: t.ThreadID}}); err != nil {
			return err
		}
		run.removed()
		return nil
	})
}

// chats removes chats trashed before the cutoff with everything said in
// them.
func (run *purge) chats() error {
	if run.left == 0 {
		return nil
	}
	var chats []core.Chat
	if err := run.c.tx.List(run.ctx, &chats, store.Q{Where: []store.Cond{store.NotNull("deleted_at"), store.Lte("deleted_at", run.cutoff)}, Order: "id", Limit: run.left}); err != nil {
		return err
	}
	for _, ch := range chats {
		if _, err := run.thread(ch.ThreadID); err != nil {
			return err
		}
		if err := run.delete(rowsIn("watchers", store.Eq("subject_type", core.ThreadChat), store.Eq("subject_id", ch.ID)),
			rowsIn("refs", store.Eq("from_scope_type", core.ThreadChat), store.Eq("from_scope_id", ch.ID)), rowsIn("refs", store.Eq("to_type", core.ThreadChat), store.Eq("to_id", ch.ID)),
			rowsIn("chats", store.Eq("id", ch.ID)), rowsIn("threads", store.Eq("id", ch.ThreadID))); err != nil {
			return err
		}
		if err := run.c.emit(event{seq: run.c.tx.NextSeq(), typ: "chat.deleted", entity: "chat", entityID: string(ch.ID), place: inChat(ch),
			data: core.EventData{ID: string(ch.ID), Gone: true, ThreadID: ch.ThreadID}}); err != nil {
			return err
		}
		if ch.ProjectID == "" {
			hold, err := heldBy(run.ctx, run.c.tx.Install())
			if err != nil {
				return err
			}
			if hold.HostID != "" {
				args, err := json.Marshal(seam.ChatFolderArgs{Thread: string(ch.ThreadID)})
				if err != nil {
					return err
				}
				if err := run.c.tx.Insert(run.ctx, core.HostRequest{
					ID: id.New(), Kind: core.RequestChatFolder, Args: args,
					Binding: hold.Binding, State: core.RequestOpen, AskedAt: run.c.at,
				}); err != nil {
					return err
				}
			}
		}
		run.removed()
	}
	return nil
}

// docs removes pages trashed before the cutoff with everything in them.
func (run *purge) docs() error {
	tx := run.c.tx
	if run.left == 0 {
		return nil
	}
	var docs []core.Doc
	if err := tx.List(run.ctx, &docs, store.Q{Where: []store.Cond{store.NotNull("deleted_at"), store.Lte("deleted_at", run.cutoff)}, Limit: run.left}); err != nil {
		return err
	}
	for _, doc := range docs {
		if _, err := tx.Update(run.ctx, "docs", map[string]any{"parent_id": ""}, store.Eq("parent_id", doc.ID)); err != nil {
			return err
		}
		// The files shown on the page and in its thread, the thread's
		// messages and runs with them.
		said, err := run.thread(doc.ThreadID)
		if err != nil {
			return err
		}
		if err := run.unindex(append(said, doc.ID)); err != nil {
			return err
		}
		// A repository whose files the page mirrored is mirrored nowhere
		// now, whether or not its source was deleted first.
		var sources []core.DocSource
		if err := tx.List(run.ctx, &sources, store.Where(store.Eq("root_doc_id", doc.ID))); err != nil {
			return err
		}
		for _, src := range sources {
			if _, err := tx.Update(run.ctx, "docs", map[string]any{"source_id": "", "source_path": "", "source_hash": ""}, store.Eq("source_id", src.ID)); err != nil {
				return err
			}
			if err := run.delete(rowsIn("doc_sources", store.Eq("id", src.ID))); err != nil {
				return err
			}
			// Told only to those who may see the page, as its own removal is.
			if err := run.c.emit(event{seq: tx.NextSeq(), typ: "source.deleted", entity: "source", entityID: src.ID, place: inDoc(doc), audience: docAudience(doc),
				data: core.EventData{ID: src.ID, Gone: true}}); err != nil {
				return err
			}
		}
		if err := run.delete(rowsIn("doc_blocks", store.Eq("doc_id", doc.ID)), rowsIn("doc_versions", store.Eq("doc_id", doc.ID)),
			rowsIn("db_properties", store.Eq("database_id", doc.ID)), rowsIn("db_views", store.Eq("database_id", doc.ID)),
			rowsIn("watchers", store.Eq("subject_type", core.ThreadDoc), store.Eq("subject_id", doc.ID)),
			rowsIn("refs", store.Eq("from_scope_type", core.ThreadDoc), store.Eq("from_scope_id", doc.ID)), rowsIn("refs", store.Eq("to_type", core.ThreadDoc), store.Eq("to_id", doc.ID)),
			rowsIn("docs", store.Eq("id", doc.ID)),
			rowsIn("threads", store.Eq("id", doc.ThreadID))); err != nil {
			return err
		}
		if err := run.c.emit(event{seq: tx.NextSeq(), typ: "doc.deleted", entity: "doc", entityID: doc.ID, place: inDoc(doc), audience: docAudience(doc), data: core.EventData{ID: doc.ID, Gone: true, ThreadID: doc.ThreadID}}); err != nil {
			return err
		}
		run.removed()
	}
	return nil
}

// files removes trashed files nothing shows any more, and keeps their
// storage keys for the caller.
func (run *purge) files() error {
	// A page of them at a time, by id: those still shown stay in the trash
	// and are passed over again by each write.
	for after := ""; run.left > 0; {
		var page []core.File
		if err := run.c.tx.List(run.ctx, &page, store.Q{Where: []store.Cond{store.NotNull("deleted_at"), store.Lte("deleted_at", run.cutoff), store.Gt("id", after)},
			Order: "id", Limit: purgeBatch}); err != nil {
			return err
		}
		if err := run.filesOf(page); err != nil || len(page) < purgeBatch {
			return err
		}
		after = page[len(page)-1].ID
	}
	return nil
}

// filesOf removes those of files nothing shows, as many as the batch has
// room for.
func (run *purge) filesOf(files []core.File) error {
	for _, f := range files {
		if run.left == 0 {
			return nil
		}
		used, err := run.c.fileUses(f.ID)
		if err != nil {
			return err
		}
		if used > 0 {
			continue
		}
		if err := run.delete(rowsIn("attachments", store.Eq("file_id", f.ID)), rowsIn("files", store.Eq("id", f.ID))); err != nil {
			return err
		}
		run.blobKeys = append(run.blobKeys, f.StorageKey)
		if f.PreviewKey != "" {
			run.blobKeys = append(run.blobKeys, f.PreviewKey)
		}
		run.removed()
	}
	return nil
}

// errBroughtBack is a workspace PurgeWorkspaces picked that was brought
// back before its write: it is left as it is.
var errBroughtBack = errors.New("brought back since it was picked")

// PurgeWorkspaces removes for good the workspaces deleted more than keep
// ago: every row that belongs to them, and returns the prefixes under which
// their files are stored. Each goes in a transaction of its own: one that
// fails is rolled back and reported, and the others go all the same.
func (e *Engine) PurgeWorkspaces(ctx context.Context, keep time.Duration) (prefixes []string, err error) {
	cutoff := e.now().Add(-keep).UnixMilli()
	var wss []core.Workspace
	if err := e.st.List(ctx, &wss, store.Where(store.NotNull("deleted_at"), store.Lt("deleted_at", cutoff))); err != nil {
		return nil, err
	}
	tables := store.Tables()
	var failed []error
	for _, ws := range wss {
		err := e.st.Atomic(ctx, func(db store.DB) error {
			// The workspace may have been brought back since it was picked:
			// it is checked again, and its row locked so that bringing it
			// back now waits for this write and finds it gone.
			still, err := db.Update(ctx, "workspaces", map[string]any{"deleted_at": ws.DeletedAt}, store.Eq("id", ws.ID), store.NotNull("deleted_at"), store.Lt("deleted_at", cutoff))
			if err != nil {
				return err
			}
			if still == 0 {
				return errBroughtBack
			}
			// Its invitations are install-level rows (a link is opened
			// before anyone signs in) that name it and the member, perhaps
			// one of its agents, who made them.
			if _, err := db.Delete(ctx, "invites", store.Eq("workspace_id", ws.ID)); err != nil {
				return err
			}
			if _, err := db.Delete(ctx, "account_api_keys", store.Eq("workspace_id", ws.ID)); err != nil {
				return err
			}
			// Its merges let go of their decisions and chats together
			// (G28) before either goes, in the thread purge's order: an
			// approved one first, then its approvals, which name the asks'
			// chats, then every other (S13); and the host's requests that
			// name it go (design note v3.2, 2.9).
			if _, err := db.Update(ctx, "operation_merges", map[string]any{"chat_thread_id": nil, "decision_id": nil},
				store.Eq("workspace_id", ws.ID), store.Eq("origin", core.OpByApproval)); err != nil {
				return err
			}
			if _, err := db.Delete(ctx, "merge_approvals", store.Eq("workspace_id", ws.ID)); err != nil {
				return err
			}
			if _, err := db.Update(ctx, "operation_merges", map[string]any{"chat_thread_id": nil, "run_id": nil, "decision_id": nil},
				store.Eq("workspace_id", ws.ID)); err != nil {
				return err
			}
			if err := db.Install().ForgetWorkspace(ctx, ws.ID); err != nil {
				return err
			}
			// Children before parents: the reverse of the order a restore loads in.
			for _, t := range slices.Backward(tables) {
				if t.Global || t.Name == "workspaces" {
					continue
				}
				if _, err := db.Delete(ctx, t.Name, store.Eq("workspace_id", ws.ID)); err != nil {
					return fmt.Errorf("%s: %w", t.Name, err)
				}
			}
			// Its workspace-owned API-key accounts are gone once its members and runs are.
			if _, err := db.Delete(ctx, "accounts", store.Eq("workspace_id", ws.ID)); err != nil {
				return err
			}
			// Its agents are accounts of this workspace only.
			if _, err := db.Delete(ctx, "users", store.Eq("workspace_id", ws.ID), store.Eq("kind", core.KindAgent)); err != nil {
				return err
			}
			if err := db.UnindexWorkspace(ctx, ws.ID); err != nil {
				return err
			}
			_, err = db.Delete(ctx, "workspaces", store.Eq("id", ws.ID))
			return err
		})
		switch {
		case errors.Is(err, errBroughtBack):
			continue
		case err != nil:
			failed = append(failed, fmt.Errorf("removing workspace %s for good: %w", ws.Slug, err))
			continue
		}
		prefixes = append(prefixes, ws.ID+"/")
	}
	return prefixes, errors.Join(failed...)
}

// restoredUnderPrivate makes a page set back from a backup private the
// same way as the page it is under, when that is private (underPrivate),
// and passes its new readers down to the pages under it that had its old
// ones. The page is told of afterwards, with its row as it then is.
func (c *cx) restoredUnderPrivate(doc *core.Doc) error {
	if doc.ParentID == "" {
		return nil
	}
	var parent core.Doc
	if there, err := store.Find(c.ctx, c.tx, &parent, store.Eq("id", doc.ParentID)); !there {
		return err // nil when the parent is gone: the page is under nothing
	}
	was := *doc
	if !underPrivate(doc, parent, "") || sameReaders(was, *doc) {
		return nil
	}
	if _, err := c.tx.Update(c.ctx, "docs", map[string]any{"owner_id": doc.OwnerID, "shared_with": doc.SharedWith}, store.Eq("id", doc.ID)); err != nil {
		return err
	}
	return c.passReadersDown(was, *doc)
}

// RestoreFromBackup sets a task or a page (kind "task" or "doc", with that
// id) back as a backup has it, and tells the feed, in one write: setBack
// writes the item's rows from the archive, and when it or anything after
// it fails, nothing of the restore is kept. The rows get new positions in
// the feed, so every copy that compares positions takes them as the newest
// state, and an open editor gets the page's text as it stands now. A page
// set back under a page that has been made private since is made private
// the same way, as a page moved there is, with the pages under it that
// shared its readers. Its comment threads on words are where the text set
// back marks them, and those it does not mark (started since) are
// detached, as when an edit takes their words out. The task or page, and
// the comments and decisions on it, are put in search as they now are.
func (e *Engine) RestoreFromBackup(ctx context.Context, workspaceID, kind, id string, setBack func(store.Tx) error) error {
	var owner core.Member
	if err := e.st.In(workspaceID).Get(ctx, &owner, store.Eq("role", string(core.RoleOwner)), store.Null("removed_at")); err != nil {
		return err
	}
	return e.System(ctx, workspaceID, owner.UserID, func(sys *Sys) error {
		tx := sys.Tx()
		if err := setBack(tx); err != nil {
			return err
		}
		next := tx.Seq() + 1 // the position the next event takes
		if kind == "task" {
			if _, err := tx.Update(ctx, "tasks", map[string]any{"updated_seq": next, "activity_seq": next}, store.Eq("id", id)); err != nil {
				return err
			}
			var t core.Task
			if err := tx.Get(ctx, &t, store.Eq("id", id)); err != nil {
				return err
			}
			if err := sys.c.emit(event{seq: tx.NextSeq(), typ: "task.restored", entity: "task", entityID: t.ID, place: inTask(t),
				data: core.EventData{Row: t, Key: &t.Key, FromBackup: true}}); err != nil {
				return err
			}
			if _, err := sys.c.link("task", t.ID, "task", t.ID, t.Title+"\n"+t.Description); err != nil {
				return err
			}
			return sys.c.reindexTask(t)
		}
		if _, err := tx.Update(ctx, "docs", map[string]any{"updated_seq": next, "content_seq": next + 1}, store.Eq("id", id)); err != nil {
			return err
		}
		if _, err := tx.Update(ctx, "doc_blocks", map[string]any{"updated_seq": next + 1}, store.Eq("doc_id", id)); err != nil {
			return err
		}
		var doc core.Doc
		if err := tx.Get(ctx, &doc, store.Eq("id", id)); err != nil {
			return err
		}
		if err := sys.c.restoredUnderPrivate(&doc); err != nil {
			return err
		}
		if err := sys.c.emit(event{seq: tx.NextSeq(), typ: "doc.restored", entity: "doc", entityID: doc.ID, place: inDoc(doc), audience: docAudience(doc),
			data: core.EventData{Row: doc, FromBackup: true}}); err != nil {
			return err
		}
		var all []core.Block
		if err := tx.List(ctx, &all, store.Q{Where: []store.Cond{store.Eq("doc_id", doc.ID)}, Order: "rank"}); err != nil {
			return err
		}
		live, gone := []core.Block{}, []string{}
		for _, b := range all {
			if b.DeletedAt != 0 {
				gone = append(gone, b.ID)
			} else {
				live = append(live, b)
			}
		}
		if err := sys.c.emit(event{seq: tx.NextSeq(), typ: "doc.edited", entity: "doc", entityID: doc.ID, place: inDoc(doc), audience: docAudience(doc),
			data: core.EventData{ID: doc.ID, Blocks: &live, Deleted: gone, FromBackup: true,
				Changes: map[string]core.FieldChange{"content_seq": {To: next + 1}}}}); err != nil {
			return err
		}
		// The threads on words go where the text set back marks them, and
		// what the page mentions is worked out again from that text.
		rows, err := LoadBlocks(cxLister{sys.c}, doc.ID)
		if err != nil {
			return err
		}
		ed := newEditor(sys.c, doc, rows)
		if err := sys.c.settleMarks(doc, ed); err != nil {
			return err
		}
		if err := sys.c.writeMarks(doc, ed); err != nil {
			return err
		}
		if err := sys.c.afterDocText(doc, ed); err != nil {
			return err
		}
		return sys.c.indexComments(doc.ThreadID, func(cm core.Message) store.SearchDoc { return docCommentEntry(doc, cm) })
	})
}

// reindexTask puts a task as it is now back into search with the comments
// and decisions on it: those in the trash are taken out.
func (c *cx) reindexTask(t core.Task) error {
	if err := c.index(store.SearchDoc{Kind: "task", EntityID: t.ID, ScopeType: "task", ScopeID: t.ID, ProjectID: t.ProjectID,
		Title: t.Key + " " + t.Title, Body: t.Description}); err != nil {
		return err
	}
	if err := c.indexComments(t.ThreadID, func(cm core.Message) store.SearchDoc { return taskCommentEntry(t, cm) }); err != nil {
		return err
	}
	var decisions []core.Decision
	if err := c.tx.List(c.ctx, &decisions, store.Where(store.Eq("thread_id", t.ThreadID))); err != nil {
		return err
	}
	for _, d := range decisions {
		if d.DeletedAt != 0 {
			if err := c.tx.Unindex(c.ctx, d.ID); err != nil {
				return err
			}
			continue
		}
		if err := c.loadOptions(&d); err != nil {
			return err
		}
		if err := c.index(store.SearchDoc{Kind: "decision", EntityID: d.ID, ScopeType: "task", ScopeID: t.ID, ProjectID: t.ProjectID,
			Title: d.Question, Body: decisionText(d.Details, d.Options)}); err != nil {
			return err
		}
	}
	return nil
}

// indexComments puts the comments in thread th (a task's, a page's) in
// search as they are now, each as entry makes it: those in the trash are
// taken out.
func (c *cx) indexComments(th core.ThreadID, entry func(core.Message) store.SearchDoc) error {
	var comments []core.Message
	if err := c.tx.List(c.ctx, &comments, store.Where(store.Eq("thread_id", th))); err != nil {
		return err
	}
	for _, cm := range comments {
		var err error
		if cm.DeletedAt != 0 {
			err = c.tx.Unindex(c.ctx, cm.ID)
		} else {
			err = c.index(entry(cm))
		}
		if err != nil {
			return err
		}
	}
	return nil
}
