package sqlstore_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"

	"github.com/agrigoryan/quadit/internal/store/sqlstore"
)

// columnsAddedSince are the columns that today's rows carry and an older
// schema did not have yet, by the version that added them, as "table
// column type". The upgrade tests write an older version's rows with
// today's engine: openWritableAt adds these columns for the writing, and
// upgrade takes them out again before upgrading, so the upgrades meet the
// schema they were written for. A version that adds a column to a table
// the engine writes adds it here, with the type its migration gives it on
// Postgres: a test that reads a row before the upgrade and again after
// reuses the connection's prepared statement, which Postgres refuses once
// a column it returns has changed type.
var columnsAddedSince = map[int][]string{
	12: {"members handoff_limit INTEGER", "tasks handoff_limit INTEGER"},
	13: {"comments quote TEXT", "comments detached_at BIGINT"},
	21: {"projects samples TEXT"},
	23: {"members tint INTEGER"},
	27: {"notifications addressed BOOLEAN"},
	34: {"webhooks created_seq BIGINT", "rules created_seq BIGINT"},
	35: {"epics priority INTEGER", "notifications epic_id UUID", "comments epic_id UUID", "task_links epic_id UUID"},
	37: {"api_tokens granted_at BIGINT", "integrations hook_secret TEXT", "doc_sources set_by TEXT"},
	38: {"integrations sync_until BIGINT", "doc_sources sync_until BIGINT"},
	40: {"members program TEXT", "members model TEXT", "members effort TEXT", "members instructions TEXT", "api_tokens runner_id UUID"},
	41: {"notifications asked_by UUID", "notifications run_id UUID", "comments run_id UUID", "api_tokens run_id UUID"},
	43: {"runs line UUID"},
	44: {"runs model TEXT", "runs files TEXT", "runs files_more INTEGER", "runs forced BOOLEAN", "runs forced_at BIGINT", "runs stop_confirmed BOOLEAN"},
	45: {"users transcript TEXT"},
	46: {"runs retry_of UUID"},
	48: {"runner_folders base TEXT", "runs place JSONB", "conversations folder_mode TEXT"},
	49: {"runs tasks_made INTEGER"},
	50: {"runner_folders merge_mode TEXT", "runner_folders push_mode TEXT"},
	// Threads: the owners name theirs, and what was on a task is in one.
	51: {"workspaces chat_counter INTEGER", "tasks thread_id UUID", "tasks extras JSONB", "epics thread_id UUID", "docs thread_id UUID",
		"decisions thread_id UUID", "attachments thread_id UUID", "attachments message_id UUID", "attachments decision_id UUID",
		"attachments option_id UUID", "notifications thread_id UUID", "runs session_id UUID", "runs thread_id UUID", "handoffs thread_id UUID"},
	// A workspace made is allowed the agents as the install says.
	53: {"agent_settings new_workspaces_allowed BOOLEAN"},
	55: {"members account_id UUID"},
	57: {"agent_settings isolation TEXT", "agent_settings container_image TEXT"},
	// A project and a person are made with their main chat.
	60: {"chats person_id UUID", "chats main BOOLEAN", "chats context_from_seq BIGINT"},
	61: {"runs given_seq BIGINT", "handoffs asked_by UUID"},
	62: {"notifications given_at BIGINT", "runs heard_at BIGINT"},
	63: {"messages schedule_id UUID"},
	67: {"agent_settings continue_interrupted BOOLEAN", "runs restarts INTEGER"},
	68: {"tasks review TEXT", "tasks review_by UUID", "runs review_id UUID", "agent_sessions review_id UUID"},
	70: {"tasks promises JSONB", "epics goal JSONB"},
	71: {"tasks model TEXT", "tasks effort TEXT", "tasks model_by UUID", "chats model TEXT", "chats effort TEXT"},
	72: {"runs root UUID", "runs moved BOOLEAN", "notifications root UUID"},
	75: {"runs quiet_since BIGINT"},
	76: {"tasks merge_into TEXT", "worktrees reached JSONB"},
	78: {"agent_settings setup TEXT"},
	79: {"tasks program TEXT", "chats program TEXT", "workspace_agents at_limit JSONB"},
}

