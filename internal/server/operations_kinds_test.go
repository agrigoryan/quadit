package server

import (
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
)

// TestEveryKindOfOperationSaysWhoSeesIt: an operation of a kind with no
// sight could not be shown.
func TestEveryKindOfOperationSaysWhoSeesIt(t *testing.T) {
	for _, kind := range core.OpKinds {
		if operationSights[kind] == nil {
			t.Errorf("a %s says of no one what they see of it", kind)
		}
	}
	if len(operationSights) != len(core.OpKinds) {
		t.Errorf("%d kinds say who sees them, of %d", len(operationSights), len(core.OpKinds))
	}
}
