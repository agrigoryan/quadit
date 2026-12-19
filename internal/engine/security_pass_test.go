package engine_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestPhase5ASecurityPassEngine covers the engine side of R1 (N4 cross-chat
// approvals, A2-2 lost-page file re-attach) and R2 (N5b purged chat id reuse
// and cross-kind id collisions).
func TestPhase5ASecurityPassEngine(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		mia := sw.person("mia")
		var alphaMember core.Member
		sw.ok("read alpha", sw.db().Get(sw.ctx(), &alphaMember, store.Eq("handle", "alpha")))
		alphaID := alphaMember.UserID
		sw.do(sw.owner.ID, "agent.update", M{"id": alphaID, "scope": M{"needs_approval": []string{"task.delete"}}})
		taskKey := sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Target task", "assignee": "@alpha"}).Key
		var task core.Task
		sw.ok("read task", sw.db().Get(sw.ctx(), &task, store.Eq("key", taskKey)))

		// N4: Open and approve a task.delete approval in a separate chat C-1.
		chatRes := sw.do(sw.owner.ID, "chat.create", M{"project": "SVA", "agent": "@alpha", "message": "Chat work"})
		decRes := sw.do(alphaID, "decision.open", M{
			"chat":     chatRes.Key,
			"kind":     core.DecisionApproval,
			"question": "Delete target?",
			"action":   "task.delete",
			"args":     M{"id": task.ID},
			"ask":      sw.owner.ID,
		})
		sw.do(sw.owner.ID, "decision.pick", M{"id": decRes.Ref, "outcome": core.OutcomeApproved})

		// Grant @alpha a run on task SVA-1 (a different thread than chat C-1).
		g := sw.grant()
		var run core.Run
		sw.ok("read run", sw.db().Get(sw.ctx(), &run, store.Eq("id", g.Ref.Run)))
		if run.ThreadID != task.ThreadID {
			g = sw.grant()
			sw.ok("read run 2", sw.db().Get(sw.ctx(), &run, store.Eq("id", g.Ref.Run)))
		}
		if run.ThreadID != task.ThreadID {
			t.Fatalf("expected task run on %s, got %s", task.ThreadID, run.ThreadID)
		}
		sw.ok("preparing", sw.r.Preparing(g.Ref))
		sw.ok("launched", sw.r.Launched(g.Ref))
		var runTok core.APIToken
		sw.ok("read run token", sw.db().Get(sw.ctx(), &runTok, store.Eq("run_id", run.ID), store.Null("revoked_at")))

		// From the task run, trying to probe with wrong args OR consume with matching args
		// must fail with the generic needs_approval refusal (never leaking approved args
		// and never marking action_used_at).
		rawWrong, _ := json.Marshal(M{"id": id.New()})
		_, err := sw.e.Apply(sw.ctx(), sw.ws.ID, engine.Actor{UserID: alphaID, Run: run.ID, Token: runTok.ID},
			engine.Change{ID: id.New(), Type: "task.delete", Args: rawWrong, Approval: decRes.Ref})
		var e *engine.Error
		if !errors.As(err, &e) || e.Code != engine.CodeNeedsApproval || strings.Contains(e.Message, task.ID) {
			t.Fatalf("N4 wrong-args probe leaked or failed wrong: %v", err)
		}

		rawRight, _ := json.Marshal(M{"id": task.ID})
		_, err = sw.e.Apply(sw.ctx(), sw.ws.ID, engine.Actor{UserID: alphaID, Run: run.ID, Token: runTok.ID},
			engine.Change{ID: id.New(), Type: "task.delete", Args: rawRight, Approval: decRes.Ref})
		if !errors.As(err, &e) || e.Code != engine.CodeNeedsApproval {
			t.Fatalf("N4 cross-chat approval consumption was not refused: %v", err)
		}
		var decAfter core.Decision
		sw.ok("read decision", sw.db().Get(sw.ctx(), &decAfter, store.Eq("id", decRes.Ref)))
		if decAfter.ActionUsedAt != 0 {
			t.Fatalf("N4 cross-chat attempt marked approval used")
		}

		// A2-2: Mia uploads a file, attaches it to a private page shared with her,
		// then loses access to that private page -> cannot re-attach to a public task.
		docID := sw.do(sw.owner.ID, "doc.create", M{"title": "Secret page", "private": true, "shared_with": []string{mia}}).Ref
		f := core.File{ID: id.New(), WorkspaceID: sw.ws.ID, Name: "secret.txt", ContentType: "text/plain", Size: 5,
			StorageKey: sw.ws.ID + "/secret", State: core.FileReady, UploadedBy: mia, CreatedAt: 1}
		sw.ok("claim file id", engine.ClaimID(sw.ctx(), sw.db(), sw.ws.ID, "file", f.ID))
		sw.ok("insert file", sw.db().Insert(sw.ctx(), f))
		sw.do(mia, "attachment.add", M{"doc": docID, "file": f.ID})
		sw.do(sw.owner.ID, "doc.update", M{"id": docID, "shared_with": []string{}})
		if _, err := sw.try(mia, "attachment.add", M{"task": taskKey, "file": f.ID}); err == nil {
			t.Fatalf("A2-2: uploader who lost private page access was allowed to re-attach file to public task")
		}

		// R2 / N5b: Purged chat UUID cannot be reused for a new chat; thread UUID cannot be reused for a doc.
		chatID := chatRes.Ref
		var ch core.Chat
		sw.ok("read chat", sw.db().Get(sw.ctx(), &ch, store.Eq("id", chatID)))
		sw.do(sw.owner.ID, "chat.delete", M{"id": chatID})
		if _, _, err := sw.e.PurgeTrash(sw.ctx(), -time.Hour); err != nil {
			t.Fatal(err)
		}
		_, err = sw.try(sw.owner.ID, "chat.create", M{"id": chatID, "project": "SVA", "agent": "@alpha", "message": "Reuse purged id"})
		if !errors.As(err, &e) || e.Code != engine.CodeConflict || e.Reason != engine.ReasonInUse {
			t.Fatalf("N5b: reusing purged chat id got %v, want conflict/in_use", err)
		}
		_, err = sw.try(sw.owner.ID, "doc.create", M{"id": string(ch.ThreadID), "title": "Reuse thread id"})
		if !errors.As(err, &e) || e.Code != engine.CodeConflict || e.Reason != engine.ReasonInUse {
			t.Fatalf("R2: reusing thread id for doc got %v, want conflict/in_use", err)
		}

		// P1 #4: Server-generated default status IDs are reserved in entity_ids
		// and cannot be reused by another entity kind.
		var statuses []core.Status
		sw.ok("list statuses", sw.db().List(sw.ctx(), &statuses, store.Q{}))
		if len(statuses) == 0 {
			t.Fatal("expected default statuses")
		}
		_, err = sw.try(sw.owner.ID, "doc.create", M{"id": statuses[0].ID, "title": "Reuse status id"})
		if !errors.As(err, &e) || e.Code != engine.CodeConflict || e.Reason != engine.ReasonInUse {
			t.Fatalf("P1 #4: reusing default status id got %v, want conflict/in_use", err)
		}

		// P3 #1: relation.add idempotency returns the existing relation without
		// failing when the caller supplies the existing relation's own id.
		task2Key := sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Second task"}).Key
		relID := id.New()
		sw.do(sw.owner.ID, "relation.add", M{"id": relID, "task": taskKey, "type": "relates", "other": task2Key})
		again := sw.do(sw.owner.ID, "relation.add", M{"id": relID, "task": taskKey, "type": "relates", "other": task2Key})
		if again.Ref != relID {
			t.Fatalf("P3 #1: idempotent relation.add returned %q, want %q", again.Ref, relID)
		}
	})
}
