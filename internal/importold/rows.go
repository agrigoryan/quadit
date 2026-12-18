// The rule of each table whose rows are looked at one by one (rules in
// tables.go): whether a row comes, and what changes in it, from Quadit
// 0.12.1's form to this version's. A column this version does not have is
// dropped by name, though loading would leave it out anyway: the rule says
// what became of it.

package importold

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/agrigoryan/quadit/internal/backup"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
)

// inChosen says whether a row of a workspace's table is of a workspace
// that comes.
func (im *Import) inChosen(row map[string]any) bool { return im.chosen[str(row, "workspace_id")] != "" }

// workspaceRow: a workspace keeps its sequence, and every event up to it
// counts as sent, so that nothing is sent again (none is carried).
func workspaceRow(im *Import, row map[string]any) bool {
	if im.chosen[str(row, "id")] == "" {
		return false
	}
	row["dispatched_seq"] = row["seq"]
	return true
}

// userRow: nobody answers for an agent any more. A person keeps their
// password; their two-step secret comes only if this install can open it,
// and without it they sign in without a second step.
func userRow(im *Import, row map[string]any) bool {
	id := str(row, "id")
	if !im.people[id] {
		im.report.NotCarried["users"]++
		if str(row, "kind") == core.KindPerson && row["deleted_at"] == nil {
			im.report.PeopleLeft = append(im.report.PeopleLeft, im.who[id])
		}
		return false
	}
	delete(row, "responsible_id")
	if by := str(row, "created_by"); by != "" && !im.people[by] {
		delete(row, "created_by") // the one who made them does not come
		im.report.MakerLeft++
	}
	if im.historyOnly[id] {
		// No longer a member of what comes: they come for what they did
		// there, with no way to sign in.
		for _, col := range []string{"password_hash", "totp_secret", "totp_at"} {
			delete(row, col)
		}
		if row["disabled_at"] == nil {
			row["disabled_at"] = im.now
		}
		im.report.HistoryOnly = append(im.report.HistoryOnly, im.who[id])
		return true
	}
	switch {
	case row["totp_at"] == nil:
		// An enrollment never finished is no two-step sign-in: it starts
		// again.
		delete(row, "totp_secret")
	case im.withoutSecondStep[id]:
		delete(row, "totp_secret")
		delete(row, "totp_at")
		im.report.LeftOut = append(im.report.LeftOut, fmt.Sprintf("the two-step sign-in of %s, with its recovery codes: they sign in without a second step", im.who[id]))
	case str(row, "totp_secret") != "":
		im.report.Sealed++
	}
	if str(row, "kind") == core.KindPerson && row["deleted_at"] == nil {
		im.persons[id] = true
		im.withPassword[id] = str(row, "password_hash") != ""
		im.withTOTP[id] = str(row, "totp_secret") != ""
		im.turnedOff[id] = row["disabled_at"] != nil
		im.admin[id] = row["is_admin"] == true
	}
	return true
}

// memberRow: what served listening, connecting and helping goes. Every
// agent comes suspended, with no program, so nothing starts it; a helper,
// which was made for one task, comes removed.
func memberRow(im *Import, row map[string]any) bool {
	if !im.inChosen(row) {
		return false
	}
	if scope, ok := row["scope"].(map[string]any); ok {
		if types, ok := scope["needs_approval"]; ok {
			scope["needs_approval"] = renameTypes(types)
		}
	}
	helper := str(row, "delegated_by") != ""
	for _, col := range []string{"listening_until", "connected_at", "delegated_by", "delegated_task"} {
		delete(row, col)
	}
	if str(row, "kind") != core.KindAgent {
		return true
	}
	if row["suspended_at"] == nil {
		row["suspended_at"] = im.now
	}
	if row["removed_at"] != nil {
		return true
	}
	agent := fmt.Sprintf("@%s in %s", str(row, "handle"), im.chosen[str(row, "workspace_id")])
	if helper {
		row["removed_at"] = im.now
		im.report.Helpers = append(im.report.Helpers, agent)
	} else {
		im.report.Agents = append(im.report.Agents, agent)
	}
	return true
}