// tablesAddedSince are the tables today's engine reads or writes on a
// change a test of an older version makes (removing a member removes their
// computers), as plainly as that needs: openWritableAt makes those the
// schema does not have, and upgrade takes them away before the versions
// that make them.
var tablesAddedSince = map[int][]string{
	40: {
		"runners (id UUID PRIMARY KEY, workspace_id UUID, owner_id UUID, name TEXT, machine_id TEXT, version TEXT, programs TEXT, parallel INTEGER, paused BOOLEAN, seen_at BIGINT, created_at BIGINT, removed_at BIGINT)",
		"runner_folders (id UUID PRIMARY KEY, workspace_id UUID, runner_id UUID)",
		"accounts (id UUID PRIMARY KEY, workspace_id UUID, runner_id UUID)",
	},
	// An agent's inbox item may start a run (the wake rule).
	41: {
		"conversations (id UUID PRIMARY KEY, workspace_id UUID, kind TEXT, task_id UUID, agent_id UUID, project_id UUID, program TEXT, native_session TEXT, " +
			"session_state TEXT, runner_id UUID, folder_label TEXT, generation INTEGER, created_at BIGINT, updated_seq BIGINT)",
		"runs (id UUID PRIMARY KEY, workspace_id UUID, conversation_id UUID, agent_id UUID, task_id UUID, project_id UUID, state TEXT, reason TEXT, " +
			"cause_seq BIGINT, cause_type TEXT, by_agent BOOLEAN, asked_by UUID, continues_run UUID, generation INTEGER, runner_id UUID, account_id UUID, " +
			"claim_id UUID, claimed_until BIGINT, attempt INTEGER, program TEXT, program_session TEXT, changes INTEGER, requested_at BIGINT, claimed_at BIGINT, " +
			"accepted_at BIGINT, ended_at BIGINT, stop_requested_at BIGINT, stop_requested_by UUID, resets_at BIGINT, machine_name TEXT, folder_label TEXT, " +
			"steps TEXT, steps_dropped INTEGER, summary TEXT, usage TEXT, updated_seq BIGINT)",
	},
	// Removing a member forgets their computers' worktrees.
	48: {
		"worktrees (id UUID PRIMARY KEY, workspace_id UUID, runner_id UUID, project_id UUID, task_id UUID, path TEXT, branch TEXT, base TEXT, " +
			"base_commit TEXT, head TEXT, ahead INTEGER, behind INTEGER, dirty INTEGER, pushed BOOLEAN, merged BOOLEAN, bytes BIGINT, kept TEXT, " +
			"told_at BIGINT, created_at BIGINT, removed_at BIGINT, updated_seq BIGINT)",
	},
	// A question asked on a task tells the chats that handed it off.
	49: {
		"handoffs (id UUID PRIMARY KEY, workspace_id UUID, chat_id UUID, task_id UUID, run_id UUID, how TEXT, outcome TEXT, told TEXT, told_at BIGINT, " +
			"created_at BIGINT, updated_seq BIGINT)",
	},
	51: {
		"threads (id UUID PRIMARY KEY, workspace_id UUID, project_id UUID, kind TEXT, created_at BIGINT)",
		"chats (id UUID PRIMARY KEY, workspace_id UUID, thread_id UUID, project_id UUID, number INTEGER, title TEXT, agent_id UUID, created_by UUID, " +
			"extras JSONB, created_at BIGINT, created_seq BIGINT, activity_seq BIGINT, updated_seq BIGINT, archived_at BIGINT, deleted_at BIGINT, deleted_by UUID)",
		"messages (id UUID PRIMARY KEY, workspace_id UUID, thread_id UUID, parent_id UUID, decision_id UUID, option_id UUID, block_id UUID, quote TEXT, " +
			"detached_at BIGINT, resolved_at BIGINT, kind TEXT, extras JSONB, run_id UUID, author_id UUID, body TEXT, created_at BIGINT, edited_at BIGINT, " +
			"created_seq BIGINT, updated_seq BIGINT, deleted_at BIGINT)",
	},
	// A workspace is made with its row of the agents, by what the
	// install's settings say of a workspace made now.
	52: {"agent_settings (id INTEGER PRIMARY KEY, enabled BOOLEAN, parallel INTEGER, paused BOOLEAN, updated_at BIGINT, updated_by UUID)"},
	53: {"workspace_agents (workspace_id UUID PRIMARY KEY, allowed BOOLEAN, ceiling INTEGER, roots JSONB, enabled BOOLEAN, parallel INTEGER, updated_seq BIGINT)"},
	54: {"entity_ids (workspace_id UUID NOT NULL, id UUID NOT NULL, kind TEXT NOT NULL, PRIMARY KEY (workspace_id, id))"},
}

