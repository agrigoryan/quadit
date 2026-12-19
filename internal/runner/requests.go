// The requests of this binding (§4.2): each open one is taken (Take),
// acted on, and answered (Answer) by compare-and-set. A request is
// served by one goroutine at a time (chore); one listed again while it
// runs waits for the next round.

package runner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/locks"
	"github.com/agrigoryan/quadit/internal/runner/masker"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// oidForm is an object id as git prints it (SHA-1 or SHA-256).
var oidForm = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// reply is a request's answer, and what is done once it commits.
type reply struct {
	seam.Answer
	after func() // once the answer committed
}

func done(body any) reply {
	raw, _ := json.Marshal(body)
	return reply{Answer: seam.Answer{State: seam.AnswerDone, Body: raw}}
}

func refused(reason string, body any) reply {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	return reply{Answer: seam.Answer{State: seam.AnswerRefused, Reason: reason, Body: raw}}
}

// serveRequest takes q, acts on it and answers it. A source_* request's
// tries are held through the answer.
func (r *Runner) serveRequest(ctx context.Context, q seam.Request) {
	err := r.eng.Take(r.d.Fence, q.ID)
	if r.fenced(err) {
		return
	}
	if err != nil {
		if _, refused := seam.AsRefused(err); !refused {
			r.log.Warn("a request was not taken", "request", q.ID, "kind", q.Kind, "err", err)
		}
		return // answered, or another's: nothing to do
	}
	var hold *locks.Hold
	a := r.act(ctx, q, &hold)
	if hold != nil {
		defer hold.Release()
	}
	// Cut short by the stop, what was read may be partial: interrupted
	// (a chat folder removed is removed all the same).
	if ctx.Err() != nil && a.State == seam.AnswerDone && q.Kind != seam.RequestChatFolder {
		a = refused(seam.AnswerInterrupted, nil)
	}
	err = r.retry(ctx, "answer", func() error { return r.eng.Answer(r.d.Fence, q.ID, a.Answer) })
	if err != nil {
		if !r.holdLost() {
			r.log.Warn("a request's answer was not written", "request", q.ID, "kind", q.Kind, "err", err)
		}
		return
	}
	if a.after != nil {
		a.after()
	}
}

// act is what q asks, done: its answer. Arguments that cannot be read
// are refused bad_args.
func (r *Runner) act(ctx context.Context, q seam.Request, hold **locks.Hold) reply {
	switch q.Kind {
	case seam.RequestProbe:
		r.probe(ctx)
		return done(struct{}{})
	case seam.RequestLeftovers:
		return r.leftovers()
	}
	var err error
	switch q.Kind {
	case seam.RequestSourceSet, seam.RequestSourceClear, seam.RequestSourceRepin:
		var args seam.SourceArgs
		if err = json.Unmarshal(q.Args, &args); err == nil {
			if q.AuthMissing {
				return refused(seam.AnswerUnreadable, &seam.SourceFacts{State: sourceUnreadable, Words: "configured git authentication secret could not be loaded"})
			}
			return r.sourceChange(ctx, q.Kind, args, q.AuthToken, hold)
		}
	case seam.RequestQuarantineClear:
		var args seam.QuarantineArgs
		if err = json.Unmarshal(q.Args, &args); err == nil {
			return r.clearQuarantine(args)
		}
	case seam.RequestTreeInspect:
		var args seam.TreeArgs
		if err = json.Unmarshal(q.Args, &args); err == nil && args.Tree != "" {
			return r.inspectAgain(ctx, args)
		}
	case seam.RequestOpClose:
		var args seam.OpCloseArgs
		if err = json.Unmarshal(q.Args, &args); err == nil && oidForm.MatchString(args.Head) && args.Source.Base != "" {
			return r.readTip(ctx, args)
		}
	case seam.RequestChatFolder:
		var args seam.ChatFolderArgs
		if err = json.Unmarshal(q.Args, &args); err == nil && id.Valid(args.Thread) {
			return r.removeChatFolder(ctx, args.Thread)
		}
	default:
		r.log.Warn("a request of a kind not known", "request", q.ID, "kind", q.Kind)
	}
	return refused(seam.AnswerBadArgs, nil)
}

