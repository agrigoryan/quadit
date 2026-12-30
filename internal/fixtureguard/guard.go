// Package fixtureguard says what in a recorded program's output, kept as
// a test fixture in this public repository, could still tell whose it was
// or when it was made, or give a credential away. scripts/scrubrecording refuses to write such a
// fixture, and the runner's tests refuse to keep one.
package fixtureguard

import (
	"regexp"
	"slices"
	"strings"
)

// The forms a fixture must not hold.
var (
	homePath  = regexp.MustCompile(`(?i)/Users/|/home/|:\\{1,2}users\\`)
	hostName  = regexp.MustCompile(`(?i)\b[a-z0-9][a-z0-9-]*\.(local|lan|internal|corp|localdomain|home\.arpa)\b|\bdesktop-[a-z0-9]{5,}\b|\blaptop-[a-z0-9]{5,}\b|macbook|\bimac\b`)
	realTime  = regexp.MustCompile(`\d{4}-\d\d-\d\d[T ]\d\d:\d\d`)
	email     = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	uuidForm  = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	standInID = regexp.MustCompile(`^([0-9a-f])[0-9a-f]{7}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	// credential is a key or a token as a provider makes it: Anthropic's
	// and OpenAI's keys, Quadit's tokens, GitHub's, Slack's, AWS's and
	// Google's keys, a JSON Web Token, a bearer token, a private key.
	credential = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}|\bqd_[A-Za-z0-9_-]{8}_[A-Za-z0-9_-]{20,}|\b(gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})|` +
		`\bxox[abprs]-[A-Za-z0-9-]{10,}|\bAKIA[0-9A-Z]{16}\b|\bAIza[0-9A-Za-z_-]{30,}|\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.|(?i:\bbearer\s+[A-Za-z0-9._~+/=-]{20,})|` +
		`-----BEGIN [A-Z ]*PRIVATE KEY-----`)
)

// Tools are the names of a program's agents' tools a fixture may hold:
// the programs' own (Codex's subagent calls among them). Any other (an MCP
// server's, a plugin's) may say whose setup it was. An MCP call's server
// and tool name are kept only as the stand-ins docs and search.
var Tools = []string{
	"Agent", "Bash", "BashOutput", "Edit", "ExitPlanMode", "Glob", "Grep", "KillShell", "MultiEdit", "NotebookEdit",
	"Read", "Task", "TaskCreate", "TaskGet", "TaskList", "TaskUpdate", "TodoWrite", "ToolSearch", "WebFetch", "WebSearch", "Write",
	"spawn_agent", "wait",
	"edit_file", "invoke_subagent", "read_file", "run_command", "schedule", "search_text", "search_web", "update_steps", "write_file",
	"docs", "search",
}

// Unfit says what in text says whose it was or when, or gives a
// credential away: a key or a token, a home folder's path, an e-mail
// address, a computer's name, a date and time, a UUID that is not an
// all-same-digit stand-in; "" for nothing. A fixture's every line is
// looked at whole and decoded, its header (the program's standard error
// among it) too.
func Unfit(text string) string {
	if credential.MatchString(text) {
		return "what looks like a key or a token"
	}
	if m := homePath.FindString(text); m != "" {
		return "a home folder's path (" + m + ")"
	}
	if m := email.FindString(text); m != "" {
		return "an e-mail address"
	}
	if m := hostName.FindString(text); m != "" {
		return "what looks like a computer's name (" + m + ")"
	}
	if m := realTime.FindString(text); m != "" {
		return "a date and time (" + m + ")"
	}
	for _, u := range uuidForm.FindAllString(text, -1) {
		m := standInID.FindStringSubmatch(strings.ToLower(u))
		if m == nil || strings.Trim(strings.ReplaceAll(strings.ToLower(u), "-", ""), m[1]) != "" {
			return "the id " + u
		}
	}
	return ""
}

// UnfitValue says the same of a decoded JSON value, read as the program
// meant it (escapes undone): each string and each field's name, and the
// name of each tool it holds, which must be one of Tools.
func UnfitValue(v any) string {
	switch v := v.(type) {
	case map[string]any:
		if tool := toolName(v); tool != "" && !slices.Contains(Tools, tool) {
			return "the tool name " + tool + ", not one of the programs' own"
		}
		for k, child := range v {
			if bad := Unfit(k); bad != "" {
				return bad
			}
			if bad := UnfitValue(child); bad != "" {
				return bad
			}
		}
	case []any:
		for _, child := range v {
			if bad := UnfitValue(child); bad != "" {
				return bad
			}
		}
	case string:
		return Unfit(v)
	}
	return ""
}

// toolName is the name of the tool an object of the protocols names: a
// Claude Code tool_use's name, a tool_name, a Codex MCP call's server and
// tool, the name of an Antigravity tool call.
func toolName(v map[string]any) string {
	for _, key := range []string{"tool_name", "server", "tool"} {
		if s, ok := v[key].(string); ok && s != "" {
			if !slices.Contains(Tools, s) {
				return s
			}
		}
	}
	if v["type"] == "tool_use" || v["type"] == "server_tool_use" || v["toolCallId"] != nil {
		if s, ok := v["name"].(string); ok {
			return s
		}
	}
	return ""
}
