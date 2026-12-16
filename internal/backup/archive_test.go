package backup_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/backup"
	"github.com/agrigoryan/quadit/internal/blob"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAnArchiveIsReadAgainAsARestoreLoadsIt: an archive opened is checked
// whole and says what made it and whether a secret sealed it; read again,
// it hands every table's rows in the order a restore loads them (a sub-task
// after its task) and every stored file, from the start each time.
func TestAnArchiveIsReadAgainAsARestoreLoadsIt(t *testing.T) {
	ctx := context.Background()
	st := testdb.SQLite(t)
	files, _ := blob.NewDisk(t.TempDir())
	fill(t, st, files)
	sealer, err := auth.NewSealer([]byte("the install's own secret"))
	if err != nil {
		t.Fatal(err)
	}
	var raw bytes.Buffer
	if _, err := backup.Write(ctx, st, files, sealer, "1.2.3", &raw); err != nil {
		t.Fatal(err)
	}

	a, err := backup.Open(bytes.NewReader(raw.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := st.SchemaVersion(ctx)
	if a.Schema != want || a.Version != "1.2.3" {
		t.Errorf("made by %q at schema %d, want 1.2.3 at %d", a.Version, a.Schema, want)
	}
	other, _ := auth.NewSealer([]byte("another install's secret"))
	if !a.SealedWith(sealer) || a.SealedWith(other) {
		t.Errorf("sealed with its own secret: %v; with another: %v", a.SealedWith(sealer), a.SealedWith(other))
	}

	for range 2 {
		var tables []string
		var tasks []string
		stored := map[string]string{}
		err := a.Read(func(name string, rows []map[string]any) error {
			if len(tables) == 0 || tables[len(tables)-1] != name {
				tables = append(tables, name)
			}
			if name == "tasks" {
				for _, row := range rows {
					tasks = append(tasks, row["key"].(string))
				}
			}
			return nil
		}, func(key string, body io.Reader) error {
			b, err := io.ReadAll(body)
			stored[key] = string(b)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		var order []string
		for _, tb := range store.Tables() {
			if slices.Contains(tables, tb.Name) {
				order = append(order, tb.Name)
			}
		}
		if !slices.Equal(tables, order) || !slices.Contains(tables, "members") {
			t.Errorf("tables handed in the order %v, want %v", tables, order)
		}
		if !slices.Equal(tasks, []string{"SVA-1", "SVA-2"}) {
			t.Errorf("tasks handed as %v, want the task before its sub-task", tasks)
		}
		if len(stored) != 1 {
			t.Errorf("stored files handed: %v", stored)
		}
		for _, body := range stored {
			if body != "PNG bytes" {
				t.Errorf("a stored file holds %q", body)
			}
		}
	}

	t.Run("a damaged archive is refused", func(t *testing.T) {
		bad := append([]byte(nil), raw.Bytes()...)
		bad[len(bad)/2] ^= 0xff
		if _, err := backup.Open(bytes.NewReader(bad)); !errors.Is(err, backup.ErrDamaged) {
			t.Fatalf("got %v, want ErrDamaged", err)
		}
	})
	t.Run("an archive made without the install secret was sealed with none", func(t *testing.T) {
		var unsealed bytes.Buffer
		if _, err := backup.Write(ctx, st, files, nil, "1.2.3", &unsealed); err != nil {
			t.Fatal(err)
		}
		a, err := backup.Open(bytes.NewReader(unsealed.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		if a.SealedWith(sealer) {
			t.Fatal("it says the install's secret sealed it")
		}
	})
}