// sourceChange is a source_*: the new place probed (§8), then the
// exclusive presence tries on the current place's checkout and each of
// its live trees, held through the answer (§6.2). A busy try is refused
// in_use; the person asks again.
func (r *Runner) sourceChange(ctx context.Context, kind string, args seam.SourceArgs, authToken string, hold **locks.Hold) reply {
	if !r.warm.evictPlace("", args.Source, "", args.Main) {
		return refused(seam.AnswerInUse, nil)
	}
	for _, t := range args.Trees {
		if !r.warm.evictPlace(t, "", "", "") {
			return refused(seam.AnswerInUse, nil)
		}
	}
	var facts *seam.SourceFacts
	clonedDir := ""
	cleanupClone := func() {
		if clonedDir != "" {
			_ = os.RemoveAll(clonedDir)
		}
	}
	if kind == seam.RequestSourceSet && args.Kind == "git" {
		f, dir, reason := r.cloneGitSource(ctx, args, authToken)
		f.Words = r.d.Masker.Text(f.Words)
		facts = &f
		if reason != "" {
			return refused(reason, facts)
		}
		clonedDir = dir
	} else if kind != seam.RequestSourceClear {
		var managed []string
		if args.Kind == "git" && args.Source != "" {
			managed = []string{args.Source}
		}
		f := r.inspectSource(ctx, args.Path, args.Mode, args.Base, managed...)
		f.Words = r.d.Masker.Text(f.Words)
		facts = &f
	}
	var wants []locks.Want
	if args.Main != "" {
		presence, err := r.presenceOf(ctx, args.Main)
		if err != nil {
			cleanupClone()
			return refused(seam.AnswerUnreadable, facts)
		}
		if presence != "" {
			wants = append(wants, locks.Want{Path: presence, Mode: locks.Exclusive})
		}
	}
	for _, t := range args.Trees {
		admin, err := r.adminAny(t)
		if err != nil {
			cleanupClone()
			return refused(seam.AnswerUnreadable, facts) // which presence is its is not known
		}
		if admin != "" {
			wants = append(wants, locks.Want{Path: locks.Presence(admin), Mode: locks.Exclusive})
		} else if id.Valid(t) && (dirThere(r.path(dirWork, t)) || dirThere(r.path(dirRemoved, t))) {
			_, presence := locks.ContainerTree(r.path(dirLocks), t)
			wants = append(wants, locks.Want{Path: presence, Mode: locks.Exclusive})
		}
	}
	if len(wants) > 0 {
		h, err := r.locks.Acquire(ctx, 0, wants...)
		if errors.Is(err, locks.ErrBusy) {
			cleanupClone()
			return refused(seam.AnswerInUse, facts)
		}
		if err != nil {
			cleanupClone()
			return refused(seam.AnswerUnreadable, facts)
		}
		*hold = h
	}
	return done(facts)
}

const cloneWithin = 5 * time.Minute

// registerGitToken registers a git HTTPS token (and its Basic-auth header
// encoding) with the runner's masker so neither leaks into logs or outputs.
func (r *Runner) registerGitToken(token string) error {
	if token == "" {
		return nil
	}
	if len(token) >= masker.MinValue {
		if err := r.d.Masker.Register(token, masker.Secret); err != nil {
			return err
		}
	}
	b64 := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
	return r.d.Masker.Register(b64, masker.Secret)
}

