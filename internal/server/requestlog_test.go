package server_test

import (
	"bufio"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/server"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestEveryRequestHasAnIDAndALine: each answer carries a request id, the
// one the caller sent when it is a plain one, and the log has one line for
// the request under that id, naming its route but never a path, which can
// hold a secret (an invite's token).
func TestEveryRequestHasAnIDAndALine(t *testing.T) {
	logs := &logBuffer{}
	s := newSiteWith(t, testdb.SQLite(t), func(cfg *server.Config) {
		cfg.Log = slog.New(slog.NewJSONHandler(logs, nil))
	})
	ask := func(t *testing.T, path, given string) string {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, s.url+path, nil)
		if given != "" {
			req.Header.Set("X-Request-Id", given)
		}
		resp, err := s.owner.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.Header.Get("X-Request-Id")
	}
	linesOf := func(id string) []map[string]any {
		logs.mu.Lock()
		defer logs.mu.Unlock()
		var found []map[string]any
		for sc := bufio.NewScanner(strings.NewReader(logs.buf.String())); sc.Scan(); {
			var line map[string]any
			if json.Unmarshal(sc.Bytes(), &line) == nil && line["request_id"] == id {
				found = append(found, line)
			}
		}
		return found
	}
	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

	t.Run("one is made when none is sent, and the request has one line under it", func(t *testing.T) {
		id := ask(t, "/api/v1/auth/invite/secret-invite-token", "")
		if !uuid.MatchString(id) {
			t.Fatalf("request id %q", id)
		}
		lines := linesOf(id)
		if len(lines) != 1 {
			t.Fatalf("%d lines for %s: %v", len(lines), id, lines)
		}
		line := lines[0]
		if line["msg"] != "request" || line["method"] != "GET" || line["route"] != "GET /api/v1/auth/invite/{token}" || line["status"] != 404.0 {
			t.Fatalf("line: %v", line)
		}
		if _, ok := line["took"]; !ok {
			t.Fatalf("line without its time: %v", line)
		}
		logs.mu.Lock()
		defer logs.mu.Unlock()
		if strings.Contains(logs.buf.String(), "secret-invite-token") {
			t.Fatal("the log holds a path's secret")
		}
	})
	t.Run("a plain one sent is kept", func(t *testing.T) {
		if id := ask(t, "/api/v1/me", "edge-7f3a.42:1"); id != "edge-7f3a.42:1" || len(linesOf(id)) != 1 {
			t.Fatalf("request id %q", id)
		}
	})
	t.Run("any other is replaced", func(t *testing.T) {
		for _, given := range []string{strings.Repeat("a", 65), "two words", `"quoted"`} {
			if id := ask(t, "/api/v1/me", given); !uuid.MatchString(id) {
				t.Errorf("for %q the request id is %q", given, id)
			}
		}
	})
	t.Run("the time requests took is a histogram in /metrics", func(t *testing.T) {
		resp, err := http.Get(s.url + "/metrics")
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		metrics := string(raw)
		buckets := regexp.MustCompile(`(?m)^quadit_http_request_duration_seconds_bucket\{le="([^"]+)"\} (\d+)$`).FindAllStringSubmatch(metrics, -1)
		if !strings.Contains(metrics, "# TYPE quadit_http_request_duration_seconds histogram") || len(buckets) < 2 || buckets[len(buckets)-1][1] != "+Inf" {
			t.Fatalf("no histogram:\n%s", metrics)
		}
		last := -1
		for _, b := range buckets {
			n, _ := strconv.Atoi(b[2])
			if n < last {
				t.Fatalf("the buckets do not add up:\n%s", metrics)
			}
			last = n
		}
		if last < 5 || !strings.Contains(metrics, "quadit_http_request_duration_seconds_count "+strconv.Itoa(last)+"\n") ||
			!strings.Contains(metrics, "quadit_http_request_duration_seconds_sum ") {
			t.Fatalf("count and sum:\n%s", metrics)
		}
	})
}
