package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/blob"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/server"
	"github.com/agrigoryan/quadit/internal/store"
)

// realQuadit is the real server, in this process, on a port of its own,
// with the owner (Aram) signed in, and the tokens of the people and agents
// the test made.
type realQuadit struct {
	t     *testing.T
	url   string
	w     string // the API's address of the workspace
	owner *http.Client
}

// ownPage stamps a request as the server's own web page makes it.
type ownPage struct{}

func (ownPage) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if r.Body != nil && r.Body != http.NoBody {
		r.Header.Set("Content-Type", "application/json")
	}
	return http.DefaultTransport.RoundTrip(r)
}

func pageBrowser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, Transport: ownPage{}}
}

// startRealQuaditOf starts the real server, its owner's workspace named
// name, which makes its slug slug.
func startRealQuaditOf(t *testing.T, st store.Store, name, slug string) *realQuadit {
	t.Helper()
	dir := t.TempDir()
	files, err := blob.NewDisk(dir + "/files")
	if err != nil {
		t.Fatal(err)
	}
	sealer, _ := auth.NewSealer([]byte("a test secret, long enough"))
	hs := httptest.NewUnstartedServer(nil)
	base := "http://" + hs.Listener.Addr().String()
	ctx, stop := context.WithCancel(context.Background())
	srv := server.New(ctx, server.Config{DataDir: dir, BaseURL: base, Version: "test"}, st, files, sealer)
	hs.Config.Handler = srv.Handler()
	hs.Start()
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		srv.Run(ctx)
	}()
	t.Cleanup(func() { stop(); <-ran; hs.Close() })
	q := &realQuadit{t: t, url: base, w: "/api/v1/w/" + slug, owner: pageBrowser()}
	q.call(q.owner, "", "POST", "/api/v1/auth/setup", map[string]any{"name": "Aram", "email": "owner@example.com",
		"password": "correct-horse-battery", "workspace_name": name}, 201, nil)
	return q
}

// call sends a request and decodes the answer, checking the status.
func (q *realQuadit) call(hc *http.Client, token, method, path string, body any, want int, out any) {
	q.t.Helper()
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, q.url+path, rd)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		q.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		q.t.Fatalf("%s %s: %d, want %d: %s", method, path, resp.StatusCode, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			q.t.Fatalf("%s %s: %v: %s", method, path, err, raw)
		}
	}
}

// change applies a change as the holder of token.
func (q *realQuadit) change(token, typ string, args map[string]any) {
	q.t.Helper()
	q.call(nil, token, "POST", q.w+"/changes", map[string]any{"id": id.New(), "type": typ, "args": args}, 200, nil)
}

// token makes a token for user ("me", or an agent's handle) through the
// browser hc.
func (q *realQuadit) token(hc *http.Client, user string) string {
	q.t.Helper()
	var tok struct{ Token string }
	q.call(hc, "", "POST", q.w+"/tokens", map[string]any{"user": user, "name": "test"}, 201, &tok)
	return tok.Token
}
