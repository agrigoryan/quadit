//go:build !windows

package place

import (
	"context"
	"errors"
)

// gitSh: a setup script runs by its own #! line here; no sh is looked for.
func gitSh(context.Context, string, []string) (string, error) {
	return "", errors.New("only Windows runs setup scripts through Git for Windows' sh")
}
