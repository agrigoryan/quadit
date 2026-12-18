package place

import (
	"os"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/system"
)

// TestMain makes the test binary a launcher when started as one, as
// quadit's main does: a grouped git's held start re-runs the binary it is
// in.
func TestMain(m *testing.M) {
	system.Launch()
	os.Exit(m.Run())
}
