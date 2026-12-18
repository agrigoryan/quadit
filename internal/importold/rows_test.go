package importold

import (
	"bytes"
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

type M = map[string]any

const (
	games, music = "ws-games", "ws-music" // workspace ids: games comes, music does not
	ada, cy      = "u-ada", "u-cy"        // people: Ada comes, Cy does not
	now          = int64(5000)
)

// oldSealer is the old install's secret, otherSealer another; sealedV1 a
// value the old one sealed.
var oldSealer, otherSealer, sealedV1 = func() (*auth.Sealer, *auth.Sealer, string) {
	old, _ := auth.NewSealer(bytes.Repeat([]byte{1}, 32))
	other, _ := auth.NewSealer(bytes.Repeat([]byte{2}, 32))
	v, _ := old.Seal("sealed")
	return old, other, v
}()

// planned is an Import that brings games and Ada, as plan would have
// worked it out, into an install whose secret is the old one's or not.
func planned(sealed bool) *Import {
	sealer := otherSealer
	if sealed {
		sealer = oldSealer
	}
	return &Import{sealer: sealer, now: now, newMetricsToken: "fresh",
		chosen: map[string]string{games: "games"}, people: map[string]bool{ada: true},
		withoutSecondStep: map[string]bool{}, clearWait: map[string]bool{}, taskKeys: map[string]string{"t-1": "OPS-1"},
		who:     map[string]string{ada: "Ada (ada@example.com)"},
		persons: map[string]bool{}, withPassword: map[string]bool{}, withPasskey: map[string]bool{},
		withTOTP: map[string]bool{}, withIdentity: map[string]bool{}, turnedOff: map[string]bool{}, admin: map[string]bool{},
		optionDecision: map[string]string{"o-1": "d-1"}, threadOf: map[rowOf]core.ThreadID{{"task", "t-1"}: "th-1", {"decision", "d-1"}: "th-1", {"comment", "c-1"}: "th-1"},
		report: Report{NotCarried: map[string]int{}}}
}

// TestEachChangedTableHasItsRule holds each rule of rows.go to what it
// does to rows synthesized in Quadit 0.12.1's form.
func TestEachChangedTableHasItsRule(t *testing.T) {
	t.Run("workspaces", func(t *testing.T) {
		im := planned(true)
		row := M{"id": games, "seq": float64(78), "dispatched_seq": float64(70)}
		if !workspaceRow(im, row) || row["dispatched_seq"] != float64(78) {
			t.Errorf("games: %v", row)
		}
		if workspaceRow(im, M{"id": music, "seq": float64(8)}) {
			t.Error("music came")
		}
	})

	t.Run("refs", func(t *testing.T) {
		im := planned(false)
		row := M{"workspace_id": games, "from_type": "comment", "from_id": "c-1", "to_type": "task", "to_id": "t-1"}
		if !refRow(im, row) || row["from_type"] != "message" {
			t.Errorf("a comment's mention: %v", row)
		}
		row = M{"workspace_id": games, "from_type": "task", "from_id": "t-1", "to_type": "doc", "to_id": "p-1"}
		if !refRow(im, row) || row["from_type"] != "task" {
			t.Errorf("a task's mention: %v", row)
		}
		if refRow(im, M{"workspace_id": music, "from_type": "comment"}) {
			t.Error("music's came")
		}
	})

	t.Run("users", func(t *testing.T) {
		im := planned(false)
		im.withoutSecondStep[ada] = true
		row := M{"id": ada, "kind": "person", "password_hash": "argon2id", "totp_secret": sealedV1, "totp_at": float64(1), "created_by": cy}
		if !userRow(im, row) {
			t.Fatal("Ada did not come")
		}
		for _, col := range []string{"totp_secret", "totp_at", "created_by"} {
			if _, ok := row[col]; ok {
				t.Errorf("%s came: %v", col, row)
			}
		}
		if row["password_hash"] != "argon2id" || !im.withPassword[ada] {
			t.Errorf("her password did not come: %v", row)
		}
		agent := M{"id": "u-artist", "kind": "agent", "workspace_id": games, "responsible_id": ada}
		im.people["u-artist"] = true
		if !userRow(im, agent) || agent["responsible_id"] != nil {
			t.Errorf("the agent: %v", agent)
		}
		if userRow(im, M{"id": cy, "kind": "person"}) {
			t.Error("Cy came")
		}
		if len(im.report.LeftOut) != 1 || !strings.Contains(im.report.LeftOut[0], "Ada (ada@example.com)") {
			t.Errorf("left out: %v", im.report.LeftOut)
		}
	})

	t.Run("members", func(t *testing.T) {
		im := planned(true)
		person := M{"workspace_id": games, "user_id": ada, "kind": "person", "handle": "ada"}
		agent := M{"workspace_id": games, "user_id": "u-artist", "kind": "agent", "handle": "artist", "listening_until": float64(9), "connected_at": float64(2)}
		helper := M{"workspace_id": games, "user_id": "u-helper", "kind": "agent", "handle": "helper", "delegated_by": "u-artist", "delegated_task": "t-1"}
		gone := M{"workspace_id": games, "user_id": "u-gone", "kind": "agent", "handle": "gone", "removed_at": float64(3), "suspended_at": float64(2)}
		for _, row := range []M{person, agent, helper, gone} {
			if !memberRow(im, row) {
				t.Fatalf("did not come: %v", row)
			}
		}
		if person["suspended_at"] != nil {
			t.Errorf("a person was suspended: %v", person)
		}
		if agent["suspended_at"] != now || agent["removed_at"] != nil || agent["listening_until"] != nil || agent["connected_at"] != nil {
			t.Errorf("the agent: %v", agent)
		}
		if helper["removed_at"] != now || helper["suspended_at"] != now || helper["delegated_by"] != nil || helper["delegated_task"] != nil {
			t.Errorf("the helper: %v", helper)
		}
		if gone["removed_at"] != float64(3) || gone["suspended_at"] != float64(2) {
			t.Errorf("an agent removed before: %v", gone)
		}
		if !slices.Equal(im.report.Agents, []string{"@artist in games"}) || !slices.Equal(im.report.Helpers, []string{"@helper in games"}) {
			t.Errorf("agents %v, helpers %v", im.report.Agents, im.report.Helpers)
		}
		if memberRow(im, M{"workspace_id": music, "user_id": cy, "kind": "person"}) {
			t.Error("a member of music came")
		}
	})

	t.Run("tasks", func(t *testing.T) {
		im := planned(true)
		im.clearWait["t-1"] = true
		held := M{"id": "t-1", "workspace_id": games, "lease_holder_id": "u-artist", "lease_until": float64(9), "waiting_on_id": ada, "waiting_on_note": "answer: Delete?"}
		waits := M{"id": "t-2", "workspace_id": games, "waiting_on_id": ada, "waiting_on_note": "answer: Which?"}
		if !taskRow(im, held) || !taskRow(im, waits) {
			t.Fatal("a task did not come")
		}
		for _, col := range []string{"lease_holder_id", "lease_until", "waiting_on_id", "waiting_on_note"} {
			if held[col] != nil {
				t.Errorf("%s stayed: %v", col, held)
			}
		}
		if waits["waiting_on_id"] != ada {
			t.Errorf("a wait on an open question went: %v", waits)
		}
		// Each with a thread of its own, of a fresh id, to load before it.
		if len(im.newThreads) != 2 || held["thread_id"] == "" || held["thread_id"] == waits["thread_id"] || held["thread_id"] == "t-1" ||
			im.newThreads[0]["id"] != held["thread_id"] || im.newThreads[0]["kind"] != core.ThreadTask || im.threadOf[rowOf{"task", "t-1"}] != core.ThreadID(str(held, "thread_id")) {
			t.Errorf("the tasks' threads: %v, %v, %v", held, waits, im.newThreads)
		}
	})

	t.Run("decisions", func(t *testing.T) {
		im := planned(true)
		approval := M{"id": "d-1", "workspace_id": games, "task_id": "t-1", "kind": "approval", "state": "open", "question": "Delete?", "unclear_note": "which one?", "action": "task.delete"}
		choice := M{"id": "d-2", "workspace_id": games, "task_id": "t-1", "kind": "choice", "state": "open"}
		answered := M{"id": "d-3", "workspace_id": games, "task_id": "t-1", "kind": "approval", "state": "picked", "outcome": "approved"}
		for _, row := range []M{approval, choice, answered} {
			if !decisionRow(im, row) {
				t.Fatalf("did not come: %v", row)
			}
		}
		if approval["state"] != core.StateNotNeeded || approval["outcome_note"] != approvalClosedNote || approval["decided_at"] != now || approval["unclear_note"] != nil || approval["action"] != "task.delete" {
			t.Errorf("the open approval: %v", approval)
		}
		if approval["thread_id"] != "th-1" || approval["task_id"] != nil {
			t.Errorf("the decision is not in its task's thread: %v", approval)
		}
		if decisionRow(im, M{"id": "d-9", "workspace_id": games, "task_id": "t-9", "kind": "choice", "state": "open"}) {
			t.Error("a decision on a task that does not come came")
		}
		if choice["state"] != "open" || answered["state"] != "picked" || answered["outcome"] != "approved" {
			t.Errorf("the others changed: %v, %v", choice, answered)
		}
		if !slices.Equal(im.report.Approvals, []string{`OPS-1 "Delete?" in games`}) {
			t.Errorf("approvals: %v", im.report.Approvals)
		}
	})

	t.Run("comments", func(t *testing.T) {
		im := planned(true)
		row := M{"id": "c-2", "workspace_id": games, "session_id": "s-1", "body": "done", "task_id": "t-1", "subject_type": "decision_option", "subject_id": "o-1",
			"kind": "result", "evidence": M{"verified": "go test"}}
		if !commentRow(im, row) || row["session_id"] != nil || row["body"] != "done" || row["thread_id"] != "th-1" ||
			row["decision_id"] != "d-1" || row["option_id"] != "o-1" || row["kind"] != "result" || row["task_id"] != nil || row["subject_type"] != nil ||
			row["evidence"] != nil || !reflect.DeepEqual(row["extras"], map[string]any{"evidence": M{"verified": "go test"}}) {
			t.Errorf("the comment: %v", row)
		}
		plain := M{"id": "c-3", "workspace_id": games, "task_id": "t-1", "subject_type": "task", "subject_id": "t-1", "kind": "comment"}
		if !commentRow(im, plain) || plain["kind"] != core.MessagePlain || plain["decision_id"] != nil || plain["extras"] != nil {
			t.Errorf("a plain comment: %v", plain)
		}
		if commentRow(im, M{"id": "c-4", "workspace_id": games, "doc_id": "p-9", "subject_type": "doc", "subject_id": "p-9"}) {
			t.Error("a comment on a page that does not come came")
		}
	})

	t.Run("attachments", func(t *testing.T) {
		im := planned(true)
		for _, tc := range []struct {
			row  M
			want M
		}{
			{M{"id": "a-1", "workspace_id": games, "subject_type": "comment", "subject_id": "c-1", "task_id": "t-1"}, M{"thread_id": "th-1", "message_id": "c-1"}},
			{M{"id": "a-2", "workspace_id": games, "subject_type": "decision_option", "subject_id": "o-1"}, M{"thread_id": "th-1", "decision_id": "d-1", "option_id": "o-1"}},
			{M{"id": "a-3", "workspace_id": games, "subject_type": "task", "subject_id": "t-1", "task_id": "t-1"}, M{"thread_id": "th-1"}},
		} {
			if !attachmentRow(im, tc.row) {
				t.Fatalf("did not come: %v", tc.row)
			}
			for _, col := range []string{"thread_id", "message_id", "decision_id", "option_id", "subject_type", "subject_id", "task_id"} {
				if fmt.Sprint(tc.row[col]) != fmt.Sprint(tc.want[col]) {
					t.Errorf("%s: %s is %v, want %v", tc.row["id"], col, tc.row[col], tc.want[col])
				}
			}
		}
	})

	t.Run("connected accounts, passkeys and recovery codes come with their person", func(t *testing.T) {
		im := planned(false)
		if !identityRow(im, M{"user_id": ada, "provider": "github"}) || identityRow(im, M{"user_id": cy}) {
			t.Error("connected accounts")
		}
		if !passkeyRow(im, M{"user_id": ada, "credential_id": "k"}) || passkeyRow(im, M{"user_id": cy}) || !im.withPasskey[ada] || im.withPasskey[cy] {
			t.Error("passkeys")
		}
		if !recoveryCodeRow(im, M{"user_id": ada}) || recoveryCodeRow(im, M{"user_id": cy}) {
			t.Error("recovery codes")
		}
		im.withoutSecondStep[ada] = true
		if recoveryCodeRow(im, M{"user_id": ada}) {
			t.Error("recovery codes came without their second step")
		}
	})

	t.Run("the audit log", func(t *testing.T) {
		im := planned(true)
		if !auditRow(im, M{"action": "install.set_up"}) || !auditRow(im, M{"workspace_id": games}) || !auditRow(im, M{"workspace_id": music}) {
			t.Error("the whole of it did not come with the whole install")
		}
		im.some = true
		if auditRow(im, M{"action": "install.set_up"}) || auditRow(im, M{"workspace_id": games}) || im.report.NotCarried["audit_log"] != 2 {
			t.Error("some of it came with --workspace")
		}
	})

	t.Run("settings", func(t *testing.T) {
		mail := func() M {
			return M{"name": "mail", "value": M{"host": "smtp.example.com", "password": sealedV1}}
		}
		backup := M{"name": "backup", "value": M{"daily": true, "copy_to": M{"kind": "bucket", "bucket": M{"bucket": "b", "secret_key": sealedV1}}}}
		metrics := M{"name": "metrics.token", "value": sealedV1}
		name := M{"name": "install.name", "value": "Games Inc"}

		im := planned(true)
		for _, row := range []M{mail(), metrics, name} {
			if !settingRow(im, row) {
				t.Errorf("with the secret, %v did not come", row)
			}
		}
		if kept := mail(); !settingRow(im, kept) || kept["value"].(M)["password"] != sealedV1 {
			t.Errorf("with the secret, the mail password went: %v", kept)
		}

		im = planned(false)
		left := mail()
		if !settingRow(im, left) || left["value"].(M)["password"] != nil || left["value"].(M)["host"] != "smtp.example.com" {
			t.Errorf("mail: %v", left)
		}
		if !settingRow(im, backup) || backup["value"].(M)["copy_to"] != nil || backup["value"].(M)["daily"] != true {
			t.Errorf("backup: %v", backup)
		}
		if !settingRow(im, metrics) || !im.report.MetricsTokenNew {
			t.Error("the metrics token was not replaced")
		}
		if tok, err := otherSealer.Open(metrics["value"].(string)); err != nil || tok != "fresh" {
			t.Errorf("the new metrics token: %q, %v", tok, err)
		}
		if !settingRow(im, name) {
			t.Error("a setting without a secret did not come")
		}
		if !settingRow(im, M{"name": "mail", "value": M{"host": "smtp.example.com"}}) {
			t.Error("a mail setting without a password did not come")
		}
		google := M{"name": "auth.google", "value": M{"enabled": true, "client_id": "id", "client_secret": sealedV1}}
		push := M{"name": "push", "value": M{"public_key": "pub", "private_key": sealedV1}}
		if !settingRow(im, google) || google["value"].(M)["client_secret"] != nil || google["value"].(M)["client_id"] != "id" {
			t.Errorf("auth.google: %v", google)
		}
		if !settingRow(im, push) || push["value"].(M)["private_key"] != nil {
			t.Errorf("push: %v", push)
		}
		want := []string{"the password of the setting mail", "where the setting backup copies backups to (bucket b), as its keys do not open: backups stay on this server",
			"the client secret of the setting auth.google", "the private key of the setting push"}
		if !slices.Equal(im.report.LeftOut, want) {
			t.Errorf("left out:\n%q\nwant\n%q", im.report.LeftOut, want)
		}
	})

	t.Run("webhooks", func(t *testing.T) {
		with := M{"workspace_id": games, "name": "Chat", "secret": sealedV1, "active": true}
		if !webhookRow(planned(true), with) || with["secret"] != sealedV1 || with["active"] != true {
			t.Errorf("with the secret: %v", with)
		}
		im := planned(false)
		sealed := M{"workspace_id": games, "name": "Chat", "secret": sealedV1, "active": true}
		plain := M{"workspace_id": games, "name": "Old", "secret": "plain:abc", "active": true}
		none := M{"workspace_id": games, "name": "Open", "active": true}
		for _, row := range []M{sealed, plain, none} {
			if !webhookRow(im, row) {
				t.Fatalf("did not come: %v", row)
			}
		}
		if sealed["secret"] != "" || sealed["active"] != false {
			t.Errorf("the sealed one: %v", sealed)
		}
		if plain["secret"] != "plain:abc" || plain["active"] != true || none["active"] != true {
			t.Errorf("one with nothing sealed changed: %v, %v", plain, none)
		}
		if len(im.report.LeftOut) != 1 || webhookRow(im, M{"workspace_id": music}) {
			t.Errorf("left out %v", im.report.LeftOut)
		}
	})

	t.Run("integrations", func(t *testing.T) {
		im := planned(false)
		sealed := M{"workspace_id": games, "kind": "github", "name": "repo", "secret": sealedV1, "hook_secret": "plain:hook", "active": true}
		public := M{"workspace_id": games, "kind": "github", "name": "public", "active": true}
		if !integrationRow(im, sealed) || !integrationRow(im, public) {
			t.Fatal("an integration did not come")
		}
		if sealed["secret"] != "" || sealed["hook_secret"] != "plain:hook" || sealed["active"] != false {
			t.Errorf("the sealed one: %v", sealed)
		}
		if public["active"] != true || len(im.report.LeftOut) != 1 {
			t.Errorf("the public one: %v; left out %v", public, im.report.LeftOut)
		}
		kept := M{"workspace_id": games, "secret": sealedV1, "active": true}
		if !integrationRow(planned(true), kept) || kept["secret"] != sealedV1 {
			t.Errorf("with the secret: %v", kept)
		}
	})

	t.Run("each sealed value on its own", func(t *testing.T) {
		// With the old install's secret, a value it does not open (damaged,
		// or sealed with yet another) is left out alone, and named.
		im := planned(true)
		elsewhere, _ := otherSealer.Seal("hook")
		repo := M{"workspace_id": games, "kind": "github", "name": "repo", "secret": sealedV1, "hook_secret": elsewhere, "active": true}
		if !integrationRow(im, repo) || repo["secret"] != sealedV1 || repo["hook_secret"] != "" || repo["active"] != false {
			t.Errorf("the integration: %v", repo)
		}
		if !secretRow(im, M{"workspace_id": games, "name": "A", "value": sealedV1}) || secretRow(im, M{"workspace_id": games, "name": "B", "value": "v1:damaged"}) {
			t.Error("the vault")
		}
		mail := M{"name": "mail", "value": M{"host": "h", "password": "v1:damaged"}}
		if !settingRow(im, mail) || mail["value"].(M)["password"] != nil {
			t.Errorf("mail: %v", mail)
		}
		want := []string{`the signing secret of the github integration "repo" in games, which comes turned off`, "the vault secret B in games", "the password of the setting mail"}
		if !slices.Equal(im.report.LeftOut, want) || im.report.Sealed != 2 {
			t.Errorf("left out:\n%q\nwant\n%q\n%d came", im.report.LeftOut, want, im.report.Sealed)
		}
	})

	t.Run("an enrollment never finished", func(t *testing.T) {
		im := planned(false)
		row := M{"id": ada, "kind": "person", "password_hash": "argon2id", "totp_secret": sealedV1}
		if !userRow(im, row) || row["totp_secret"] != nil || len(im.report.LeftOut) != 0 {
			t.Errorf("Ada: %v; left out %v", row, im.report.LeftOut)
		}
	})

	t.Run("the vault", func(t *testing.T) {
		if !secretRow(planned(true), M{"workspace_id": games, "name": "DEPLOY_TOKEN", "value": sealedV1}) {
			t.Error("with the secret, the vault secret did not come")
		}
		im := planned(false)
		if secretRow(im, M{"workspace_id": games, "name": "DEPLOY_TOKEN", "value": sealedV1}) || !slices.Equal(im.report.LeftOut, []string{"the vault secret DEPLOY_TOKEN in games"}) {
			t.Errorf("without it: left out %v", im.report.LeftOut)
		}
	})
}

// TestEveryTableIsNamed: each table the store registers is named once, as
// carried as it is, with a rule, not carried, or new since 0.12.1, so that
// a table added later cannot be left out unnoticed. Every name is a table
// this version has, or one only 0.12.1 had and that is not carried.
func TestEveryTableIsNamed(t *testing.T) {
	lists := map[string][]string{"asTheyAre": asTheyAre, "rules": slices.Sorted(maps.Keys(rules)), "notCarried": notCarried, "newSinceOld": newSinceOld}
	named := map[string][]string{}
	for list, tables := range lists {
		for _, table := range tables {
			named[table] = append(named[table], list)
		}
	}
	// A table renamed is named by the name 0.12.1 gave it.
	oldName := map[string]string{}
	for old, now := range renamed {
		oldName[now] = old
	}
	for _, tb := range store.Tables() {
		if name := cmp.Or(oldName[tb.Name], tb.Name); len(named[name]) != 1 {
			t.Errorf("%s is named in %v: name it once", name, named[name])
		}
	}
	onlyOld := []string{"connect_codes", "listeners", "agent_sessions"}
	for table, in := range named {
		if _, ok := store.TableNamed(cmp.Or(renamed[table], table)); !ok && (!slices.Contains(onlyOld, table) || !slices.Equal(in, []string{"notCarried"})) {
			t.Errorf("%s (in %v) is no table of this version's", table, in)
		}
	}
	for _, table := range asTheyAre {
		if tb, ok := store.TableNamed(table); ok && tb.Global {
			t.Errorf("%s is the install's, not a workspace's: it needs a rule for whose rows come", table)
		}
	}
}

// TestWhatAnOldRowNamesByTypeIsNamedAnew: an agent that had to have
// comment.create approved has to have message.create approved; a webhook
// or a rule that heard comments hears messages.
func TestWhatAnOldRowNamesByTypeIsNamedAnew(t *testing.T) {
	im := planned(true)
	agent := M{"workspace_id": games, "user_id": "u-artist", "kind": "agent", "handle": "artist",
		"scope": M{"projects": []any{"p-1"}, "needs_approval": []any{"comment.create", "comment.delete", "conversation.fresh", "task.delete"}}}
	if !memberRow(im, agent) {
		t.Fatal("the agent did not come")
	}
	scope := agent["scope"].(M)
	if !reflect.DeepEqual(scope["needs_approval"], []any{"message.create", "message.delete", "session.fresh", "task.delete"}) ||
		!reflect.DeepEqual(scope["projects"], []any{"p-1"}) {
		t.Errorf("the agent's scope: %v", scope)
	}
	hook := M{"workspace_id": games, "name": "Chat", "active": true, "event_types": []any{"comment.*", "comment.created", "task.created"}}
	if !webhookRow(im, hook) || !reflect.DeepEqual(hook["event_types"], []any{"message.*", "message.created", "task.created"}) {
		t.Errorf("the webhook: %v", hook)
	}
	every := M{"workspace_id": games, "name": "All", "active": true}
	if !webhookRow(im, every) {
		t.Fatal("a webhook of every type did not come")
	}
	if _, ok := every["event_types"]; ok {
		t.Errorf("a webhook of every type was given types: %v", every)
	}
	rule := M{"workspace_id": games, "name": "Replies", "match_on": M{"event_types": []any{"comment.updated", "conversation.*"}, "project_id": "p-1"}}
	if !ruleRow(im, rule) || !reflect.DeepEqual(rule["match_on"], M{"event_types": []any{"message.updated", "session.*"}, "project_id": "p-1"}) {
		t.Errorf("the rule: %v", rule)
	}
	if ruleRow(im, M{"workspace_id": "w-other", "name": "Not chosen"}) {
		t.Error("a rule of a workspace that does not come came")
	}
}

// TestATaskAndAPageOfOneIDKeepTheirOwnThreads: ids are unique within a
// kind only, so a task and a page that share one each come with their own
// thread, and what was on each lands in that one's thread.
func TestATaskAndAPageOfOneIDKeepTheirOwnThreads(t *testing.T) {
	im := planned(true)
	im.threadOf = nil
	task := M{"id": "x-1", "workspace_id": games, "project_id": "p-secret", "created_at": float64(1)}
	page := M{"id": "x-1", "workspace_id": games, "created_at": float64(2)}
	if !taskRow(im, task) || !docRow(im, page) || task["thread_id"] == page["thread_id"] {
		t.Fatalf("the threads: task %v, page %v", task["thread_id"], page["thread_id"])
	}
	onTask := M{"id": "c-1", "workspace_id": games, "task_id": "x-1", "subject_type": "task", "subject_id": "x-1"}
	onPage := M{"id": "c-2", "workspace_id": games, "doc_id": "x-1", "subject_type": "doc", "subject_id": "x-1"}
	if !commentRow(im, onTask) || !commentRow(im, onPage) || onTask["thread_id"] != task["thread_id"] || onPage["thread_id"] != page["thread_id"] {
		t.Errorf("the comments: on the task %v, on the page %v", onTask["thread_id"], onPage["thread_id"])
	}
	question := M{"id": "x-1", "workspace_id": games, "task_id": "x-1", "state": "picked"}
	if !decisionRow(im, question) || question["thread_id"] != task["thread_id"] {
		t.Errorf("the question: %v", question["thread_id"])
	}
	for _, tc := range []struct {
		row  M
		want any
	}{
		{M{"id": "a-1", "workspace_id": games, "subject_type": "task", "subject_id": "x-1", "task_id": "x-1"}, task["thread_id"]},
		{M{"id": "a-2", "workspace_id": games, "subject_type": "doc", "subject_id": "x-1"}, page["thread_id"]},
		{M{"id": "a-3", "workspace_id": games, "subject_type": "comment", "subject_id": "c-2"}, page["thread_id"]},
		{M{"id": "a-4", "workspace_id": games, "subject_type": "decision", "subject_id": "x-1"}, task["thread_id"]},
	} {
		if !attachmentRow(im, tc.row) || tc.row["thread_id"] != tc.want {
			t.Errorf("the file %s: %v, want %v", tc.row["id"], tc.row["thread_id"], tc.want)
		}
	}
}
