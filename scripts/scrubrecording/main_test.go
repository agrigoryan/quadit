package main

import (
	"strings"
	"testing"
)

func TestALineIsScrubbedByWhatItsFieldsHold(t *testing.T) {
	s, err := newScrubber("/work/game")
	if err != nil {
		t.Fatal(err)
	}
	line := `{"type":"assistant","session_id":"01a27d9b-95d0-7363-9089-b2170aa722a4","uuid":"5c0a2f1e-0000-4000-8000-123456789abc",` +
		`"message":{"content":[{"type":"tool_use","id":"toolu_01AbCdEfGhIjKlMnOp","name":"Write","input":{"file_path":"/work/game/notes.txt","content":"Hi Ann, 42"}}]},` +
		`"wire_tool_inputs":{"toolu_01AbCdEfGhIjKlMnOp":{}},"usage":{"input_tokens":1234},"tool_use_result":{"filePath":"/work/game/a.go","stdout":"ok 7"},"rate_limit_info":{"status":"allowed","resetsAt":1790000000},` +
		`"plugins":[{"path":"/opt/p"}],"tools":["Bash"],"tasks":[{"start_time":1797404066549,"created_at":"2026-12-16T10:00:00Z"}]}`
	got, keep, err := s.line([]byte(line))
	if err != nil || !keep {
		t.Fatalf("not kept: %v", err)
	}
	for _, want := range []string{
		`"session_id":"11111111-1111-1111-1111-111111111111"`,
		`"uuid":"00000000-0000-0000-0000-000000000000"`,
		`"id":"toolu_000000000000000001"`,
		`"toolu_000000000000000001":{}`,
		`"file_path":"{folder}/notes.txt"`,
		`"content":"xx xxx, 00"`,
		`"name":"Write"`,
		`"usage":{"input_tokens":1234}`,
		`"tool_use_result":{"filePath":"{folder}/a.go","stdout":"xx 0"}`,
		`"rate_limit_info":{"status":"allowed"}`,
		`"tools":[]`,
		`"start_time":0`,
		`"created_at":"0000-00-00x00:00:00x"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	if strings.Contains(got, "plugins") {
		t.Errorf("the plugins kept: %s", got)
	}
	if _, keep, _ := s.line([]byte(`{"type":"system","subtype":"hook_started","hook_name":"x"}`)); keep {
		t.Error("a hook's line kept")
	}
}

func TestAFixtureThatStillSaysWhoseItWasIsRefused(t *testing.T) {
	for _, text := range []string{"/Users/someone/x", "/home/someone", `C:\\Users\\someone`, "a@b.org", "01a27d9b-95d0-7363-9089-b2170aa722a4",
		"Someones-MacBook-Pro.local", "DESKTOP-4F2K9QA", "at 2026-12-16T10:00:00Z",
		`{"exit":1,"stderr":"auth failed for sk-ant-api03-abcdefghijklmnopqrstuv"}`, `{"stderr":"ghp_\u0061bcdefghijklmnopqrstuvwxyz0123"}`} {
		if Unfit(text) == "" {
			t.Errorf("%q passed", text)
		}
	}
	if bad := Unfit(`{"session":"11111111-1111-1111-1111-111111111111","folder":"{folder}"}`); bad != "" {
		t.Errorf("a scrubbed line refused: %s", bad)
	}
}