// cloneGitSource clones a git source into <data>/agents/clones/<new_source_id>
// and inspects it. On any failure, removes the partial clone directory.
func (r *Runner) cloneGitSource(ctx context.Context, args seam.SourceArgs, authToken string) (seam.SourceFacts, string, string) {
	if !id.Valid(args.NewSourceID) || args.URL == "" || place.CredentialURL(args.URL) {
		return seam.SourceFacts{State: sourceUnreadable, Words: "invalid git source arguments"}, "", seam.AnswerBadArgs
	}
	if authToken != "" {
		if err := r.registerGitToken(authToken); err != nil {
			return seam.SourceFacts{State: sourceUnreadable, Words: "git credentials could not be masked"}, "", seam.AnswerUnreadable
		}
	}
	clonesRoot := r.path(dirClones)
	if err := os.MkdirAll(clonesRoot, 0o700); err != nil {
		return seam.SourceFacts{State: sourceUnreadable, Words: err.Error()}, "", seam.AnswerUnreadable
	}
	cloneDir := filepath.Join(clonesRoot, args.NewSourceID)
	_ = os.RemoveAll(cloneDir)
	g := r.gitRun(sourceOwner, nil).In(clonesRoot, r.env)
	g.Network, g.Within, g.AuthToken = true, cloneWithin, authToken
	cloneArgs := []string{"-c", "protocol.ext.allow=never"}
	if !strings.HasPrefix(args.URL, "file://") {
		cloneArgs = append(cloneArgs, "-c", "protocol.file.allow=never")
	}
	cloneArgs = append(cloneArgs, "clone", "--no-recurse-submodules", "--", args.URL, cloneDir)
	if _, err := g.Run(ctx, cloneArgs...); err != nil {
		_ = os.RemoveAll(cloneDir)
		return seam.SourceFacts{State: sourceUnreadable, Words: "git clone failed: " + place.GitWords(err)}, "", seam.AnswerUnreadable
	}
	// If a specific base branch was requested, check it out locally from origin
	// when the default clone checked out another branch.
	if args.Base != "" && wire.BaseForm.MatchString(args.Base) {
		cg := r.gitRun(sourceOwner, nil).In(cloneDir, r.env)
		if _, err := cg.Line(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+args.Base+"^{commit}"); err != nil {
			if _, err2 := cg.Run(ctx, "checkout", "-q", "-B", args.Base, "refs/remotes/origin/"+args.Base); err2 != nil {
				_ = os.RemoveAll(cloneDir)
				return seam.SourceFacts{State: sourceBaseMissing, Words: "the branch " + args.Base + " was not found on origin"}, "", seam.AnswerUnreadable
			}
		}
	}
	if args.Subfolder != "" {
		if _, err := place.ResolveSubfolder(cloneDir, args.Subfolder); err != nil {
			_ = os.RemoveAll(cloneDir)
			return seam.SourceFacts{State: sourceNotAFolder, Words: "subfolder " + args.Subfolder + ": " + err.Error()}, "", seam.AnswerUnreadable
		}
	}
	f := r.inspectSource(ctx, cloneDir, wire.ModeWorktree, args.Base, args.NewSourceID)
	if f.State != sourceReady && (args.Base != "" || f.State != sourceBaseMissing || f.DefaultBranch == "") {
		_ = os.RemoveAll(cloneDir)
		return f, "", seam.AnswerUnreadable
	}
	// When no base was asked, re-inspect with the discovered default branch so
	// BaseRef and BaseOID are populated cleanly.
	if args.Base == "" && f.DefaultBranch != "" {
		f = r.inspectSource(ctx, cloneDir, wire.ModeWorktree, f.DefaultBranch, args.NewSourceID)
		if f.State != sourceReady {
			_ = os.RemoveAll(cloneDir)
			return f, "", seam.AnswerUnreadable
		}
	}
	return f, cloneDir, ""
}

// presenceOf is a checkout's presence lock: in its git dir for a
// repository, under locks/ for a folder in none; "" when nothing is
// there to hold.
func (r *Runner) presenceOf(ctx context.Context, dir string) (string, error) {
	if !dirThere(dir) {
		return "", nil
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		gitDir, err := r.gitRun("source", nil).In(dir, r.env).Line(ctx, "rev-parse", "--absolute-git-dir")
		if err != nil {
			return "", err
		}
		return locks.Presence(gitDir), nil
	}
	_, presence, err := locks.Folder(r.path(dirLocks), dir)
	return presence, err
}

