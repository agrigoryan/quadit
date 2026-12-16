package sqlstore_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/store/sqlstore"
)

// TestUpgradeGivesAgentsNoProgramAndMakesRoomForComputers: version 40, on
// a database with agents and tokens, leaves every agent as it was with no
// program chosen yet, and every token as it was, naming no computer. A
// computer, its folder and its account can then be stored, and a workspace
// holds one computer of a machine at a time.
func TestUpgradeGivesAgentsNoProgramAndMakesRoomForComputers(t *testing.T) {
	for _, d := range []sqlstore.Dialect{sqlstore.SQLite, sqlstore.Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			ctx := context.Background()
			st := openWritableAt(t, d, 39)
			e := engine.New(st, nil)
			ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram@example.com", OwnerHandle: "aram", WorkspaceSlug: "games", WorkspaceName: "Games"})
			if err != nil {
				t.Fatal(err)
			}
			do := func(typ string, args map[string]any) string {
				t.Helper()
				raw, _ := json.Marshal(args)
				res, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: typ, Args: raw})
				if err != nil {
					t.Fatalf("%s: %v", typ, err)
				}
				return res.Ref
			}
			project := do("project.create", map[string]any{"key": "SVA", "name": "Game"})
			coder := do("agent.create", map[string]any{"program": "claude", "name": "Coder", "handle": "coder", "handoff_limit": 3})
			db := st.In(ws.ID)
			now := time.Now().UnixMilli()
			token := core.APIToken{ID: id.New(), WorkspaceID: ws.ID, UserID: owner.ID, Name: "laptop", TokenHash: "hash", Prefix: "qd_ab",
				Kind: core.TokenAPI, CreatedBy: owner.ID, CreatedAt: now}
			if err := db.Insert(ctx, token); err != nil {
				t.Fatal(err)
			}
			var before core.Member
			if err := db.Get(ctx, &before, store.Eq("user_id", coder)); err != nil {
				t.Fatal(err)
			}

			upgrade(t, st)
			var after core.Member
			if err := db.Get(ctx, &after, store.Eq("user_id", coder)); err != nil {
				t.Fatal(err)
			}
			if after.Program != "" {
				t.Errorf("an agent from before runs as %q, want no program", after.Program)
			}
			before.Program = ""
			if !reflect.DeepEqual(after, before) {
				t.Errorf("after the upgrade the agent is %+v, want %+v", after, before)
			}
			var tokenAfter core.APIToken
			if err := db.Get(ctx, &tokenAfter, store.Eq("id", token.ID)); err != nil || tokenAfter != token {
				t.Errorf("after the upgrade the token is %+v (%v), want %+v", tokenAfter, err, token)
			}

			laptop := core.Runner{ID: id.New(), WorkspaceID: ws.ID, OwnerID: owner.ID, Name: "Laptop", MachineID: "0123456789abcdef", Parallel: core.RunnerParallelDefault,
				Programs: []core.RunnerProgram{{Program: core.ProgramClaude, Version: "2.1", SignedIn: true, CheckedAt: now}}, CreatedAt: now}
			for _, row := range []any{
				laptop,
				core.RunnerFolder{ID: id.New(), RunnerID: laptop.ID, ProjectID: project, Label: "~/devel/game", Mode: core.FolderInPlace, CreatedAt: now},
				core.Account{ID: id.New(), Kind: core.AccountCLILogin, Program: core.ProgramClaude, RunnerID: laptop.ID, OwnerID: owner.ID, Billing: core.BillingUnknown},
				core.APIToken{ID: id.New(), UserID: owner.ID, Name: "Laptop", TokenHash: "runner-hash", Prefix: "qd_cd", Kind: core.TokenRunner,
					RunnerID: laptop.ID, CreatedBy: owner.ID, CreatedAt: now},
			} {
				if err := db.Insert(ctx, row); err != nil {
					t.Fatalf("%T after the upgrade: %v", row, err)
				}
			}
			var stored core.Runner
			if err := db.Get(ctx, &stored, store.Eq("id", laptop.ID)); err != nil || !reflect.DeepEqual(stored, laptop) {
				t.Errorf("the computer is stored as %+v (%v), want %+v", stored, err, laptop)
			}
			again := core.Runner{ID: id.New(), OwnerID: owner.ID, Name: "Same machine", MachineID: laptop.MachineID, Parallel: 1, CreatedAt: now}
			if err := db.Insert(ctx, again); err == nil {
				t.Error("a second computer of one machine was taken")
			}
			if _, err := db.Update(ctx, "runners", map[string]any{"removed_at": now}, store.Eq("id", laptop.ID)); err != nil {
				t.Fatal(err)
			}
			if err := db.Insert(ctx, again); err != nil {
				t.Errorf("the machine of a removed computer is not free again: %v", err)
			}
		})
	}
}
