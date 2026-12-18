// quadit runner merge KEY: a chat's agent in the main checkout of a folder
// of worktree mode decides WHEN a task's work goes into the base; this
// does HOW, by rule (C8c, C8d). It refuses, with words and nothing
// changed, unless the run, the task, its branch, the checkout and (with
// merge: ask) the person's approval are as they must be; then it merges
// the commit the task's last run ended at, checks what the merge made,
// writes it down, and pushes the base when the folder pushes and every
// commit the push would publish is the tasks' own. The server is told the
// folder's worktrees after it.
//
// It guards against mistakes (an agent that means well, git's
// configuration, the person working in the same checkout at the same
// time), not against the agent, which runs as the person and can run git
// itself (C8d).

package runner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// MergeReads are what quadit runner merge asks the server, with the run's
// own token: the task, and the chat's approval.
type MergeReads interface {
	// Task is the task as the server says it now.
	Task(ctx context.Context, key string) (MergeTaskRead, error)
	// OpenApproval asks the person (a handle) an approval on the chat,
	// with the decision's id given.
	OpenApproval(ctx context.Context, chat, decision, person, question string) error
	// Decision is that approval as the server says it now.
	Decision(ctx context.Context, chat, decision string) (MergeDecision, error)
}

// MergeTaskRead is a task as quadit runner merge reads it: its id, the
// category of its status (done, canceled, started…) and the keys of the
// chats that handed it off (from_chats of GET /tasks/KEY).
type MergeTaskRead struct {
	ID        string
	Category  string
	FromChats []string
}

// MergeDecision is a decision on the chat as quadit runner merge reads it:
// its kind, its question as it stands, and its state (ApprovalApproved,
// ApprovalDeclined, ApprovalOpen or ApprovalGone).
type MergeDecision struct {
	Kind, Question, State string
}

// The states of an approval as quadit runner merge reads them.
const (
	ApprovalApproved = "approved"
	ApprovalDeclined = "declined"
	ApprovalOpen     = "open"
	ApprovalGone     = "gone"
)

// MergeRequest is quadit runner merge KEY [--ask] as the agent ran it.
type MergeRequest struct {
	Dir   string // the runner's folder (QUADIT_RUNNER_DIR)
	Run   string // the run it is inside (QUADIT_RUN)
	Key   string // the task
	Ask   bool   // --ask: ask the person, merge nothing
	Env   []string
	Reads MergeReads
	// Server is the computer's own, to tell the worktrees with; nil: made
	// from the setup.
	Server wire.Server
}

// MergeResult is what the command did: asked, or merged and maybe pushed,
// in Words.
type MergeResult struct {
	Asked, Merged, Pushed bool
	Words                 string
}

// ErrMergeRefused is a merge refused: nothing was changed.
var ErrMergeRefused = errors.New("quadit runner merge refused")

func mergeRefused(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrMergeRefused, fmt.Sprintf(format, args...))
}

// The bounds of the command's own git: the merge and the push run the
// person's hooks, which may run checks (a pre-push, Git LFS's upload).
const (
	mergeWithin = 10 * time.Minute
	pushWithin  = 10 * time.Minute
)

// mergeRecord is a merge the command made, kept per folder and base
// (work/merges.json): the range of a push is judged against them.
type mergeRecord struct {
	Machine    string `json:"machine"`
	Folder     string `json:"folder"` // the folder's identity
	Base       string `json:"base"`
	Task       string `json:"task"`
	BaseCommit string `json:"base_commit"` // what the task's worktree was made from
	Head       string `json:"head"`        // what was merged
	Before     string `json:"before"`      // the base before
	Result     string `json:"result"`      // the base after
	// MergeCommit is whether Result is the command's own merge commit,
	// its parents (Before, Head); else a fast-forward to Head.
	MergeCommit bool   `json:"merge_commit"`
	At          string `json:"at"`
}

// mergeAsk is an approval the command asked (work/merge-asks.json):
// a later merge goes on only on it, for that chat, task, branch, head and
// base, and pushes only when it said so.
type mergeAsk struct {
	Machine  string `json:"machine"`
	Folder   string `json:"folder"`
	Chat     string `json:"chat"` // its key
	ChatID   string `json:"chat_id"`
	Task     string `json:"task"` // its key
	TaskID   string `json:"task_id"`
	Branch   string `json:"branch"`
	Head     string `json:"head"`
	Base     string `json:"base"`
	Push     bool   `json:"push"`
	Decision string `json:"decision"`
	Question string `json:"question"` // the command's words, as asked
}

