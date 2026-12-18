package backup_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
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
		// The install admin did not allow this one, and gave it a ceiling.
		if err := src.Write(ctx, ws.ID, func(tx store.Tx) error {
			_, err := tx.Update(ctx, "workspace_agents", map[string]any{"allowed": false, "ceiling": 2}, store.Eq("workspace_id", ws.ID))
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

		other := testdb.SQLite(t)
		older := withSchema(t, without(t, archive.Bytes(), "db/workspace_agents.jsonl"), store.OldestSchema, "test")
		if _, err := backup.Restore(ctx, other, files, nil, bytes.NewReader(older)); err != nil {
			t.Fatal(err)
		}
		if err := other.In(ws.ID).Get(ctx, &a, store.Eq("workspace_id", ws.ID)); err != nil || !a.Allowed || !a.Enabled || a.Ceiling != nil {
			t.Fatalf("the row of an archive of schema 52: %+v, %v", a, err)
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
