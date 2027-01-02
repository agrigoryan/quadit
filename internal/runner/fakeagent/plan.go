// The stand-in's answer to the question how much of its plan is used, made
// up, in its own program's way.

package fakeagent

import (
	"bufio"
	"io"
	"os"
	"slices"
	"strings"
)

// codexPlan is what Codex is asked with, over the same talk as its models:
// a made-up answer is sayModels'.
const codexPlan = "account/rateLimits/read"

// asksPlan says whether args start a program only to ask it for its plan.
func asksPlan(which string, args []string) bool {
	switch which {
	case "claude":
		return asksModels(which, args) && slices.Contains(args, "--no-session-persistence")
	case "codex":
		return asksModels(which, args) && os.Getenv("FAKEAGENT_PLAN") != ""
	case "agy":
		return len(args) > 0 && args[0] == "usage"
	}
	return false
}

// sayPlan answers the question: with FAKEAGENT_PLAN, with the lines of that
// file.
func sayPlan(which string, in io.Reader) int {
	asked := ""
	for lines := bufio.NewScanner(in); which != "agy" && asked == "" && lines.Scan(); {
		if text := lines.Text(); which == "claude" && strings.Contains(text, `"/usage"`) || strings.Contains(text, codexPlan) {
			asked = text
		} else if which == "codex" && strings.Contains(text, `"initialize"`) {
			say(map[string]any{"id": 1, "result": map[string]any{}})
		}
	}
	file := os.Getenv("FAKEAGENT_PLAN")
	if file == "" {
		sayMadeUpPlan(which)
		return 0
	}
	recorded, err := os.ReadFile(file)
	if err != nil {
		fail(err.Error())
	}
	_, _ = os.Stdout.Write(recorded)
	return 0
}

func sayMadeUpPlan(which string) {
	switch which {
	case "claude":
		say(map[string]any{"type": "assistant", "usage_report": map[string]any{"rate_limits": map[string]any{"limits": []map[string]any{
			{"kind": "weekly_all", "group": "weekly", "percent": 29}}}}})
	case "codex":
		say(map[string]any{"id": 2, "result": map[string]any{"rateLimits": map[string]any{"primary": map[string]any{"usedPercent": 12, "windowDurationMins": 10080}}}})
	case "agy":
		say(map[string]any{"status": "SUCCESS", "command": map[string]any{"name": "usage", "data": map[string]any{"groups": []map[string]any{
			{"name": "Gemini Models", "buckets": []map[string]any{{"window": "5h", "remaining_fraction": 0.92}}}}}}})
	}
}
