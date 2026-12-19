package engine_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestProjectlessAndStandingChatLifecycle covers C18a, C18b, and C18h:
// creating a chat without a project, starter-only privacy (no admin
// exception), private event audience, notification/watcher/decision
// boundaries, and the standing chat's one-per-(starter,agent) lifecycle.
func TestProjectlessAndStandingChatLifecycle(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		bea := sw.person("bea")
		other := sw.person("cy")

		// Bea starts a projectless chat with @alpha.
		res := sw.do(bea, "chat.create", M{"agent": "@alpha", "message": "Look across the workspace @cy"})
		var ch core.Chat
		sw.ok("get chat", sw.db().Get(sw.ctx(), &ch, store.Eq("id", res.Ref)))
		if ch.ProjectID != "" || ch.Standing {
			t.Fatalf("expected projectless non-standing chat, got %+v", ch)
		}

		// Every event emitted for this chat must carry AudienceID == bea.
		evs, err := sw.db().Events(sw.ctx(), store.EventFilter{ScopeType: core.ThreadChat, ScopeID: string(ch.ID), Limit: 100})
		sw.ok("events", err)
		if len(evs) == 0 {
			t.Fatal("expected events on projectless chat")
		}
		for _, ev := range evs {
			if ev.AudienceID != bea && ev.EntityType != "notification" {
				t.Fatalf("event %s (%s) leaked with AudienceID=%q, want %q", ev.Type, ev.EntityType, ev.AudienceID, bea)
			}
		}

		// Mentioning @cy in a projectless chat must NOT notify @cy.
		var cyNotes []core.Notification
		sw.ok("cy notes", sw.db().List(sw.ctx(), &cyNotes, store.Where(store.Eq("user_id", other), store.Eq("thread_id", ch.ThreadID))))
		if len(cyNotes) != 0 {
			t.Fatalf("@cy must not be notified from @bea's private chat: %+v", cyNotes)
		}

		// Neither workspace owner/admin nor @cy can read, write, rename, archive,
		// delete, watch, stop runs, or start a fresh session on Bea's chat.
		for _, outsider := range []string{sw.owner.ID, other} {
			sw.refused(engine.CodeNotFound, outsider, "message.create", M{"chat": ch.Key(), "body": "intrude"})
			sw.refused(engine.CodeNotFound, outsider, "chat.update", M{"id": ch.Key(), "title": "hijack"})
			sw.refused(engine.CodeNotFound, outsider, "chat.delete", M{"id": ch.Key()})
			sw.refused(engine.CodeNotFound, outsider, "watch.set", M{"type": "chat", "subject": ch.Key()})
			sw.refused(engine.CodeNotFound, outsider, "session.fresh", M{"chat": ch.Key()})
		}
		var runs []core.Run
		sw.ok("runs", sw.db().List(sw.ctx(), &runs, store.Where(store.Eq("thread_id", ch.ThreadID))))
		if len(runs) != 1 {
			t.Fatalf("expected 1 run, got %d", len(runs))
		}
		sw.refused(engine.CodeNotFound, sw.owner.ID, "run.stop", M{"id": runs[0].ID})
		// Asking someone else in a private chat is refused.
		sw.refused(engine.CodeInvalid, bea, "decision.open", M{"chat": ch.Key(), "question": "Ask Cy?", "ask": "@cy"})

		// Standing chat lifecycle (C18h): created on first message, reused on
		// second, un-archived on message, freed on delete, restore conflicts if
		// a replacement standing chat exists.
		s1 := sw.do(bea, "chat.standing", M{"agent": "@alpha", "message": "First standing message"})
		var sch core.Chat
		sw.ok("get standing", sw.db().Get(sw.ctx(), &sch, store.Eq("id", s1.Ref)))
		if !sch.Standing || sch.ProjectID != "" {
			t.Fatalf("expected standing projectless chat, got %+v", sch)
		}
		s2 := sw.do(bea, "chat.standing", M{"agent": "@alpha", "message": "Second standing message"})
		if s2.Ref != s1.Ref {
			t.Fatalf("second chat.standing must reuse %s, got %s", s1.Ref, s2.Ref)
		}
		// Archive then send again: must un-archive and reuse.
		sw.do(bea, "chat.update", M{"id": sch.Key(), "archived": true})
		s3 := sw.do(bea, "chat.standing", M{"agent": "@alpha", "message": "Wake standing chat"})
		if s3.Ref != s1.Ref {
			t.Fatalf("archived standing chat must be reused, got %s", s3.Ref)
		}
		sw.ok("reloaded standing", sw.db().Get(sw.ctx(), &sch, store.Eq("id", s1.Ref)))
		if sch.ArchivedAt != 0 {
			t.Fatalf("chat.standing must un-archive existing standing chat: %+v", sch)
		}
		// Delete frees the key; a new standing chat takes it; restoring the old one fails.
		sw.do(bea, "chat.delete", M{"id": sch.Key()})
		sNew := sw.do(bea, "chat.standing", M{"agent": "@alpha", "message": "Fresh standing chat"})
		if sNew.Ref == s1.Ref {
			t.Fatal("deleted standing chat must free the key for a new one")
		}
		sw.refused(engine.CodeConflict, bea, "chat.restore", M{"id": sch.Key()})
		// Deleting the new one lets the old one restore.
		sw.do(bea, "chat.delete", M{"id": sNew.Key})
		sw.do(bea, "chat.restore", M{"id": sch.Key()})
	})
}

