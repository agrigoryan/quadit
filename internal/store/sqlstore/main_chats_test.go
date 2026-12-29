package sqlstore

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// beforeMainChats is a database at the version before chats had owners,
// with a workspace of two projects (AAA, BBB), a person and an agent, and
// what adds a chat to it.
type beforeMainChats struct {
	s                 *Store
	ws, person, agent string
	aaa, bbb          string
	exec              func(query string, args ...any)
	chat              func(number int, project any, more string) (chatID, threadID string)
	ownerOf           func(chatID string) (project, person, agent string, main bool)
	chatsOf           func(where string, args ...any) int
}

func newBeforeMainChats(t *testing.T, d Dialect) *beforeMainChats {
	t.Helper()
	ctx := context.Background()
	db := schema52DB(t, d)
	b := &beforeMainChats{s: New(db, d), ws: id.New(), person: id.New(), agent: id.New(), aaa: id.New(), bbb: id.New()}
	if err := b.s.MigrateTo(ctx, store.ChatOwnersSchema-1); err != nil {
		t.Fatal(err)
	}
	b.exec = func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, d.Rebind(query), args...); err != nil {
			t.Fatal(err)
		}
	}
	b.exec(`INSERT INTO workspaces (id, slug, name, seq, chat_counter, created_at, updated_at) VALUES (?, 'w', 'W', 9, 4, 1, 1)`, b.ws)
	for who, kind := range map[string]string{b.person: "person", b.agent: "agent"} {
		var of any // an agent is its workspace's
		if kind == "agent" {
			of = b.ws
		}
		b.exec(`INSERT INTO users (id, kind, workspace_id, name, created_at, updated_at) VALUES (?, ?, ?, ?, 1, 1)`, who, kind, of, "the "+kind)
		b.exec(`INSERT INTO members (workspace_id, user_id, role, handle, kind, name, created_at, updated_seq) VALUES (?, ?, 'member', ?, ?, 'x', 1, 1)`, b.ws, who, kind, kind)
	}
	for key, p := range map[string]string{"AAA": b.aaa, "BBB": b.bbb} {
		b.exec(`INSERT INTO projects (id, workspace_id, key, name, rank, created_by, created_at, updated_at, created_seq, updated_seq) VALUES (?, ?, ?, 'P', ?, ?, 1, 1, 1, 1)`, p, b.ws, key, key, b.person)
	}
	b.chat = func(number int, project any, more string) (string, string) {
		t.Helper()
		ch, th := id.New(), id.New()
		b.exec(`INSERT INTO threads (id, workspace_id, project_id, kind, created_at) VALUES (?, ?, ?, 'chat', 1)`, th, b.ws, project)
		b.exec(`INSERT INTO chats (id, workspace_id, thread_id, project_id, number, title, agent_id, created_by, created_at, created_seq, updated_seq, activity_seq) VALUES (?, ?, ?, ?, ?, 'T', ?, ?, 1, 1, 1, 1)`,
			ch, b.ws, th, project, number, b.agent, b.person)
		if more != "" {
			b.exec(`UPDATE chats SET `+more+` WHERE id = ?`, ch)
		}
		return ch, th
	}
	b.ownerOf = func(chatID string) (project, person, agent string, main bool) {
		t.Helper()
		if err := db.QueryRowContext(ctx, d.Rebind(`SELECT COALESCE(CAST(project_id AS TEXT), ''), COALESCE(CAST(person_id AS TEXT), ''), COALESCE(CAST(agent_id AS TEXT), ''), main FROM chats WHERE id = ?`), chatID).
			Scan(&project, &person, &agent, &main); err != nil {
			t.Fatal(err)
		}
		return project, person, agent, main
	}
	b.chatsOf = func(where string, args ...any) (n int) {
		t.Helper()
		if err := db.QueryRowContext(ctx, d.Rebind(`SELECT COUNT(*) FROM chats c JOIN threads t ON t.id = c.thread_id AND t.kind = 'chat' JOIN entity_ids e ON e.id = c.id AND e.kind = 'chat' WHERE `+where), args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	return b
}

// TestEachOwnerGetsAMainChat upgrades a workspace where one project has a
// chat: it becomes the project's main one, with its agent, and the other
// project and the person get an empty one with no agent, numbered on.
func TestEachOwnerGetsAMainChat(t *testing.T) {
	for _, d := range []Dialect{SQLite, Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			ctx := context.Background()
			b := newBeforeMainChats(t, d)
			kept, _ := b.chat(1, b.aaa, "")
			if err := b.s.MigrateTo(ctx, 0); err != nil {
				t.Fatal(err)
			}
			if project, person, agent, main := b.ownerOf(kept); project != b.aaa || person != "" || agent != b.agent || !main {
				t.Errorf("the chat there was: project %s, person %q, agent %s, main %v", project, person, agent, main)
			}
			if n := b.chatsOf(`c.project_id = ? AND c.main AND c.agent_id IS NULL AND c.number > 4`, b.bbb); n != 1 {
				t.Errorf("the project without a chat has %d new main chats, want 1", n)
			}
			if n := b.chatsOf(`c.person_id = ? AND c.main AND c.agent_id IS NULL AND c.number > 4`, b.person); n != 1 {
				t.Errorf("the person has %d new main chats, want 1", n)
			}
			if n := b.chatsOf(`c.workspace_id = ?`, b.ws); n != 3 {
				t.Errorf("%d chats in all, want 3: none for the agent", n)
			}
			var ws struct{ counter int }
			if err := b.s.db.QueryRowContext(ctx, `SELECT chat_counter FROM workspaces`).Scan(&ws.counter); err != nil || ws.counter != 6 {
				t.Errorf("the last number given is %d (%v), want 6", ws.counter, err)
			}
			// Run again on the rows, as a restore does, it adds nothing.
			if err := b.s.UpgradeLoaded(ctx, store.ChatOwnersSchema-1); err != nil {
				t.Fatal(err)
			}
			if n := b.chatsOf(`c.workspace_id = ?`, b.ws); n != 3 {
				t.Errorf("%d chats after the rows were upgraded again, want 3", n)
			}
		})
	}
}