// taskRow: no lease on a task is held. A task that waited on an answer to
// a question no longer open after the import (an approval it closes, for
// one: decisionRow) waits no more.
func taskRow(im *Import, row map[string]any) bool {
	if !im.inChosen(row) {
		return false
	}
	im.ownThread("tasks", row)
	id := str(row, "id")
	if str(row, "lease_holder_id") != "" {
		im.report.LeasesLetGo = append(im.report.LeasesLetGo, im.taskKeys[id])
	}
	delete(row, "lease_holder_id")
	delete(row, "lease_until")
	if im.clearWait[id] {
		im.report.WaitsCleared = append(im.report.WaitsCleared, fmt.Sprintf("%s (waited on %s: %q)", im.taskKeys[id], im.handle(str(row, "waiting_on_id")), str(row, "waiting_on_note")))
		delete(row, "waiting_on_id")
		delete(row, "waiting_on_note")
	}
	// A helper comes removed, and its open tasks come as a removal leaves
	// them: no one's, and waiting on no one.
	if helper := str(row, "assignee_id"); im.helpers[helper] && im.openTask[id] {
		delete(row, "assignee_id")
		im.report.HelperTasks = append(im.report.HelperTasks, fmt.Sprintf("%s (assigned to %s)", im.taskKeys[id], im.handle(helper)))
	}
	if helper := str(row, "waiting_on_id"); im.helpers[helper] {
		delete(row, "waiting_on_id")
		delete(row, "waiting_on_note")
		im.report.HelperTasks = append(im.report.HelperTasks, fmt.Sprintf("%s (waiting on %s)", im.taskKeys[id], im.handle(helper)))
	}
	return true
}

// approvalClosedNote is what an approval still open in the archive says
// once the import closed it.
const approvalClosedNote = "asked before the import; ask again"

// decisionRow: an approval keeps no secret of the change it was for
// (backup.KeepNoSecret), and one still open is closed as not needed. What it
// would have done on approval was a change of the old version, perhaps by
// an agent that no longer runs, so it is asked again rather than run.
// Other open questions stay open.
func decisionRow(im *Import, row map[string]any) bool {
	if !im.inChosen(row) {
		return false
	}
	task := str(row, "task_id")
	th := im.threadOf[rowOf{core.ThreadTask, task}]
	if th == "" {
		im.report.NotCarried["decisions"]++
		return false
	}
	row["thread_id"] = string(th)
	delete(row, "task_id")
	im.inThread("decision", str(row, "id"), th)
	backup.KeepNoSecret(row)
	if str(row, "state") != core.StateOpen {
		return true
	}
	if asked := str(row, "asked_id"); im.helpers[asked] {
		// Nobody answers for a helper that comes removed.
		closeQuestion(im, row, helperClosedNote)
		im.report.Approvals = append(im.report.Approvals, fmt.Sprintf("%s %q in %s, asked of %s", im.taskKeys[task], str(row, "question"),
			im.chosen[str(row, "workspace_id")], im.handle(asked)))
		return true
	}
	if str(row, "kind") != core.DecisionApproval {
		return true
	}
	closeQuestion(im, row, approvalClosedNote)
	im.report.Approvals = append(im.report.Approvals, fmt.Sprintf("%s %q in %s", im.taskKeys[task], str(row, "question"), im.chosen[str(row, "workspace_id")]))
	return true
}

// helperClosedNote is what a question asked of a helper says once the
// import closed it.
const helperClosedNote = "asked of a helper, which the import removed; ask again"

