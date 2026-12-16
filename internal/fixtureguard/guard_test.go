package fixtureguard

import (
	"encoding/json"
	"testing"
)

func TestDecodedValuesAndToolNamesAreLookedAt(t *testing.T) {
	for _, tc := range []struct {
		line string
		fit  bool
	}{
		{`{"type":"tool_use","name":"Bash","input":{"command":"ls"}}`, true},
		{`{"type":"tool_use","name":"mcp__acme_crm__lookup","input":{}}`, false},
		{`{"item":{"type":"mcp_tool_call","server":"docs","tool":"search"}}`, true},
		{`{"item":{"type":"mcp_tool_call","server":"acme-crm","tool":"search"}}`, false},
		{`{"text":"\/Us\u0065rs\/ann\/x"}`, false}, // escaped: only decoded it says it
		{`{"text":"ann\u0040example.com"}`, false}, // an address, escaped
		{`{"\/home\/ann":1}`, false},               // in a field's name
		{`{"text":"in {folder}/notes.txt"}`, true},
	} {
		var v any
		if err := json.Unmarshal([]byte(tc.line), &v); err != nil {
			t.Fatal(err)
		}
		if bad := UnfitValue(v); (bad == "") != tc.fit {
			t.Errorf("%s: %q", tc.line, bad)
		}
	}
}