func mergesFile(dir string) string { return filepath.Join(place.WorktreesDir(dir), "merges.json") }
func mergeAsksFile(dir string) string {
	return filepath.Join(place.WorktreesDir(dir), "merge-asks.json")
}

// mergeCheck is what the checks found: the run, its folder, the task's
// worktree, the base and the folder's settings as read now.
type mergeCheck struct {
	setup  Setup
	chat   runChat
	folder LocalFolder
	wt     place.WorktreeRecord
	taskID string // the server's
	base   string
	g      place.GitCall // the runner's own: no hooks of the person's
	pushes bool          // the folder pushes after a merge, and has origin
	// hooksEnv is what the person's hooks run with: of the command's own
	// environment (a program's), what a setup script gets.
	hooksEnv []string
}

// MergeTask is quadit runner merge KEY [--ask]. Everything it holds a
// merge to is read under the repository's lock, the one the runner takes
// to make and remove worktrees.
func MergeTask(ctx context.Context, q MergeRequest) (MergeResult, error) {
	key := strings.ToUpper(strings.TrimSpace(q.Key))
	if !wire.TaskKeyForm.MatchString(key) {
		return MergeResult{}, mergeRefused("%q is not a task's key (SVA-12)", q.Key)
	}
	if q.Run == "" || q.Dir == "" {
		return MergeResult{}, mergeRefused("it works only inside a chat's run in the main checkout of a folder of worktrees, or a chat's of no project, as Quadit starts it")
	}
	// The command's git sees the history as it is (no replacement objects).
	q.Env = append(slices.Clone(q.Env), "GIT_NO_REPLACE_OBJECTS=1")
	setup, err := ReadSetup(q.Dir)
	if err != nil {
		return MergeResult{}, mergeRefused("this computer's setup cannot be read: %v", err)
	}
	_, folder, err := runFolder(q, setup, key)
	if err != nil {
		return MergeResult{}, err
	}
	lock, err := waitRepoLock(ctx, q.Dir, folder.Repo, 30*time.Second)
	if err != nil {
		return MergeResult{}, mergeRefused("the repository is busy (%v): try again in a moment", err)
	}
	locked := true
	unlock := func() {
		if locked {
			locked = false
			_ = lock.Close()
		}
	}
	defer unlock()
	m, err := checkMerge(ctx, q, key)
	if err != nil {
		return MergeResult{}, err
	}
	if q.Ask {
		return m.ask(ctx, q)
	}
	// Unreadable records are never written over, and nothing is merged
	// that could not be written down.
	if _, err := readList[mergeRecord](mergesFile(q.Dir)); err != nil {
		return MergeResult{}, mergeRefused("%v", err)
	}
	before, err := m.checkout(ctx)
	if err != nil {
		return MergeResult{}, err
	}
	if m.g.OK(ctx, "merge-base", "--is-ancestor", m.wt.Head, before) {
		// Merged before: the push is tried again, but never on an
		// approval already spent.
		words := fmt.Sprintf("%s (%s at %s) is in %s already: nothing to merge", m.wt.Key, m.wt.Branch, short(m.wt.Head), m.base)
		unlock()
		if m.folder.merge() == wire.MergeAsk {
			return MergeResult{Merged: true, Words: words + "; nothing pushed: the approval was spent on its merge (the person pushes)"}, nil
		}
		pushed, pushWords := m.push(ctx, q, before, m.pushes, "")
		m.tell(ctx, q)
		return MergeResult{Merged: true, Pushed: pushed, Words: words + "; " + pushWords}, nil
	}
	push, noPush := m.pushes, ""
	if m.folder.merge() == wire.MergeAsk {
		a, err := m.approved(ctx, q)
		if err != nil {
			return MergeResult{}, err
		}
		if !a.Push {
			push, noPush = false, "not pushed: the approval did not say the base is pushed (the person pushes)"
		}
	}
	result, own, err := m.merge(ctx, before)
	if err != nil {
		return MergeResult{}, err
	}
	words := fmt.Sprintf("merged %s (%s at %s) into %s here, now at %s", m.wt.Key, m.wt.Branch, short(m.wt.Head), m.base, short(result))
	if err := changeList(ctx, q.Dir, "merges", mergesFile(q.Dir), func(have []mergeRecord) []mergeRecord {
		return append(have, mergeRecord{Machine: m.setup.MachineID, Folder: m.folder.Identity, Base: m.base, Task: m.wt.Key,
			BaseCommit: m.wt.BaseCommit, Head: m.wt.Head, Before: before, Result: result, MergeCommit: own, At: time.Now().UTC().Format(time.RFC3339)})
	}); err != nil {
		unlock()
		m.tell(ctx, q)
		return MergeResult{Merged: true, Words: words + "; it could not be written down (" + err.Error() + "), so nothing is pushed: the person pushes"}, nil
	}
	_ = changeList(ctx, q.Dir, "merge-asks", mergeAsksFile(q.Dir), func(have []mergeAsk) []mergeAsk {
		return slices.DeleteFunc(have, func(a mergeAsk) bool { return a.Folder == m.folder.Identity && a.Task == m.wt.Key })
	})
	unlock()
	pushed, pushWords := m.push(ctx, q, result, push, noPush)
	m.tell(ctx, q)
	return MergeResult{Merged: true, Pushed: pushed, Words: words + "; " + pushWords}, nil
}

