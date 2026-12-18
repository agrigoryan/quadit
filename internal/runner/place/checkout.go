// What a merge reads of the checkout it merges into (§6.6, H1): the
// tracked paths it writes, compared as the inventory compares them, and
// what is in the way of the paths it adds.

package place

import (
	"context"
	"path"
	"slices"
	"strings"
)

// CheckoutLook is what a merge finds of the paths it writes in a
// checkout: Dirty, tracked paths whose working bytes, type or mode differ
// from the index (raw or smudged, the mode whatever core.fileMode says);
// InTheWay, paths (or a parent of them) present on disk and not tracked.
type CheckoutLook struct {
	Dirty    []string
	InTheWay []string
}

// LookAtCheckout compares, in the checkout at dir, each of paths (with /,
// relative to its root) and each parent of each: a tracked path as the
// inventory compares it, an untracked one by whether anything is there,
// read without following links. A conflicted index entry is dirty.
func LookAtCheckout(ctx context.Context, git GitRun, env []string, dir string, paths []string) (CheckoutLook, error) {
	ctx, cancel := context.WithTimeout(ctx, DefaultCaps.Within)
	defer cancel()
	iv := &inventorying{ctx: ctx, in: InventoryInput{Git: git, Tree: dir}, caps: DefaultCaps, env: slices.Clone(env)}
	format, err := iv.line(dir, "rev-parse", "--show-object-format")
	if err != nil {
		return CheckoutLook{}, err
	}
	iv.format = format
	out, err := iv.git(dir, nil, "ls-files", "--stage", "-z")
	if err != nil {
		return CheckoutLook{}, err
	}
	index := map[string][]IndexEntry{}
	dirs := map[string]bool{} // every folder that holds a tracked path
	for rec := range strings.SplitSeq(string(out), "\x00") {
		head, p, ok := strings.Cut(rec, "\t")
		f := strings.Fields(head)
		if !ok || len(f) != 3 {
			continue
		}
		index[p] = append(index[p], IndexEntry{Path: p, Mode: f[0], OID: f[1], Stage: int(f[2][0] - '0')})
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	if iv.tree, err = openTree(dir); err != nil {
		return CheckoutLook{}, err
	}
	defer iv.tree.close()
	var look CheckoutLook
	seen := map[string]bool{}
	for _, p := range paths {
		var chain []string
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			chain = append(chain, d)
		}
		slices.Reverse(chain)
		for _, q := range append(chain, p) {
			if seen[q] {
				continue
			}
			if slices.ContainsFunc(look.InTheWay, func(w string) bool { return strings.HasPrefix(q, w+"/") }) {
				continue // under something in the way: not looked at
			}
			seen[q] = true
			dirty, inTheWay, err := iv.compareOne(q, index[q], dirs[q], q == p)
			if err != nil {
				return CheckoutLook{}, err
			}
			if dirty {
				look.Dirty = append(look.Dirty, q)
			}
			if inTheWay {
				look.InTheWay = append(look.InTheWay, q)
			}
		}
	}
	return look, nil
}

// compareOne compares one path: tracked (entries), a folder of tracked
// paths (holds), or neither. A destination (dest: a path the merge writes,
// never a folder) where a folder of tracked paths stands replaces that
// folder: anything in it git does not track, ignored files included, is
// in the way (git would take it away).
func (iv *inventorying) compareOne(rel string, entries []IndexEntry, holds, dest bool) (dirty, inTheWay bool, err error) {
	fact, blob, err := iv.look(rel, true)
	if err != nil {
		return false, false, err
	}
	switch {
	case len(entries) == 0 && holds && dest && fact.Kind == KindDir:
		others, err := iv.git(iv.in.Tree, nil, "ls-files", "--others", "-z", "--", rel+"/")
		if err != nil {
			return false, false, err
		}
		return false, len(others) > 0, nil
	case len(entries) == 0 && holds:
		return false, fact.Kind != KindDir && fact.Kind != KindAbsent, nil // a folder of tracked paths is no folder now
	case len(entries) == 0:
		return false, fact.Kind != KindAbsent, nil
	case len(entries) > 1 || entries[0].Stage != 0:
		return true, false, nil
	}
	e := entries[0]
	switch {
	case fact.Kind == KindAbsent || fact.Kind != indexKind(e.Mode):
		return true, false, nil
	case ModeKnown && fact.Kind == KindFile && fact.Exec != (e.Mode == "100755"):
		return true, false, nil
	case blob == e.OID:
		return false, false, nil
	}
	same, err := iv.smudgedEqual(rel, e.OID, fact)
	return !same, false, err
}