// standIns makes the tables and columns of tablesAddedSince and
// columnsAddedSince that the schema st is at does not have, for today's
// engine to write; upgrade takes them away.
func standIns(t *testing.T, st *sqlstore.Store) {
	t.Helper()
	// The tables first: a column added later may be one of theirs.
	for _, table := range laterTables(t, st) {
		if err := st.Exec(context.Background(), "CREATE TABLE "+table); err != nil {
			t.Fatal(err)
		}
	}
	for _, col := range laterColumns(t, st) {
		table, def, _ := strings.Cut(col, " ")
		if err := st.Exec(context.Background(), "ALTER TABLE "+table+" ADD COLUMN "+def); err != nil {
			if !strings.Contains(err.Error(), "duplicate column") && !strings.Contains(err.Error(), "already exists") {
				t.Fatal(err)
			}
		}
	}
}

// openWritableAt opens an empty database at an older schema version that
// today's engine can write into (see columnsAddedSince).
func openWritableAt(t *testing.T, d sqlstore.Dialect, version int) *sqlstore.Store {
	t.Helper()
	st, db := openAt(t, d, version)
	if version < 39 {
		withoutResponsible(t, st, db)
	}
	standIns(t, st)
	if standsInForSearch(t, st) {
		if err := st.Exec(context.Background(), "CREATE TEXT SEARCH CONFIGURATION quadit_text (COPY = simple)"); err != nil {
			t.Fatal(err)
		}
	}
	if version < 51 {
		// The key 0051 gives watchers (a subject of one kind in one
		// workspace), which this version's upserts name.
		keyed := []string{"ALTER TABLE watchers DROP CONSTRAINT watchers_pkey", "ALTER TABLE watchers ADD PRIMARY KEY (workspace_id, subject_type, subject_id, user_id)"}
		if d.Name == sqlstore.SQLite.Name {
			keyed = []string{"CREATE TABLE watchers_by_kind (workspace_id TEXT NOT NULL, user_id TEXT NOT NULL, subject_type TEXT NOT NULL, subject_id TEXT NOT NULL, " +
				"created_at INTEGER NOT NULL, PRIMARY KEY (workspace_id, subject_type, subject_id, user_id))",
				"INSERT INTO watchers_by_kind SELECT workspace_id, user_id, subject_type, subject_id, created_at FROM watchers",
				"DROP TABLE watchers", "ALTER TABLE watchers_by_kind RENAME TO watchers", "CREATE INDEX watchers_user ON watchers (workspace_id, user_id)"}
		}
		for _, stmt := range keyed {
			if err := st.Exec(context.Background(), stmt); err != nil {
				t.Fatal(err)
			}
		}
	}
	return st
}