// runFolder is the live chat's run the command runs in and the folder of
// worktrees the task key is merged in, as the setup says them now: the
// run's own, or for a chat of no project (C18e) the folder of the task's
// project on this computer, whose settings then apply as from that
// project's own chat.
func runFolder(q MergeRequest, setup Setup, key string) (runRecord, LocalFolder, error) {
	rec, err := liveRun(q.Dir, setup.MachineID, q.Run)
	if err != nil {
		return rec, LocalFolder{}, err
	}
	if rec.Chat == nil {
		return rec, LocalFolder{}, mergeRefused("run %s is not a chat's run in the main checkout of a folder of worktrees: only such a run merges", q.Run)
	}
	if rec.Chat.Anywhere {
		f, err := taskFolder(q, setup, key)
		return rec, f, err
	}
	i := slices.IndexFunc(setup.Folders, func(f LocalFolder) bool { return f.Identity == rec.FolderID })
	if i < 0 || setup.Folders[i].mode() != wire.ModeWorktree {
		return rec, LocalFolder{}, mergeRefused("the folder of run %s is no longer one of worktrees on this computer", q.Run)
	}
	return rec, setup.Folders[i], nil
}

// taskFolder is the folder of worktrees the task key is merged in from a
// chat of no project: the folder its worktree on this computer was made
// in, else this computer's folder of the project its key names.
func taskFolder(q MergeRequest, setup Setup, key string) (LocalFolder, error) {
	project, _, _ := strings.Cut(key, "-")
	i := -1
	for _, w := range place.WorktreeRecords(q.Dir) {
		if w.Machine == setup.MachineID && w.Key == key {
			i = slices.IndexFunc(setup.Folders, func(f LocalFolder) bool { return f.Identity == w.Folder })
			break
		}
	}
	if i < 0 {
		i = slices.IndexFunc(setup.Folders, func(f LocalFolder) bool { return f.Project == project })
	}
	if i < 0 {
		return LocalFolder{}, mergeRefused("this computer has no folder for project %s, so %s is not merged here: quadit runner add %s FOLDER adds one", project, key, project)
	}
	if f := setup.Folders[i]; f.mode() != wire.ModeWorktree {
		return LocalFolder{}, mergeRefused("the folder of %s on this computer, %s, is worked in place: only a task worked in a worktree of its own is merged", f.Project, f.Label)
	}
	return setup.Folders[i], nil
}