// closeQuestion closes an open question as not needed, at the import, as
// decision.close does.
func closeQuestion(im *Import, row map[string]any, note string) {
	row["state"], row["outcome_note"], row["decided_at"], row["updated_at"] = core.StateNotNeeded, note, im.now, im.now
	for _, col := range []string{"outcome", "decided_by", "unclear_note"} {
		delete(row, col)
	}
}

// handle is how the report names a member: "@handle".
func (im *Import) handle(userID string) string { return "@" + cmp.Or(im.handles[userID], userID) }

// commentRow: a comment comes as a message in the thread of its task,
// page or epic, on what it was on there (a decision, an option, a block:
// its anchor); a plain one is of kind plain, and a result keeps its
// evidence in its extras. It no longer names the session of the old
// runner it was posted from. One on nothing that comes does not come.
func commentRow(im *Import, row map[string]any) bool {
	if !im.inChosen(row) {
		return false
	}
	var th core.ThreadID
	switch {
	case str(row, "task_id") != "":
		th = im.threadOf[rowOf{core.ThreadTask, str(row, "task_id")}]
	case str(row, "doc_id") != "":
		th = im.threadOf[rowOf{core.ThreadDoc, str(row, "doc_id")}]
	default:
		th = im.threadOf[rowOf{core.ThreadEpic, str(row, "epic_id")}]
	}
	if th == "" {
		im.report.NotCarried["comments"]++
		return false
	}
	row["thread_id"] = string(th)
	switch on := str(row, "subject_id"); str(row, "subject_type") {
	case "decision":
		row["decision_id"] = on
	case "decision_option":
		row["decision_id"], row["option_id"] = im.optionDecision[on], on
	case "doc_block":
		row["block_id"] = on
	}
	if k := str(row, "kind"); k == "" || k == "comment" {
		row["kind"] = core.MessagePlain
	}
	if ev := row["evidence"]; ev != nil {
		row["extras"] = map[string]any{"evidence": ev}
	}
	for _, col := range []string{"task_id", "doc_id", "epic_id", "subject_type", "subject_id", "session_id", "evidence"} {
		delete(row, col)
	}
	im.rootAnchor(row)
	im.inThread("comment", str(row, "id"), th)
	return true
}

// anchor is a comment's parent and what it is on.
type anchor struct{ parent, decision, option, block string }

// rootAnchor keeps what comment row is on, and puts a reply on what its
// root, the top of its parents, is on, as a reply made now is: an old
// reply may have kept a block its root's words left since. A reply
// answers its root (threads are one level deep) and has no words of its
// own: those are its root's. The reading pass sees every comment, so the
// writing pass knows every root, wherever it lies in the archive.
func (im *Import) rootAnchor(row map[string]any) {
	if im.anchors == nil {
		im.anchors = map[string]anchor{}
	}
	if _, seen := im.anchors[str(row, "id")]; !seen {
		im.anchors[str(row, "id")] = anchor{parent: str(row, "parent_id"), decision: str(row, "decision_id"), option: str(row, "option_id"), block: str(row, "block_id")}
	}
	if str(row, "parent_id") == "" {
		return
	}
	root, at := str(row, "parent_id"), im.anchors[str(row, "parent_id")]
	for steps := 0; at.parent != "" && steps < len(im.anchors); steps++ {
		next, ok := im.anchors[at.parent]
		if !ok {
			break
		}
		root, at = at.parent, next
	}
	if _, known := im.anchors[root]; !known {
		return // a parent that does not come: the key refuses the reply as before
	}
	row["parent_id"] = root
	for col, v := range map[string]string{"decision_id": at.decision, "option_id": at.option, "block_id": at.block} {
		if v == "" {
			delete(row, col)
		} else {
			row[col] = v
		}
	}
	delete(row, "quote")
	delete(row, "detached_at")
}

// rowOf names a row of the old archive by its kind (task, doc, epic,
// comment, decision) and its id.
type rowOf struct{ kind, id string }

