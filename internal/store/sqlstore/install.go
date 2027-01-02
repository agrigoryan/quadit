// The typed install methods of the agents (store.Install, the design
// note's 3.13): plain statements on the install's rows, with the row locks
// Postgres needs named in each. On SQLite the single writer serializes
// every transaction, and a lock clause is left out.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// install is a conn's store.Install: the same transaction, never limited
// to the conn's workspace.
type install struct{ r runner }

// Install is c's typed view of the install's rows of the agents.
func (c conn) Install() store.Install { return install{r: c.runner} }

// lock is the row lock clause of a read on Postgres ("FOR SHARE", "FOR
// UPDATE"); nothing on SQLite.
func (in install) lock(clause string) string {
	if in.r.dialect.Name == "postgres" {
		return " " + clause
	}
	return ""
}

// list runs a SELECT of T's columns (as alias.col when alias is set)
// followed by rest, and returns its rows.
func list[T any](ctx context.Context, in install, alias, rest string, args ...any) ([]T, error) {
	m, err := metaOf(reflect.TypeFor[T]())
	if err != nil {
		return nil, err
	}
	cols := m.cols
	if alias != "" {
		cols = alias + "." + strings.ReplaceAll(m.cols, ", ", ", "+alias+".")
	}
	rows, err := in.r.query(ctx, "SELECT "+cols+" "+rest, args...)
	if err != nil {
		return nil, err
	}
	var out []T
	if err := scanAll(rows, m, reflect.ValueOf(&out).Elem()); err != nil {
		return nil, err
	}
	return out, nil
}

func (in install) EnsureInstallRows(ctx context.Context, enabled bool, now int64) error {
	for _, program := range core.Programs {
		if _, err := in.r.exec(ctx, `INSERT INTO programs (program) VALUES (?) ON CONFLICT DO NOTHING`, program); err != nil {
			return err
		}
		var n int
		if err := in.r.row(ctx, `SELECT COUNT(*) FROM host_logins WHERE program = ?`, program).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		account := id.New()
		if _, err := in.r.exec(ctx, `INSERT INTO accounts (id, kind, program, created_at) VALUES (?, ?, ?, ?)`,
			account, core.AccountHostLogin, program, now); err != nil {
			return err
		}
		if _, err := in.r.exec(ctx, `INSERT INTO host_logins (account_id, program) VALUES (?, ?)`, account, program); err != nil {
			return err
		}
	}
	if _, err := in.r.exec(ctx, `INSERT INTO agent_settings (id, enabled, setup, updated_at) VALUES (1, ?, ?, ?) ON CONFLICT DO NOTHING`,
		enabled, core.SetupDefault, now); err != nil {
		return err
	}
	_, err := in.r.exec(ctx, `INSERT INTO agent_hold (id) VALUES (1) ON CONFLICT DO NOTHING`)
	return err
}

// readHold reads the hold with the lock clause given.
func (in install) readHold(ctx context.Context, lock string) (core.AgentHold, error) {
	holds, err := list[core.AgentHold](ctx, in, "", "FROM agent_hold WHERE id = 1"+in.lock(lock))
	if err != nil {
		return core.AgentHold{}, err
	}
	if len(holds) == 0 {
		return core.AgentHold{}, &store.NotFoundError{What: "hold"}
	}
	return holds[0], nil
}

func (in install) HoldRead(ctx context.Context, share bool) (core.AgentHold, error) {
	if share {
		return in.readHold(ctx, "FOR SHARE")
	}
	return in.readHold(ctx, "")
}

func (in install) HoldTake(ctx context.Context, host string, clock func() int64) (core.AgentHold, bool, error) {
	if !looksUUID(host) {
		return core.AgentHold{}, false, fmt.Errorf("store: %q is no host's id", host)
	}
	hold, err := in.readHold(ctx, "FOR UPDATE")
	if err != nil {
		return hold, false, err
	}
	now := clock() // the lock held: the time of the binding itself
	var res sql.Result
	switch hold.HostID {
	case "":
		// The first take binds. Of an install never bound, it is neither
		// a rebind nor a restore: bound_at 0, no quiet (no earlier holder
		// may still be acting). After a restore, the quiet counts from it.
		bound := now
		if hold.Binding == 0 {
			bound = 0
		}
		res, err = in.r.exec(ctx, `UPDATE agent_hold SET host_id = ?, fence = fence + 1, binding = binding + 1, taken_at = ?, bound_at = ?
			WHERE id = 1 AND host_id IS NULL`, host, now, bound)
	case host:
		res, err = in.r.exec(ctx, `UPDATE agent_hold SET fence = fence + 1, taken_at = ? WHERE id = 1 AND host_id = ?`, now, host)
	default:
		return hold, false, nil
	}
	return in.afterHoldWrite(ctx, hold, res, err)
}