// checkMerge holds, under the repository's lock, what does not depend on
// the person's checkout: the run, the folder and its settings, the task,
// its worktree and branch, as they are now.
func checkMerge(ctx context.Context, q MergeRequest, key string) (mergeCheck, error) {
	var m mergeCheck
	setup, err := ReadSetup(q.Dir)
	if err != nil {
		return m, mergeRefused("this computer's setup cannot be read: %v", err)
	}
	m.setup = setup
	rec, folder, err := runFolder(q, setup, key)
	if err != nil {
		return m, err
	}
	m.chat, m.folder = *rec.Chat, folder
	if now, err := system.FolderIdentity(m.folder.Path); err != nil || now != m.folder.Identity {
		return m, mergeRefused("the folder %s is no longer the one added: it was moved or replaced", m.folder.Label)
	}
	if err := place.CheckGit(ctx, q.Env); err != nil {
		return m, mergeRefused("%v", err)
	}
	hooks, err := place.NoHooksDir(q.Dir)
	if err != nil {
		return m, mergeRefused("%v", err)
	}
	m.g = place.GitCall{Dir: m.folder.Repo, Env: q.Env, Hooks: hooks}
	m.hooksEnv = place.ScriptEnv(q.Env, nil, "")
	b, err := place.FindBase(ctx, m.g, m.folder.Base)
	if err != nil {
		return m, mergeRefused("the base of %s cannot be read: %s", m.folder.Label, place.GitWords(err))
	}
	m.base = b.Name
	wts := slices.DeleteFunc(place.WorktreeRecords(q.Dir), func(w place.WorktreeRecord) bool {
		return w.Machine != setup.MachineID || w.Key != key || w.Folder != m.folder.Identity
	})
	if len(wts) != 1 {
		return m, mergeRefused("%s has no worktree of this folder on this computer: only a task worked here is merged here", key)
	}
	m.wt = wts[0]
	if live := taskRunLive(q.Dir, setup.MachineID, m.wt); live != "" {
		return m, mergeRefused("%s has a run working now (run %s): it is merged once that run ended", key, live)
	}
	if m.wt.Head == "" {
		return m, mergeRefused("no run of %s has ended since its worktree was made, so the commit to merge is not known", key)
	}
	if now, _ := m.g.Line(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+m.wt.Branch+"^{commit}"); now != m.wt.Head {
		return m, mergeRefused("the branch %s moved since the last run of %s ended (at %s, now %s): only what a run of the task ended at is merged",
			m.wt.Branch, key, short(m.wt.Head), cmp.Or(short(now), "gone"))
	}
	task, err := q.Reads.Task(ctx, key)
	switch {
	case err != nil:
		return m, mergeRefused("the server could not say what %s is: %v", key, err)
	case task.ID == "" || task.ID != m.wt.Task:
		return m, mergeRefused("%s on the server is not the task its worktree here was made for: nothing is merged", key)
	case len(task.FromChats) == 0:
		return m, mergeRefused("the server names no chat that handed off %s: only a task this chat (%s) handed off is merged here", key, m.chat.Key)
	case !slices.Contains(task.FromChats, m.chat.Key):
		return m, mergeRefused("%s is not a task this chat (%s) handed off (%s did): only those are merged here", key, m.chat.Key, strings.Join(task.FromChats, ", "))
	case task.Category != "done":
		return m, mergeRefused("%s is not done (its status is %s): a task is merged once it is done", key, cmp.Or(task.Category, "unknown"))
	}
	m.taskID = task.ID
	m.pushes = m.folder.push() == wire.PushAfterMerge && place.HasOrigin(ctx, m.g)
	return m, nil
}

// liveRun is the record of the run, here, of this computer, under way: its
// program still the process the run started.
func liveRun(dir, machine, run string) (runRecord, error) {
	keys, err := openRuns(dir)
	if err != nil {
		return runRecord{}, mergeRefused("%v", err)
	}
	for _, k := range keys {
		if k.run != run {
			continue
		}
		rec, err := readRecord(dir, k)
		if err != nil || rec.Machine != machine || rec.Run != run {
			continue
		}
		if _, err := system.ReadFile(k.end(dir)); err == nil {
			return rec, mergeRefused("run %s has ended", run)
		}
		if system.CheckProcess(rec.PID, rec.Started) != system.ProcessOurs {
			return rec, mergeRefused("run %s is not under way on this computer", run)
		}
		return rec, nil
	}
	return runRecord{}, mergeRefused("run %s is not a run of this computer under way", run)
}

// taskRunLive is the id of a run of the task's worktree under way on this
// computer: one whose program is still the process it started, or not
// started yet; "" when none is.
func taskRunLive(dir, machine string, wt place.WorktreeRecord) string {
	keys, _ := openRuns(dir)
	for _, k := range keys {
		rec, err := readRecord(dir, k)
		if err != nil || rec.Machine != machine || rec.Key != wt.Key && rec.Worktree != wt.Path {
			continue
		}
		if _, err := system.ReadFile(k.end(dir)); err == nil {
			continue
		}
		if rec.PID == 0 && rec.Started == "" || system.CheckProcess(rec.PID, rec.Started) == system.ProcessOurs {
			return rec.Run
		}
	}
	return ""
}

// question is the approval's fixed words.
func (m mergeCheck) question() string {
	q := fmt.Sprintf("Merge %s (branch %s at %s) into %s", m.wt.Key, m.wt.Branch, short(m.wt.Head), m.base)
	if m.pushes {
		q += " and push to origin"
	}
	return q + "?"
}

