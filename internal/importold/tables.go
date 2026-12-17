// What becomes of each table of Quadit 0.12.1. Every table the store
// registers is named once here, in one of the lists or as a rule, so a
// table added later cannot be left out unnoticed (TestEveryTableIsNamed).

package importold

// asTheyAre are the tables of a workspace whose rows are the same in this
// version: a row comes as it was when its workspace comes.
var asTheyAre = []string{
	"projects", "statuses", "labels", "epics", "milestones", "cycles", "task_labels", "task_relations",
	"decision_options", "docs", "doc_blocks", "doc_versions", "db_properties", "db_views", "doc_sources",
	"views", "watchers", "task_links", "refs", "templates", "preferences", "files", "attachments",
	"custom_emoji", "rules", "resources", "task_keys",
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
	"tasks":           taskRow,
	"decisions":       decisionRow,
	"comments":        commentRow,
	"identities":      identityRow,
	"passkeys":        passkeyRow,
	"recovery_codes":  recoveryCodeRow,
	"settings":        settingRow,
	"audit_log":       auditRow,
	"webhooks":        webhookRow,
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
	"agent_sessions", "sessions", "one_time_tokens", "invites", "rate_counters", "push_subscriptions",
	"oauth_clients", "jobs", "doc_presence", "backups", "webhook_deliveries",
}

// newSinceOld are the tables this version has that Quadit 0.12.1 did not:
// an old archive has no rows of them.
var newSinceOld = []string{"runners", "accounts", "runner_folders", "conversations", "runs", "run_items", "run_transcripts", "worktrees", "handoffs"}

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