// inThread says the row of kind and id came in thread th.
func (im *Import) inThread(kind, id string, th core.ThreadID) {
	if im.threadOf == nil {
		im.threadOf = map[rowOf]core.ThreadID{}
	}
	im.threadOf[rowOf{kind, id}] = th
}

// epicRow, taskRow, docRow: each owner comes with a thread of its own, of
// a fresh id (ownThread).
func epicRow(im *Import, row map[string]any) bool {
	return im.inChosen(row) && im.ownThread("epics", row)
}

func docRow(im *Import, row map[string]any) bool {
	return im.inChosen(row) && im.ownThread("docs", row)
}

// ownThread makes the thread of an owner row of table, to load before it,
// and says so in the row.
func (im *Import) ownThread(table string, row map[string]any) bool {
	th := core.ThreadID(id.New())
	thread := map[string]any{"id": string(th), "workspace_id": row["workspace_id"], "kind": owners[table], "created_at": row["created_at"]}
	if p := str(row, "project_id"); p != "" {
		thread["project_id"] = p
	}
	im.newThreads = append(im.newThreads, thread)
	im.inThread(owners[table], str(row, "id"), th)
	row["thread_id"] = string(th)
	return true
}

// attachmentRow: a file comes into the thread of what it was on, on its
// anchor there: a comment's (now a message), a decision or an option; on
// a task or a page itself, with none. One on nothing that comes does not
// come.
func attachmentRow(im *Import, row map[string]any) bool {
	if !im.inChosen(row) {
		return false
	}
	on := str(row, "subject_id")
	var th core.ThreadID
	switch str(row, "subject_type") {
	case "comment":
		th, row["message_id"] = im.threadOf[rowOf{"comment", on}], on
	case "decision":
		th, row["decision_id"] = im.threadOf[rowOf{"decision", on}], on
	case "decision_option":
		d := im.optionDecision[on]
		th, row["decision_id"], row["option_id"] = im.threadOf[rowOf{"decision", d}], d, on
	case core.ThreadTask, core.ThreadDoc, core.ThreadEpic: // the owner itself
		th = im.threadOf[rowOf{str(row, "subject_type"), on}]
	}
	if th == "" {
		im.report.NotCarried["attachments"]++
		return false
	}
	row["thread_id"] = string(th)
	for _, col := range []string{"subject_type", "subject_id", "task_id"} {
		delete(row, col)
	}
	return true
}

// identityRow: a connected account (Google, GitHub, OIDC) comes with its
// person, unless they come only for what they did.
func identityRow(im *Import, row map[string]any) bool {
	id := str(row, "user_id")
	comes := im.people[id] && !im.historyOnly[id]
	if comes {
		im.withIdentity[id] = true
	}
	return comes
}

// passkeyRow: a passkey comes with its person. It signs in only at the
// address it was made at.
func passkeyRow(im *Import, row map[string]any) bool {
	id := str(row, "user_id")
	comes := im.people[id] && !im.historyOnly[id]
	if comes {
		im.withPasskey[id] = true
	}
	return comes
}

// recoveryCodeRow: recovery codes come with a two-step sign-in that comes.
func recoveryCodeRow(im *Import, row map[string]any) bool {
	id := str(row, "user_id")
	if !im.people[id] {
		return false
	}
	if im.historyOnly[id] || im.withoutSecondStep[id] {
		im.report.NotCarried["recovery_codes"]++
		return false
	}
	return true
}

// auditRow: the record of the install comes when the whole of it does.
func auditRow(im *Import, _ map[string]any) bool {
	if im.some {
		// Split off, the workspaces leave the install's record behind: it
		// names people and what they did that do not come.
		im.report.NotCarried["audit_log"]++
		return false
	}
	return true
}

