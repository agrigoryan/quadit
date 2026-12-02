package server

import (
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// stats counts requests for the metrics endpoint.
type stats struct {
	mu       sync.Mutex
	requests map[string]int64 // requests by "METHOD 2xx"
	seconds  float64          // time spent answering, in all
	started  time.Time        // when the first request was counted
	// took counts requests by how long they took: took[i] those that took
	// no more than tookBounds[i] seconds and more than the bound before;
	// the last, those that took longer than every bound.
	took [len(tookBounds) + 1]int64
}

// tookBounds are the bounds, in seconds, of the histogram of the time
// requests take: Prometheus's own defaults.
var tookBounds = [...]float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// observe counts one answered request: its method, its status class and
// how long it took.
func (s *stats) observe(r *http.Request, status int, d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.requests == nil {
		s.requests, s.started = map[string]int64{}, time.Now()
	}
	s.requests[fmt.Sprintf("%s %dxx", methodLabel(r.Method), status/100)]++
	s.seconds += d.Seconds()
	i := 0
	for i < len(tookBounds) && d.Seconds() > tookBounds[i] {
		i++
	}
	s.took[i]++
}

// writeTook writes took, the histogram of the time requests took (as
// stats keeps it), and seconds, their sum, in the Prometheus text format.
func writeTook(w io.Writer, took [len(tookBounds) + 1]int64, seconds float64) {
	fmt.Fprintln(w, "# TYPE quadit_http_request_duration_seconds histogram")
	var n int64
	for i, bound := range tookBounds {
		n += took[i]
		fmt.Fprintf(w, "quadit_http_request_duration_seconds_bucket{le=\"%g\"} %d\n", bound, n)
	}
	n += took[len(tookBounds)]
	fmt.Fprintf(w, "quadit_http_request_duration_seconds_bucket{le=\"+Inf\"} %d\n", n)
	fmt.Fprintf(w, "quadit_http_request_duration_seconds_sum %.3f\nquadit_http_request_duration_seconds_count %d\n", seconds, n)
}

// methodLabel is a request's method as /metrics counts it: a method the
// caller made up is OTHER, so callers cannot add a line per method.
func methodLabel(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return method
	}
	return "OTHER"
}
