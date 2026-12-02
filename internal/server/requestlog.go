package server

import (
	"context"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
)

// Each request's id and its line in the log. The id comes back in the
// answer's X-Request-Id, so a person can quote it, and every line logged
// with the request's context carries it, so the lines of one request can
// be found together. A proxy in front may set the id itself.

// plainRequestID is an id a caller may choose: short, and of characters
// that cannot break a log line or pass for another field.
var plainRequestID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)

// requestIDKey is the context key of the request's id.
type requestIDKey struct{}

// withRequestID gives r an id, the one it came with when that is plain,
// and sets it on the answer.
func withRequestID(w http.ResponseWriter, r *http.Request) *http.Request {
	rid := r.Header.Get("X-Request-Id")
	if !plainRequestID.MatchString(rid) {
		rid = id.New()
	}
	w.Header().Set("X-Request-Id", rid)
	return r.WithContext(context.WithValue(r.Context(), requestIDKey{}, rid))
}

// requestIDs is the server's log handler: a line logged with a request's
// context gets its id as request_id.
type requestIDs struct{ slog.Handler }

func (h requestIDs) Handle(ctx context.Context, rec slog.Record) error {
	if rid, ok := ctx.Value(requestIDKey{}).(string); ok {
		rec = rec.Clone()
		rec.AddAttrs(slog.String("request_id", rid))
	}
	return h.Handler.Handle(ctx, rec)
}

func (h requestIDs) WithAttrs(attrs []slog.Attr) slog.Handler {
	return requestIDs{h.Handler.WithAttrs(attrs)}
}

func (h requestIDs) WithGroup(name string) slog.Handler {
	return requestIDs{h.Handler.WithGroup(name)}
}

// logRequest writes the request's line.
func (s *Server) logRequest(r *http.Request, rec *recorder, took time.Duration) {
	s.log.LogAttrs(r.Context(), slog.LevelInfo, "request",
		slog.String("method", r.Method), slog.String("route", s.routeOf(r)), slog.Int("status", rec.status),
		slog.Int64("bytes", rec.size), slog.Duration("took", took), slog.String("ip", s.clientIP(r)))
}

// routeOf is how a log line names a request: by its route, never by its
// path, which can hold a secret (an invitation's token, a reset's).
func (s *Server) routeOf(r *http.Request) string {
	switch {
	case r.Pattern != "":
		return r.Pattern
	case s.web != nil && !s.servedByMux(r):
		return "web app"
	}
	return "none"
}
