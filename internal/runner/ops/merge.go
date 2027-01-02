package ops

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

// The budgets of a merge (§6.5).
const (
	MergeTotal   = 30 * time.Minute
	MergeWithin  = 10 * time.Minute // the merge, with the person's hooks
	PushWithin   = 10 * time.Minute // the push, with the person's hooks
	FetchWithin  = time.Minute      // a fetch, an ls-remote
	MaxRange     = 10000            // the commits a push may publish, read to one more
	MaxReads     = 64               // the git reads a merge makes at most
	mergeTrailer = "Quadit-Operation"
)

// The reasons of a merge's refusal (state failed) the runner gives.
const (
	ReasonCheckoutChanged = "checkout_changed"   // the toplevel's or the common dir's identity is not the source's
	ReasonNotOnBase       = "not_on_base"        // HEAD left the base branch while it was merged into there
	ReasonBaseElsewhere   = "base_checked_out"   // the base is checked out in a folder of a person's own, not the source's
	ReasonBaseMoved       = "base_moved"         // the base tip is not base_before
	ReasonGitBusy         = "git_busy"           // a merge, rebase, cherry-pick, revert, bisect or index lock in progress
	ReasonCheckoutDirty   = "checkout_dirty"     // a tracked change in the checkout (H1: on a path the merge writes, raw/smudged and mode)
	ReasonHeadMoved       = "head_moved"         // the tree's branch is not at the operation's head
	ReasonBranchElsewhere = "branch_checked_out" // the tree's branch is checked out somewhere other than its tree
	ReasonConflict        = "conflict"           // the preview conflicts; Paths names them
	ReasonInTheWay        = "in_the_way"         // an untracked or ignored path where the merge writes; Paths names them
	ReasonUnreadable      = "unreadable"         // git could not be read
)

// EarlierMerge is a done merge of the same checkout and base, as C9
// records it: what a push may publish of it.
type EarlierMerge = seam.EarlierMerge

// Merge is one attempt at merging a task's head into the base checkout,
// and pushing the result when it may.
type Merge struct {
	Engine seam.Engine
	Fence  seam.Fence
	Op     string

	Git       place.GitRun // how git is run: its reads bounded to MaxReads
	Env       []string     // git's environment (GitEnv cuts it)
	HooksEnv  []string     // the person's hooks' environment (ScriptEnv), for the merge and the push
	AuthToken string       // optional HTTPS token for git fetch and push (never passed to local hooks/merge)
	Mask      func(string) string

	Dir      string        // the source's toplevel: where it merges when the base is checked out there
	Apart    func() string // where to make a folder of its own to merge in otherwise, asked once it needs one; whoever gives it removes that (place.RemoveApart)
	FolderID string        // its pinned identity
	CommonID string        // its common dir's pinned identity
	Base     string        // the base branch

	Key        string // the task's key, for the message
	Branch     string // the tree's branch
	Head       string // the operation's head
	BaseCommit string // the tree's base commit
	Tree       string // the tree's folder, where its branch may be checked out; "": nowhere
	Isolation  string // "host" (default) or "container" (--shared clone fetched on host)

	Push    bool           // the merge may push
	Ask     bool           // --ask: checks and preview only, no fetch
	Earlier []EarlierMerge // done merges, for the range rule

	Started  time.Time // the operation's start, for its total; zero: now
	Now      func() time.Time
	MaxRange int // 0: MaxRange
}

// merging is the merge's progress.
type merging struct {
	*Merge
	stepper
	ctx      context.Context
	at       string // where it merges: Dir, or Apart once that is made
	apart    bool   // the base is not checked out in Dir
	before   string
	preview  string
	result   *seam.MergeResult
	fetched  error        // the fetch before the merge, when it may push
	reads    place.GitRun // Git, its reads counted
	identity string       // whose the merge commit is (place.MergeIdentity)
	tempRef  string       // temporary host ref fetched for container merges; deleted on return
}

// Run runs the merge and gives its outcome. The error is seam.ErrFence
// alone: the runner is no longer the holder, and nothing is finished.
func (m *Merge) Run(ctx context.Context) (seam.Outcome, error) {
	g := &merging{Merge: m, stepper: stepper{engine: m.Engine, fence: m.Fence, op: m.Op, stop: ctx}, ctx: ctx, at: m.Dir, reads: m.Git}
	g.reads.Reads = &place.Reads{Most: MaxReads}
	if g.Now == nil {
		g.Now = time.Now
	}
	if g.Started.IsZero() {
		g.Started = g.Now()
	}
	if g.Mask == nil {
		g.Mask = func(s string) string { return s }
	}
	out, err := g.run()
	if g.tempRef != "" {
		_, _ = g.Merge.Git.In(g.Dir, g.Env).Run(context.WithoutCancel(ctx), "update-ref", "-d", g.tempRef)
	}
	return stopped(out, err)
}

