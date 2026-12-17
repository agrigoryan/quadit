package privatefile

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestAFileIsWrittenWholeAndKeptToItsOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runner.json")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []byte(`{"token":"x"}`)); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != `{"token":"x"}` {
		t.Fatalf("read %q, %v", raw, err)
	}
	if st, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) {
		t.Fatalf("the file: %v, %v", st.Mode(), err)
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".runner.json.*"))
	if len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

// A rename a reader holds back for a moment, as Windows does, is made once
// the file is let go; one held back for longer, or failing otherwise,
// gives its error.
func TestARenameAReaderHoldsBackIsMadeOnceItIsLetGo(t *testing.T) {
	errHeld := errors.New("held")
	held := func(err error) bool { return errors.Is(err, errHeld) }
	failing := func(times int, fault error) (func(string, string) error, *int) {
		tries := 0
		return func(string, string) error {
			tries++
			if tries <= times {
				return fault
			}
			return nil
		}, &tries
	}

	rename, tries := failing(2, errHeld)
	if err := replaceTrying("a", "b", rename, held); err != nil || *tries != 3 {
		t.Fatalf("held twice: %v after %d tries", err, *tries)
	}

	rename, tries = failing(1, os.ErrPermission)
	if err := replaceTrying("a", "b", rename, held); !errors.Is(err, os.ErrPermission) || *tries != 1 {
		t.Fatalf("refused: %v after %d tries", err, *tries)
	}

	start := time.Now()
	rename, tries = failing(1_000_000, errHeld)
	if err := replaceTrying("a", "b", rename, held); !errors.Is(err, errHeld) || *tries < 2 {
		t.Fatalf("held throughout: %v after %d tries", err, *tries)
	}
	if took := time.Since(start); took < replaceFor || took > replaceFor+time.Second {
		t.Fatalf("held throughout took %v, want about %v", took, replaceFor)
	}
}