func (in install) HoldOpened(ctx context.Context, fence int64) error {
	_, err := in.r.exec(ctx, `UPDATE agent_hold SET opened_fence = fence WHERE id = 1 AND fence = ?`, fence)
	return err
}

func (in install) HoldRebind(ctx context.Context, seenHost string, seenFence int64, host string, clock func() int64) (core.AgentHold, bool, error) {
	if !looksUUID(host) || !looksUUID(seenHost) {
		return core.AgentHold{}, false, errors.New("store: a rebind names the host seen and its own")
	}
	hold, err := in.readHold(ctx, "FOR UPDATE")
	if err != nil {
		return hold, false, err
	}
	now := clock() // the lock held: the quiet counts from the binding
	res, err := in.r.exec(ctx, `UPDATE agent_hold SET host_id = ?, fence = fence + 1, binding = binding + 1, taken_at = ?, bound_at = ?
		WHERE id = 1 AND host_id = ? AND fence = ?`, host, now, now, seenHost, seenFence)
	return in.afterHoldWrite(ctx, hold, res, err)
}

// afterHoldWrite is the hold after a conditional write of it: read again
// when the write took (true), as it was when it did not.
func (in install) afterHoldWrite(ctx context.Context, was core.AgentHold, res sql.Result, err error) (core.AgentHold, bool, error) {
	if err != nil {
		return was, false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return was, false, err
	}
	now, err := in.readHold(ctx, "")
	return now, err == nil, err
}

func (in install) LockAccount(ctx context.Context, accountID string) (core.Account, error) {
	if !looksUUID(accountID) {
		return core.Account{}, &store.NotFoundError{What: "account"}
	}
	accounts, err := list[core.Account](ctx, in, "", "FROM accounts WHERE id = ?"+in.lock("FOR UPDATE"), accountID)
	if err != nil {
		return core.Account{}, err
	}
	if len(accounts) == 0 {
		return core.Account{}, &store.NotFoundError{What: "account"}
	}
	return accounts[0], nil
}

func (in install) Occupancy(ctx context.Context, binding int64) (int, error) {
	var n int
	err := in.r.row(ctx, `SELECT COUNT(*) FROM runs WHERE binding = ? AND claimed_at IS NOT NULL AND reaped_at IS NULL`, binding).Scan(&n)
	return n, err
}

