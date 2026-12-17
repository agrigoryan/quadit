// quadit runner merge KEY: a chat's agent in the main checkout of a folder
// of worktree mode decides WHEN a task's work goes into the base; this
// does HOW, by rule (C8c). It refuses, with words and nothing changed,
// unless the run, the task, its branch, the checkout and (with merge:
// ask) the person's approval are as they must be; then it merges the
// commit the task's last run ended at, writes the merge down, and pushes
// the base when the folder pushes and every commit the push would publish
// is the tasks' own. The server is told the folder's worktrees after it.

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
)

// MergeReads are what quadit runner merge asks the server, with the run's
// own token: the task's state, and the chat's approval.
type MergeReads interface {
	// Task is the task as the server says it now.
	Task(ctx context.Context, key string) (MergeTaskRead, error)
	// OpenApproval asks the person (a handle) an approval on the chat,
	// with the decision's id given.
	OpenApproval(ctx context.Context, chat, decision, person, question string) error
	// Approval is the state of that approval: ApprovalApproved,
	// ApprovalDeclined, ApprovalOpen, or ApprovalGone.
	Approval(ctx context.Context, chat, decision string) (string, error)
}

// MergeTaskRead is a task as quadit runner merge reads it: the category
// of its status (done, canceled, started…) and the keys of the chats that
// handed it off (from_chats of GET /tasks/KEY).
type MergeTaskRead struct {
	Category  string
	FromChats []string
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
	Server Server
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

// mergeRecord is a merge the command made, kept per folder and base
// (worktrees/merges.json): the range of a push is judged against them.
type mergeRecord struct {
	Machine    string `json:"machine"`
	Folder     string `json:"folder"` // the folder's identity
	Base       string `json:"base"`
	Task       string `json:"task"`
	BaseCommit string `json:"base_commit"` // what the task's worktree was made from
	Head       string `json:"head"`        // what was merged
	Before     string `json:"before"`      // the base before
	Result     string `json:"result"`      // the base after
	At         string `json:"at"`
}

// mergeAsk is an approval the command asked (worktrees/merge-asks.json):
// a later merge goes on only on it, for that head, and pushes only when it
// said so.
type mergeAsk struct {
	Machine  string `json:"machine"`
	Folder   string `json:"folder"`
	Task     string `json:"task"`
	Chat     string `json:"chat"`
	Decision string `json:"decision"`
	Head     string `json:"head"`
	Push     bool   `json:"push"`
}

func mergesFile(dir string) string    { return filepath.Join(worktreesDir(dir), "merges.json") }
func mergeAsksFile(dir string) string { return filepath.Join(worktreesDir(dir), "merge-asks.json") }

// mergeCheck is what the checks found: the run, its folder, the task's
// worktree, the base and the folder's settings as read now.
type mergeCheck struct {
	setup  Setup
	chat   runChat
	folder LocalFolder
	wt     worktreeRecord
	base   string
	g      gitCall
	pushes bool // the folder pushes after a merge, and has origin
}

// MergeTask is quadit runner merge KEY [--ask].
func MergeTask(ctx context.Context, q MergeRequest) (MergeResult, error) {
	m, err := checkMerge(ctx, q)
	if err != nil {
		return MergeResult{}, err
	}
	if q.Ask {
		return m.ask(ctx, q)
	}
	if m.folder.merge() == MergeAsk {
		if err := m.approved(ctx, q); err != nil {
			return MergeResult{}, err
		}
	}
	repo, err := waitRepoLock(ctx, q.Dir, m.folder.Repo, 30*time.Second)
	if err != nil {
		return MergeResult{}, mergeRefused("the repository is busy (%v): try again in a moment", err)
	}
	defer repo.Close()
	before, err := m.checkout(ctx)
	if err != nil {
		return MergeResult{}, err
	}
	result, merged, err := m.merge(ctx, before)
	if err != nil {
		return MergeResult{}, err
	}
	words := fmt.Sprintf("merged %s (%s at %s) into %s here, now at %s", m.wt.Key, m.wt.Branch, short(m.wt.Head), m.base, short(result))
	if !merged {
		words = fmt.Sprintf("%s (%s at %s) is in %s already: nothing to merge", m.wt.Key, m.wt.Branch, short(m.wt.Head), m.base)
	}
	if err := changeList(ctx, q.Dir, "merges", mergesFile(q.Dir), func(have []mergeRecord) []mergeRecord {
		if !merged {
			return have
		}
		return append(have, mergeRecord{Machine: m.setup.MachineID, Folder: m.folder.Identity, Base: m.base, Task: m.wt.Key,
			BaseCommit: m.wt.BaseCommit, Head: m.wt.Head, Before: before, Result: result, At: time.Now().UTC().Format(time.RFC3339)})
	}); err != nil {
		m.tell(ctx, q)
		return MergeResult{Merged: true, Words: words + "; it could not be written down (" + err.Error() + "), so nothing is pushed: push it yourself"}, nil
	}
	_ = changeList(ctx, q.Dir, "merge-asks", mergeAsksFile(q.Dir), func(have []mergeAsk) []mergeAsk {
		return slices.DeleteFunc(have, func(a mergeAsk) bool { return a.Folder == m.folder.Identity && a.Task == m.wt.Key })
	})
	pushed, pushWords := m.push(ctx, q, result)
	m.tell(ctx, q)
	return MergeResult{Merged: true, Pushed: pushed, Words: words + "; " + pushWords}, nil
}

// checkMerge holds what does not depend on the person's checkout: the run,
// the folder and its settings, the task, its worktree and branch.
func checkMerge(ctx context.Context, q MergeRequest) (mergeCheck, error) {
	var m mergeCheck
	key := strings.ToUpper(strings.TrimSpace(q.Key))
	if !taskKeyForm.MatchString(key) {
		return m, mergeRefused("%q is not a task's key (SVA-12)", q.Key)
	}
	if q.Run == "" || q.Dir == "" {
		return m, mergeRefused("it works only inside a chat's run in the main checkout of a folder of worktrees, as Quadit starts it")
	}
	setup, err := ReadSetup(q.Dir)
	if err != nil {
		return m, mergeRefused("this computer's setup cannot be read: %v", err)
	}
	m.setup = setup
	rec, err := liveRun(q.Dir, setup.MachineID, q.Run)
	if err != nil {
		return m, err
	}
	if rec.Chat == nil {
		return m, mergeRefused("run %s is not a chat's run in the main checkout of a folder of worktrees: only such a run merges", q.Run)
	}
	m.chat = *rec.Chat
	i := slices.IndexFunc(setup.Folders, func(f LocalFolder) bool { return f.Identity == rec.FolderID })
	if i < 0 || setup.Folders[i].mode() != ModeWorktree {
		return m, mergeRefused("the folder of run %s is no longer one of worktrees on this computer", q.Run)
	}
	m.folder = setup.Folders[i]
	if now, err := FolderIdentity(m.folder.Path); err != nil || now != m.folder.Identity {
		return m, mergeRefused("the folder %s is no longer the one added: it was moved or replaced", m.folder.Label)
	}
	if err := checkGit(ctx, q.Env); err != nil {
		return m, mergeRefused("%v", err)
	}
	hooks, err := noHooksDir(q.Dir)
	if err != nil {
		return m, mergeRefused("%v", err)
	}
	m.g = gitCall{dir: m.folder.Repo, env: q.Env, hooks: hooks}
	b, err := findBase(ctx, m.g, m.folder.Base)
	if err != nil {
		return m, mergeRefused("the base of %s cannot be read: %s", m.folder.Label, gitWords(err))
	}
	m.base = b.name
	wts := slices.DeleteFunc(worktreeRecords(q.Dir), func(w worktreeRecord) bool {
		return w.Machine != setup.MachineID || w.Key != key || w.Folder != m.folder.Identity
	})
	if len(wts) != 1 {
		return m, mergeRefused("%s has no worktree of this folder on this computer: only a task worked here is merged here", key)
	}
	m.wt = wts[0]
	if m.wt.Head == "" {
		return m, mergeRefused("no run of %s has ended since its worktree was made, so the commit to merge is not known", key)
	}
	if now, _ := m.g.line(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+m.wt.Branch+"^{commit}"); now != m.wt.Head {
		return m, mergeRefused("the branch %s moved since the last run of %s ended (at %s, now %s): only what a run of the task ended at is merged",
			m.wt.Branch, key, short(m.wt.Head), cmp.Or(short(now), "gone"))
	}
	task, err := q.Reads.Task(ctx, key)
	switch {
	case err != nil:
		return m, mergeRefused("the server could not say what %s is: %v", key, err)
	case len(task.FromChats) == 0:
		return m, mergeRefused("the server names no chat that handed off %s: only a task this chat (%s) handed off is merged here", key, m.chat.Key)
	case !slices.Contains(task.FromChats, m.chat.Key):
		return m, mergeRefused("%s is not a task this chat (%s) handed off (%s did): only those are merged here", key, m.chat.Key, strings.Join(task.FromChats, ", "))
	case task.Category != "done":
		return m, mergeRefused("%s is not done (its status is %s): a task is merged once it is done", key, cmp.Or(task.Category, "unknown"))
	}
	m.pushes = m.folder.push() == PushAfterMerge && hasOrigin(ctx, m.g)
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
		if _, err := readFile(k.end(dir)); err == nil {
			return rec, mergeRefused("run %s has ended", run)
		}
		if checkProcess(rec.PID, rec.Started) != processOurs {
			return rec, mergeRefused("run %s is not under way on this computer", run)
		}
		return rec, nil
	}
	return runRecord{}, mergeRefused("run %s is not a run of this computer under way", run)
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
	if m.folder.merge() != MergeAsk {
		return MergeResult{}, mergeRefused("this folder merges without asking: quadit runner merge %s merges", m.wt.Key)
	}
	decision := id.New()
	ask := mergeAsk{Machine: m.setup.MachineID, Folder: m.folder.Identity, Task: m.wt.Key, Chat: m.chat.Key, Decision: decision, Head: m.wt.Head, Push: m.pushes}
	// Written down first: an approval whose answer was lost is still found.
	if err := changeList(ctx, q.Dir, "merge-asks", mergeAsksFile(q.Dir), func(have []mergeAsk) []mergeAsk {
		have = slices.DeleteFunc(have, func(a mergeAsk) bool { return a.Folder == ask.Folder && a.Task == ask.Task })
		return append(have, ask)
	}); err != nil {
		return MergeResult{}, mergeRefused("the question could not be written down: %v", err)
	}
	if err := q.Reads.OpenApproval(ctx, m.chat.Key, decision, m.chat.Asker, m.question()); err != nil {
		return MergeResult{}, mergeRefused("the approval could not be asked: %v", err)
	}
	return MergeResult{Asked: true, Words: fmt.Sprintf("asked @%s on %s: %q. End your turn: the answer starts you again; then quadit runner merge %s",
		m.chat.Asker, m.chat.Key, m.question(), m.wt.Key)}, nil
}

