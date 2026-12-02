package server

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestAFailureIsLoggedByItsRouteNotItsPath: the line of a request that
// failed, or whose handler panicked, names its route: its path can hold a
// live invitation's token.
func TestAFailureIsLoggedByItsRouteNotItsPath(t *testing.T) {
	var logs bytes.Buffer
	s := &Server{log: slog.New(requestIDs{slog.NewTextHandler(&logs, nil)}), mux: http.NewServeMux()}
	s.mux.HandleFunc("GET /api/v1/auth/invite/{token}", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("panic") != "" {
			panic("the handler broke")
		}
		s.fail(w, r, errors.New("the database is away"))
	})
	for _, path := range []string{"/api/v1/auth/invite/live-secret", "/api/v1/auth/invite/live-secret?panic=1"} {
		logs.Reset()
		s.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
		got := logs.String()
		if strings.Contains(got, "live-secret") || !strings.Contains(got, "/api/v1/auth/invite/{token}") || !strings.Contains(got, "level=ERROR") {
			t.Errorf("%s logged:\n%s", path, got)
		}
	}
}
