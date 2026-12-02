package importer

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAnOrbitServerKeepsItsFilesInTheImportsFolder: a file id that is not
// an id (a way up and out of the import's folder) is not fetched, a file
// larger than the install takes is not kept, and the rest come over.
func TestAnOrbitServerKeepsItsFilesInTheImportsFolder(t *testing.T) {
	const inner = "/api/v1/workspaces/ws1/tasks/t1/attachments"
	fetched := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		items := func(list ...map[string]any) { json.NewEncoder(rw).Encode(map[string]any{"items": list}) }
		switch p := r.URL.Path; {
		case p == inner:
			items(map[string]any{"id": "../../../../escaped", "display_name": "x.txt"},
				map[string]any{"id": "big", "display_name": "big.bin"},
				map[string]any{"id": "small", "display_name": "small.txt"})
		case strings.HasPrefix(p, inner+"/"):
			fetched[p] = true
			if strings.Contains(p, "/big/") {
				rw.Write([]byte(strings.Repeat("x", 2048)))
				return
			}
			rw.Write([]byte("small"))
		case strings.HasSuffix(p, "/projects"):
			items(map[string]any{"id": "p1", "name": "Samurai", "key": "SVA"})
		case strings.HasSuffix(p, "/tasks"):
			items(map[string]any{"id": "t1", "identifier": "SVA-1", "number": 1, "project_id": "p1", "title": "Fight"})
		default:
			items()
		}
	}))
	defer srv.Close()
	plan, err := orbit{}.Read(t.Context(), srv.URL, Options{"workspace": "ws1", "token": "t", "session": "s"}, Service{Client: srv.Client(), MaxFile: 1024})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	if len(plan.Files) != 1 || plan.Files[0].Ext != "small" {
		t.Fatalf("files brought over: %+v; notes: %v", plan.Files, plan.Notes)
	}
	if rel, err := filepath.Rel(plan.Tmp, plan.Files[0].Path); err != nil || !filepath.IsLocal(rel) {
		t.Fatalf("the file was kept at %s, outside %s", plan.Files[0].Path, plan.Tmp)
	}
	for p := range fetched {
		if strings.Contains(p, "escaped") {
			t.Errorf("fetched %s", p)
		}
	}
	if _, err := os.Stat(filepath.Join(plan.Tmp, "big", "big.bin")); err == nil {
		t.Error("a file larger than the install takes was kept")
	}
	if notes := strings.Join(plan.Notes, "\n"); !strings.Contains(notes, "big.bin") || !strings.Contains(notes, "x.txt") {
		t.Errorf("the plan does not say which files stayed behind: %s", notes)
	}
}