func (m *merging) run() (seam.Outcome, error) {
	if m.spent() {
		return failed(seam.ReasonOutOfTime, "the merge's 30 minutes are spent"), nil
	}
	if err := m.physical(); err != nil {
		return seam.Outcome{}, err
	}
	if m.Push && !m.Ask {
		m.fetched = m.fetch()
	}
	in, err := m.git().Ancestor(m.ctx, m.Head, m.before)
	if err != nil {
		return seam.Outcome{}, m.refuse(ReasonUnreadable, "%s", place.GitWords(err))
	}
	if in {
		// The evidence the engine ends already_in by: a checked step whose
		// head is the merge's, the base's own tree its preview (a merge of
		// a head it holds changes nothing).
		tree, err := m.git().Line(m.ctx, "rev-parse", "--verify", "-q", m.before+"^{tree}")
		if err != nil || tree == "" {
			return seam.Outcome{}, m.refuse(ReasonUnreadable, "the base's tree cannot be read: %s", errWords(err))
		}
		m.preview = tree
		if err := m.step(seam.StepChecked, seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: m.before, Head: m.Head, PreviewTree: m.preview}}); err != nil {
			return seam.Outcome{}, err
		}
		return seam.Outcome{State: seam.OpDone, Outcome: seam.AlreadyIn}, nil
	}
	if err := m.previewed(); err != nil {
		return seam.Outcome{}, err
	}
	if m.Ask {
		return seam.Outcome{State: seam.OpDone, Outcome: seam.Asked, Words: "checked without a fetch"}, nil
	}
	if err := m.step(seam.StepChecked, seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: m.before, Head: m.Head, PreviewTree: m.preview}}); err != nil {
		return seam.Outcome{}, err
	}
	if m.spent() {
		return failed(seam.ReasonOutOfTime, "the merge's 30 minutes are spent"), nil
	}
	if err := m.ownFolder(); err != nil {
		return seam.Outcome{}, err
	}
	if err := m.physical(); err != nil {
		return seam.Outcome{}, err
	}
	// Whose the merge commit is: the repository's own identity, or
	// Quadit's when git has none for it (C19an), read before the intent.
	identity, err := place.MergeIdentity(m.ctx, m.git())
	if err != nil {
		return seam.Outcome{}, m.refuse(ReasonUnreadable, "who the merge commit is by cannot be read: %s", place.GitWords(err))
	}
	m.identity = identity
	if m.spent() { // again, right before the intent: the checks took time
		return failed(seam.ReasonOutOfTime, "the merge's 30 minutes are spent"), nil
	}
	if err := m.step(seam.StepMergingBefore, seam.StepFacts{}); err != nil {
		return seam.Outcome{}, err
	}
	if err := m.merge(m.ctx); err != nil {
		return seam.Outcome{}, err
	}
	return m.push()
}

// git is a read where it merges: one of MaxReads, bounded by what is left
// of the merge's time.
func (m *merging) git() place.GitCall {
	g := m.reads.In(m.at, m.Env)
	if left := MergeTotal - m.Now().Sub(m.Started); left < cmp.Or(g.Within, place.GitWithin) {
		g.Within = max(left, time.Millisecond)
	}
	return g
}

// persons is the person's git: their hooks run, in their hooks'
// environment.
func (m *merging) persons(within time.Duration, network bool) place.GitCall {
	g := m.Merge.Git.In(m.at, m.HooksEnv)
	g.Hooks, g.Person, g.Network, g.Within = "", true, network, within // the person's own hooks
	return g
}