func (in install) GrantWorkspaces(ctx context.Context, binding int64) ([]store.WorkspaceQueue, error) {
	rows, err := in.r.query(ctx, `SELECT w.id,
		(SELECT COUNT(*) FROM runs r WHERE r.workspace_id = w.id AND r.binding = ? AND r.claimed_at IS NOT NULL AND r.reaped_at IS NULL) AS running
		FROM workspaces w
		JOIN workspace_agents wa ON wa.workspace_id = w.id
		WHERE w.deleted_at IS NULL AND wa.allowed AND wa.enabled
			AND EXISTS (SELECT 1 FROM runs q WHERE q.workspace_id = w.id AND q.state = ?)
		ORDER BY running ASC, w.id ASC`, binding, core.RunRequested)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.WorkspaceQueue
	for rows.Next() {
		var q store.WorkspaceQueue
		if err := rows.Scan(&q.WorkspaceID, &q.Running); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

func (in install) SourceOverlap(ctx context.Context, canonical, commonID, except string) ([]core.ProjectSource, error) {
	parts, ok := pathComponents(canonical)
	if !ok {
		return nil, fmt.Errorf("store: %q is no canonical path", canonical)
	}
	// Every live source with a canonical path or the repository, then the
	// paths compared in Go: component by component, in this system's
	// form (drive letters and backslashes on Windows), case-folded where
	// folders are named without regard to case. An install has few
	// sources.
	where := "retired_at IS NULL AND (canonical <> ''"
	var args []any
	if commonID != "" {
		where += " OR common_id = ?"
		args = append(args, commonID)
	}
	where += ")"
	if looksUUID(except) {
		where += " AND id <> ?"
		args = append(args, except)
	}
	all, err := list[core.ProjectSource](ctx, in, "", "FROM project_sources WHERE "+where+" ORDER BY id", args...)
	if err != nil {
		return nil, err
	}
	var out []core.ProjectSource
	for _, s := range all {
		other, ok := pathComponents(s.Canonical)
		if (commonID != "" && s.CommonID == commonID) || ok && (pathHolds(parts, other, foldPaths) || pathHolds(other, parts, foldPaths)) {
			out = append(out, s)
		}
	}
	return out, nil
}

func (in install) OpenQuarantines(ctx context.Context, binding int64, sources, trees []string) ([]core.Quarantine, error) {
	var conds []string
	var args []any
	for _, ids := range []struct {
		col string
		ids []string
	}{{"source_id", sources}, {"worktree_id", trees}} {
		var some []any
		for _, v := range ids.ids {
			if looksUUID(v) {
				some = append(some, v)
			}
		}
		if len(some) > 0 {
			conds = append(conds, "p."+ids.col+" IN ("+strings.TrimSuffix(strings.Repeat("?, ", len(some)), ", ")+")")
			args = append(args, some...)
		}
	}
	naming := "q.everything"
	if len(conds) > 0 {
		naming = "(q.everything OR EXISTS (SELECT 1 FROM quarantine_places p WHERE p.quarantine_id = q.id AND (" + strings.Join(conds, " OR ") + ")))"
	}
	return list[core.Quarantine](ctx, in, "q", "FROM quarantines q WHERE q.binding = ? AND q.cleared_at IS NULL AND "+naming+" ORDER BY q.since, q.id",
		append([]any{binding}, args...)...)
}

func (in install) OpenSourceRequest(ctx context.Context, projectID string, binding int64) (core.HostRequest, bool, error) {
	if !looksUUID(projectID) {
		return core.HostRequest{}, false, nil
	}
	reqs, err := list[core.HostRequest](ctx, in, "", "FROM host_requests WHERE project_id = ? AND binding = ? AND state = ?", projectID, binding,
		core.RequestOpen)
	if err != nil || len(reqs) == 0 {
		return core.HostRequest{}, false, err
	}
	return reqs[0], true, nil
}

func (in install) ForgetWorkspace(ctx context.Context, workspaceID string) error {
	if !looksUUID(workspaceID) {
		return nil
	}
	_, err := in.r.exec(ctx, `DELETE FROM host_requests WHERE workspace_id = ?`, workspaceID)
	return err
}

func (in install) Pending(ctx context.Context, binding int64, lapse store.Lapse) (store.Pending, error) {
	var p store.Pending
	var err error
	if p.Ending, err = list[core.Run](ctx, in, "", `FROM runs WHERE binding = ? AND claimed_at IS NOT NULL AND reaped_at IS NULL
		AND (state NOT IN ('claimed', 'running') OR stop_requested_at IS NOT NULL OR claim_end = 'give_up' OR fence < ?
			OR (state = 'claimed' AND preparing_at IS NULL AND claimed_at < ?)
			OR (state = 'claimed' AND launched_at IS NULL AND preparing_at < ?)
			OR (state = 'claimed' AND launched_at < ?))
		ORDER BY claimed_at, id`, binding, lapse.Fence, lapse.Claimed, lapse.Preparing, lapse.Launched); err != nil {
		return p, err
	}
	if p.Awaited, err = list[core.Run](ctx, in, "r", `FROM runs r WHERE r.binding = ? AND r.state = 'running' AND r.stop_requested_at IS NULL AND r.reaped_at IS NULL
		AND EXISTS (SELECT 1 FROM notifications n
			WHERE n.user_id = r.agent_id AND n.thread_id = r.thread_id AND n.run_id IS NULL AND n.asked_by = r.asked_by
			AND n.given_at IS NULL)
		ORDER BY r.claimed_at, r.id`, binding); err != nil {
		return p, err
	}
	if p.Behind, err = list[core.Run](ctx, in, "r", `FROM runs r JOIN tasks t ON t.thread_id = r.thread_id JOIN workspace_agents wa ON wa.workspace_id = r.workspace_id
		WHERE r.state = 'requested' AND t.deleted_at IS NULL AND wa.allowed AND wa.enabled
		AND EXISTS (SELECT 1 FROM task_relations x JOIN worktrees w ON w.task_id = x.task_id
			WHERE x.related_task_id = t.id AND x.type = 'blocks' AND w.end_state = ?)
		ORDER BY r.requested_at, r.id`, core.TreeMerged); err != nil {
		return p, err
	}
	if p.Requests, err = list[core.HostRequest](ctx, in, "", "FROM host_requests WHERE binding = ? AND state = ? ORDER BY asked_at, id",
		binding, core.RequestOpen); err != nil {
		return p, err
	}
	if p.Plans, err = list[core.HostLogin](ctx, in, "", `FROM host_logins WHERE signed_in AND sign_in <> ?
		AND plan_wanted_at IS NOT NULL AND (plan_asked_at IS NULL OR plan_asked_at < plan_wanted_at) ORDER BY program`, core.SignInAPIKey); err != nil {
		return p, err
	}
	if p.Sources, err = list[core.ProjectSource](ctx, in, "s", `FROM project_sources s JOIN workspaces w ON w.id = s.workspace_id
		WHERE s.retired_at IS NULL AND w.deleted_at IS NULL AND (s.checked_binding <> ? OR s.answered_seq < s.asked_seq)
		ORDER BY s.set_at, s.id`, binding); err != nil {
		return p, err
	}
	// An operation waits for the last claim on its tree to be reaped: a merge
	// by itself is queued as the run ended, one a person has merged without
	// its review as the reviewer is stopped, and the tree is still the
	// claim's until then. Operations start only in a workspace allowed and
	// switched on.
	if p.Operations, err = list[core.Operation](ctx, in, "o", `FROM operations o
		JOIN workspace_agents wa ON wa.workspace_id = o.workspace_id
		WHERE o.binding = ? AND o.state = ? AND wa.allowed AND wa.enabled
		AND NOT EXISTS (SELECT 1 FROM run_sources x JOIN runs r ON r.id = x.run_id AND r.claim_id = x.claim_id
			WHERE x.worktree_id = o.worktree_id AND r.reaped_at IS NULL)
		ORDER BY o.created_at, o.id`, binding, core.OpQueued); err != nil {
		return p, err
	}
	// A clean-up is due on a merged tree that is made (an unknown one
	// waits for a person), with no unreaped claim, no open operation, and
	// not held by its last system removal's refusal for risk with no
	// person's removal after it (3.7, Q21), in a workspace allowed and on.
	p.Cleanups, err = list[core.Worktree](ctx, in, "t", "FROM worktrees t JOIN workspace_agents wa ON wa.workspace_id = t.workspace_id WHERE wa.allowed AND wa.enabled AND "+cleanupDue+" ORDER BY t.ended_at, t.id", cleanupArgs(binding)...)
	return p, err
}

// cleanupDue is the condition of a tree whose clean-up is due (Pending's
// Cleanups), with cleanupArgs.
const cleanupDue = `t.binding = ? AND t.end_state = ? AND t.disk = ?
	AND NOT EXISTS (SELECT 1 FROM run_sources x JOIN runs r ON r.id = x.run_id AND r.claim_id = x.claim_id
		WHERE x.worktree_id = t.id AND r.reaped_at IS NULL)
	AND NOT EXISTS (SELECT 1 FROM operations o WHERE o.worktree_id = t.id AND o.state IN (?, ?, ?))
	AND NOT EXISTS (SELECT 1 FROM operations o WHERE o.worktree_id = t.id AND o.kind = ? AND o.origin = ? AND o.state = ?
		AND o.outcome IN (?, ?, ?, ?)
		AND NOT EXISTS (SELECT 1 FROM operations q WHERE q.worktree_id = t.id AND q.kind = ? AND q.origin = ? AND q.created_at > o.created_at))`

func cleanupArgs(binding int64) []any {
	return []any{binding, core.TreeMerged, core.DiskMade, core.OpQueued, core.OpRunning, core.OpUnresolved,
		core.OpRemove, core.OpBySystem, core.OpFailed, "needs_confirmation", "too_large", "unsafe", "branch_checked_out",
		core.OpRemove, core.OpByPerson}
}

func (in install) CleanupDue(ctx context.Context, binding int64, treeID string) (core.Worktree, bool, error) {
	if !looksUUID(treeID) {
		return core.Worktree{}, false, nil
	}
	trees, err := list[core.Worktree](ctx, in, "t", "FROM worktrees t JOIN workspace_agents wa ON wa.workspace_id = t.workspace_id WHERE t.id = ? AND wa.allowed AND wa.enabled AND "+cleanupDue, append([]any{treeID}, cleanupArgs(binding)...)...)
	if err != nil || len(trees) == 0 {
		return core.Worktree{}, false, err
	}
	return trees[0], true, nil
}

func (in install) MergedInto(ctx context.Context, sourceID, base string, limit int) ([]core.Operation, []core.OperationMerge, error) {
	if !looksUUID(sourceID) {
		return nil, nil, nil
	}
	const of = `FROM operations o JOIN operation_merges m ON m.operation_id = o.id
		WHERE m.source_id = ? AND m.base = ? AND o.kind = ? AND o.state = ? AND o.outcome IN (?, ?, ?)`
	args := []any{sourceID, base, core.OpMerge, core.OpDone, "merged_pushed", "merged_not_pushed", "merged_push_unknown", limit}
	ops, err := list[core.Operation](ctx, in, "o", of+" ORDER BY o.ended_at DESC, o.id DESC LIMIT ?", args...)
	if err != nil {
		return nil, nil, err
	}
	merges, err := list[core.OperationMerge](ctx, in, "m", of+" ORDER BY o.ended_at DESC, o.id DESC LIMIT ?", args...)
	return ops, merges, err
}

// The cursor of Recovery: the operations' part, then the trees'.
const recoveringOps, recoveringTrees = "op:", "tree:"

func (in install) Recovery(ctx context.Context, binding int64, cursor string, limit int) (store.RecoveryPage, error) {
	var page store.RecoveryPage
	if limit < 1 {
		limit = 50
	}
	// after is the condition of the rows after the cursor's id, if any.
	after := func(col, id string) (string, []any) {
		if !looksUUID(id) {
			return "", nil
		}
		return " AND " + col + " > ?", []any{id}
	}
	if !strings.HasPrefix(cursor, recoveringTrees) {
		cond, args := after("id", strings.TrimPrefix(cursor, recoveringOps))
		ops, err := list[core.Operation](ctx, in, "", fmt.Sprintf("FROM operations WHERE binding = ? AND state = ?%s ORDER BY id LIMIT %d",
			cond, limit+1), append([]any{binding, core.OpRunning}, args...)...)
		if err != nil {
			return page, err
		}
		if len(ops) > limit {
			ops = ops[:limit]
			page.Next = recoveringOps + ops[len(ops)-1].ID
		}
		for _, op := range ops {
			r := store.Recovering{Operation: op}
			if r.Steps, err = list[core.OperationStep](ctx, in, "", "FROM operation_steps WHERE operation_id = ? ORDER BY n", op.ID); err != nil {
				return page, err
			}
			invs, err := list[core.Inventory](ctx, in, "", "FROM inventories WHERE operation_id = ?", op.ID)
			if err != nil {
				return page, err
			}
			if len(invs) > 0 {
				r.Inventory = &invs[0]
			}
			page.Operations = append(page.Operations, r)
		}
		if page.Next != "" {
			return page, nil
		}
		cursor = ""
	}
	cond, args := after("t.id", strings.TrimPrefix(cursor, recoveringTrees))
	trees, err := list[core.Worktree](ctx, in, "t", fmt.Sprintf(`FROM worktrees t WHERE t.binding = ? AND t.end_state = ''%s AND (
		(t.disk = ? AND NOT EXISTS (SELECT 1 FROM run_sources x JOIN runs r ON r.id = x.run_id AND r.claim_id = x.claim_id
			WHERE x.worktree_id = t.id AND r.reaped_at IS NULL))
		OR (t.disk = ? AND NOT EXISTS (SELECT 1 FROM operations o WHERE o.worktree_id = t.id AND o.state = ?)))
		ORDER BY t.id LIMIT %d`, cond, limit+1), append(append([]any{binding}, args...), core.DiskMaking, core.DiskUnknown, core.OpUnresolved)...)
	if err != nil {
		return page, err
	}
	if len(trees) > limit {
		trees = trees[:limit]
		page.Next = recoveringTrees + trees[len(trees)-1].ID
	}
	page.Trees = trees
	return page, nil
}

func (in install) Quarantine(ctx context.Context, q core.Quarantine, places []core.QuarantinePlace) (bool, error) {
	open, err := list[core.Quarantine](ctx, in, "", "FROM quarantines WHERE binding = ? AND record = ? AND cleared_at IS NULL", q.Binding, q.Record)
	if err != nil || len(open) > 0 {
		return false, err
	}
	c := conn{runner: in.r}
	if err := c.Insert(ctx, q); err != nil {
		return false, err
	}
	for _, p := range places {
		if err := c.Insert(ctx, p); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (in install) Unquarantine(ctx context.Context, binding int64, record, why, by string, now int64) error {
	_, err := in.r.exec(ctx, `UPDATE quarantines SET cleared_at = ?, cleared_why = ?, cleared_by = ? WHERE binding = ? AND record = ?
		AND cleared_at IS NULL`, now, why, sql.NullString{String: by, Valid: by != ""}, binding, record)
	return err
}

func (in install) InterruptRequests(ctx context.Context, binding, fence, now int64) error {
	_, err := in.r.exec(ctx, `UPDATE host_requests SET state = ?, reason = ?, answered_at = ? WHERE binding = ? AND state = ?
		AND taken_fence > 0 AND taken_fence < ?`, core.RequestRefused, "interrupted", now, binding, core.RequestOpen, fence)
	return err
}

func (in install) AskRequest(ctx context.Context, q core.HostRequest) error {
	return conn{runner: in.r}.Insert(ctx, q)
}

func (in install) Request(ctx context.Context, id string) (core.HostRequest, bool, error) {
	if !looksUUID(id) {
		return core.HostRequest{}, false, nil
	}
	reqs, err := list[core.HostRequest](ctx, in, "", "FROM host_requests WHERE id = ?", id)
	if err != nil || len(reqs) == 0 {
		return core.HostRequest{}, false, err
	}
	return reqs[0], true, nil
}

func (in install) Requests(ctx context.Context, limit int) ([]core.HostRequest, error) {
	return list[core.HostRequest](ctx, in, "", "FROM host_requests ORDER BY asked_at DESC, id DESC LIMIT ?", max(limit, 1))
}

func (in install) ProjectRequest(ctx context.Context, projectID string) (core.HostRequest, bool, error) {
	if !looksUUID(projectID) {
		return core.HostRequest{}, false, nil
	}
	reqs, err := list[core.HostRequest](ctx, in, "", "FROM host_requests WHERE project_id = ? AND kind IN (?, ?, ?) ORDER BY asked_at DESC, id DESC LIMIT 1",
		projectID, core.RequestSourceSet, core.RequestSourceClear, core.RequestSourceRepin)
	if err != nil || len(reqs) == 0 {
		return core.HostRequest{}, false, err
	}
	return reqs[0], true, nil
}

func (in install) TakeRequest(ctx context.Context, id string, binding, fence, now int64) (bool, error) {
	if !looksUUID(id) {
		return false, nil
	}
	res, err := in.r.exec(ctx, `UPDATE host_requests SET taken_fence = ?, taken_at = ? WHERE id = ? AND binding = ? AND state = ? AND taken_fence < ?`,
		fence, now, id, binding, core.RequestOpen, fence)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 1 {
		return n == 1, err
	}
	reqs, err := list[core.HostRequest](ctx, in, "", "FROM host_requests WHERE id = ? AND binding = ? AND state = ? AND taken_fence = ?",
		id, binding, core.RequestOpen, fence)
	return len(reqs) == 1, err
}

func (in install) AnswerRequest(ctx context.Context, id string, fence int64, state, reason string, answer []byte, now int64) (bool, error) {
	var body any
	if len(answer) > 0 {
		body = string(answer)
	}
	res, err := in.r.exec(ctx, `UPDATE host_requests SET state = ?, reason = ?, answer = ?, answered_at = ? WHERE id = ? AND state = ? AND taken_fence = ?`,
		state, reason, body, now, id, core.RequestOpen, fence)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (in install) QuarantinedPlaces(ctx context.Context, binding int64) ([]core.QuarantinePlace, bool, error) {
	var n int
	if err := in.r.row(ctx, `SELECT COUNT(*) FROM quarantines WHERE binding = ? AND cleared_at IS NULL AND everything`, binding).Scan(&n); err != nil {
		return nil, false, err
	}
	places, err := list[core.QuarantinePlace](ctx, in, "p", `FROM quarantine_places p JOIN quarantines q ON q.id = p.quarantine_id
		WHERE q.binding = ? AND q.cleared_at IS NULL ORDER BY p.quarantine_id, p.n`, binding)
	return places, n > 0, err
}

func (in install) Quarantines(ctx context.Context) ([]core.Quarantine, error) {
	return list[core.Quarantine](ctx, in, "", "FROM quarantines WHERE cleared_at IS NULL ORDER BY since, id")
}

func (in install) InUse(ctx context.Context, binding int64, sourceID string, trees []string) (store.InUse, error) {
	var u store.InUse
	if !looksUUID(sourceID) {
		return u, nil
	}
	ids := []any{sourceID}
	for _, t := range trees {
		if looksUUID(t) {
			ids = append(ids, t)
		}
	}
	marks := strings.TrimSuffix(strings.Repeat("?, ", len(ids)), ", ")
	count := func(query string, args ...any) (int, error) {
		var n int
		err := in.r.row(ctx, query, args...).Scan(&n)
		return n, err
	}
	var err error
	if u.Runs, err = count(`SELECT COUNT(DISTINCT r.id) FROM runs r JOIN run_sources x ON x.run_id = r.id AND x.claim_id = r.claim_id
		WHERE r.binding = ? AND r.claimed_at IS NOT NULL AND r.reaped_at IS NULL AND x.source_id = ?`, binding, sourceID); err != nil {
		return u, err
	}
	opArgs := append([]any{core.OpQueued, core.OpRunning, core.OpUnresolved, sourceID}, ids[1:]...)
	treeCond := ""
	if len(ids) > 1 {
		treeCond = " OR worktree_id IN (" + strings.TrimSuffix(strings.Repeat("?, ", len(ids)-1), ", ") + ")"
	}
	// An earlier binding's operation keeps nothing (S26): it ended with it.
	if u.Operations, err = count(`SELECT COUNT(*) FROM operations WHERE binding = ? AND state IN (?, ?, ?) AND (source_id = ?`+treeCond+`)`,
		append([]any{binding}, opArgs...)...); err != nil {
		return u, err
	}
	u.Quarantined, err = count(`SELECT COUNT(DISTINCT q.id) FROM quarantines q WHERE q.binding = ? AND q.cleared_at IS NULL AND (q.everything
		OR EXISTS (SELECT 1 FROM quarantine_places p WHERE p.quarantine_id = q.id AND (p.source_id IN (`+marks+`) OR p.worktree_id IN (`+marks+`))))`,
		append(append([]any{binding}, ids...), ids...)...)
	return u, err
}

func (in install) OpenOperations(ctx context.Context, binding int64) (int, error) {
	var n int
	err := in.r.row(ctx, `SELECT COUNT(*) FROM operations WHERE binding = ? AND state IN (?, ?, ?)`, binding, core.OpQueued, core.OpRunning,
		core.OpUnresolved).Scan(&n)
	return n, err
}

func (in install) PathTaken(ctx context.Context, path string) (bool, error) {
	var n int
	err := in.r.row(ctx, `SELECT COUNT(*) FROM project_sources WHERE path = ? AND retired_at IS NULL`, path).Scan(&n)
	return n > 0, err
}