// standsInForSearch reports whether st is a Postgres database from before
// version 38, which made the text search configuration today's search asks
// by name: openWritableAt makes a plain one so that today's code searches
// such a database, and upgrade takes it away before 38 makes its own.
func standsInForSearch(t *testing.T, st *sqlstore.Store) bool {
	t.Helper()
	at, err := st.SchemaVersion(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return st.Dialect() == sqlstore.Postgres.Name && at < 38
}

// upgrade brings a database opened with openWritableAt to schema 50, as a
// binary of then did, once the columns added for the writing
// are gone.
func upgrade(t *testing.T, st *sqlstore.Store) {
	t.Helper()
	ctx := context.Background()
	for _, col := range laterColumns(t, st) {
		table, def, _ := strings.Cut(col, " ")
		name, _, _ := strings.Cut(def, " ")
		if err := st.Exec(ctx, "ALTER TABLE "+table+" DROP COLUMN "+name); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range laterTables(t, st) {
		name, _, _ := strings.Cut(table, " ")
		if err := st.Exec(ctx, "DROP TABLE "+name); err != nil {
			t.Fatal(err)
		}
	}
	if standsInForSearch(t, st) {
		if err := st.Exec(ctx, "DROP TEXT SEARCH CONFIGURATION quadit_text"); err != nil {
			t.Fatal(err)
		}
	}
	if at, err := st.SchemaVersion(ctx); err != nil {
		t.Fatal(err)
	} else if at < 39 {
		responsibleAgain(t, st)
	}
	// Version 51 makes the tables of what is said on a task again, and
	// refuses a database with rows in them: no rows of today's engine pass
	// it, so the upgrades of the versions before stop at 50.
	if err := st.MigrateTo(ctx, 50); err != nil {
		t.Fatal(err)
	}
	// Version 55 added members.account_id; re-add it as a stand-in so today's
	// core.Member struct can read back the schema-50 database.
	if err := st.Exec(ctx, "ALTER TABLE members ADD COLUMN account_id UUID"); err != nil {
		t.Fatal(err)
	}
}

// laterColumns are the columns of columnsAddedSince that the schema st is
// at does not have.
func laterColumns(t *testing.T, st *sqlstore.Store) []string {
	t.Helper()
	at, err := st.SchemaVersion(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for version, cols := range columnsAddedSince {
		if version > at {
			out = append(out, cols...)
		}
	}
	return out
}

// laterTables are the tables of tablesAddedSince that the schema st is at
// does not have.
func laterTables(t *testing.T, st *sqlstore.Store) []string {
	t.Helper()
	at, err := st.SchemaVersion(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for version, tables := range tablesAddedSince {
		if version > at {
			out = append(out, tables...)
		}
	}
	return out
}

// withoutResponsible lets today's engine write an agent into a database
// from before version 39, where an agent needed a person responsible for
// it, which today's rows do not name: it takes that out of the users'
// check. responsibleAgain names one before the upgrade. SQLite cannot
// change a check, so its schema's text is changed in place, on one
// connection, and its version moved on so that every other connection
// reads it again.
func withoutResponsible(t *testing.T, st *sqlstore.Store, db *sql.DB) {
	t.Helper()
	ctx := context.Background()
	if st.Dialect() != sqlstore.SQLite.Name {
		if err := st.Exec(ctx, "ALTER TABLE users DROP CONSTRAINT users_check"); err != nil {
			t.Fatal(err)
		}
		return
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var version int
	if err := conn.QueryRowContext(ctx, "PRAGMA schema_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"PRAGMA writable_schema = ON",
		"UPDATE sqlite_master SET sql = replace(sql, ' AND responsible_id IS NOT NULL', '') WHERE type = 'table' AND name = 'users'",
		fmt.Sprintf("PRAGMA schema_version = %d", version+1),
		"PRAGMA writable_schema = OFF",
	} {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
}

// responsibleAgain makes each agent's person responsible for it the first
// person of its workspace, as the schema before version 39 holds, and on
// Postgres puts the check back that withoutResponsible took out, so that
// the upgrades meet the rows they were written for.
func responsibleAgain(t *testing.T, st *sqlstore.Store) {
	t.Helper()
	ctx := context.Background()
	if err := st.Exec(ctx, `UPDATE users SET responsible_id = (SELECT m.user_id FROM members m
		WHERE m.workspace_id = users.workspace_id AND m.kind = 'person' ORDER BY m.created_at, m.user_id LIMIT 1)
		WHERE kind = 'agent' AND responsible_id IS NULL`); err != nil {
		t.Fatal(err)
	}
	if st.Dialect() != sqlstore.SQLite.Name {
		if err := st.Exec(ctx, "ALTER TABLE users ADD CONSTRAINT users_check CHECK (kind = 'person' OR (workspace_id IS NOT NULL AND responsible_id IS NOT NULL))"); err != nil {
			t.Fatal(err)
		}
	}
}

// openAtVersion opens an empty database of a kind at a schema version,
// standing in for an older binary's.
func openAtVersion(t *testing.T, d sqlstore.Dialect, version int) *sqlstore.Store {
	t.Helper()
	st, _ := openAt(t, d, version)
	return st
}

// openAt is openAtVersion, with the database under the store.
func openAt(t *testing.T, d sqlstore.Dialect, version int) (*sqlstore.Store, *sql.DB) {
	t.Helper()
	var db *sql.DB
	var err error
	switch d.Name {
	case sqlstore.SQLite.Name:
		db, err = sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "quadit.sqlite")+"?_pragma=foreign_keys(1)")
	default:
		url := os.Getenv("QUADIT_TEST_POSTGRES")
		if url == "" {
			t.Skip("QUADIT_TEST_POSTGRES is not set")
		}
		schema := fmt.Sprintf("t%d", time.Now().UnixNano())
		admin, err := sql.Open("pgx", url)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := admin.Exec(`DROP SCHEMA ` + schema + ` CASCADE`); err != nil {
				t.Logf("schema %s is left behind: %v", schema, err)
			}
			admin.Close()
		})
		sep := "?"
		if strings.Contains(url, "?") {
			sep = "&"
		}
		db, err = sql.Open("pgx", url+sep+"search_path="+schema)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	st := sqlstore.New(db, d)
	t.Cleanup(func() { st.Close() })
	if err := st.MigrateTo(context.Background(), version); err != nil {
		t.Fatal(err)
	}
	return st, db
}
