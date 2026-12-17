// What a run changed in its folder, from git: the folder as it was when
// the program started, and the files whose changes are not the same at
// its end.

package runner

import (
	"bufio"
	"bytes"
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// maxFiles is the most changed files an end names; the rest are counted.
const maxFiles = 200

// The bounds of a scan of a run's files besides git's own (gitCall): what
// is read of new files to count their lines (a file past its share, or
// past what is left of all, is counted as not known: 0).
const (
	maxFileRead    = 4 << 20
	maxNewFileRead = 32 << 20
)

// gitState is a git folder as it was: the commit it was at, and what
// differed from that commit then (tracked files' lines, untracked files'
// size and time), so that what a run changed is told apart from what was
// changed before it. By counts: a file that was changed already and is
// changed again to the same counts is not told, and its counts are the
// folder's from the commit, not the run's alone; another's edits made in
// the folder while it ran are counted as its.
type gitState struct {
	folder  string
	env     []string
	base    string                // the commit (or the empty tree of a repository with none)
	changes map[string]FileChange // tracked files that differed from base, by path in the folder
	others  map[string]fileMark   // untracked regular files, not ignored
}

// gitNow is the git state of folder, nil when it is not in a git
// repository or git cannot tell (none is installed, it refuses the folder,
// ctx ended).
func gitNow(ctx context.Context, folder string, env []string) *gitState {
	st := &gitState{folder: folder, env: env}
	inside, err := st.git(ctx, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(string(inside)) != "true" {
		return nil
	}
	head, err := st.git(ctx, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		// A repository with no commit yet: everything in it is new.
		if head, err = st.git(ctx, "hash-object", "-t", "tree", "--stdin"); err != nil {
			return nil
		}
	}
	st.base = strings.TrimSpace(string(head))
	if st.changes, st.others, err = st.read(ctx); err != nil {
		return nil
	}
	return st
}

// changed are the files of the folder whose changes from the base are not
// what they were (a file changed and changed back counts, with 0 and 0),
// each once, by path, at most maxFiles, and how many more there are. The
// files named are chosen before any is read.
func (st *gitState) changed(ctx context.Context) ([]FileChange, int) {
	if st == nil {
		return nil, 0
	}
	changes, others, err := st.read(ctx)
	if err != nil {
		return nil, 0
	}
	files := map[string]FileChange{}
	for path, now := range changes {
		if was, ok := st.changes[path]; !ok || was != now {
			files[path] = now
		}
	}
	for path := range st.changes {
		if _, still := changes[path]; !still {
			files[path] = FileChange{Path: path}
		}
	}
	for path := range st.others {
		if _, still := others[path]; !still {
			files[path] = FileChange{Path: path} // an untracked file gone: its lines not known
		}
	}
	count := map[string]bool{} // the new files whose lines are counted
	for path, now := range others {
		if was, ok := st.others[path]; !ok || was != now {
			if _, tracked := files[path]; !tracked {
				files[path], count[path] = FileChange{Path: path}, true
			}
		}
	}
	paths := slices.Sorted(maps.Keys(files))
	more := max(0, len(paths)-maxFiles)
	paths = paths[:len(paths)-more]
	out := make([]FileChange, 0, len(paths))
	left := int64(maxNewFileRead)
	for _, path := range paths {
		f := files[path]
		if count[path] && ctx.Err() == nil {
			f.Added = linesOf(filepath.Join(st.folder, filepath.FromSlash(path)), &left)
		}
		out = append(out, f)
	}
	return out, more
}

// read is what differs in the folder from the base now: each tracked
// file's lines added and removed, and the untracked regular files.
func (st *gitState) read(ctx context.Context) (map[string]FileChange, map[string]fileMark, error) {
	// --relative: only what is in the folder, by its path in it.
	out, err := st.git(ctx, "diff", "--numstat", "-z", "--no-renames", "--no-ext-diff", "--no-textconv", "--relative", st.base, "--")
	if err != nil {
		return nil, nil, err
	}
	changes := map[string]FileChange{}
	// Each record is "added\tremoved\tpath", "-\t-\tpath" for a binary file.
	for record := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		fields := strings.SplitN(record, "\t", 3)
		if len(fields) != 3 {
			continue
		}
		added, _ := strconv.Atoi(fields[0]) // "-": a binary file, 0
		removed, _ := strconv.Atoi(fields[1])
		changes[fields[2]] = FileChange{Path: fields[2], Added: added, Removed: removed}
	}
	out, err = st.git(ctx, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, nil, err
	}
	others := map[string]fileMark{}
	for path := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		if path == "" {
			continue
		}
		// A link, a pipe, a device: not followed, not read, not told.
		if info, err := os.Lstat(filepath.Join(st.folder, filepath.FromSlash(path))); err == nil && info.Mode().IsRegular() {
			others[path] = fileMark{MTime: info.ModTime().UnixNano(), Size: info.Size()}
		}
	}
	return changes, others, nil
}

// git runs git in the folder, hardened (gitCall), and gives what it
// printed.
func (st *gitState) git(ctx context.Context, args ...string) ([]byte, error) {
	return gitCall{dir: st.folder, env: st.env}.run(ctx, args...)
}

// linesOf is how many lines a new file holds: 0 for a binary one (a NUL
// in its first 8000 bytes, as git tells one), one that is not a regular
// file (never followed, never waited on), and one past maxFileRead or
// what is left of left, which it takes what it read from.
func linesOf(path string, left *int64) int {
	f, err := openRegular(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > min(maxFileRead, *left) {
		return 0
	}
	rd := bufio.NewReaderSize(f, 8000)
	if head, _ := rd.Peek(8000); bytes.IndexByte(head, 0) >= 0 {
		return 0
	}
	lines, last, read := 0, byte('\n'), int64(0)
	buf := make([]byte, 64<<10)
	for read <= maxFileRead && read <= *left {
		n, err := rd.Read(buf)
		read += int64(n)
		lines += bytes.Count(buf[:n], []byte("\n"))
		if n > 0 {
			last = buf[n-1]
		}
		if err != nil {
			break // its end, or what could not be read: counted so far
		}
	}
	*left -= read
	if *left < 0 || read > maxFileRead {
		return 0 // grew past its share as it was read: not known
	}
	if last != '\n' {
		lines++ // a last line with no line break
	}
	return lines
}