// ask asks the person to approve this merge, and writes the ask down.
func (m mergeCheck) ask(ctx context.Context, q MergeRequest) (MergeResult, error) {
	if m.folder.merge() != wire.MergeAsk {
		return MergeResult{}, mergeRefused("this folder merges without asking: quadit runner merge %s merges", m.wt.Key)
	}
	ask := mergeAsk{Machine: m.setup.MachineID, Folder: m.folder.Identity, Chat: m.chat.Key, ChatID: m.chat.ID, Task: m.wt.Key, TaskID: m.taskID,
		Branch: m.wt.Branch, Head: m.wt.Head, Base: m.base, Push: m.pushes, Decision: id.New(), Question: m.question()}
	// Written down first: an approval whose answer was lost is still found.
	if err := changeList(ctx, q.Dir, "merge-asks", mergeAsksFile(q.Dir), func(have []mergeAsk) []mergeAsk {
		have = slices.DeleteFunc(have, func(a mergeAsk) bool { return a.Folder == ask.Folder && a.Task == ask.Task })
		return append(have, ask)
	}); err != nil {
		return MergeResult{}, mergeRefused("the question could not be written down: %v", err)
	}
	if err := q.Reads.OpenApproval(ctx, m.chat.Key, ask.Decision, m.chat.Asker, ask.Question); err != nil {
		return MergeResult{}, mergeRefused("the approval could not be asked: %v", err)
	}
	return MergeResult{Asked: true, Words: fmt.Sprintf("asked @%s on %s: %q. End your turn: the answer starts you again; then quadit runner merge %s",
		m.chat.Asker, m.chat.Key, ask.Question, m.wt.Key)}, nil
}

// approved is the approval the command asked for this merge, read under
// the lock: of this chat, task, branch, head and base, its question still
// the command's words, approved by a person.
func (m mergeCheck) approved(ctx context.Context, q MergeRequest) (mergeAsk, error) {
	asks, err := readList[mergeAsk](mergeAsksFile(q.Dir))
	if err != nil {
		return mergeAsk{}, mergeRefused("%v", err)
	}
	i := slices.IndexFunc(asks, func(a mergeAsk) bool {
		return a.Machine == m.setup.MachineID && a.Folder == m.folder.Identity && a.Task == m.wt.Key
	})
	again := fmt.Sprintf("ask again with quadit runner merge %s --ask", m.wt.Key)
	if i < 0 {
		return mergeAsk{}, mergeRefused("this folder merges once @%s approves it: ask first with quadit runner merge %s --ask, then end your turn", m.chat.Asker, m.wt.Key)
	}
	a := asks[i]
	switch {
	case a.ChatID != m.chat.ID || a.Chat != m.chat.Key:
		return a, mergeRefused("the merge of %s was asked on another chat (%s): %s", m.wt.Key, a.Chat, again)
	case a.TaskID != m.taskID || a.Branch != m.wt.Branch:
		return a, mergeRefused("the merge asked was of another task or branch than %s's now: %s", m.wt.Key, again)
	case a.Head != m.wt.Head:
		return a, mergeRefused("%s moved since its merge was asked (then at %s, now at %s): %s", m.wt.Key, short(a.Head), short(m.wt.Head), again)
	case a.Base != m.base:
		return a, mergeRefused("the merge was asked into %s, and the base is %s now: %s", a.Base, m.base, again)
	}
	d, err := q.Reads.Decision(ctx, a.Chat, a.Decision)
	switch {
	case err != nil:
		return a, mergeRefused("the server could not say whether the merge was approved: %v", err)
	case d.State == ApprovalGone:
		return a, mergeRefused("the approval of the merge of %s is gone: %s", m.wt.Key, again)
	case d.Kind != "approval" || d.Question != a.Question:
		return a, mergeRefused("the approval asked for %s no longer has the command's words: %s", m.wt.Key, again)
	case d.State == ApprovalOpen:
		return a, mergeRefused("the merge of %s is not answered yet: end your turn, the answer starts you again", m.wt.Key)
	case d.State != ApprovalApproved:
		return a, mergeRefused("the merge of %s was not approved (%s): it is not merged; ask again only if @%s wants it", m.wt.Key, d.State, m.chat.Asker)
	}
	return a, nil
}