// approved holds a merge of a folder of merge: ask to the approval the
// command asked for this task: approved by a person, for this head, and
// for the push when the folder pushes now.
func (m mergeCheck) approved(ctx context.Context, q MergeRequest) error {
	asks := readList[mergeAsk](mergeAsksFile(q.Dir))
	i := slices.IndexFunc(asks, func(a mergeAsk) bool {
		return a.Machine == m.setup.MachineID && a.Folder == m.folder.Identity && a.Task == m.wt.Key
	})
	if i < 0 {
		return mergeRefused("this folder merges once %s approves it: ask first with quadit runner merge %s --ask, then end your turn", "@"+m.chat.Asker, m.wt.Key)
	}
	a := asks[i]
	switch {
	case a.Head != m.wt.Head:
		return mergeRefused("%s moved since its merge was asked (then at %s, now at %s): ask again with quadit runner merge %s --ask", m.wt.Key, short(a.Head), short(m.wt.Head), m.wt.Key)
	case m.pushes && !a.Push:
		return mergeRefused("the approval asked did not say the base is pushed, and this folder pushes now: ask again with quadit runner merge %s --ask", m.wt.Key)
	}
	state, err := q.Reads.Approval(ctx, a.Chat, a.Decision)
	switch {
	case err != nil:
		return mergeRefused("the server could not say whether the merge was approved: %v", err)
	case state == ApprovalOpen:
		return mergeRefused("the merge of %s is not answered yet: end your turn, the answer starts you again", m.wt.Key)
	case state != ApprovalApproved:
		return mergeRefused("the merge of %s was not approved (%s): it is not merged; ask again only if %s wants it", m.wt.Key, state, "@"+m.chat.Asker)
	}
	return nil
}

