package engine_test

import (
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

// TestAWorkspaceChatIsItsPersonsAlone: what happens in a person's own chat
// is told to them alone, and nobody else, owners and admins included,
// finds it, writes in it or changes it.
func TestAWorkspaceChatIsItsPersonsAlone(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		bea, other := sw.person("bea"), sw.person("cy")
		ch := sw.chatRow(sw.ask(bea, sw.workspaceChat(bea), "@alpha", "Look across the workspace @cy"))

		evs, err := sw.db().Events(sw.ctx(), store.EventFilter{ScopeType: core.ThreadChat, ScopeID: string(ch.ID), Limit: 100})
		sw.ok("events", err)
		if len(evs) == 0 {
			t.Fatal("no events in the chat")
		}
		for _, ev := range evs {
			if ev.AudienceID != bea && ev.EntityType != "notification" {
				t.Fatalf("event %s (%s) is told to %q, want %q alone", ev.Type, ev.EntityType, ev.AudienceID, bea)
			}
		}
		if n := sw.rows("notifications", store.Eq("user_id", other), store.Eq("thread_id", ch.ThreadID)); n != 0 {
			t.Fatalf("@cy, named in bea's own chat, was told %d times", n)
		}

		var run core.Run
		sw.ok("the run", sw.db().Get(sw.ctx(), &run, store.Eq("thread_id", ch.ThreadID)))
		for _, outsider := range []string{sw.owner.ID, other} {
			sw.refused(engine.CodeNotFound, outsider, "message.create", M{"chat": ch.Key(), "body": "intrude"})
			sw.refused(engine.CodeNotFound, outsider, "chat.set_agent", M{"id": ch.Key(), "agent": "@alpha"})
			sw.refused(engine.CodeNotFound, outsider, "chat.reset", M{"id": ch.Key()})
			sw.refused(engine.CodeNotFound, outsider, "watch.set", M{"type": "chat", "subject": ch.Key()})
			sw.refused(engine.CodeNotFound, outsider, "run.stop", M{"id": run.ID})
		}
		sw.refused(engine.CodeInvalid, bea, "decision.open", M{"chat": ch.Key(), "question": "Ask Cy?", "ask": "@cy"})
	})
}

// TestAWorkspaceChatIsGivenTheProjectsItReaches: a workspace chat's run
// starts with no project's source ready, in a folder of the chat's own,
// where its session goes on; it is given the ready sources both its person
// and its agent reach.
func TestAWorkspaceChatIsGivenTheProjectsItReaches(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st)
		sw.do(sw.owner.ID, "project.create", M{"key": "OPS", "name": "Ops"})
		sw.do(sw.owner.ID, "project.create", M{"key": "BAD", "name": "Bad"})

		sw.k.pass(engine.HoldQuiet + time.Second)
		sw.ok("open hold", sw.h.Open(sw.ctx()))
		var alpha core.Member
		sw.ok("alpha", sw.db().Get(sw.ctx(), &alpha, store.Eq("handle", "alpha")))
		ch := sw.chatRow(sw.workspaceChat(sw.owner.ID))
		out, err := sw.e.RunOutlook(sw.ctx(), sw.db(), alpha, sw.owner.ID, false, engine.ChatWork(ch), sw.k.now().UnixMilli())
		sw.ok("the outlook", err)
		if out.Outlook != engine.OutlookStarts || out.Mode != "" {
			t.Fatalf("expected starts with empty mode when no sources exist, got %+v", out)
		}

		sw.ask(sw.owner.ID, ch.Key(), "@alpha", "Plan with no sources yet")
		g0 := sw.grant()
		if g0.Chat.ID != string(ch.ID) || g0.Chat.ProjectKey != "" || len(g0.Sources) != 0 {
			t.Fatalf("expected a grant with 0 sources, got chat=%+v sources=%+v", g0.Chat, g0.Sources)
		}
		sw.ok("preparing 0", sw.r.Preparing(g0.Ref))
		sw.ok("launched 0", sw.r.Launched(g0.Ref))
		_, err = sw.r.Accept(g0.Ref, seam.Accepted{ID: id.New(), ProgramSession: "sess-1", Fresh: true, SessionGen: g0.Session.Generation})
		sw.ok("accept 0", err)
		sw.ok("end 0", sw.r.End(g0.Ref, seam.Ended{ID: id.New(), State: wire.StateDone, Final: "Done.", SessionGen: g0.Session.Generation}))
		sw.ok("reaped 0", sw.r.Reaped(sw.fence(), g0.Ref.ClaimID))

		// Verify agent_sessions stored folder = "chat:<thread_id>".
		var sess core.AgentSession
		sw.ok("session", sw.db().Get(sw.ctx(), &sess, store.Eq("thread_id", ch.ThreadID)))
		if sess.SessionState != core.SessionOK || sess.Folder != "chat:"+string(ch.ThreadID) {
			t.Fatalf("unexpected session after the accept: %+v", sess)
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

		// Second message in the same chat: must resume session AND
		// attach ONLY SVA (not OPS, which @alpha cannot read; not BAD, no source).
		sw.do(sw.owner.ID, "message.create", M{"chat": ch.Key(), "body": "Follow up with sources"})
		g1 := sw.grant()
		if !g1.Session.Resume || g1.Session.NativeSession != "sess-1" {
			t.Fatalf("expected the session to be resumed, got %+v", g1.Session)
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
	})
}