// checkout holds the person's checkout to being on the base, with no
// change to a tracked file and nothing under way; it gives its commit.
func (m mergeCheck) checkout(ctx context.Context) (string, error) {
	branch, err := m.g.Line(ctx, "branch", "--show-current")
	if err != nil {
		return "", mergeRefused("the checkout cannot be read: %s", place.GitWords(err))
	}
	if branch != m.base {
		return "", mergeRefused("the checkout %s is on %s, not on %s: nothing is merged into another branch", m.folder.Label, cmp.Or(branch, "no branch"), m.base)
	}
	busy, err := place.GitBusy(ctx, m.g)
	switch {
	case err != nil:
		return "", mergeRefused("what git is doing in %s cannot be read: %s", m.folder.Label, place.GitWords(err))
	case busy != "":
		return "", mergeRefused("%s: finish or abort it first", busy)
	}
	if dirty, err := m.tracked(ctx); err != nil || dirty {
		return "", mergeRefused("%s has changes to tracked files: nothing is merged into a checkout with work in it", m.folder.Label)
	}
	before, err := m.g.Line(ctx, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", mergeRefused("the checkout cannot be read: %s", place.GitWords(err))
	}
	return before, nil
}

// tracked is whether the checkout has a change to a tracked file.
func (m mergeCheck) tracked(ctx context.Context) (bool, error) {
	status, err := m.g.Line(ctx, "status", "--porcelain", "--untracked-files=no")
	return status != "", err
}

// personsGit is the command's git as the person's own: their hooks run
// (a pre-push check, Git LFS's upload), in the environment of setup
// scripts and hooks (place.ScriptEnv: no provider's key or sign-in),
// within a generous time.
func (m mergeCheck) personsGit(within time.Duration) place.GitCall {
	g := m.g
	g.Hooks, g.Within, g.Person, g.Env = "", within, true, m.hooksEnv
	return g
}

// merge merges the head the task's run ended at, as a commit of its own
// or a fast-forward, and checks what that made: the task's head (a
// fast-forward) or a commit whose parents are exactly (before, head), the
// checkout on the base with nothing under way. own is whether the result
// is the command's merge commit. A merge that failed is aborted only when
// it is the command's own (MERGE_HEAD the task's head), and checked.
func (m mergeCheck) merge(ctx context.Context, before string) (result string, own bool, err error) {
	_, mergeErr := m.personsGit(mergeWithin).Run(ctx, "merge", "--commit", "--no-squash", "--no-autostash", "--no-edit", "--no-overwrite-ignore",
		"-m", fmt.Sprintf("Merge %s (%s)", m.wt.Key, m.wt.Branch), m.wt.Head)
	if mergeErr != nil {
		return "", false, m.afterFailed(context.WithoutCancel(ctx), before, mergeErr)
	}
	result, err = m.g.Line(ctx, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", false, fmt.Errorf("%s was merged, but what it made cannot be read (%s): nothing is written down or pushed; look at it with git log", m.wt.Key, place.GitWords(err))
	}
	branch, _ := m.g.Line(ctx, "branch", "--show-current")
	busy, busyErr := place.GitBusy(ctx, m.g)
	parents, _ := m.g.Line(ctx, "rev-parse", result+"^@")
	switch {
	case branch != m.base || busy != "" || busyErr != nil:
		return "", false, fmt.Errorf("the merge of %s did not end as asked (the checkout is on %s; %s): nothing is written down or pushed; tell the person, who looks at it with git status",
			m.wt.Key, cmp.Or(branch, "no branch"), cmp.Or(busy, "nothing under way"))
	case result == m.wt.Head:
		return result, false, nil
	case parents == before+"\n"+m.wt.Head:
		return result, true, nil
	}
	return "", false, fmt.Errorf("the merge of %s did not end as asked: %s is at %s, neither %s's commit nor a merge of it into %s's: nothing is written down or pushed, and nothing undone; tell the person, who looks at it with git log",
		m.wt.Key, m.base, short(result), m.wt.Key, short(before))
}