// checkout holds the person's checkout to being on the base, with no
// change to a tracked file and nothing under way; it gives its commit.
func (m mergeCheck) checkout(ctx context.Context) (string, error) {
	branch, err := m.g.line(ctx, "branch", "--show-current")
	if err != nil {
		return "", mergeRefused("the checkout cannot be read: %s", gitWords(err))
	}
	if branch != m.base {
		return "", mergeRefused("the checkout %s is on %s, not on %s: nothing is merged into another branch", m.folder.Label, cmp.Or(branch, "no branch"), m.base)
	}
	if m.g.ok(ctx, "rev-parse", "--verify", "-q", "MERGE_HEAD") {
		return "", mergeRefused("a merge is under way in %s: finish or abort it first", m.folder.Label)
	}
	status, err := m.g.line(ctx, "status", "--porcelain", "--untracked-files=no")
	switch {
	case err != nil:
		return "", mergeRefused("the checkout cannot be read: %s", gitWords(err))
	case status != "":
		return "", mergeRefused("%s has changes to tracked files: nothing is merged into a checkout with work in it", m.folder.Label)
	}
	before, err := m.g.line(ctx, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", mergeRefused("the checkout cannot be read: %s", gitWords(err))
	}
	return before, nil
}

// merge merges the head the task's run ended at; a conflict, or any
// failure, is aborted and the checkout left as it was. merged is false
// when it was in the base already.
func (m mergeCheck) merge(ctx context.Context, before string) (result string, merged bool, err error) {
	if m.g.ok(ctx, "merge-base", "--is-ancestor", m.wt.Head, before) {
		return before, false, nil
	}
	_, mergeErr := m.g.run(ctx, "merge", "--no-edit", "--no-overwrite-ignore", "-m", fmt.Sprintf("Merge %s (%s)", m.wt.Key, m.wt.Branch), m.wt.Head)
	if mergeErr != nil {
		_, _ = m.g.run(context.WithoutCancel(ctx), "merge", "--abort")
		now, _ := m.g.line(context.WithoutCancel(ctx), "rev-parse", "HEAD")
		words := "the checkout is as it was"
		if now != before {
			words = "the checkout could not be put back: look at it with git status"
		}
		return "", false, mergeRefused("%s did not merge into %s (%s): the merge was aborted and %s; tell the person", m.wt.Key, m.base, gitWords(mergeErr), words)
	}
	result, err = m.g.line(ctx, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", true, fmt.Errorf("merged, but the result cannot be read: %s", gitWords(err))
	}
	return result, true, nil
}

