package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// A merge decision is answered and closed with the CLI's own verbs: pick
// yes|no (or approved|declined) and close go as decision.merge.pick and
// decision.merge.close once the server says the decision is a merge one;
// any other decision as before.
func TestAMergeDecisionIsPickedAndClosedWithTheCLIsOwnVerbs(t *testing.T) {
	const merge, plain = "0199aaaa-0000-7000-8000-0000000000aa", "0199aaaa-0000-7000-8000-0000000000bb"
	var mu sync.Mutex
	var sent []string
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		var b struct {
			Type string         `json:"type"`
			Args map[string]any `json:"args"`
		}
		_ = json.Unmarshal(raw, &b)
		args, _ := json.Marshal(b.Args)
		mu.Lock()
		sent = append(sent, b.Type+" "+string(args))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if b.Args["id"] == merge && !strings.HasPrefix(b.Type, "decision.merge.") {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"error":{"code":"invalid","field":"id","reason":"merge_decision","message":"a merge decision is answered with decision.merge.pick and closed with decision.merge.close; it is not changed otherwise"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"results":[{"seq":7}]}`)
	}))
	run := func(args ...string) []string {
		t.Helper()
		mu.Lock()
		sent = nil
		mu.Unlock()
		r := &runner{ctx: t.Context(), c: c, out: &bytes.Buffer{}}
		if err := r.run(args[0], args[1:]); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), sent...)
	}
	for _, c := range []struct {
		args []string
		last string
	}{
		{[]string{"pick", merge, "yes"}, `decision.merge.pick {"answer":"yes","id":"` + merge + `"}`},
		{[]string{"pick", merge, "approved"}, `decision.merge.pick {"answer":"yes","id":"` + merge + `"}`},
		{[]string{"pick", merge, "no"}, `decision.merge.pick {"answer":"no","id":"` + merge + `"}`},
		{[]string{"pick", merge, "declined"}, `decision.merge.pick {"answer":"no","id":"` + merge + `"}`},
		{[]string{"close", merge, "not", "needed"}, `decision.merge.close {"id":"` + merge + `"}`},
		{[]string{"pick", plain, "approved"}, `decision.pick {"id":"` + plain + `","outcome":"approved"}`},
		{[]string{"pick", plain, "yes"}, `decision.pick {"id":"` + plain + `","option":"yes"}`},
		{[]string{"close", plain, "moot"}, `decision.close {"id":"` + plain + `","note":"moot"}`},
	} {
		got := run(c.args...)
		if got[len(got)-1] != c.last || c.args[1] == plain && len(got) != 1 {
			t.Errorf("%v sent %q", c.args, got)
		}
	}
	// An option of a merge decision is no answer: the refusal stands.
	r := &runner{ctx: t.Context(), c: c, out: &bytes.Buffer{}}
	if err := r.run("pick", []string{merge, "2"}); err == nil || !strings.Contains(err.Error(), "decision.merge.pick") {
		t.Fatalf("an option: %v", err)
	}
}
