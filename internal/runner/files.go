// What a run changed in its folder, from git: the folder as it was when
// the program started, and the files whose changes are not the same at
// its end.

package runner

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// maxFiles is the most changed files an end names; the rest are counted.
const maxFiles = 200

// gitWithin bounds each git command: a folder git is slow in has no
// files told, nothing worse.
const gitWithin = 30 * time.Second

// gitState is a git folder as it was: the commit it was at, and what
// differed from that commit then (tracked files' lines, untracked files'
// size and time), so that what a run changed is told apart from what was
// changed before it. Another's edits made in the folder while it ran are
// counted as its.
type gitState struct {
	folder  string
	env     []string
	base    string                // the commit (or the empty tree of a repository with none)
	changes map[string]FileChange // tracked files that differed from base, by path in the folder
	others  map[string]fileMark   // untracked files, not ignored
}

// gitNow is the git state of folder, nil when it is not in a git
// repository or git cannot tell (none is installed, it refuses the folder).
func gitNow(ctx context.Context, folder string, env []string) *gitState {
	st := &gitState{folder: folder, env: gitEnv(env)}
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
// by path, at most maxFiles, and how many more there are.
func (st *gitState) changed(ctx context.Context) ([]FileChange, int) {
	if st == nil {
		return nil, 0
	}
	changes, others, err := st.read(ctx)
	if err != nil {
		return nil, 0
	}
	var files []FileChange
	for path, now := range changes {
		if was, ok := st.changes[path]; !ok || was != now {
			files = append(files, now)
		}
	}
	for path := range st.changes {
		if _, still := changes[path]; !still {
			if _, untracked := others[path]; !untracked {
				files = append(files, FileChange{Path: path})
			}
		}
	}
	for path := range st.others {
		_, still := others[path]
		if _, tracked := changes[path]; !still && !tracked {
			files = append(files, FileChange{Path: path}) // an untracked file gone: its lines not known
		}
	}
	for path, now := range others {
		if was, ok := st.others[path]; !ok || was != now {
			files = append(files, FileChange{Path: path, Added: linesOf(filepath.Join(st.folder, filepath.FromSlash(path)))})
		}
	}
	slices.SortFunc(files, func(a, b FileChange) int { return strings.Compare(a.Path, b.Path) })
	if len(files) > maxFiles {
		return files[:maxFiles], len(files) - maxFiles
	}
	return files, 0
}

// read is what differs in the folder from the base now: each tracked
// file's lines added and removed, and the untracked files.
func (st *gitState) read(ctx context.Context) (map[string]FileChange, map[string]fileMark, error) {
	// --relative: only what is in the folder, by its path in it.
	out, err := st.git(ctx, "diff", "--numstat", "-z", "--no-renames", "--no-ext-diff", "--relative", st.base, "--")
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
		if info, err := os.Lstat(filepath.Join(st.folder, filepath.FromSlash(path))); err == nil {
			others[path] = fileMark{MTime: info.ModTime().UnixNano(), Size: info.Size()}
		}
	}
	return changes, others, nil
}

// git runs git in the folder, with nothing on its standard input, and
// gives what it printed.
func (st *gitState) git(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), gitWithin)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir, cmd.Env, cmd.Stdin = st.folder, st.env, strings.NewReader("")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// gitEnv is the environment git runs in: the program's, without what
// would point git at another repository than the folder's, taking no
// lock a program in the folder could find held, asking nothing.
func gitEnv(env []string) []string {
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(gitElsewhere, name)
	})
	return append(out, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
}

// gitElsewhere are the variables that point git at another repository,
// index or object store than the folder's.
var gitElsewhere = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_COMMON_DIR", "GIT_NAMESPACE", "GIT_PREFIX", "GIT_OPTIONAL_LOCKS", "GIT_TERMINAL_PROMPT"}

// linesOf is how many lines a new file holds, 0 for a binary one (a NUL
// in its first 8000 bytes, as git tells one) or one not read.
func linesOf(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	rd := bufio.NewReader(f)
	if head, _ := rd.Peek(8000); bytes.IndexByte(head, 0) >= 0 {
		return 0
	}
	lines, last := 0, byte('\n')
	buf := make([]byte, 64<<10)
	for {
		n, err := rd.Read(buf)
		lines += bytes.Count(buf[:n], []byte("\n"))
		if n > 0 {
			last = buf[n-1]
		}
		if err != nil {
			break // its end, or what could not be read: counted so far
		}
	}
	if last != '\n' {
		lines++ // a last line with no line break
	}
	return lines
}