// push pushes the result to origin's base when the folder pushes and
// everything it would publish is the tasks' own; else it says why not.
func (m mergeCheck) push(ctx context.Context, q MergeRequest, result string) (bool, string) {
	switch {
	case m.folder.push() == PushNever:
		return false, "not pushed: this folder never pushes (the person does)"
	case !hasOrigin(ctx, m.g):
		return false, "not pushed: the repository has no remote origin"
	}
	if why := m.pushWhere(ctx); why != "" {
		return false, "not pushed: " + why + " (the person pushes)"
	}
	if err := fetchBase(ctx, m.g, m.base); err != nil {
		return false, fmt.Sprintf("not pushed: origin's %s could not be fetched (%s)", m.base, gitWords(err))
	}
	remote := "refs/remotes/origin/" + m.base
	if !m.g.ok(ctx, "rev-parse", "--verify", "-q", remote+"^{commit}") {
		return false, fmt.Sprintf("not pushed: origin has no branch %s", m.base)
	}
	if m.g.ok(ctx, "merge-base", "--is-ancestor", result, remote) {
		return false, fmt.Sprintf("origin's %s holds it already", m.base)
	}
	if foreign, err := m.notTheTasks(ctx, q, remote, result); err != nil {
		return false, "not pushed: what it would publish cannot be read (" + gitWords(err) + ")"
	} else if len(foreign) > 0 {
		return false, fmt.Sprintf("not pushed: %s has commits that are not the tasks' (%s), and a push would publish them: the person pushes", m.base, strings.Join(foreign, "; "))
	}
	g := m.g
	g.network, g.within = true, fetchWithin
	if _, err := g.run(ctx, "push", "--no-follow-tags", "--recurse-submodules=no", "origin", result+":refs/heads/"+m.base); err != nil {
		return false, fmt.Sprintf("the push was refused (%s): the merge stays here, nothing else was done", gitWords(err))
	}
	// Merges origin holds now are no longer needed to judge a push.
	_ = changeList(ctx, q.Dir, "merges", mergesFile(q.Dir), func(have []mergeRecord) []mergeRecord {
		return slices.DeleteFunc(have, func(r mergeRecord) bool {
			return r.Folder == m.folder.Identity && r.Base == m.base && m.g.ok(ctx, "merge-base", "--is-ancestor", r.Result, result)
		})
	})
	return true, fmt.Sprintf("pushed %s to origin's %s", short(result), m.base)
}