// TestProjectlessChatGrantAttachedSourcesAndPurge covers C18c, C18d, C18f,
// H26, and H28: granting with attached sources filtered by reach & readiness,
// granting with zero sources, session persistence & resume on chat:<thread>,
// outlook without a project, and chat_folder_remove on purge.
func TestProjectlessChatGrantAttachedSourcesAndPurge(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st)
		sw.do(sw.owner.ID, "project.create", M{"key": "OPS", "name": "Ops"})
		sw.do(sw.owner.ID, "project.create", M{"key": "BAD", "name": "Bad"})

		// Zero ready sources yet: NewChatOutlook must still say "starts" (mode ""),
		// and a projectless chat run must still grant with 0 attached sources.
		sw.k.pass(engine.HoldQuiet + time.Second)
		sw.ok("open hold", sw.h.Open(sw.ctx()))
		var alpha core.Member
		sw.ok("alpha", sw.db().Get(sw.ctx(), &alpha, store.Eq("handle", "alpha")))
		out, err := engine.NewChatOutlook(sw.ctx(), sw.db(), alpha, sw.owner.ID, false, sw.ws.ID, sw.k.now().UnixMilli())
		sw.ok("new chat outlook", err)
		if out.Outlook != engine.OutlookStarts || out.Mode != "" {
			t.Fatalf("expected starts with empty mode when no sources exist, got %+v", out)
		}

		cRes := sw.do(sw.owner.ID, "chat.create", M{"agent": "@alpha", "message": "Plan with no sources yet"})
		g0 := sw.grant()
		if g0.Chat.ID != cRes.Ref || g0.Chat.ProjectKey != "" || len(g0.Sources) != 0 {
			t.Fatalf("expected projectless grant with 0 sources, got chat=%+v sources=%+v", g0.Chat, g0.Sources)
		}
		sw.ok("preparing 0", sw.r.Preparing(g0.Ref))
		sw.ok("launched 0", sw.r.Launched(g0.Ref))
		_, err = sw.r.Accept(g0.Ref, seam.Accepted{ID: id.New(), ProgramSession: "sess-1", Fresh: true, SessionGen: g0.Session.Generation})
		sw.ok("accept 0", err)
		sw.ok("end 0", sw.r.End(g0.Ref, seam.Ended{ID: id.New(), State: wire.StateDone, Final: "Done.", SessionGen: g0.Session.Generation}))
		sw.ok("reaped 0", sw.r.Reaped(sw.fence(), g0.Ref.ClaimID))

		// Verify agent_sessions stored folder = "chat:<thread_id>".
		var ch core.Chat
		sw.ok("chat", sw.db().Get(sw.ctx(), &ch, store.Eq("id", cRes.Ref)))
		var sess core.AgentSession
		sw.ok("session", sw.db().Get(sw.ctx(), &sess, store.Eq("thread_id", ch.ThreadID)))
		if sess.SessionState != core.SessionOK || sess.Folder != "chat:"+string(ch.ThreadID) {
			t.Fatalf("unexpected session after projectless chat accept: %+v", sess)
		}

		// Now make SVA and OPS ready, and BAD missing; limit @alpha to SVA only.
		for _, key := range []string{"SVA", "OPS"} {
			srcPath := testdb.OSPath("/src/" + key)
			if err := sw.st.Write(sw.ctx(), sw.ws.ID, func(tx store.Tx) error {
				return tx.Insert(sw.ctx(), core.ProjectSource{
					ID: id.New(), WorkspaceID: sw.ws.ID, ProjectID: sw.projectID(key), Kind: core.SourceKindLocal,
					Path: srcPath, Mode: core.FolderWorktree, Base: "main",
					MergePolicy: core.MergeAuto, PushPolicy: core.PushAfterMerge,
					Rev: 1, State: core.SourceReady, Canonical: srcPath,
					CommonDir: testdb.OSPath("/src/" + key + "/.git"), BaseRef: "refs/heads/main",
					Identity: "id:" + key, CommonID: "repo:" + key,
					CheckedBinding: sw.h.Binding(), ObsSeq: 1, SeenSeq: 1,
					CheckedAt: 1, SetBy: sw.owner.ID, SetByInstallAdmin: true, SetAt: 1, UpdatedSeq: tx.NextSeq(),
				})
			}); err != nil {
				t.Fatal(err)
			}
		}
		sw.do(sw.owner.ID, "agent.update", M{"id": "@alpha", "scope": M{"projects": []string{"SVA"}}})

		// Second message in the same projectless chat: must resume session AND
		// attach ONLY SVA (not OPS, which @alpha cannot read; not BAD, no source).
		sw.do(sw.owner.ID, "message.create", M{"chat": ch.Key(), "body": "Follow up with sources"})
		g1 := sw.grant()
		if !g1.Session.Resume || g1.Session.NativeSession != "sess-1" {
			t.Fatalf("expected projectless chat session resume, got %+v", g1.Session)
		}
		if len(g1.Sources) != 1 || g1.Sources[0].Project != "SVA" || g1.Sources[0].Main {
			t.Fatalf("expected 1 attached source SVA (Main=false), got %+v", g1.Sources)
		}
		var runSources []core.RunSource
		sw.ok("run_sources", sw.db().List(sw.ctx(), &runSources, store.Where(store.Eq("run_id", g1.Ref.Run))))
		if len(runSources) != 1 || runSources[0].Role != core.SourceAttached || runSources[0].ProjectID != sw.projectID("SVA") {
			t.Fatalf("expected 1 attached run_source for SVA, got %+v", runSources)
		}
		sw.ok("preparing 1", sw.r.Preparing(g1.Ref))
		sw.ok("launched 1", sw.r.Launched(g1.Ref))
		_, err = sw.r.Accept(g1.Ref, seam.Accepted{ID: id.New(), ProgramSession: "sess-1", SessionGen: g1.Session.Generation})
		sw.ok("accept 1", err)
		sw.ok("end 1", sw.r.End(g1.Ref, seam.Ended{ID: id.New(), State: wire.StateDone, Final: "Done.", SessionGen: g1.Session.Generation}))
		sw.ok("reaped 1", sw.r.Reaped(sw.fence(), g1.Ref.ClaimID))

		// Delete and purge the projectless chat: must write chat_folder_remove (H28).
		sw.do(sw.owner.ID, "chat.delete", M{"id": ch.Key()})
		_, _, err = sw.e.PurgeTrash(sw.ctx(), 0)
		sw.ok("purge trash", err)
		var reqs []core.HostRequest
		sw.ok("host requests", sw.db().List(sw.ctx(), &reqs, store.Where(store.Eq("kind", core.RequestChatFolder))))
		if len(reqs) != 1 || reqs[0].AskedBy != "" || reqs[0].WorkspaceID != "" || reqs[0].ProjectID != "" {
			t.Fatalf("expected 1 chat_folder_remove host request with empty asked_by/ws/project, got %+v", reqs)
		}
		var args seam.ChatFolderArgs
		if err := json.Unmarshal(reqs[0].Args, &args); err != nil || args.Thread != string(ch.ThreadID) {
			t.Fatalf("expected chat_folder_remove for thread %s, got %s (%v)", ch.ThreadID, reqs[0].Args, err)
		}
	})
}