// isDone is whether done is closed: the holder stopped.
func isDone(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

func (m *merging) spent() bool { return m.Now().Sub(m.Started) >= MergeTotal }

// refuse ends the merge failed with reason, before any intent.
func (m *merging) refuse(reason, format string, args ...any) error {
	return m.inconsistent(reason, m.Mask(fmt.Sprintf(format, args...)))
}

// physical is §6.6's checks, under the locks: before the fetch, and again
// right before merging:before. The first sets base_before.
func (m *merging) physical() error {
	g := m.git()
	if id, err := system.FolderIdentity(m.Dir); err != nil || id != m.FolderID {
		return m.refuse(ReasonCheckoutChanged, "the checkout is not the source's folder")
	}
	common, err := g.Line(m.ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return m.refuse(ReasonUnreadable, "%s", place.GitWords(err))
	}
	if id, err := system.FolderIdentity(common); err != nil || id != m.CommonID {
		return m.refuse(ReasonCheckoutChanged, "the checkout's repository is not the source's")
	}
	if why := place.HistoryOverridden(common); why != "" {
		return m.refuse(ReasonUnreadable, "the repository's history cannot be proven: %s", why)
	}
	first := m.before == ""
	head, _ := g.Line(m.ctx, "symbolic-ref", "-q", "HEAD")
	switch onBase := head == "refs/heads/"+m.Base; {
	case onBase:
	case first:
		m.apart = true
	default:
		return m.refuse(ReasonNotOnBase, "the checkout is on %s, not on %s", cmp.Or(head, "no branch"), m.Base)
	}
	tip, err := g.Line(m.ctx, "rev-parse", "--verify", "-q", "refs/heads/"+m.Base+"^{commit}")
	switch {
	case err != nil:
		return m.refuse(ReasonUnreadable, "%s", place.GitWords(err))
	case first:
		m.before = tip
	case tip != m.before:
		return m.refuse(ReasonBaseMoved, "%s moved from %s to %s", m.Base, m.before, tip)
	}
	if m.hasCheckout() {
		if err := m.checkoutFree(); err != nil {
			return err
		}
	} else if there, err := m.outElsewhere(m.Base, ""); err != nil {
		return m.refuse(ReasonUnreadable, "%s", place.GitWords(err))
	} else if there != "" {
		return m.refuse(ReasonBaseElsewhere, "%s is checked out at %s: Quadit does not merge in a folder of yours it was not given", m.Base, there)
	}
	if m.Isolation == "container" {
		// Container worktrees are --shared clones whose commits live inside m.Tree.
		// Fetch the task's branch into an operation-scoped temporary ref using
		// hardened host git (NoHooksDir, GitEnv) so container hooks and config
		// never touch the host and existing host branches are never overwritten.
		if m.Tree == "" {
			return m.refuse(ReasonHeadMoved, "container worktree folder is missing")
		}
		st, err := os.Lstat(filepath.Join(m.Tree, ".git"))
		if err != nil || !st.IsDir() {
			return m.refuse(ReasonUnreadable, "container worktree has no standalone .git directory")
		}
		tempRef := "refs/quadit/merge/" + m.Op
		if _, err := g.Run(m.ctx, "fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--no-prune",
			"--no-write-fetch-head", "--no-auto-maintenance", "--", m.Tree, "+refs/heads/"+m.Branch+":"+tempRef); err != nil {
			return m.refuse(ReasonUnreadable, "could not fetch container branch: %s", place.GitWords(err))
		}
		m.tempRef = tempRef
		at, err := g.Line(m.ctx, "rev-parse", "--verify", "-q", tempRef+"^{commit}")
		if err != nil || at != m.Head {
			return m.refuse(ReasonHeadMoved, "%s is not at the operation's head", m.Branch)
		}
		return nil
	}
	at, err := g.Line(m.ctx, "rev-parse", "--verify", "-q", "refs/heads/"+m.Branch+"^{commit}")
	if err != nil || at != m.Head {
		return m.refuse(ReasonHeadMoved, "%s is not at the operation's head", m.Branch)
	}
	if elsewhere, err := m.outElsewhere(m.Branch, m.Tree); err != nil {
		return m.refuse(ReasonUnreadable, "%s", place.GitWords(err))
	} else if elsewhere != "" {
		return m.refuse(ReasonBranchElsewhere, "%s is checked out at %s", m.Branch, elsewhere)
	}
	return nil
}

// hasCheckout is whether where it merges has the base checked out: not
// before its own folder is made, when the source's is on another branch.
func (m *merging) hasCheckout() bool { return !m.apart || m.at != m.Dir }

// checkoutFree is that nothing is under way in the checkout it merges in,
// and no tracked file changed there.
func (m *merging) checkoutFree() error {
	if busy, err := m.busy(); err != nil {
		return m.refuse(ReasonGitBusy, "%v", err)
	} else if busy != "" {
		return m.refuse(ReasonGitBusy, "%s in the checkout", busy)
	}
	if out, err := m.git().Run(m.ctx, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=no", "--ignore-submodules=none"); err != nil {
		return m.refuse(ReasonUnreadable, "%s", place.GitWords(err))
	} else if len(out) > 0 {
		return m.refuse(ReasonCheckoutDirty, "the checkout has changes to tracked files")
	}
	return nil
}

// ownFolder makes the merge's own folder on the base, when that is not
// checked out in the source's: the person's stays on the branch it is on.
func (m *merging) ownFolder() error {
	if !m.apart {
		return nil
	}
	g := m.Merge.Git.In(m.Dir, m.Env)
	g.Within = MergeWithin
	dir := m.Apart()
	if err := place.MakeApart(m.ctx, g, dir, m.Base); err != nil {
		return m.refuse(ReasonUnreadable, "the folder to merge in could not be made: %s", place.GitWords(err))
	}
	m.at = dir
	return nil
}

// busyFiles are what git leaves while it is in the middle of something.
var busyFiles = []string{"MERGE_HEAD", "rebase-merge", "rebase-apply", "CHERRY_PICK_HEAD", "REVERT_HEAD", "sequencer", "BISECT_LOG", "BISECT_START", "index.lock"}

// busy is the first of busyFiles present in the checkout's git dir: one
// that cannot be looked at is an error.
func (m *merging) busy() (string, error) {
	args := []string{"rev-parse", "--path-format=absolute"}
	for _, f := range busyFiles {
		args = append(args, "--git-path", f)
	}
	out, err := m.git().Run(m.ctx, args...)
	if err != nil {
		return "", err
	}
	paths := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	if len(paths) != len(busyFiles) {
		return "", errors.New("git did not say where its files are")
	}
	for i, p := range paths {
		if _, err := os.Lstat(p); err == nil {
			return busyFiles[i], nil
		} else if !place.IsGone(err) {
			return "", err
		}
	}
	return "", nil
}

// outElsewhere is a worktree other than the folder but that has the branch
// checked out, "" none.
func (m *merging) outElsewhere(branch, but string) (string, error) {
	out, err := m.git().Run(m.ctx, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return "", err
	}
	butID := ""
	if but != "" {
		butID, _ = system.FolderIdentity(but)
	}
	var path string
	for field := range strings.SplitSeq(string(out), "\x00") {
		switch {
		case strings.HasPrefix(field, "worktree "):
			path = strings.TrimPrefix(field, "worktree ")
		case field == "branch refs/heads/"+branch:
			if id, err := system.FolderIdentity(path); err != nil || butID == "" || id != butID {
				return path, nil
			}
		}
	}
	return "", nil
}

// fetch brings the base's remote-tracking branch up, when it may push.
func (m *merging) fetch() error {
	if !place.HasOrigin(m.ctx, m.git()) {
		return errors.New("the repository has no remote origin")
	}
	g := m.git()
	g.Network, g.Within, g.AuthToken = true, FetchWithin, m.AuthToken
	_, err := g.Run(m.ctx, "fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--no-prune", "--no-write-fetch-head", "--no-auto-maintenance",
		"--refmap=", "origin", "+refs/heads/"+m.Base+":refs/remotes/origin/"+m.Base)
	return err
}

// previewed is Q13's preview and H1's comparison: the tree the merge
// would make, every path it writes, and what of them in the checkout is
// changed or not tracked.
func (m *merging) previewed() error {
	g := m.git()
	out, code, err := g.RunCode(m.ctx, "merge-tree", "--write-tree", "-z", "--no-messages", "--name-only", m.before, m.Head)
	tree, rest, _ := strings.Cut(string(out), "\x00")
	switch {
	case code == 1:
		o := failed(ReasonConflict, fmt.Sprintf("%s conflicts with %s", m.Key, m.Base))
		for p := range strings.SplitSeq(rest, "\x00") {
			if p != "" && !slices.Contains(o.Paths, p) {
				o.Paths = append(o.Paths, p)
			}
		}
		return &errStop{out: o}
	case err != nil:
		return m.refuse(ReasonUnreadable, "%s", place.GitWords(err))
	}
	out = []byte(tree)
	m.preview = strings.TrimRight(string(out), "\x00\n")
	if !m.hasCheckout() {
		return nil // its own folder, new, has nothing of a person's in it
	}
	names, err := g.Run(m.ctx, "diff", "--no-renames", "--name-only", "-z", m.before, m.preview)
	if err != nil {
		return m.refuse(ReasonUnreadable, "%s", place.GitWords(err))
	}
	var paths []string
	for p := range strings.SplitSeq(string(names), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	look, err := place.LookAtCheckout(m.ctx, m.reads, m.Env, m.Dir, paths)
	switch {
	case err != nil:
		return m.refuse(ReasonUnreadable, "%v", err)
	case len(look.InTheWay) > 0:
		o := failed(ReasonInTheWay, "untracked or ignored files are where the merge writes")
		o.Paths = look.InTheWay
		return &errStop{out: o}
	case len(look.Dirty) > 0:
		o := failed(ReasonCheckoutDirty, "tracked files the merge writes are changed in the checkout")
		o.Paths = look.Dirty
		return &errStop{out: o}
	}
	return nil
}

// merge runs the merge with the person's hooks and reads what it made:
// as the identity read before its intent (C19an).
func (m *merging) merge(ctx context.Context) error {
	_, mergeErr := place.WithIdentity(m.persons(MergeWithin, false), m.identity).Run(ctx, "merge", "--no-ff", "--no-overwrite-ignore", "--commit", "--no-squash", "--no-autostash", "--no-edit",
		"-m", fmt.Sprintf("Merge %s (%s)", m.Key, m.Branch), "-m", mergeTrailer+": "+m.Op, m.Head)
	ctx = context.WithoutCancel(ctx)
	if mergeErr != nil {
		return m.aborted(ctx, mergeErr)
	}
	result, err := ReadMerge(ctx, m.git(), "refs/heads/"+m.Base)
	if err != nil {
		return &errStop{out: unresolved(ReasonUnreadable, place.GitWords(err))}
	}
	if head, _ := m.git().Line(ctx, "symbolic-ref", "-q", "HEAD"); head != "refs/heads/"+m.Base ||
		!slices.Equal(result.Parents, []string{m.before, m.Head}) {
		return &errStop{out: unresolved(ReasonChanged, "the merge did not end as a merge of the head into the base")}
	}
	countMerged(ctx, m.git(), result)
	m.result = result
	if err := m.write(seam.StepMerged, seam.StepFacts{Merged: result}); err != nil {
		if errors.Is(err, seam.ErrFence) {
			return stopFence(err)
		}
		// The last durable step is merging:before: what recovery would
		// prove from the tip, said now (H19, H23).
		if result.Trailer == m.Op {
			o := m.notPushed(seam.NotPushedInterrupted, err.Error())
			o.Recovered = &seam.Recovered{Merged: result}
			return &errStop{out: o}
		}
		return &errStop{out: unresolved(reasonOf(err), err.Error())}
	}
	return nil
}

// ReadMerge reads the commit at rev: its oid, tree, parents and this
// trailer (§16 #25).
func ReadMerge(ctx context.Context, g place.GitCall, rev string) (*seam.MergeResult, error) {
	out, err := g.Run(ctx, "log", "-1", "--format=%H%x00%T%x00%P%x00%(trailers:key="+mergeTrailer+",valueonly,separator=%x2C)", rev, "--")
	if err != nil {
		return nil, err
	}
	f := strings.SplitN(strings.TrimRight(string(out), "\n"), "\x00", 4)
	if len(f) != 4 {
		return nil, fmt.Errorf("git log said %q", out)
	}
	return &seam.MergeResult{OID: f[0], Tree: f[1], Parents: strings.Fields(f[2]), Trailer: strings.TrimSpace(f[3])}, nil
}

// countMerged sets how many commits a merge proven of base_before and
// head brought into the base: base_before..head. Unread, it stays 0: the
// merge is no less done.
func countMerged(ctx context.Context, g place.GitCall, r *seam.MergeResult) {
	if len(r.Parents) != 2 {
		return
	}
	n, err := g.Line(ctx, "rev-list", "--count", r.Parents[0]+".."+r.Parents[1])
	if err != nil {
		return
	}
	r.Commits, _ = strconv.Atoi(n)
}

// aborted is a merge that failed: aborted only when the merge under way
// is ours (MERGE_HEAD the head), then verified as it was before.
func (m *merging) aborted(ctx context.Context, mergeErr error) error {
	words := m.Mask(place.GitWords(mergeErr))
	g := m.git()
	underWay, _ := g.Line(ctx, "rev-parse", "--verify", "-q", "MERGE_HEAD")
	switch underWay {
	case m.Head:
		if _, err := g.Run(ctx, "merge", "--abort"); err != nil {
			return &errStop{out: unresolved(ReasonActFailed, words+"; the abort failed: "+m.Mask(place.GitWords(err)))}
		}
	case "":
	default:
		return &errStop{out: unresolved(ReasonChanged, words+"; another merge is under way")}
	}
	if !m.asWas(ctx) {
		return &errStop{out: unresolved(ReasonNotProven, words+"; the checkout is not proven as it was")}
	}
	return &errStop{out: failed(seam.ReasonMergeAborted, words)}
}

// asWas is the checkout positively as before the merge: no merge under
// way, on the base at base_before, no tracked change.
func (m *merging) asWas(ctx context.Context) bool {
	g := m.git()
	if _, err := g.Line(ctx, "rev-parse", "--verify", "-q", "MERGE_HEAD"); err == nil {
		return false
	}
	head, _ := g.Line(ctx, "symbolic-ref", "-q", "HEAD")
	tip, _ := g.Line(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+m.Base+"^{commit}")
	status, err := g.Run(ctx, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=no")
	busy, busyErr := m.busy()
	return head == "refs/heads/"+m.Base && tip == m.before && err == nil && len(status) == 0 && busyErr == nil && busy == ""
}

// unread is the merge not pushed for something of origin's or of the
// range that could not be read: out of time when the merge's time ran
// out meanwhile (a read is cut to what is left of it).
func (m *merging) unread(words string) seam.Outcome {
	if m.spent() {
		return m.notPushed(seam.NotPushedOutOfTime, words)
	}
	return m.notPushed(seam.NotPushedUnreadable, words)
}

// notPushed is the merge done and nothing published, why as its code.
func (m *merging) notPushed(code, words string) seam.Outcome {
	o := seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: code, Words: m.Mask(words), Merged: m.result}
	if m.result != nil && m.result.Trailer != m.Op {
		o.Words = strings.TrimPrefix(o.Words+"; trailer: missing", "; ")
	}
	if m.result != nil && m.result.Tree != m.preview {
		o.Words = strings.TrimPrefix(o.Words+"; a hook changed the merged tree", "; ")
	}
	return o
}

// push publishes the result when it may (F4, G18), and ends the merge.
func (m *merging) push() (seam.Outcome, error) {
	o, err := m.pushing()
	return o, stopFence(err)
}

func (m *merging) pushing() (seam.Outcome, error) {
	result := m.result.OID
	if !m.Push {
		return m.notPushed(seam.NotPushedNever, ""), nil
	}
	if stopped := m.ctx.Done(); isDone(stopped) {
		return m.notPushed(seam.NotPushedInterrupted, "not pushed: the holder stopped before the push"), nil
	}
	if m.spent() {
		return m.notPushed(seam.NotPushedOutOfTime, "the merge's 30 minutes are spent: not pushed"), nil
	}
	url, code, why := m.where()
	if why != "" {
		return m.notPushed(code, "not pushed: "+why), nil
	}
	if err := m.fetch(); err != nil {
		return m.unread("not pushed: origin's " + m.Base + " could not be fetched: " + place.GitWords(err)), nil
	}
	g := m.git()
	out, exit, err := g.RunCode(m.ctx, "rev-parse", "--verify", "-q", "refs/remotes/origin/"+m.Base+"^{commit}")
	switch {
	case err != nil && exit == 1: // proven absent
		return m.notPushed(seam.NotPushedNoBase, "not pushed: origin has no branch "+m.Base), nil
	case err != nil:
		return m.unread("not pushed: origin's " + m.Base + " cannot be read: " + place.GitWords(err)), nil
	}
	expected := strings.TrimSpace(string(out))
	// Origin holding the result already, itself or in its history: no push
	// (its hooks included) is made again.
	there, err := g.Ancestor(m.ctx, result, expected)
	if err != nil {
		return m.unread("not pushed: whether origin holds the result cannot be read: " + place.GitWords(err)), nil
	}
	if there {
		return m.alreadyThere(url, expected, result)
	}
	ff, err := g.Ancestor(m.ctx, expected, result)
	if err != nil {
		return m.unread("not pushed: whether the push is a fast-forward cannot be read: " + place.GitWords(err)), nil
	}
	if !ff {
		return m.notPushed(seam.NotPushedOriginMoved, "not pushed: origin's "+m.Base+" is not in the result's history (not a fast-forward)"), nil
	}
	carried, ahead, code, why := m.ranged(expected, result)
	if why != "" {
		o := m.notPushed(code, "not pushed: "+why)
		o.BaseAhead = ahead
		return o, nil
	}
	if m.spent() { // again, right before the intent: the fetch and the range took time
		return m.notPushed(seam.NotPushedOutOfTime, "the merge's 30 minutes are spent: not pushed"), nil
	}
	intent := &seam.PushIntent{URL: url, Base: m.Base, Expected: expected, Result: result, Commits: carried}
	if err := m.write(seam.StepPushingBefore, seam.StepFacts{Push: intent}); err != nil {
		if errors.Is(err, seam.ErrFence) {
			return seam.Outcome{}, err
		}
		// merged is the last durable step: nothing was pushed (H23).
		return m.notPushed(seam.NotPushedInterrupted, "not pushed: "+err.Error()), nil
	}
	var pushGit place.GitCall
	if m.AuthToken != "" {
		// Server-managed git source with transient HTTPS credentials: run push
		// with the runner's empty hooks directory so local hooks never inherit AuthToken.
		pushGit = m.git()
		pushGit.Network, pushGit.Within, pushGit.AuthToken = true, PushWithin, m.AuthToken
	} else {
		pushGit = m.persons(PushWithin, true)
	}
	out, _, pushErr := pushGit.RunCode(m.ctx, "push", "--porcelain", "--no-follow-tags", "--recurse-submodules=no",
		"--force-with-lease=refs/heads/"+m.Base+":"+expected, url, result+":refs/heads/"+m.Base)
	flag, words := porcelain(out, "refs/heads/"+m.Base)
	switch {
	case flag == '!':
		return m.notPushed(seam.NotPushedRefused, "the push was refused: "+cmp.Or(words, errWords(pushErr))), nil
	case pushErr != nil || strings.IndexByte(" +*=", flag) < 0:
		// Admitted and not proven (H23).
		return seam.Outcome{State: seam.OpDone, Outcome: seam.MergedPushUnknown, Reason: seam.NotPushedUnknown, Words: m.Mask(cmp.Or(words, errWords(pushErr))), Merged: m.result}, nil
	}
	pushed := &seam.PushResult{Already: flag == '='}
	if err := m.fetch(); err != nil {
		pushed.Fetch = m.Mask(place.GitWords(err))
	}
	o := seam.Outcome{State: seam.OpDone, Outcome: seam.MergedPushed, Merged: m.result, Words: pushed.Fetch, PushedCommits: &carried}
	if pushed.Already {
		o.PushedCommits = new(0)
	}
	if err := m.write(seam.StepPushed, seam.StepFacts{Pushed: pushed}); err != nil {
		if errors.Is(err, seam.ErrFence) {
			return seam.Outcome{}, err
		}
		// The porcelain proved the push: what recovery proves from the
		// remote, said now (H19).
		o.Words = strings.TrimPrefix(o.Words+"; "+err.Error(), "; ")
		o.Recovered = &seam.Recovered{RemoteTip: result}
	}
	return o, nil
}

// alreadyThere is a result origin's base holds already (§6.7 row 29):
// pushed, with nothing sent; written as an intent and its proof, so the
// last durable step says so.
func (m *merging) alreadyThere(url, expected, result string) (seam.Outcome, error) {
	intent := &seam.PushIntent{URL: url, Base: m.Base, Expected: expected, Result: result}
	if err := m.write(seam.StepPushingBefore, seam.StepFacts{Push: intent}); err != nil {
		if errors.Is(err, seam.ErrFence) {
			return seam.Outcome{}, err
		}
		return m.notPushed(seam.NotPushedInterrupted, "not pushed: "+err.Error()), nil
	}
	o := seam.Outcome{State: seam.OpDone, Outcome: seam.MergedPushed, Merged: m.result, Words: "origin's " + m.Base + " holds it already", PushedCommits: new(0)}
	if err := m.write(seam.StepPushed, seam.StepFacts{Pushed: &seam.PushResult{Already: true}}); err != nil {
		if errors.Is(err, seam.ErrFence) {
			return seam.Outcome{}, err
		}
		o.Recovered = &seam.Recovered{RemoteTip: expected}
	}
	return o, nil
}

// where is the URL a push goes to, or why it may not (pushWhere), as a
// code and words: one URL, the same for fetch and push; no push refspec
// or mirror; the base following origin's, or nothing.
func (m *merging) where() (url, code, words string) {
	g := m.git()
	fetch, err1 := g.Run(m.ctx, "remote", "get-url", "--all", "origin")
	push, err2 := g.Run(m.ctx, "remote", "get-url", "--push", "--all", "origin")
	fetchURLs, pushURLs := strings.Fields(string(fetch)), strings.Fields(string(push))
	switch {
	case err1 != nil || err2 != nil:
		return "", seam.NotPushedNoRemote, "the repository has no remote origin, or its addresses cannot be read"
	case len(fetchURLs) != 1 || len(pushURLs) != 1 || fetchURLs[0] != pushURLs[0]:
		return "", seam.NotPushedDestination, "origin pushes elsewhere than it fetches from, or to several places"
	}
	// Each setting read by git's exit: 1 is its proven absence; a setting
	// there, even with no value, is there; any other end is no answer.
	read := func(key string) (string, bool, string) {
		out, code, err := g.RunCode(m.ctx, "config", "--get-all", key)
		switch {
		case err == nil:
			return strings.TrimSuffix(string(out), "\n"), true, ""
		case code == 1:
			return "", false, ""
		}
		return "", false, key + " cannot be read: " + place.GitWords(err)
	}
	if _, there, bad := read("remote.origin.push"); bad != "" {
		return "", seam.NotPushedUnreadable, bad
	} else if there {
		return "", seam.NotPushedDestination, "origin has a push setting of its own (remote.origin.push)"
	}
	if _, there, bad := read("remote.origin.mirror"); bad != "" {
		return "", seam.NotPushedUnreadable, bad
	} else if there {
		return "", seam.NotPushedDestination, "origin is a mirror (remote.origin.mirror)"
	}
	remote, hasRemote, bad := read("branch." + m.Base + ".remote")
	if bad != "" {
		return "", seam.NotPushedUnreadable, bad
	}
	merge, hasMerge, bad := read("branch." + m.Base + ".merge")
	if bad != "" {
		return "", seam.NotPushedUnreadable, bad
	}
	if hasRemote && remote != "origin" || hasMerge && merge != "refs/heads/"+m.Base {
		return "", seam.NotPushedDestination, fmt.Sprintf("%s follows %s of %s, not origin's", m.Base, cmp.Or(merge, "a branch"), cmp.Or(remote, "a remote"))
	}
	if place.CredentialURL(pushURLs[0]) {
		// The URL goes into the push's durable intent: a token in it would
		// be written down. A credential helper keeps it instead.
		return "", seam.NotPushedDestination, "origin's address carries a credential (user:token@): Quadit records the address it pushes to, so it does not push there"
	}
	return pushURLs[0], "", ""
}

// ranged is how many commits a push would publish (expected..result),
// and why it may not, "" when it may, as a code and words, with how many
// commits no merge made (base_ahead): read to one past the most, and each
// commit a done merge's (C8d):
// in its base_commit..head and its before..result, or its own merge
// commit, for each merge whose result it would publish, this one included:
// what an earlier one brought is at origin with it. As those may be
// many, the reads are counted anew for them.
func (m *merging) ranged(expected, result string) (carried, ahead int, code, why string) {
	most := cmp.Or(m.MaxRange, MaxRange)
	g := m.git()
	out, err := g.Run(m.ctx, "rev-list", fmt.Sprintf("--max-count=%d", most+1), expected+".."+result)
	if err != nil {
		return 0, 0, seam.NotPushedUnreadable, "what it would publish cannot be read: " + place.GitWords(err)
	}
	commits := strings.Fields(string(out))
	if len(commits) > most {
		return 0, 0, seam.NotPushedRangeTooBig, fmt.Sprintf("too many commits to check (more than %d)", most)
	}
	revs := func(from, to string) (map[string]bool, error) {
		out, err := g.Run(m.ctx, "rev-list", from+".."+to)
		set := map[string]bool{}
		for c := range strings.FieldsSeq(string(out)) {
			set[c] = true
		}
		return set, err
	}
	merges := append(slices.Clone(m.Earlier), EarlierMerge{BaseCommit: m.BaseCommit, Before: m.before, Head: m.Head, Result: result, MergeCommit: true})
	merges = slices.DeleteFunc(merges, func(e EarlierMerge) bool { return e.BaseCommit == "" || !slices.Contains(commits, e.Result) })
	m.reads.Reads = &place.Reads{Most: MaxReads + 2*len(merges)}
	g = m.git()
	ours := map[string]bool{}
	for _, e := range merges {
		made, err := revs(e.BaseCommit, e.Head)
		if err != nil {
			return 0, 0, seam.NotPushedUnreadable, "what it would publish cannot be read: " + place.GitWords(err)
		}
		added, err := revs(e.Before, e.Result)
		if err != nil {
			return 0, 0, seam.NotPushedUnreadable, "what it would publish cannot be read: " + place.GitWords(err)
		}
		for c := range made {
			if added[c] {
				ours[c] = true
			}
		}
		if e.MergeCommit {
			ours[e.Result] = true
		}
	}
	var foreign []string
	for _, c := range commits {
		if !ours[c] {
			foreign = append(foreign, c)
		}
	}
	if len(foreign) > 0 {
		return 0, len(foreign), seam.NotPushedBaseAhead, fmt.Sprintf("%s has %s no merge made (%s), and a push would publish %s", m.Base, Commits(len(foreign)),
			strings.Join(foreign[:min(len(foreign), 3)], ", "), pick(len(foreign) == 1, "it", "them"))
	}
	return len(commits), 0, "", ""
}

// Commits is n commits in words: "1 commit", "2 commits".
func Commits(n int) string {
	if n == 1 {
		return "1 commit"
	}
	return strconv.Itoa(n) + " commits"
}

func pick(first bool, a, b string) string {
	if first {
		return a
	}
	return b
}

// porcelain reads push --porcelain's line for ref: its flag, and its
// summary and reason ("" and 0 when there is none).
func porcelain(out []byte, ref string) (byte, string) {
	for line := range bytes.SplitSeq(out, []byte("\n")) {
		f := strings.SplitN(string(line), "\t", 3)
		if len(f) < 3 || len(f[0]) != 1 {
			continue
		}
		if _, to, ok := strings.Cut(f[1], ":"); ok && to == ref {
			return f[0][0], f[2]
		}
	}
	return 0, ""
}

// errWords is an error's words, "" for none.
func errWords(err error) string {
	if err == nil {
		return ""
	}
	return place.GitWords(err)
}
