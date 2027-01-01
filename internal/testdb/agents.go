package testdb

import (
	"context"
	"errors"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// Agents makes the install's agents ready to take runs of the projects
// whose keys are given, in workspace workspaceID: the agents on, two at a
// time; claude and codex found and signed in, each with its account; and
// each project with a source, a repository worked in in place, found ready, at /src/KEY (or, that
// path taken by another workspace's, /src/WORKSPACE/KEY). The install's
// rows, which every workspace of the database shares, are set ready again
// however an earlier test left them; a project's source there already is
// kept. It writes rows as the agents' own observations would leave them,
// and starts nothing.
func Agents(t *testing.T, st store.Store, workspaceID string, projects ...string) {
	t.Helper()
	ctx := context.Background()
	err := st.Write(ctx, workspaceID, func(tx store.Tx) error {
		var settings core.AgentSettings
		if there, err := store.Find(ctx, tx, &settings, store.Eq("id", 1)); err != nil {
			return err
		} else if !there {
			if err := tx.Insert(ctx, core.AgentSettings{ID: 1, Enabled: true, NewWorkspacesAllowed: true, ContinueInterrupted: true, Isolation: core.IsolationHost, Setup: core.SetupClean, UpdatedAt: 1}); err != nil {
				return err
			}
		} else if _, err := tx.Update(ctx, "agent_settings", map[string]any{"enabled": true, "parallel": nil, "paused": false},
			store.Eq("id", 1)); err != nil {
			return err
		}
		for _, program := range core.Programs {
			if there, err := store.Find(ctx, tx, &core.Program{}, store.Eq("program", program)); err != nil {
				return err
			} else if there {
				// A row the hold's first take made is never seen yet: it is
				// seen now, as a probe would.
				if _, err := tx.Update(ctx, "programs", map[string]any{"found": true, "version": "1.0", "path": "/bin/" + program, "obs_seq": 1,
					"seen_seq": 1, "checked_at": 1}, store.Eq("program", program), store.Eq("seen_seq", 0)); err != nil {
					return err
				}
				if _, err := tx.Update(ctx, "programs", map[string]any{"found": true, "version": "1.0", "path": "/bin/" + program},
					store.Eq("program", program)); err != nil {
					return err
				}
				if _, err := tx.Update(ctx, "host_logins", map[string]any{"signed_in": true, "sign_in": core.SignInSubscription, "obs_seq": 1, "signed_seq": 1,
					"checked_at": 1}, store.Eq("program", program), store.Eq("signed_seq", 0)); err != nil {
					return err
				}
				if _, err := tx.Update(ctx, "host_logins", map[string]any{"signed_in": true}, store.Eq("program", program)); err != nil {
					return err
				}
				if _, err := tx.Update(ctx, "accounts", map[string]any{"held_until": nil, "held_reason": nil, "limit_streak": 0},
					store.Eq("program", program)); err != nil {
					return err
				}
				continue
			}
			if err := tx.Insert(ctx, core.Program{Program: program, Found: true, Version: "1.0", Path: "/bin/" + program, ObsSeq: 1, SeenSeq: 1,
				CheckedAt: 1}); err != nil {
				return err
			}
			account := id.New()
			if err := tx.Insert(ctx, core.Account{ID: account, Kind: core.AccountHostLogin, Program: program, CreatedAt: 1}); err != nil {
				return err
			}
			if err := tx.Insert(ctx, core.HostLogin{AccountID: account, Program: program, SignedIn: true, SignIn: core.SignInSubscription,
				ObsSeq: 1, SignedSeq: 1, CheckedAt: 1}); err != nil {
				return err
			}
		}
		for _, key := range projects {
			var p core.Project
			if err := tx.Get(ctx, &p, store.Eq("key", key)); err != nil {
				return errors.Join(err, errors.New("project "+key))
			}
			if there, err := store.Find(ctx, tx, &core.ProjectSource{}, store.Eq("project_id", p.ID), store.Null("retired_at")); err != nil || there {
				if err != nil {
					return err
				}
				continue
			}
			// A path is one live source's in the install: another
			// workspace's project of the same key gets its own.
			path := "/src/" + key
			if taken, err := store.Find(ctx, st, &core.ProjectSource{}, store.Eq("path", path), store.Null("retired_at")); err != nil {
				return err
			} else if taken {
				path = "/src/" + workspaceID + "/" + key
			}
			if err := tx.Insert(ctx, core.ProjectSource{ID: id.New(), WorkspaceID: workspaceID, ProjectID: p.ID, Kind: core.SourceKindLocal, Path: path,
				Mode: core.FolderInPlace, Rev: 1, State: core.SourceReady, Canonical: path, Identity: "1:" + p.ID, CommonDir: path + "/.git", CommonID: "2:" + p.ID, CheckedBinding: 1,
				ObsSeq: 1, SeenSeq: 1, CheckedAt: 1, SetBy: p.CreatedBy, SetAt: 1}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