// adminAny is the admin dir a tree's .git names, at work/<id> or at
// removed/<id>, wherever its repository is; "" when neither names one.
func (r *Runner) adminAny(tree string) (string, error) {
	if !id.Valid(tree) {
		return "", nil
	}
	for _, dir := range []string{r.path(dirWork, tree), r.path(dirRemoved, tree)} {
		named, err := place.GitFileNames(dir)
		if err != nil {
			return "", errors.Join(errRegistrationUnreadable, err)
		}
		if named != "" {
			return filepath.Clean(named), nil
		}
	}
	return "", nil
}

// clearQuarantine is a quarantine_clear: the whole groups folder read
// again, since a record that cannot be read keeps everything; while one
// cannot, still_held naming its file. Then, with stop, the members
// signaled first under StuckGroup's rule; then both proofs. Gone (or no
// record left, as a person who removed a bad record leaves it): done, and
// the record and its hold removed once the answer commits. Not:
// still_held, with what remains.
func (r *Runner) clearQuarantine(args seam.QuarantineArgs) reply {
	entries, _, err := r.groups.List()
	if err != nil {
		return refused(seam.AnswerUnreadable, nil)
	}
	var unreadable []string
	for _, e := range entries {
		if e.Err != nil {
			unreadable = append(unreadable, e.ID+".json")
		}
	}
	if len(unreadable) > 0 {
		return refused(seam.AnswerStillHeld, seam.StillHeld{Unreadable: unreadable})
	}
	i := slices.IndexFunc(entries, func(e system.GroupEntry) bool { return e.ID == args.Record })
	if i < 0 {
		return done(struct{}{}) // no record: nothing of it is left
	}
	rec := entries[i].Record
	if args.Stop {
		if rec.Container != "" {
			_ = system.StopContainer(r.tools.Docker, r.env, rec.Container)
		}
		r.t.ladders.Ladder(system.StuckGroup(rec.Pgid, rec.LeaderStart, rec.ID), r.t.ladders.Infra, nil)
		r.stopHolders(r.groups.HoldPath(rec.ID))
	}
	if r.groupGone(rec) == nil {
		a := done(struct{}{})
		a.after = func() {
			if err := r.groups.Remove(rec.ID); err != nil {
				r.log.Warn("a group record cleared was not removed", "record", rec.ID, "err", err)
			}
		}
		return a
	}
	return refused(seam.AnswerStillHeld, seam.StillHeld{Processes: r.stillHeld(rec)})
}

// stillHeld are the processes that keep rec from being gone, as far as
// this system tells: its members while its id is still its own (its
// leader the one recorded), the processes that carry its marker, and the
// holders of its hold file.
func (r *Runner) stillHeld(rec system.GroupRecord) []seam.HeldProcess {
	var out []seam.HeldProcess
	seen := map[int]bool{}
	add := func(ps []system.HeldBy) {
		for _, p := range ps {
			if !seen[p.PID] {
				seen[p.PID] = true
				out = append(out, seam.HeldProcess{PID: p.PID, Command: r.d.Masker.Text(p.Command)})
			}
		}
	}
	if system.LeftGroup(rec.Pgid, rec.LeaderStart).IDOurs() {
		if ps, err := system.GroupProcesses(rec.Pgid); err == nil {
			add(ps)
		}
	}
	if ps, err := system.MarkedProcesses(rec.ID); err == nil {
		add(ps)
	}
	if ps, err := system.HoldHolders(r.groups.HoldPath(rec.ID)); err == nil {
		add(ps)
	}
	return out
}

// inspectAgain is a tree_inspect: Observed on the tree, then its disk
// and facts. A busy turn is refused busy; a tree the engine refuses to
// observe (lost: final) is answered with the facts alone.
func (r *Runner) inspectAgain(ctx context.Context, args seam.TreeArgs) reply {
	disk, facts, err := r.observeTree(ctx, seam.TreeToSee{Tree: args.Tree, Version: args.Version, Source: args.Source, Branch: args.Branch, Isolation: args.Isolation}, "")
	switch _, refusedNow := seam.AsRefused(err); {
	case errors.Is(err, errSkipped):
		return refused(seam.AnswerBusy, nil)
	case refusedNow:
		return done(seam.TreeSeen{Facts: facts})
	case err != nil:
		return refused(seam.AnswerUnreadable, nil)
	}
	return done(seam.TreeSeen{Disk: disk, Facts: facts})
}

