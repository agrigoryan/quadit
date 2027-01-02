// The registry of tables, which row struct is stored in which
// table, and the order tables are loaded in.
//
// Adding a table takes four steps:
//
//  1. A migration that creates it: a new file with the next number in
//     internal/store/sqlstore/migrations (released files are never
//     edited: see TestMigrationsAreFrozen).
//  2. Its row struct in package core, one field per column, tagged
//     `db:"col"`, `db:"col,null"` or `db:"col,json"` (the rules are in
//     internal/store/sqlstore/record.go). A table of a workspace has a
//     workspace_id column.
//  3. An entry in the list below: table[core.Thing]("things", "thing",
//     inWorkspace), or global for a table outside workspaces.
//  4. The entry's place in that list: it is the order a backup is loaded
//     back in (and the reverse is the order a workspace is purged in), so
//     a table goes after every table it refers to.
//
// A backup takes every registered table; nothing else lists them.

package store

import (
	"reflect"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
)

// Table is one registry entry: where a row type is stored.
type Table struct {
	Name string       // the table's name in the database
	Type reflect.Type // the row struct of package core
	// Noun is what a person calls one row ("task", "invitation"): the
	// words of the error when one is not found.
	Noun string
	// Global tables sit outside workspaces: a workspace-bound DB does not
	// limit them.
	Global bool
}

// Where a table is: inside workspaces, or outside them (Table.Global).
const inWorkspace, global = false, true

// tables is every table, in the order a backup loads them back (the
// reverse is the order a workspace is purged in): a table comes after
// every table it refers to.
var tables = []*Table{
	table[core.Workspace]("workspaces", "workspace", global),
	table[core.User]("users", "user", global),
	table[core.Program]("programs", "program", global),
	table[core.Account]("accounts", "account", global),
	table[core.HostLogin]("host_logins", "sign-in", global),
	table[core.AgentSettings]("agent_settings", "agent settings", global),
	table[core.EntityID]("entity_ids", "entity id", inWorkspace),
	table[core.Member]("members", "member", inWorkspace),
	table[core.WorkspaceAgents]("workspace_agents", "agents of the workspace", inWorkspace),
	table[core.APIToken]("api_tokens", "token", inWorkspace),
	table[core.Project]("projects", "project", inWorkspace),
	table[core.ProjectSource]("project_sources", "source", inWorkspace),
	table[core.Status]("statuses", "status", inWorkspace),
	table[core.Label]("labels", "label", inWorkspace),
	table[core.Thread]("threads", "thread", inWorkspace),
	table[core.Epic]("epics", "epic", inWorkspace),
	table[core.Milestone]("milestones", "milestone", inWorkspace),
	table[core.Cycle]("cycles", "cycle", inWorkspace),
	table[core.Task]("tasks", "task", inWorkspace),
	table[core.Chat]("chats", "chat", inWorkspace),
	table[core.Schedule]("schedules", "schedule", inWorkspace),
	table[core.TaskLabel]("task_labels", "task label", inWorkspace),
	table[core.Relation]("task_relations", "relation", inWorkspace),
	table[core.Worktree]("worktrees", "worktree", inWorkspace),
	table[core.Review]("reviews", "review", inWorkspace),
	table[core.Improvement]("improvements", "improvement", inWorkspace),
	table[core.Try]("tries", "try", inWorkspace),
	table[core.AgentSession]("agent_sessions", "agent session", inWorkspace),
	table[core.ParkedSession]("parked_sessions", "parked session", inWorkspace),
	table[core.Run]("runs", "run", inWorkspace),
	table[core.RunSource]("run_sources", "run's source", inWorkspace),
	table[core.RunItem]("run_items", "transcript item", inWorkspace),
	table[core.RunTranscript]("run_transcripts", "transcript", inWorkspace),
	table[core.Handoff]("handoffs", "hand-off", inWorkspace),
	table[core.Decision]("decisions", "decision", inWorkspace),
	table[core.Option]("decision_options", "option", inWorkspace),
	// Two pairs refer to each other through deferred keys, loaded in one
	// transaction: operations with inventories, operation_merges with
	// merge_approvals.
	table[core.Operation]("operations", "operation", inWorkspace),
	table[core.OperationStep]("operation_steps", "operation step", inWorkspace),
	table[core.Inventory]("inventories", "inventory", inWorkspace),
	table[core.OperationMerge]("operation_merges", "merge", inWorkspace),
	table[core.OperationMeasure]("operation_measures", "measurement", inWorkspace),
	table[core.MergeApproval]("merge_approvals", "merge approval", inWorkspace),
	table[core.Doc]("docs", "page", inWorkspace),
	table[core.Block]("doc_blocks", "block", inWorkspace),
	table[core.DocVersion]("doc_versions", "version", inWorkspace),
	table[core.DBProperty]("db_properties", "property", inWorkspace),
	table[core.DBView]("db_views", "database view", inWorkspace),
	table[core.DocSource]("doc_sources", "source", inWorkspace),
	table[core.Message]("messages", "message", inWorkspace),
	table[core.Event]("events", "event", inWorkspace),
	table[core.AppliedChange]("changes", "change", inWorkspace),
	table[core.Cursor]("cursors", "cursor", inWorkspace),
	table[core.View]("views", "view", inWorkspace),
	table[core.Watcher]("watchers", "watcher", inWorkspace),
	table[core.Notification]("notifications", "notification", inWorkspace),
	table[core.TaskLink]("task_links", "link", inWorkspace),
	table[core.Ref]("refs", "reference", inWorkspace),
	table[core.Template]("templates", "template", inWorkspace),
	table[core.Preference]("preferences", "preference", inWorkspace),
	table[core.File]("files", "file", inWorkspace),
	table[core.Attachment]("attachments", "attachment", inWorkspace),
	table[core.CustomEmoji]("custom_emoji", "custom emoji", inWorkspace),
	table[core.Session]("sessions", "session", global),
	table[core.Identity]("identities", "connected account", global),
	table[core.Passkey]("passkeys", "passkey", global),
	table[core.RecoveryCode]("recovery_codes", "recovery code", global),
	table[core.Invite]("invites", "invitation", global),
	table[core.OneTimeToken]("one_time_tokens", "one-time link", global),
	table[core.Setting]("settings", "setting", global),
	table[core.AuditEntry]("audit_log", "audit entry", global),
	table[core.RateCounter]("rate_counters", "rate counter", global),
	table[core.PushSubscription]("push_subscriptions", "push subscription", global),
	table[core.OAuthClient]("oauth_clients", "OAuth client", global),
	table[core.Backup]("backups", "backup", global),
	table[core.Webhook]("webhooks", "webhook", inWorkspace),
	table[core.WebhookDelivery]("webhook_deliveries", "delivery", inWorkspace),
	table[core.Rule]("rules", "rule", inWorkspace),
	table[core.Job]("jobs", "job", global),
	table[core.Resource]("resources", "resource", inWorkspace),
	table[core.ResourceClaim]("resource_claims", "claim", inWorkspace),
	table[core.Integration]("integrations", "integration", inWorkspace),
	table[core.Secret]("secrets", "secret", inWorkspace),
	table[core.SourceGit]("source_git", "git source", inWorkspace),
	table[core.AccountKey]("account_api_keys", "account api key", global),
	table[core.Presence]("doc_presence", "presence", inWorkspace),
	table[core.TaskKey]("task_keys", "task key", inWorkspace),
}