// settingRow: a setting comes as it is, but for its sealed fields when
// this install cannot open them; a setting that is a secret as a whole
// does not come then.
func settingRow(im *Import, row map[string]any) bool {
	name := str(row, "name")
	if !im.people[str(row, "updated_by")] {
		delete(row, "updated_by")
	}
	if name == localOwner {
		if owner, _ := row["value"].(string); !im.people[owner] {
			im.report.NotCarried["settings"]++
			return false // the app's owner does not come: the setting names no one
		}
	}
	if name == "files" {
		// Where the old install kept its files is not where this one keeps
		// them: the files go into this install's own storage, as it is set
		// when the import runs.
		cfg, _ := row["value"].(map[string]any)
		im.report.OldFileStorage = cmp.Or(str(cfg, "kind"), "disk")
		if b := str(cfg, "bucket"); b != "" {
			im.report.OldFileStorage += " bucket " + b
		}
		im.report.NotCarried["settings"]++
		return false
	}
	if name == "backup" {
		// A destination comes whole or not at all.
		copyTo, _ := fieldOf(row["value"], "copy_to.kind")
		for _, path := range oldSealedSettings[name] {
			holder, f := fieldOf(row["value"], path)
			if v, _ := holder[f].(string); v != "" && !im.opens(v) {
				delete(row["value"].(map[string]any), "copy_to")
				im.report.LeftOut = append(im.report.LeftOut, fmt.Sprintf("where the setting backup copies backups to (%s %s), as its keys do not open: backups stay on this server",
					cmp.Or(str(copyTo, "kind"), "bucket"), str(holder, "bucket")))
				return true
			}
		}
	}
	for _, path := range oldSealedSettings[name] {
		if path == "" {
			v, _ := row["value"].(string)
			switch {
			case v == "" || strings.HasPrefix(v, plainMark):
			case im.opens(v):
				im.report.Sealed++
			case name == metricsToken:
				// Without its token /metrics would be open to anyone: a new
				// one, sealed with this install's secret, takes its place.
				im.report.MetricsTokenNew = true
				if im.sealer == nil {
					return false // only read, never written: Write needs the install's secret
				}
				sealed, err := im.sealer.Seal(im.newMetricsToken)
				if err != nil {
					return false
				}
				row["value"] = sealed
			default:
				im.report.NotCarried["settings"]++
				im.report.LeftOut = append(im.report.LeftOut, fmt.Sprintf("the setting %s", name))
				return false
			}
			continue
		}
		holder, f := fieldOf(row["value"], path)
		if v, _ := holder[f].(string); v == "" {
			continue
		}
		if im.opens(holder[f]) {
			im.report.Sealed++
			continue
		}
		delete(holder, f)
		im.report.LeftOut = append(im.report.LeftOut, fmt.Sprintf("the %s of the setting %s", strings.ReplaceAll(path, "_", " "), name))
	}
	return true
}

// metricsToken is the setting holding the token /metrics asks for.
const metricsToken = "metrics.token"

// localOwner is the setting naming the person the desktop app set the
// install up for.
const localOwner = "install.local_owner"

// fieldOf finds the field at path ("copy_to.bucket.secret_key") in a
// setting's value: the object holding it, nil if there is none, and its
// name.
func fieldOf(value any, path string) (map[string]any, string) {
	keys := strings.Split(path, ".")
	obj, _ := value.(map[string]any)
	for _, key := range keys[:len(keys)-1] {
		obj, _ = obj[key].(map[string]any)
	}
	return obj, keys[len(keys)-1]
}

// plainMark is put by migration 0037 in front of a secret stored before
// such secrets were sealed: it is not sealed.
const plainMark = "plain:"

// refRow: a mention made in a comment is now made in a message.
func refRow(im *Import, row map[string]any) bool {
	if !im.inChosen(row) {
		return false
	}
	if str(row, "from_type") == "comment" {
		row["from_type"] = "message"
	}
	return true
}

