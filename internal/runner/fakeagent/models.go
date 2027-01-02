// The stand-in's answer to the question which models it offers, each
// made up, in its own program's protocol.

package fakeagent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// asksModels says whether args start a program only to ask it for its
// models: a run's start always names more.
func asksModels(which string, args []string) bool {
	switch which {
	case "claude":
		return slices.Contains(args, "--input-format") && !slices.Contains(args, "--session-id") && !slices.Contains(args, "--resume")
	case "codex":
		return len(args) == 1 && args[0] == "app-server"
	case "agy":
		return len(args) > 0 && args[0] == "acp" && !slices.Contains(args, "--process-per-session")
	}
	return false
}

// The models it offers, a name and its levels; the first is the default.
var offered = map[string][][]string{
	"claude": {{"opus", "Opus", "low", "medium", "high", "xhigh", "max"}, {"haiku", "Haiku", "low", "medium", "high"}, {"claude-old", "Old Claude"}},
	"codex":  {{"gpt-x", "GPT-X", "low", "medium", "high", "xhigh", "ultra", "persistent"}, {"gpt-mini", "GPT Mini", "low", "medium"}},
	"agy":    {{"gemini-x", "Gemini X", "low", "medium", "high", "xhigh"}, {"gemini-lite", "Gemini Lite", "low", "medium", "high"}, {"orchestrator", "Orchestrator"}},
}

// sayModels answers until its input is closed; with FAKEAGENT_MODELS, a
// file of answers, each line that asks something is answered with the
// file's next, and it ends after the last.
func sayModels(which string, in io.Reader) int {
	lines := bufio.NewScanner(in)
	if file := os.Getenv("FAKEAGENT_MODELS"); file != "" {
		recorded, err := os.ReadFile(file)
		if err != nil {
			fail(err.Error())
		}
		for answer := range strings.Lines(string(recorded)) {
			for lines.Scan() && !strings.Contains(lines.Text(), `id":`) { // a notification: answered by nothing
			}
			_, _ = os.Stdout.WriteString(answer)
		}
		return 0
	}
	for lines.Scan() {
		var l struct {
			ID      json.RawMessage `json:"id"`
			Request string          `json:"request_id"`
			Method  string          `json:"method"`
			Params  struct {
				Value string `json:"value"`
			} `json:"params"`
		}
		if json.Unmarshal(lines.Bytes(), &l) != nil {
			continue
		}
		models := offered[which]
		switch {
		case which == "claude" && l.Request != "":
			said := []map[string]any{{"value": "default", "resolvedModel": models[0][0] + "-full", "displayName": "Default", "supportedEffortLevels": models[0][2:]}}
			for i, m := range models {
				said = append(said, map[string]any{"value": m[0], "resolvedModel": m[0] + "-full", "displayName": m[1], "supportedEffortLevels": m[2:], "overflow": i == 2})
			}
			say(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": l.Request, "response": map[string]any{"models": said}}})
		case len(l.ID) == 0:
		case l.Method == codexPlan:
			sayMadeUpPlan(which)
		case l.Method == "model/list":
			var said []map[string]any
			for i, m := range models {
				levels := []map[string]any{}
				for _, level := range m[2:] {
					levels = append(levels, map[string]any{"reasoningEffort": level})
				}
				said = append(said, map[string]any{"id": m[0], "model": m[0], "displayName": m[1], "isDefault": i == 0, "supportedReasoningEfforts": levels})
			}
			say(map[string]any{"id": l.ID, "result": map[string]any{"data": said}})
		case l.Method == "session/new", l.Method == "session/set_config_option":
			now := models[max(0, slices.IndexFunc(models, func(m []string) bool { return m[0] == l.Params.Value }))]
			var choices, levels []map[string]any
			for _, m := range models {
				choices = append(choices, map[string]any{"value": m[0], "name": m[1]})
			}
			for _, level := range now[2:] {
				levels = append(levels, map[string]any{"value": level, "name": strings.ToUpper(level)})
			}
			options := []map[string]any{{"id": "model", "currentValue": now[0], "options": choices}}
			if len(levels) > 0 {
				options = append(options, map[string]any{"id": "thought_level", "currentValue": now[2], "options": levels})
			}
			say(map[string]any{"jsonrpc": "2.0", "id": l.ID, "result": map[string]any{"sessionId": newThread, "configOptions": options}})
		default:
			say(map[string]any{"jsonrpc": "2.0", "id": l.ID, "result": map[string]any{}})
		}
	}
	if err := lines.Err(); err != nil {
		fail(fmt.Sprintf("its input could not be read: %v", err))
	}
	return 0
}
