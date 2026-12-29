package backup_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/agrigoryan/quadit/internal/backup"
	"github.com/agrigoryan/quadit/internal/blob"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestARestoreGivesEveryWorkspaceItsAgentsRow: a workspace's row of the
// agents comes back as the archive has it; from an archive made at schema
// 52, which has none, every workspace gets one, allowed and on, as the
// upgrade to 53 left every workspace there was.
func TestARestoreGivesEveryWorkspaceItsAgentsRow(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		src := testdb.SQLite(t)
		srcFiles, _ := blob.NewDisk(t.TempDir())
		ws, _, _ := fill(t, src, srcFiles)
		testdb.Agents(t, src, ws.ID)
		// The install admin did not allow this one, gave it a ceiling, and
		// turned off allowing new workspaces by default.
		if err := src.Write(ctx, ws.ID, func(tx store.Tx) error {
			if _, err := tx.Update(ctx, "workspace_agents", map[string]any{"allowed": false, "ceiling": 2}, store.Eq("workspace_id", ws.ID)); err != nil {
				return err
			}
			_, err := tx.Update(ctx, "agent_settings", map[string]any{"new_workspaces_allowed": false}, store.Eq("id", 1))
			return err
		}); err != nil {
			t.Fatal(err)
		}
		var archive bytes.Buffer
		if _, err := backup.Write(ctx, src, srcFiles, nil, "test", &archive); err != nil {
			t.Fatal(err)
		}

		files, _ := blob.NewDisk(t.TempDir())
		if _, err := backup.Restore(ctx, st, files, nil, bytes.NewReader(archive.Bytes())); err != nil {
			t.Fatal(err)
		}
		var a core.WorkspaceAgents
		if err := st.In(ws.ID).Get(ctx, &a, store.Eq("workspace_id", ws.ID)); err != nil || a.Allowed || a.Ceiling == nil || *a.Ceiling != 2 {
			t.Fatalf("the row as the archive has it: %+v, %v", a, err)
		}
		var settings core.AgentSettings
		if err := st.In("").Get(ctx, &settings, store.Eq("id", 1)); err != nil || settings.NewWorkspacesAllowed {
			t.Fatalf("schema 53 restore must keep new_workspaces_allowed=false: %+v, %v", settings, err)
		}

		// A real schema 52 archive has no workspace_agents table and no
		// new_workspaces_allowed key on agent_settings.
		other := testdb.SQLite(t)
		older := withSchema(t, withoutColumn(t, without(t, beforeOwners(t, archive.Bytes()), "db/workspace_agents.jsonl"), "db/agent_settings.jsonl", "new_workspaces_allowed"), store.OldestSchema, "test")
		if _, err := backup.Restore(ctx, other, files, nil, bytes.NewReader(older)); err != nil {
			t.Fatal(err)
		}
		if err := other.In(ws.ID).Get(ctx, &a, store.Eq("workspace_id", ws.ID)); err != nil || !a.Allowed || !a.Enabled || a.Ceiling != nil {
			t.Fatalf("the row of an archive of schema 52: %+v, %v", a, err)
		}
		if err := other.In("").Get(ctx, &settings, store.Eq("id", 1)); err != nil || !settings.NewWorkspacesAllowed {
			t.Fatalf("schema 52 restore must default new_workspaces_allowed=true: %+v, %v", settings, err)
		}
	})
}

// without is an archive without the member name, its manifest's entry
// gone with it.
func without(t *testing.T, archive []byte, name string) []byte {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var out bytes.Buffer
	gw := gzip.NewWriter(&out)
	tw := tar.NewWriter(gw)
	found := false
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if h.Name == name {
			found = true
			continue
		}
		if h.Name == "manifest.json" {
			var m backup.Manifest
			if err := json.Unmarshal(body, &m); err != nil {
				t.Fatal(err)
			}
			m.Entries = slices.DeleteFunc(m.Entries, func(e backup.Entry) bool { return e.Name == name })
			body, _ = json.Marshal(m)
			h.Size = int64(len(body))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if !found {
		t.Fatalf("the archive has no %s", name)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// withoutColumn removes a JSON field from every row of an archive member.
func withoutColumn(t *testing.T, archive []byte, name, field string) []byte {
	t.Helper()
	return withRows(t, archive, name, func(row map[string]any) { delete(row, field) })
}

// beforeOwners is an archive with its chats as they were before they had an
// owner (store.ChatOwnersSchema): each started by someone.
func beforeOwners(t *testing.T, archive []byte) []byte {
	t.Helper()
	return withRows(t, archive, "db/chats.jsonl", func(row map[string]any) {
		row["created_by"] = row["person_id"]
		delete(row, "person_id")
		delete(row, "main")
	})
}

// withRows changes every line of a jsonl archive member and updates its
// manifest size and sha256.
func withRows(t *testing.T, archive []byte, name string, change func(row map[string]any)) []byte {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	type entry struct {
		h    tar.Header
		body []byte
	}
	var files []entry
	var updated []byte
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if h.Name == name {
			var lines [][]byte
			for line := range bytes.SplitSeq(bytes.TrimRight(body, "\n"), []byte("\n")) {
				if len(line) == 0 {
					continue
				}
				var row map[string]any
				if err := json.Unmarshal(line, &row); err != nil {
					t.Fatal(err)
				}
				change(row)
				b, err := json.Marshal(row)
				if err != nil {
					t.Fatal(err)
				}
				lines = append(lines, b)
			}
			body = append(bytes.Join(lines, []byte("\n")), '\n')
			updated = body
			h.Size = int64(len(body))
		}
		files = append(files, entry{h: *h, body: body})
	}
	if updated == nil {
		t.Fatalf("the archive has no %s", name)
	}
	var out bytes.Buffer
	gw := gzip.NewWriter(&out)
	tw := tar.NewWriter(gw)
	for _, f := range files {
		if f.h.Name == "manifest.json" {
			var m backup.Manifest
			if err := json.Unmarshal(f.body, &m); err != nil {
				t.Fatal(err)
			}
			for i := range m.Entries {
				if m.Entries[i].Name == name {
					m.Entries[i].Size = int64(len(updated))
					sum := sha256.Sum256(updated)
					m.Entries[i].SHA256 = hex.EncodeToString(sum[:])
				}
			}
			f.body, _ = json.Marshal(m)
			f.h.Size = int64(len(f.body))
		}
		if err := tw.WriteHeader(&f.h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(f.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