// webhookRow: a webhook whose signing secret this install cannot open
// comes without it, turned off, to be given a secret again.
func webhookRow(im *Import, row map[string]any) bool {
	if !im.inChosen(row) {
		return false
	}
	if types, ok := row["event_types"]; ok {
		row["event_types"] = renameTypes(types)
	}
	switch {
	case !sealedValue(row["secret"]):
	case im.opens(row["secret"]):
		im.report.Sealed++
	default:
		row["secret"], row["active"] = "", false
		im.report.LeftOut = append(im.report.LeftOut, fmt.Sprintf("the signing secret of the webhook %q in %s, which comes turned off", str(row, "name"), im.chosen[str(row, "workspace_id")]))
	}
	return true
}

// integrationRow: an integration whose token or signing secret this
// install cannot open comes without it, turned off.
func integrationRow(im *Import, row map[string]any) bool {
	if !im.inChosen(row) {
		return false
	}
	var left []string
	for _, c := range []struct{ col, what string }{{"secret", "token"}, {"hook_secret", "signing secret"}} {
		switch {
		case !sealedValue(row[c.col]) && (c.col == "hook_secret" || str(row, c.col) == ""):
			// Nothing, or a signing secret kept from before it was sealed.
		case im.opens(row[c.col]):
			im.report.Sealed++
		default:
			row[c.col] = ""
			left = append(left, c.what)
		}
	}
	if len(left) > 0 {
		row["active"] = false
		im.report.LeftOut = append(im.report.LeftOut, fmt.Sprintf("the %s of the %s integration %q in %s, which comes turned off",
			strings.Join(left, " and "), str(row, "kind"), str(row, "name"), im.chosen[str(row, "workspace_id")]))
	}
	return true
}

// secretRow: a secret of the vault is nothing but its sealed value, so it
// comes only if this install can open it.
func secretRow(im *Import, row map[string]any) bool {
	if !im.inChosen(row) {
		return false
	}
	if str(row, "value") != "" && !im.opens(row["value"]) {
		im.report.NotCarried["secrets"]++
		im.report.LeftOut = append(im.report.LeftOut, fmt.Sprintf("the vault secret %s in %s", str(row, "name"), im.chosen[str(row, "workspace_id")]))
		return false
	}
	if str(row, "value") != "" {
		im.report.Sealed++
	}
	return true
}

// sealedValue says whether a column holds a value sealed with the old
// install's secret. A hook secret kept from before secrets were sealed is
// marked plain (migration 0037), and is not sealed.
func sealedValue(v any) bool {
	s, _ := v.(string)
	return s != "" && !strings.HasPrefix(s, plainMark)
}

// claimRow: a claim on a resource comes as its history. One that held the
// resource, or waited for it, at the backup comes let go of then: nothing
// holds a resource until an agent runs again.
func claimRow(im *Import, row map[string]any) bool {
	if !im.inChosen(row) {
		return false
	}
	if str(row, "state") != core.ClaimReleased {
		row["state"], row["released_at"] = core.ClaimReleased, im.archive.Manifest.CreatedAt
		delete(row, "lease_until")
		im.report.ClaimsLetGo++
	}
	return true
}

// ruleRow: a rule comes hearing the events it heard, by their names now.
func ruleRow(im *Import, row map[string]any) bool {
	if !im.inChosen(row) {
		return false
	}
	if match, ok := row["match_on"].(map[string]any); ok {
		if types, ok := match["event_types"]; ok {
			match["event_types"] = renameTypes(types)
		}
	}
	return true
}

// renameTypes gives a list of change or event types (or families) by the
// names this version has for them (renamedTypes). What is not a list is
// left as it is: a column that held none still holds none.
func renameTypes(v any) any {
	list, ok := v.([]any)
	if !ok {
		return v
	}
	out := make([]any, len(list))
	for i, t := range list {
		if s, ok := t.(string); ok && renamedTypes[s] != "" {
			t = renamedTypes[s]
		}
		out[i] = t
	}
	return out
}
