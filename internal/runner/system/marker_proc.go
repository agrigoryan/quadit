//go:build linux || darwin

package system

import "slices"

// carries says whether a process's environment, as the system shows it,
// holds the marker of id.
func carries(environ []string, id string) bool {
	return slices.Contains(environ, GroupMarker+"="+id)
}