// afterFailed says a merge that failed, and puts the checkout back when
// the merge under way is the command's own: refused when the checkout is
// as it was, an error that says what the person runs when it is not.
func (m mergeCheck) afterFailed(ctx context.Context, before string, mergeErr error) error {
	asWas := func() bool {
		head, _ := m.g.Line(ctx, "rev-parse", "--verify", "HEAD^{commit}")
		branch, _ := m.g.Line(ctx, "branch", "--show-current")
		busy, busyErr := place.GitBusy(ctx, m.g)
		dirty, err := m.tracked(ctx)
		return head == before && branch == m.base && busy == "" && busyErr == nil && !dirty && err == nil
	}
	underWay, _ := m.g.Line(ctx, "rev-parse", "--verify", "-q", "MERGE_HEAD")
	switch {
	case underWay == "" && asWas():
		return mergeRefused("%s did not merge into %s (%s): the checkout is as it was; tell the person", m.wt.Key, m.base, place.GitWords(mergeErr))
	case underWay == "":
		return fmt.Errorf("%s did not merge into %s (%s), and the checkout is not as it was: tell the person, who looks at it with git status", m.wt.Key, m.base, place.GitWords(mergeErr))
	case underWay != m.wt.Head:
		return fmt.Errorf("%s did not merge into %s (%s); a merge of another commit is under way there and is left as it is: tell the person", m.wt.Key, m.base, place.GitWords(mergeErr))
	}
	_, abortErr := m.g.Run(ctx, "merge", "--abort")
	if abortErr == nil && asWas() {
		return mergeRefused("%s did not merge into %s (%s): the merge was aborted and the checkout is as it was; tell the person", m.wt.Key, m.base, place.GitWords(mergeErr))
	}
	return fmt.Errorf("%s did not merge into %s (%s), and the checkout is left in the middle of that merge: tell the person, who runs git merge --abort there (or resolves it and commits)",
		m.wt.Key, m.base, place.GitWords(mergeErr))
}

// push pushes the result to origin's base when push says so and
// everything it would publish is the tasks' own; else it says why not
// (noPush, when the caller knows).
func (m mergeCheck) push(ctx context.Context, q MergeRequest, result string, push bool, noPush string) (bool, string) {
	switch {
	case noPush != "":
		return false, noPush
	case m.folder.push() == wire.PushNever:
		return false, "not pushed: this folder never pushes (the person does)"
	case !push || !place.HasOrigin(ctx, m.g):
		return false, "not pushed: the repository has no remote origin"
	}
	if why := m.pushWhere(ctx); why != "" {
		return false, "not pushed: " + why + " (the person pushes)"
	}
	if err := place.FetchBase(ctx, m.g, m.base); err != nil {
		return false, fmt.Sprintf("not pushed: origin's %s could not be fetched (%s)", m.base, place.GitWords(err))
	}
	remote := "refs/remotes/origin/" + m.base
	if !m.g.OK(ctx, "rev-parse", "--verify", "-q", remote+"^{commit}") {
		return false, fmt.Sprintf("not pushed: origin has no branch %s", m.base)
	}
	if m.g.OK(ctx, "merge-base", "--is-ancestor", result, remote) {
		return false, fmt.Sprintf("origin's %s holds it already", m.base)
	}
	going, err := m.g.Run(ctx, "rev-list", "--reverse", remote+".."+result)
	if err != nil {
		return false, "not pushed: what it would publish cannot be read (" + place.GitWords(err) + ")"
	}
	commits := strings.Fields(string(going))
	if foreign, err := m.notTheTasks(ctx, q, commits, result); err != nil {
		return false, "not pushed: what it would publish cannot be read (" + place.GitWords(err) + ")"
	} else if len(foreign) > 0 {
		return false, fmt.Sprintf("not pushed: %s has commits that are not the tasks' (%s), and a push would publish them: the person pushes", m.base, strings.Join(foreign, "; "))
	}
	g := m.personsGit(pushWithin)
	g.Network = true
	if _, err := g.Run(ctx, "push", "--no-follow-tags", "--recurse-submodules=no", "origin", result+":refs/heads/"+m.base); err != nil {
		return false, fmt.Sprintf("the push was refused (%s): the merge stays here, nothing else was done", place.GitWords(err))
	}
	// Merges origin holds now are no longer needed to judge a push.
	_ = changeList(ctx, q.Dir, "merges", mergesFile(q.Dir), func(have []mergeRecord) []mergeRecord {
		return slices.DeleteFunc(have, func(r mergeRecord) bool {
			return r.Folder == m.folder.Identity && r.Base == m.base && m.g.OK(ctx, "merge-base", "--is-ancestor", r.Result, result)
		})
	})
	return true, fmt.Sprintf("pushed %s to origin's %s: %s", short(result), m.base, m.named(ctx, commits, 8))
}

