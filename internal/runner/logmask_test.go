package runner

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/masker"
)

// R37: the server's log is masked: a message, an error's words, a
// panic's value.
func TestTheServersLogIsMasked(t *testing.T) {
	t.Parallel()
	m := masker.New()
	if err := m.Register(aSecret, masker.Secret); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	log := slog.New(maskedHandler{h: slog.NewTextHandler(&buf, nil), mask: m.Text})
	log.With("pre", aSecret).Error("refused: "+aSecret, "err", errors.New("git said "+aSecret), "panic", any(struct{ S string }{aSecret}),
		slog.Group("g", "inner", aSecret))
	if strings.Contains(buf.String(), aSecret) || strings.Count(buf.String(), masker.Secret) != 5 {
		t.Fatalf("the log says %s", buf.String())
	}
}

// R37: a run's log is masked line by line, whatever writes to it.
func TestARunsLogIsMasked(t *testing.T) {
	t.Parallel()
	m := masker.New()
	if err := m.Register(aSecret, masker.Secret); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	l := openRunLog(dir, "r1", m.Text)
	l.Line("attempt", "not started: "+aSecret)
	l.Close()
	b, err := os.ReadFile(filepath.Join(dir, "r1.log"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), aSecret) || !strings.Contains(string(b), masker.Secret) {
		t.Fatalf("the log says %s", b)
	}
}
