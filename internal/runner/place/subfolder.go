package place

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ResolveSubfolder validates that sub is a clean relative subfolder inside root,
// exists as a directory, and that its symlink-resolved path stays strictly inside
// root's symlink-resolved path (preventing intermediate or final symlink escape).
func ResolveSubfolder(root, sub string) (string, error) {
	sub = strings.Trim(strings.ReplaceAll(strings.TrimSpace(sub), "\\", "/"), "/")
	if sub == "" {
		return root, nil
	}
	clean := filepath.Clean(filepath.FromSlash(sub))
	if clean == "." || !filepath.IsLocal(clean) {
		return "", errors.New("subfolder must be a relative path inside the repository")
	}
	canonRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	canonRoot = filepath.Clean(canonRoot)
	target := filepath.Join(canonRoot, clean)
	canonTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	canonTarget = filepath.Clean(canonTarget)
	if !WithinRoot(canonRoot, canonTarget) {
		return "", errors.New("subfolder resolves outside the repository checkout")
	}
	st, err := os.Stat(canonTarget)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", errors.New("subfolder is not a directory")
	}
	return canonTarget, nil
}