// named are commits as a person reads them: how many, and each by its
// short id and subject, most of them.
func (m mergeCheck) named(ctx context.Context, commits []string, most int) string {
	words := fmt.Sprintf("%d commits", len(commits))
	if len(commits) == 1 {
		words = "1 commit"
	}
	var each []string
	for i, c := range commits {
		if i == most {
			each = append(each, fmt.Sprintf("and %d more", len(commits)-most))
			break
		}
		subject, _ := m.g.Line(ctx, "log", "-1", "--format=%s", c)
		each = append(each, short(c)+" "+wire.OneLine(subject, 60))
	}
	return words + " (" + strings.Join(each, "; ") + ")"
}

// pushWhere is why a push to origin may go elsewhere than origin's base,
// "" when it cannot: one push URL, the fetch's; no push refspec of its
// own; the base following origin's, or nothing.
func (m mergeCheck) pushWhere(ctx context.Context) string {
	fetch, err1 := m.g.Run(ctx, "remote", "get-url", "--all", "origin")
	push, err2 := m.g.Run(ctx, "remote", "get-url", "--push", "--all", "origin")
	fetchURLs, pushURLs := strings.Fields(string(fetch)), strings.Fields(string(push))
	switch {
	case err1 != nil || err2 != nil:
		return "origin's addresses cannot be read"
	case len(fetchURLs) != 1 || len(pushURLs) != 1 || fetchURLs[0] != pushURLs[0]:
		return "origin pushes elsewhere than it fetches from, or to several places"
	}
	if refspecs, _ := m.g.Line(ctx, "config", "--get-all", "remote.origin.push"); refspecs != "" {
		return "origin has a push setting of its own (remote.origin.push)"
	}
	remote, _ := m.g.Line(ctx, "config", "--get", "branch."+m.base+".remote")
	merge, _ := m.g.Line(ctx, "config", "--get", "branch."+m.base+".merge")
	if remote != "" && remote != "origin" || merge != "" && merge != "refs/heads/"+m.base {
		return fmt.Sprintf("%s follows %s of %s, not origin's %s", m.base, cmp.Or(merge, "a branch"), cmp.Or(remote, "a remote"), m.base)
	}
	return ""
}

// notTheTasks are those of the commits a push of result would publish
// that no merge written down made, a few named. A commit is a merged
// task's when, for a merge whose result is in result's history, it is in
// the task's base_commit..head AND in the merge's before..result (it was
// not on the base before it), or is that merge's own merge commit (C8d).
func (m mergeCheck) notTheTasks(ctx context.Context, q MergeRequest, commits []string, result string) ([]string, error) {
	records, err := readList[mergeRecord](mergesFile(q.Dir))
	if err != nil {
		return nil, err
	}
	revs := func(from, to string) (map[string]bool, error) {
		out, err := m.g.Run(ctx, "rev-list", from+".."+to)
		set := map[string]bool{}
		for c := range strings.FieldsSeq(string(out)) {
			set[c] = true
		}
		return set, err
	}
	ours := map[string]bool{}
	for _, r := range records {
		if r.Machine != m.setup.MachineID || r.Folder != m.folder.Identity || r.Base != m.base || r.BaseCommit == "" ||
			!m.g.OK(ctx, "merge-base", "--is-ancestor", r.Result, result) {
			continue
		}
		made, err := revs(r.BaseCommit, r.Head)
		if err != nil {
			return nil, err
		}
		added, err := revs(r.Before, r.Result)
		if err != nil {
			return nil, err
		}
		for c := range made {
			if added[c] {
				ours[c] = true
			}
		}
		if r.MergeCommit {
			ours[r.Result] = true
		}
	}
	var foreign []string
	for _, c := range commits {
		if !ours[c] {
			foreign = append(foreign, c)
		}
	}
	if len(foreign) == 0 {
		return nil, nil
	}
	return []string{m.named(ctx, foreign, 5)}, nil
}

// tell tells the server the folder's worktrees now, so the tasks that
// wait on this one go on during the chat's run.
func (m mergeCheck) tell(ctx context.Context, q MergeRequest) {
	srv := q.Server
	if srv == nil {
		srv = wire.NewHTTPServer(m.setup.Server, m.setup.Token, &http.Client{Timeout: time.Minute})
	}
	s := &serving{cfg: Config{Dir: q.Dir, Server: srv}, times: defaultTimings(), srv: srv, env: q.Env, setup: m.setup, machine: m.setup.MachineID}
	s.tellFolder(ctx, m.folder.Identity)
}

// short is a commit's first seven characters.
func short(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}
