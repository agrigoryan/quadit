package system

import (
	"os"
	"testing"
)

// TestMain makes the test binary a launcher when started as one, as
// quadit's main does: a held start re-runs the binary it is in.
func TestMain(m *testing.M) {
	Launch()
	os.Exit(m.Run())
}
