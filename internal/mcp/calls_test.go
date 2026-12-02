package mcp

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

// answering is an API that answers every call with answer, keeping the
// body of the last one sent.
func answering(answer string, sent *map[string]any) API {
	return func(_ context.Context, _, _, _ string, _ url.Values, body []byte, _ string) (string, bool) {
		*sent = nil
		json.Unmarshal(body, sent)
		return answer, true
	}
}

func TestTheChangeToolSaysWhatTheServerAnswered(t *testing.T) {
	warned := `{"results":[{"type":"doc.write","seq":7,"ref":"d1","warnings":["the words thread T was on are gone"]}],"seq":7}`
	t.Run("a single change's warnings", func(t *testing.T) {
		var sent map[string]any
		out, ok := toolChange(caller{ctx: context.Background(), api: answering(warned, &sent)}, map[string]any{"type": "doc.write", "args": map[string]any{}})
		if !ok || !strings.Contains(out, "ok doc.write") || !strings.Contains(out, "warning: the words thread T was on are gone") {
			t.Fatalf("answer: %q", out)
		}
	})
	t.Run("a batch's warnings, under the change that has them", func(t *testing.T) {
		var sent map[string]any
		out, ok := toolChange(caller{ctx: context.Background(), api: answering(warned, &sent)}, map[string]any{"changes": []any{map[string]any{"type": "doc.write"}}})
		if !ok || !strings.Contains(out, "ok doc.write") || !strings.Contains(out, "warning: the words thread T was on are gone") {
			t.Fatalf("answer: %q", out)
		}
	})
	t.Run("a batch's dry run is not said as made", func(t *testing.T) {
		var sent map[string]any
		dry := `{"results":[{"type":"task.update","seq":0,"key":"SVA-1"}],"seq":0,"dry_run":true}`
		out, ok := toolChange(caller{ctx: context.Background(), api: answering(dry, &sent)}, map[string]any{"dry_run": true, "changes": []any{map[string]any{"type": "task.update"}}})
		if !ok || strings.Contains(out, "ok ") || !strings.Contains(out, "would be accepted: task.update SVA-1") {
			t.Fatalf("answer: %q", out)
		}
		if sent["dry_run"] != true {
			t.Fatalf("sent: %v", sent)
		}
	})
}

func TestABatchCarriesTheApprovalGivenWithIt(t *testing.T) {
	var sent map[string]any
	c := caller{ctx: context.Background(), api: answering(`{"results":[{"type":"task.delete"},{"type":"task.update"}],"seq":3}`, &sent)}
	if out, ok := toolChange(c, map[string]any{"approval": "dec-1", "changes": []any{
		map[string]any{"type": "task.delete"},
		map[string]any{"type": "task.update", "approval": "dec-2"},
	}}); !ok {
		t.Fatalf("refused: %s", out)
	}
	list, _ := sent["changes"].([]any)
	if len(list) != 2 {
		t.Fatalf("sent: %v", sent)
	}
	if got := list[0].(map[string]any)["approval"]; got != "dec-1" {
		t.Errorf("the change without one of its own carries %v", got)
	}
	if got := list[1].(map[string]any)["approval"]; got != "dec-2" {
		t.Errorf("the change with its own carries %v", got)
	}
	if err := checkArgs(tools[toolIndex(t, "change")], map[string]any{"changes": []any{map[string]any{"type": "task.delete", "approval": 7.0}}}); err == nil || !strings.Contains(err.Error(), "changes[0].approval must be text") {
		t.Errorf("a change's own approval is not held to the schema: %v", err)
	}
}

// toolIndex is where the tool of that name is in the list.
func toolIndex(t *testing.T, name string) int {
	t.Helper()
	for i, tl := range tools {
		if tl.Name == name {
			return i
		}
	}
	t.Fatalf("no tool %s", name)
	return -1
}