// pushWhere is why a push to origin may go elsewhere than origin's base,
// "" when it cannot: one push URL, the fetch's; no push refspec of its
// own; the base following origin's, or nothing.
func (m mergeCheck) pushWhere(ctx context.Context) string {
	fetch, err1 := m.g.run(ctx, "remote", "get-url", "--all", "origin")
	push, err2 := m.g.run(ctx, "remote", "get-url", "--push", "--all", "origin")
	fetchURLs, pushURLs := strings.Fields(string(fetch)), strings.Fields(string(push))
	switch {
	case err1 != nil || err2 != nil:
		return "origin's addresses cannot be read"
	case len(fetchURLs) != 1 || len(pushURLs) != 1 || fetchURLs[0] != pushURLs[0]:
		return "origin pushes elsewhere than it fetches from, or to several places"
	}
	if refspecs, _ := m.g.line(ctx, "config", "--get-all", "remote.origin.push"); refspecs != "" {
		return "origin has a push setting of its own (remote.origin.push)"
	}
	remote, _ := m.g.line(ctx, "config", "--get", "branch."+m.base+".remote")
	merge, _ := m.g.line(ctx, "config", "--get", "branch."+m.base+".merge")
	if remote != "" && remote != "origin" || merge != "" && merge != "refs/heads/"+m.base {
		return fmt.Sprintf("%s follows %s of %s, not origin's %s", m.base, cmp.Or(merge, "a branch"), cmp.Or(remote, "a remote"), m.base)
	}
	return ""
}

// notTheTasks are the commits a push of result would publish that are
// neither what a merged task made (its base_commit..head) nor one of this
// command's own merges, a few named.
func (m mergeCheck) notTheTasks(ctx context.Context, q MergeRequest, remote, result string) ([]string, error) {
	out, err := m.g.run(ctx, "rev-list", remote+".."+result)
	if err != nil {
		return nil, err
	}
	ours := map[string]bool{}
	for _, r := range readList[mergeRecord](mergesFile(q.Dir)) {
		if r.Machine != m.setup.MachineID || r.Folder != m.folder.Identity || r.Base != m.base {
			continue
		}
		ours[r.Result] = true
		made, err := m.g.run(ctx, "rev-list", r.BaseCommit+".."+r.Head)
		if err != nil {
			return nil, err
		}
		for c := range strings.FieldsSeq(string(made)) {
			ours[c] = true
		}
	}
	var foreign []string
	for c := range strings.FieldsSeq(string(out)) {
		if ours[c] {
			continue
		}
		if len(foreign) == 5 {
			foreign = append(foreign, "and more")
			break
		}
		subject, _ := m.g.line(ctx, "log", "-1", "--format=%s", c)
		foreign = append(foreign, short(c)+" "+oneLine(subject, 60))
	}
	return foreign, nil
}

// tell tells the server the folder's worktrees now, so the tasks that
// wait on this one go on during the chat's run.
func (m mergeCheck) tell(ctx context.Context, q MergeRequest) {
	srv := q.Server
	if srv == nil {
		srv = NewHTTPServer(m.setup.Server, m.setup.Token, &http.Client{Timeout: time.Minute})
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
