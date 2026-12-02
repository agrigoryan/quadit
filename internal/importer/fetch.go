// Fetching from another tool's API: JSON answers and files.

package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// The longest a JSON answer and a file may take to arrive, and the most of
// a JSON answer read.
const (
	jsonTimeout = 60 * time.Second
	fileTimeout = 10 * time.Minute
	jsonLimit   = 64 << 20
)

// get asks a service for u through hc with a bearer token (none when
// empty), within timeout and while ctx lasts.
func get(ctx context.Context, hc *http.Client, u, token, accept string, timeout time.Duration) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		cancel()
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("User-Agent", "quadit-import")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = cancelOnClose{resp.Body, cancel}
	return resp, nil
}

// cancelOnClose is an answer's body that ends its request's time when it
// is closed.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c cancelOnClose) Close() error {
	defer c.cancel()
	return c.ReadCloser.Close()
}

// getJSON reads a JSON answer into dst.
func getJSON(ctx context.Context, hc *http.Client, u, token string, dst any) error {
	resp, err := get(ctx, hc, u, token, "application/json", jsonTimeout)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, jsonLimit))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s answered %s: %.200s", u, resp.Status, body)
	}
	if err != nil {
		return fmt.Errorf("%s: reading the answer: %w", u, err)
	}
	return json.Unmarshal(body, dst)
}

// errTooLarge is a file larger than a read may fetch.
var errTooLarge = errors.New("it is larger than this install takes")

// getFile fetches a file of at most limit bytes to path, making its
// folder. A larger one is errTooLarge, and nothing of it is kept.
func getFile(ctx context.Context, hc *http.Client, u, token, path string, limit int64) error {
	resp, err := get(ctx, hc, u, token, "", fileTimeout)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s answered %s", u, resp.Status)
	}
	if resp.ContentLength > limit {
		return errTooLarge
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(resp.Body, limit+1))
	if err == nil && n > limit {
		err = errTooLarge
	}
	if err != nil {
		out.Close()
		os.Remove(path)
		return err
	}
	return out.Close()
}