// table is the entry of row type T.
func table[T any](name, noun string, isGlobal bool) *Table {
	return &Table{Name: name, Type: reflect.TypeFor[T](), Noun: noun, Global: isGlobal}
}

// views are row types read from a registered table in fewer of its
// columns, for a scan that needs only some (a run's standing, not what it
// said). They are read only: never written, listed in Tables or backed up.
var views = []*Table{
	table[core.RunHead]("runs", "run", inWorkspace),
	table[core.RunItemHead]("run_items", "transcript item", inWorkspace),
}

// hostRows are the install's rows of the host that holds the agents:
// neither archived nor loaded (a backup is the data's, they are the
// host's), and written only by the typed methods of Install. They are
// found by row type, for reading, never by name.
var hostRows = []*Table{
	table[core.AgentHold]("agent_hold", "hold", global),
	table[core.Quarantine]("quarantines", "quarantine", global),
	table[core.QuarantinePlace]("quarantine_places", "quarantined place", global),
	table[core.HostRequest]("host_requests", "request", global),
}

var byType, byName = indexTables()

// indexTables finds the tables by row type and by name; a view and a host
// row by its row type only.
func indexTables() (map[reflect.Type]*Table, map[string]*Table) {
	byType, byName := map[reflect.Type]*Table{}, map[string]*Table{}
	for _, t := range tables {
		byType[t.Type], byName[t.Name] = t, t
	}
	for _, v := range slices.Concat(views, hostRows) {
		byType[v.Type] = v
	}
	return byType, byName
}

// TableOf returns the table of a registered row type.
func TableOf(t reflect.Type) (*Table, bool) { tb, ok := byType[t]; return tb, ok }

// TableNamed returns a registered table by name.
func TableNamed(name string) (*Table, bool) { tb, ok := byName[name]; return tb, ok }

// Tables lists every registered table, in an order that is safe to load (a
// table comes after the tables it refers to).
func Tables() []*Table { return slices.Clone(tables) }
