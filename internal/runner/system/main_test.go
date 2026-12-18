package system

import (
	"os"
	"testing"
)

// TestMain makes the test binary a launcher when started as one, as
// quadit's main does: a held start re-runs the binary it is in. Asked
// (escapeIfAsked), it is a descendant that leaves its group.
func TestMain(m *testing.M) {
	Launch()
	escapeIfAsked()
	os.Exit(m.Run())
}
