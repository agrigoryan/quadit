package server_test

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestMetricsCountAMadeUpMethodAsOther: a request with a method of the
// caller's making is counted under OTHER, so callers cannot add lines to
// /metrics, one per method, without end.
func TestMetricsCountAMadeUpMethodAsOther(t *testing.T) {
	t.Parallel()
	s := newSite(t, testdb.SQLite(t))
	for i := range 3 {
		req, _ := http.NewRequest(fmt.Sprintf("MADEUP%d", i), s.url+"/api/v1/health", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	resp, err := http.Get(s.url + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(body), "MADEUP") || !strings.Contains(string(body), `method="OTHER"`) {
		t.Fatalf("/metrics after made-up methods:\n%s", body)
	}
}
