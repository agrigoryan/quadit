// What a run changed in its folder, from git: the folder as it was when
// the program started, and the files whose changes are not the same at
// its end.

package place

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

	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// MaxFiles is the most changed files an end names; the rest are counted.
const MaxFiles = 200

// The bounds of a scan of a run's files besides git's own (GitCall): what
// is read of new files to count their lines (a file past its share, or
// past what is left of all, is counted as not known: 0).
const (
	MaxFileRead    = 4 << 20
	MaxNewFileRead = 32 << 20
)

// GitState is a git folder as it was: the commit it was at, and what
// differed from that commit then (tracked files' lines, untracked files'
// size and time), so that what a run changed is told apart from what was
// changed before it. By counts: a file that was changed already and is
// changed again to the same counts is not told, and its counts are the
// folder's from the commit, not the run's alone; another's edits made in
// the folder while it ran are counted as its.
type GitState struct {
	folder  string
	env     []string
	base    string                     // the commit (or the empty tree of a repository with none)
	changes map[string]wire.FileChange // tracked files that differed from base, by path in the folder
	others  map[string]FileMark        // untracked regular files, not ignored
}

// GitNow is the git state of folder, nil when it is not in a git
// repository or git cannot tell (none is installed, it refuses the folder,
// ctx ended).
func GitNow(ctx context.Context, folder string, env []string) *GitState {
	st := &GitState{folder: folder, env: env}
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

// Changed are the files of the folder whose changes from the base are not
// what they were (a file changed and changed back counts, with 0 and 0),
// each once, by path, at most MaxFiles, and how many more there are. The
// files named are chosen before any is read.
func (st *GitState) Changed(ctx context.Context) ([]wire.FileChange, int) {
	if st == nil {
		return nil, 0
	}
	changes, others, err := st.read(ctx)
	if err != nil {
		return nil, 0
	}
	files := map[string]wire.FileChange{}
	for path, now := range changes {
		if was, ok := st.changes[path]; !ok || was != now {
			files[path] = now
		}
	}
	for path := range st.changes {
		if _, still := changes[path]; !still {
			files[path] = wire.FileChange{Path: path}
		}
	}
	for path := range st.others {
		if _, still := others[path]; !still {
			files[path] = wire.FileChange{Path: path} // an untracked file gone: its lines not known
		}
	}
	count := map[string]bool{} // the new files whose lines are counted
	for path, now := range others {
		if was, ok := st.others[path]; !ok || was != now {
			if _, tracked := files[path]; !tracked {
				files[path], count[path] = wire.FileChange{Path: path}, true
			}
		}
	}
	paths := slices.Sorted(maps.Keys(files))
	more := max(0, len(paths)-MaxFiles)
	paths = paths[:len(paths)-more]
	out := make([]wire.FileChange, 0, len(paths))
	left := int64(MaxNewFileRead)
	for _, path := range paths {
		f := files[path]
		if count[path] && ctx.Err() == nil {
			f.Added = LinesOf(filepath.Join(st.folder, filepath.FromSlash(path)), &left)
		}
		out = append(out, f)
	}
	return out, more
}

// read is what differs in the folder from the base now: each tracked
// file's lines added and removed, and the untracked regular files.
func (st *GitState) read(ctx context.Context) (map[string]wire.FileChange, map[string]FileMark, error) {
	// --relative: only what is in the folder, by its path in it.
	out, err := st.git(ctx, "diff", "--numstat", "-z", "--no-renames", "--no-ext-diff", "--no-textconv", "--relative", st.base, "--")
	if err != nil {
		return nil, nil, err
	}
	changes := map[string]wire.FileChange{}
	// Each record is "added\tremoved\tpath", "-\t-\tpath" for a binary file.
	for record := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		fields := strings.SplitN(record, "\t", 3)
		if len(fields) != 3 {
			continue
		}
		added, _ := strconv.Atoi(fields[0]) // "-": a binary file, 0
		removed, _ := strconv.Atoi(fields[1])
		changes[fields[2]] = wire.FileChange{Path: fields[2], Added: added, Removed: removed}
	}
	out, err = st.git(ctx, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, nil, err
	}
	others := map[string]FileMark{}
	for path := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		if path == "" {
			continue
		}
		// A link, a pipe, a device: not followed, not read, not told.
		if info, err := os.Lstat(filepath.Join(st.folder, filepath.FromSlash(path))); err == nil && info.Mode().IsRegular() {
			others[path] = FileMark{MTime: info.ModTime().UnixNano(), Size: info.Size()}
		}
	}
	return changes, others, nil
}

// git runs git in the folder, hardened (GitCall), and gives what it
// printed.
func (st *GitState) git(ctx context.Context, args ...string) ([]byte, error) {
	return GitCall{Dir: st.folder, Env: st.env}.Run(ctx, args...)
}

// LinesOf is how many lines a new file holds: 0 for a binary one (a NUL
// in its first 8000 bytes, as git tells one), one that is not a regular
// file (never followed, never waited on), and one past MaxFileRead or
// what is left of left, which it takes what it read from.
func LinesOf(path string, left *int64) int {
	f, err := system.OpenRegular(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > min(MaxFileRead, *left) {
		return 0
	}
	rd := bufio.NewReaderSize(f, 8000)
	if head, _ := rd.Peek(8000); bytes.IndexByte(head, 0) >= 0 {
		return 0
	}
	lines, last, read := 0, byte('\n'), int64(0)
	buf := make([]byte, 64<<10)
	for read <= MaxFileRead && read <= *left {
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
	if *left < 0 || read > MaxFileRead {
		return 0 // grew past its share as it was read: not known
	}
	if last != '\n' {
		lines++ // a last line with no line break
	}
	return lines
}

// FileMark is what a session file looked like.
type FileMark struct {
	MTime int64 `json:"mtime"` // Unix milliseconds
	Size  int64 `json:"size"`
}
