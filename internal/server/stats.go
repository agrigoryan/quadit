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
	s.requests[fmt.Sprintf("%s %dxx", r.Method, status/100)]++
	s.seconds += d.Seconds()
	i := 0
	for i < len(tookBounds) && d.Seconds() > tookBounds[i] {
		i++
	}
	s.took[i]++
}

// writeTook writes the histogram of the time requests took, in the
// Prometheus text format. The caller holds s.mu.
func (s *stats) writeTook(w io.Writer) {
	fmt.Fprintln(w, "# TYPE quadit_http_request_duration_seconds histogram")
	var n int64
	for i, bound := range tookBounds {
		n += s.took[i]
		fmt.Fprintf(w, "quadit_http_request_duration_seconds_bucket{le=\"%g\"} %d\n", bound, n)
	}
	n += s.took[len(tookBounds)]
	fmt.Fprintf(w, "quadit_http_request_duration_seconds_bucket{le=\"+Inf\"} %d\n", n)
	fmt.Fprintf(w, "quadit_http_request_duration_seconds_sum %.3f\nquadit_http_request_duration_seconds_count %d\n", s.seconds, n)
}