// readTip is an op_close: the base tip read in the checkout, its
// identity checked first, and whether it contains the head.
func (r *Runner) readTip(ctx context.Context, args seam.OpCloseArgs) reply {
	s := args.Source
	if now, err := system.FolderIdentity(s.Path); err != nil || now != s.FolderID {
		return refused(seam.AnswerUnreadable, nil)
	}
	// Its own files say which repository it is now (R32): its .git may
	// name another though the folder stands.
	if s.CommonID == "" || checkoutInRepository(s.Path, s.CommonID) != nil || place.HistoryOverridden(s.Common) != "" {
		return refused(seam.AnswerUnreadable, nil)
	}
	git := r.gitRun("op/"+args.Op, nil).In(s.Path, r.env)
	tip, err := git.Line(ctx, "rev-parse", "--verify", "refs/heads/"+s.Base+"^{commit}")
	if err != nil {
		return refused(seam.AnswerUnreadable, nil)
	}
	// Git's own answer, exit 0 or 1, and nothing else: one it did not
	// give (its time out) is unreadable, never "not contained".
	contains, err := git.Ancestor(ctx, args.Head, tip)
	if err != nil {
		return refused(seam.AnswerUnreadable, nil)
	}
	return done(seam.TipRead{Tip: tip, Contains: contains})
}

// removeChatFolder is a chat_folder_remove: under an exclusive try of the
// chat's lock, its folder removed as a plain folder, never following a
// link. Busy or cut short, the folder stays, a leftover.
func (r *Runner) removeChatFolder(ctx context.Context, thread string) reply {
	if !r.warm.evictPlace("", "", thread, r.path(dirChats, thread)) {
		return refused(seam.AnswerBusy, nil)
	}
	h, err := r.locks.Acquire(ctx, 0, locks.Want{Path: locks.Chat(r.path(dirLocks), thread), Mode: locks.Exclusive})
	if err != nil {
		return refused(seam.AnswerBusy, nil)
	}
	defer h.Release()
	if err := r.removeChat(thread); err != nil {
		r.log.Warn("a chat folder was not removed", "thread", thread, "err", err)
		return refused(seam.AnswerInterrupted, nil)
	}
	return done(struct{}{})
}

// leftovers are the entries of work/, removed/ and chats/: the engine
// keeps those no row names. Nothing is touched.
func (r *Runner) leftovers() reply {
	var out seam.Leftovers
	for _, d := range []string{dirWork, dirRemoved, dirChats, dirClones} {
		entries, err := os.ReadDir(r.path(d))
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return refused(seam.AnswerUnreadable, nil)
		}
		for _, e := range entries {
			path := r.path(d, e.Name())
			info, err := os.Lstat(path)
			if err != nil {
				continue // gone meanwhile
			}
			out.Entries = append(out.Entries, seam.Leftover{Path: path, Size: sizeOf(path, info), MTime: info.ModTime().UnixMilli()})
		}
	}
	if out.Entries == nil {
		out.Entries = []seam.Leftover{}
	}
	return done(out)
}

// sizeOf is an entry's size: a folder's, its entries' summed, walked
// without following links.
func sizeOf(path string, info fs.FileInfo) int64 {
	if !info.IsDir() {
		return info.Size()
	}
	var n int64
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // what cannot be read counts nothing
		}
		if d.Type().IsRegular() {
			if i, err := d.Info(); err == nil {
				n += i.Size()
			}
		}
		return nil
	})
	return n
}

// removeChat removes a chat's folder anchored at the runner's own folder:
// no link on the way (chats/ a link redirects nothing), nothing it holds
// followed (place.Beneath).
func (r *Runner) removeChat(thread string) error {
	rel := filepath.Join(dirChats, thread)
	if !filepath.IsLocal(rel) || filepath.Dir(rel) != dirChats {
		return fmt.Errorf("%q names no chat folder", thread)
	}
	b, err := place.OpenBeneath(r.d.Dir)
	if err != nil {
		return err
	}
	defer func() { _ = b.Close() }()
	return b.RemoveAll(rel)
}
