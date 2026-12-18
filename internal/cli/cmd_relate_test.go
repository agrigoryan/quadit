package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// TestRelationsFromTheCommandLine: new takes blocked_by=KEY,KEY, relate
// relates two tasks and unrelate takes their relations away, each a thin
// call of the changes that exist; on a chat's key relate is refused.
func TestRelationsFromTheCommandLine(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(root, "quadit", "claude.json")
	w := newChatWorkspace(t, "Games", "games", filepath.Join(root, "devel", "game"))
	if code, said := quaditIn(t, config, root, w.owner, "login", w.q.url, "-"); code != 0 {
		t.Fatalf("login: %s", said)
	}
	t.Setenv("QUADIT_CONFIG", config)
	var out bytes.Buffer
	if code := useWith(context.Background(), folderRules{home: root}, []string{w.slug, "project=SVA", "folder=" + w.folder}, switches{}, &out, &out); code != 0 {
		t.Fatalf("use: %s", out.String())
	}
	quadit := func(args ...string) string {
		t.Helper()
		code, said := quaditIn(t, config, w.folder, "", args...)
		if code != 0 {
			t.Fatalf("quadit %s: %d %s", strings.Join(args, " "), code, said)
		}
		return said
	}
	relations := func(key string) []map[string]any {
		var detail struct {
			Relations []map[string]any `json:"relations"`
		}
		var raw json.RawMessage
		w.q.call(nil, w.owner, "GET", w.q.w+"/tasks/"+key, nil, 200, &raw)
		if err := json.Unmarshal(raw, &detail); err != nil {
			t.Fatal(err)
		}
		return detail.Relations
	}

	quadit("new", "SVA", "Light the arena", "blocked_by=SVA-1,SVA-2")
	if rel := relations("SVA-13"); len(rel) != 2 || rel[0]["type"] != "blocked_by" || rel[1]["type"] != "blocked_by" {
		t.Fatalf("made blocked: %v", rel)
	}
	quadit("relate", "SVA-3", "relates", "SVA-4")
	quadit("relate", "SVA-3", "blocks", "SVA-4")
	if rel := relations("SVA-4"); len(rel) != 2 {
		t.Fatalf("related twice: %v", rel)
	}
	quadit("unrelate", "SVA-4", "SVA-3")
	if rel := relations("SVA-4"); len(rel) != 0 {
		t.Fatalf("after unrelate: %v", rel)
	}
	if code, said := quaditIn(t, config, w.folder, "", "unrelate", "SVA-4", "SVA-3"); code == 0 || !strings.Contains(said, "SVA-4 and SVA-3 are not related") {
		t.Fatalf("unrelate again: %d %s", code, said)
	}
	w.q.change(w.owner, "chat.create", map[string]any{"project": "SVA", "agent": "@claude", "message": "Plan the arena"})
	// A chat's key (C-N, the workspace's first) sent as a task is refused, naming chat (C17e).
	if code, said := quaditIn(t, config, w.folder, "", "relate", "C-1", "blocks", "SVA-4"); code == 0 || !strings.Contains(said, "chat") {
		t.Fatalf("relate a chat: %d %s", code, said)
	}
}
