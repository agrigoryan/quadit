// What becomes of each table of Quadit 0.12.1. Every table the store
// registers is named once here, in one of the lists or as a rule, so a
// table added later cannot be left out unnoticed (TestEveryTableIsNamed).

package importold

import "github.com/agrigoryan/quadit/internal/core"

// asTheyAre are the tables of a workspace whose rows are the same in this
// version: a row comes as it was when its workspace comes.
var asTheyAre = []string{
	"projects", "statuses", "labels", "milestones", "cycles", "task_labels", "task_relations",
	"decision_options", "doc_blocks", "doc_versions", "db_properties", "db_views", "doc_sources",
	"views", "watchers", "task_links", "templates", "preferences", "files",
	"custom_emoji", "resources", "task_keys",
	// What answers a change sent again: a browser that sent one just before
	// the backup and never heard back sends it again after.
	"changes",
}

// rules are the tables whose rows are looked at one by one: changed to
// this version's form, or left out (rows.go). A rule says whether the row
// comes, and changes it in place.
var rules = map[string]func(im *Import, row map[string]any) bool{
	"workspaces":      workspaceRow,
	"users":           userRow,
	"members":         memberRow,
	"epics":           epicRow,
	"tasks":           taskRow,
	"docs":            docRow,
	"decisions":       decisionRow,
	"comments":        commentRow, // into messages (renamed)
	"attachments":     attachmentRow,
	"refs":            refRow,
	"identities":      identityRow,
	"passkeys":        passkeyRow,
	"recovery_codes":  recoveryCodeRow,
	"settings":        settingRow,
	"audit_log":       auditRow,
	"webhooks":        webhookRow,
	"rules":           ruleRow,
	"integrations":    integrationRow,
	"secrets":         secretRow,
	"resource_claims": claimRow,
}

// notCarried are the tables of Quadit 0.12.1 whose rows do not come: the
// activity history and the inbox (an agent's inbox item is pending work in
// this version), sign-in sessions and the links and codes that lead to
// one (everyone signs in again), API tokens, what agents listened and
// connected with, and what the server kept for itself.
var notCarried = []string{
	"events", "notifications", "cursors", "api_tokens", "connect_codes", "listeners",
	// 0.12.1's agent_sessions (what a listening agent was connected
	// with) is not this version's table of the same name (an agent's
	// session in a thread): its rows never come.
	"agent_sessions", "sessions", "one_time_tokens", "invites", "rate_counters", "push_subscriptions",
	"oauth_clients", "jobs", "doc_presence", "backups", "webhook_deliveries",
}

// newSinceOld are the tables this version has that Quadit 0.12.1 did not:
// an old archive has no rows of them.
var newSinceOld = []string{"programs", "accounts", "host_logins", "agent_settings", "project_sources", "threads", "chats", "schedules", "worktrees", "runs", "parked_sessions", "reviews", "improvements", "tries",
	"run_sources", "run_items", "run_transcripts", "handoffs", "operations", "operation_steps", "inventories", "operation_merges", "operation_measures", "merge_approvals",
	"workspace_agents", "entity_ids", "account_api_keys", "source_git"}

// rowsAsOf is the schema version the rows are made for (rows.go). What
// later versions do to a database's rows is done to them once loaded, as
// it is to a restored archive's: each project and person gets a main chat.
const rowsAsOf = 60

// renamed are the tables of Quadit 0.12.1 whose rows load into a table of
// another name in this version.
var renamed = map[string]string{"comments": "messages"}

// renamedTypes are the change and event types of Quadit 0.12.1 that this
// version calls by another name, with the families ("comment.*") a
// webhook or a rule may name. Wherever an old row names a type (what an
// agent must have approved, what a webhook or a rule hears) it names the
// new one, so nothing it held to stops holding (renameTypes).
var renamedTypes = map[string]string{
	"comment.create": "message.create", "comment.update": "message.update", "comment.delete": "message.delete",
	"comment.created": "message.created", "comment.updated": "message.updated", "comment.deleted": "message.deleted",
	"comment.*":          "message.*",
	"conversation.fresh": "session.fresh", "conversation.*": "session.*",
}

// owners are the tables whose rows own a thread, by the thread's kind:
// each row comes with a thread of its own, loaded just before it.
var owners = map[string]string{"epics": core.ThreadEpic, "tasks": core.ThreadTask, "docs": core.ThreadDoc}

// oldSealedSettings are the fields Quadit 0.12.1 sealed with the install's
// secret in each setting that held one, by setting and path ("" for a
// setting that is a secret as a whole). The "files" setting sealed its
// keys too, but it never comes (settingRow).
var oldSealedSettings = map[string][]string{
	"auth.google":   {"client_secret"},
	"auth.github":   {"client_secret"},
	"auth.oidc":     {"client_secret"},
	"mail":          {"password"},
	"metrics.token": {""},
	"backup":        {"copy_to.bucket.secret_key", "copy_to.bucket.credentials", "copy_to.bucket.account_key"},
	"push":          {"private_key"},
}
