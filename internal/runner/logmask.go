// The server's log is masked as the run's is (§2.2): every message and
// every value written to it goes through the one masker first, whatever
// it is (an error of git's, a panic's value, an engine's refusal).

package runner

import (
	"context"
	"fmt"
	"log/slog"
)

// maskedHandler is h with every message and value masked by mask.
type maskedHandler struct {
	h    slog.Handler
	mask func(string) string
}

func (m maskedHandler) Enabled(ctx context.Context, l slog.Level) bool { return m.h.Enabled(ctx, l) }

func (m maskedHandler) Handle(ctx context.Context, rec slog.Record) error {
	out := slog.NewRecord(rec.Time, rec.Level, m.mask(rec.Message), rec.PC)
	rec.Attrs(func(a slog.Attr) bool {
		out.AddAttrs(m.attr(a))
		return true
	})
	return m.h.Handle(ctx, out)
}

func (m maskedHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	masked := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		masked[i] = m.attr(a)
	}
	return maskedHandler{h: m.h.WithAttrs(masked), mask: m.mask}
}

func (m maskedHandler) WithGroup(name string) slog.Handler {
	return maskedHandler{h: m.h.WithGroup(name), mask: m.mask}
}

// attr is a masked: a string as it is masked, a group each of its own,
// anything else but a number, a time or a bool by its words.
func (m maskedHandler) attr(a slog.Attr) slog.Attr {
	v := a.Value.Resolve()
	switch v.Kind() {
	case slog.KindString:
		return slog.String(a.Key, m.mask(v.String()))
	case slog.KindGroup:
		group := v.Group()
		out := make([]any, len(group))
		for i, g := range group {
			out[i] = m.attr(g)
		}
		return slog.Group(a.Key, out...)
	case slog.KindAny:
		return slog.String(a.Key, m.mask(fmt.Sprint(v.Any())))
	default:
		return slog.Attr{Key: a.Key, Value: v}
	}
}