// TestAChatOfNoProjectBecomesItsPersons keeps the conversation a person
// had outside any project as their own main chat.
func TestAChatOfNoProjectBecomesItsPersons(t *testing.T) {
	for _, d := range []Dialect{SQLite, Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			b := newBeforeMainChats(t, d)
			kept, _ := b.chat(2, nil, "standing = TRUE")
			if err := b.s.MigrateTo(context.Background(), 0); err != nil {
				t.Fatal(err)
			}
			if project, person, agent, main := b.ownerOf(kept); project != "" || person != b.person || agent != b.agent || !main {
				t.Errorf("project %q, person %s, agent %s, main %v", project, person, agent, main)
			}
			if n := b.chatsOf(`c.person_id = ?`, b.person); n != 1 {
				t.Errorf("the person has %d chats, want the one", n)
			}
		})
	}
}

// TestASessionHasSeenWhatItsLastRunWasGiven: a message said after the last
// run its program took up is still to be told; a hand-off of a person's
// chat is for that person, whoever's run made it.
func TestASessionHasSeenWhatItsLastRunWasGiven(t *testing.T) {
	for _, d := range []Dialect{SQLite, Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			ctx := context.Background()
			b := newBeforeMainChats(t, d)
			_, th := b.chat(1, nil, "")
			session, other, run := id.New(), id.New(), id.New()
			b.exec(`INSERT INTO users (id, kind, name, created_at, updated_at) VALUES (?, 'person', 'other', 1, 1)`, other)
			b.exec(`INSERT INTO agent_sessions (id, workspace_id, thread_id, agent_id, program, native_session, session_state, folder, binding, created_at, updated_seq) VALUES (?, ?, ?, ?, 'claude', 's', 'ok', '/f', 1, 1, 1)`, session, b.ws, th, b.agent)
			b.exec(`INSERT INTO runs (id, workspace_id, session_id, thread_id, agent_id, state, asked_by, requested_at, claimed_at, preparing_at, launched_at, accepted_at, ended_at, updated_seq) VALUES (?, ?, ?, ?, ?, 'done', ?, 10, 20, 20, 20, 21, 30, 1)`,
				run, b.ws, session, th, b.agent, other)
			for seq, at := range map[int]int{5: 10, 8: 40} {
				b.exec(`INSERT INTO messages (id, workspace_id, thread_id, kind, author_id, body, created_at, created_seq, updated_seq) VALUES (?, ?, ?, 'plain', ?, 'x', ?, ?, ?)`, id.New(), b.ws, th, b.person, at, seq, seq)
			}
			taskThread, task, status := id.New(), id.New(), id.New()
			b.exec(`INSERT INTO threads (id, workspace_id, project_id, kind, created_at) VALUES (?, ?, ?, 'task', 1)`, taskThread, b.ws, b.aaa)
			b.exec(`INSERT INTO statuses (id, workspace_id, project_id, name, category, rank, is_default, created_at, updated_seq) VALUES (?, ?, ?, 'Todo', 'unstarted', 'a', TRUE, 1, 1)`, status, b.ws, b.aaa)
			b.exec(`INSERT INTO tasks (id, workspace_id, thread_id, project_id, number, key, title, status_id, rank, created_by, created_at, updated_at, created_seq, updated_seq, activity_seq) VALUES (?, ?, ?, ?, 1, 'AAA-1', 'T', ?, 'a', ?, 1, 1, 1, 1, 1)`,
				task, b.ws, taskThread, b.aaa, status, b.person)
			b.exec(`INSERT INTO handoffs (id, workspace_id, thread_id, task_id, run_id, how, created_at, updated_seq) VALUES (?, ?, ?, ?, ?, 'created', 1, 1)`, id.New(), b.ws, th, task, run)
			if err := b.s.MigrateTo(ctx, 0); err != nil {
				t.Fatal(err)
			}
			var seen int
			var askedBy string
			if err := b.s.db.QueryRowContext(ctx, `SELECT s.seen_seq, CAST(h.asked_by AS TEXT) FROM agent_sessions s JOIN handoffs h ON h.thread_id = s.thread_id`).Scan(&seen, &askedBy); err != nil {
				t.Fatal(err)
			}
			if seen != 5 || askedBy != b.person {
				t.Errorf("seen up to %d, want 5; the hand-off is for %s, want %s", seen, askedBy, b.person)
			}
		})
	}
}

// TestSeveralChatsStopTheUpgrade: which of a project's chats goes on, and
// whether one in the trash does, is a person's choice.
func TestSeveralChatsStopTheUpgrade(t *testing.T) {
	for _, d := range []Dialect{SQLite, Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			ctx := context.Background()
			for name, set := range map[string]func(b *beforeMainChats){
				"two in a project": func(b *beforeMainChats) { b.chat(1, b.aaa, ""); b.chat(3, b.aaa, "archived_at = 1") },
				"two of a person":  func(b *beforeMainChats) { b.chat(1, nil, ""); b.chat(3, nil, "standing = TRUE") },
				"one in the trash": func(b *beforeMainChats) { b.chat(3, b.aaa, "deleted_at = 1") },
			} {
				t.Run(name, func(t *testing.T) {
					b := newBeforeMainChats(t, d)
					set(b)
					err := b.s.Upgrade(ctx)
					if !errors.Is(err, store.ErrManyChats) || !strings.Contains(err.Error(), "C-3 (") {
						t.Fatalf("the upgrade: %v", err)
					}
					if v, _ := b.s.SchemaVersion(ctx); v != store.ChatOwnersSchema-1 {
						t.Errorf("the database is at %d: it was changed", v)
					}
				})
			}
		})
	}
}
