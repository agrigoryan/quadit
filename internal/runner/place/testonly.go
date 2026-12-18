package place

import "testing"

// Ungrouped is r for a test: its calls run without groups (no record, no
// hold, no gate). Outside a test binary it panics: every git the runner
// runs goes through its groups (GitCall.RunCode refuses one that does
// not).
func Ungrouped(r GitRun) GitRun {
	if !testing.Testing() {
		panic("place.Ungrouped is for tests")
	}
	r.ungrouped = true
	return r
}

// UngroupedCall is Ungrouped for one call.
func UngroupedCall(g GitCall) GitCall {
	if !testing.Testing() {
		panic("place.UngroupedCall is for tests")
	}
	g.ungrouped = true
	return g
}
