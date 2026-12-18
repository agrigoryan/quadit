package sqlstore

import "github.com/agrigoryan/quadit/internal/core"

var foldPaths = core.FoldPaths

func pathComponents(p string) ([]string, bool) { return core.PathComponents(p) }

func pathHolds(outer, inner []string, fold bool) bool {
	return core.PathComponentsHold(outer, inner, fold)
}
