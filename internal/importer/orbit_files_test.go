package importer

import (
	"encoding/json"
	"fmt"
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

// TestAnOrbitImportKeepsToItsBudget: an Orbit server that gives the same
// page of tasks again and again, one with more tasks than an import takes,
// one whose tasks' text adds up to more than it holds, and one whose files add up to more than it takes, each stop the import
// with an error that says so, rather than read or store without end.
func TestAnOrbitImportKeepsToItsBudget(t *testing.T) {
	serve := func(tasks func(rw http.ResponseWriter, r *http.Request)) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			items := func(list ...map[string]any) { json.NewEncoder(rw).Encode(map[string]any{"items": list}) }
			switch p := r.URL.Path; {
			case strings.HasSuffix(p, "/attachments"):
				items(map[string]any{"id": "a", "display_name": "a.bin"}, map[string]any{"id": "b", "display_name": "b.bin"})
			case strings.HasSuffix(p, "/download"):
				rw.Write([]byte(strings.Repeat("x", 600)))
			case strings.HasSuffix(p, "/projects"):
				items(map[string]any{"id": "p1", "name": "Samurai", "key": "SVA"})
			case strings.HasSuffix(p, "/tasks"):
				tasks(rw, r)
			default:
				items()
			}
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	task := func(n int) map[string]any {
		return map[string]any{"id": fmt.Sprintf("t%d", n), "identifier": fmt.Sprintf("SVA-%d", n), "number": n, "project_id": "p1", "title": "Fight"}
	}
	read := func(srv *httptest.Server, via Service) error {
		via.Client = srv.Client()
		plan, err := orbit{}.Read(t.Context(), srv.URL, Options{"workspace": "ws1", "token": "t", "session": "s"}, via)
		plan.Close()
		return err
	}

	again := serve(func(rw http.ResponseWriter, r *http.Request) {
		json.NewEncoder(rw).Encode(map[string]any{"items": []any{task(1)}, "next_cursor": "same"})
	})
	if err := read(again, Service{MaxFile: 1024}); err == nil || !strings.Contains(err.Error(), "cursor") {
		t.Errorf("a cursor given again: %v", err)
	}

	pages := 0
	many := serve(func(rw http.ResponseWriter, r *http.Request) {
		pages++
		json.NewEncoder(rw).Encode(map[string]any{"items": []any{task(2 * pages), task(2*pages + 1)}, "next_cursor": fmt.Sprint(pages)})
	})
	if err := read(many, Service{MaxFile: 1024, MaxItems: 5}); err == nil || !strings.Contains(err.Error(), "more than 5") {
		t.Errorf("more tasks than an import takes: %v (after %d pages)", err, pages)
	}

	pages = 0
	wordy := serve(func(rw http.ResponseWriter, r *http.Request) {
		pages++
		t := task(pages)
		t["description"] = strings.Repeat("words ", 200)
		json.NewEncoder(rw).Encode(map[string]any{"items": []any{t}, "next_cursor": fmt.Sprint(pages)})
	})
	if err := read(wordy, Service{MaxFile: 1024, MaxText: 5000}); err == nil || !strings.Contains(err.Error(), "5000 bytes") {
		t.Errorf("task pages adding up to more than an import holds: %v (after %d pages)", err, pages)
	}

	heavy := serve(func(rw http.ResponseWriter, r *http.Request) {
		json.NewEncoder(rw).Encode(map[string]any{"items": []any{task(1)}})
	})
	if err := read(heavy, Service{MaxFile: 1024, MaxBytes: 1000}); err == nil || !strings.Contains(err.Error(), "1000 bytes") {
		t.Errorf("files adding up to more than an import takes: %v", err)
	}
}
