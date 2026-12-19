// A project's source, as a person sets it (design note v3.2, 3.5): a
// policy change is written at once; a change of place, a clear and a
// re-pin are requests the holder completes (Answer); a check asks the
// holder to look again. None touches the host here.

package engine

import (
	"cmp"
	"context"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	rplace "github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("project.source.set", core.RoleAdmin, sourceSet)
	register("project.source.clear", core.RoleAdmin, func(c *cx, a sourceEndArgs) error { return c.sourceEnd(core.RequestSourceClear, a) })
	register("project.source.repin", core.RoleAdmin, func(c *cx, a sourceEndArgs) error { return c.sourceEnd(core.RequestSourceRepin, a) })
	register("project.source.check", core.RoleAdmin, sourceCheck)
}

// SourceView is a source as its readers see it (3.9): Canonical and
// BaseRef for its project's admins only.
type SourceView struct {
	ID            string  `json:"id"`
	ProjectID     string  `json:"project_id"`
	Kind          string  `json:"kind"`
	Path          string  `json:"path"`
	URL           string  `json:"url,omitempty"`
	SecretID      string  `json:"secret_id,omitempty"`
	Subfolder     string  `json:"subfolder,omitempty"`
	Mode          string  `json:"mode"`
	Base          *string `json:"base"`
	Merge         *string `json:"merge"`
	Push          *string `json:"push"`
	Rev           int     `json:"rev"`
	State         string  `json:"state"`
	StateWords    string  `json:"state_words,omitempty"`
	ConflictWords string  `json:"conflict_words,omitempty"`
	CheckedAt     *int64  `json:"checked_at"`
	Checking      bool    `json:"checking"`
	SetBy         string  `json:"set_by,omitempty"`
	SetAt         int64   `json:"set_at,omitempty"`
	RetiredAt     *int64  `json:"retired_at"`
	RetiredWhy    *string `json:"retired_why"`
	Canonical     string  `json:"canonical,omitempty"`
	BaseRef       string  `json:"base_ref,omitempty"`
	MergeIdentity string  `json:"merge_identity,omitempty"`
	OutsideRoots  bool    `json:"outside_roots,omitempty"`
	UpdatedSeq    int64   `json:"updated_seq"`
}

func strOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ViewSource is s as a reader sees it under binding (the hold's): a
// check of another binding reads unchecked. admin adds the canonical path
// and the base's ref.
func ViewSource(s core.ProjectSource, binding int64, admin bool) SourceView {
	v := SourceView{ID: s.ID, ProjectID: s.ProjectID, Kind: cmp.Or(s.Kind, core.SourceKindLocal), Path: s.Path, Mode: s.Mode, Rev: s.Rev, State: s.State, StateWords: s.StateWords,
		CheckedAt: msOrNil(s.CheckedAt), SetBy: s.SetBy, SetAt: s.SetAt, RetiredAt: msOrNil(s.RetiredAt), RetiredWhy: strOrNil(s.RetiredWhy),
		UpdatedSeq: s.UpdatedSeq}
	if s.Mode == core.FolderWorktree {
		v.Base, v.Merge, v.Push = strOrNil(s.Base), strOrNil(s.MergePolicy), strOrNil(s.PushPolicy)
		v.MergeIdentity = s.MergeIdentity
	}
	if s.RetiredAt == 0 {
		v.Checking = s.AnsweredSeq < s.AskedSeq || binding > 0 && s.CheckedBinding != binding
		if s.CheckedBinding != binding && s.State != core.SourceUnchecked {
			v.State, v.StateWords, v.CheckedAt, v.MergeIdentity = core.SourceUnchecked, "", nil, ""
		}
	}
	if v.State == core.SourceConflict {
		v.ConflictWords = conflictElsewhere
	}
	if admin {
		v.Canonical, v.BaseRef = s.Canonical, s.BaseRef
	}
	return v
}

// conflictElsewhere is a conflict's words to a reader who does not read
// the other source's project.
const conflictElsewhere = "overlaps another source on the machine that runs the agents"

// SourceOutsideRoots reports whether a live source lies outside the
// workspace's allowed folders (roots). When roots is non-empty, both Path
// and (if checked) Canonical must lie inside roots; when roots is empty
// (install-admin-only mode), a source set by an install admin is not
// flagged, while one set by a workspace admin (whose roots were all later
// removed) is.
func SourceOutsideRoots(ctx context.Context, db store.DB, s core.ProjectSource, roots []string) (bool, error) {
	if s.RetiredAt != 0 || s.Kind == core.SourceKindGit {
		return false, nil
	}
	if len(roots) > 0 {
		if !core.PathInRoots(s.Path, roots) {
			return true, nil
		}
		if s.Canonical != "" && !core.CanonicalInRoots(s.Canonical, roots) {
			return true, nil
		}
		return false, nil
	}
	if !s.SetByInstallAdmin || s.SetBy == "" {
		return true, nil
	}
	byAdmin, err := IsInstallAdmin(ctx, db, s.SetBy)
	if err != nil {
		return false, err
	}
	return !byAdmin, nil
}

// SourceFor is s as a reader sees it (3.9): ViewSource, with a conflict's
// words naming the other source's project when reads says the reader
// reads it, and outside_roots for install admins.
func SourceFor(ctx context.Context, db store.DB, s core.ProjectSource, binding int64, admin, installAdmin bool, reads func(projectID string) bool) (SourceView, error) {
	v := ViewSource(s, binding, admin)
	if s.Kind == core.SourceKindGit {
		var sg core.SourceGit
		if there, err := store.Find(ctx, db, &sg, store.Eq("source_id", s.ID)); err != nil {
			return v, err
		} else if there {
			v.URL, v.Subfolder = sg.URL, sg.Subfolder
			if admin {
				v.SecretID = sg.SecretID
			}
		}
	}
	if installAdmin && s.RetiredAt == 0 {
		var wa core.WorkspaceAgents
		if _, err := store.Find(ctx, db, &wa, store.Eq("workspace_id", s.WorkspaceID)); err != nil {
			return v, err
		}
		var err error
		if v.OutsideRoots, err = SourceOutsideRoots(ctx, db, s, wa.Roots); err != nil {
			return v, err
		}
	}
	if v.State != core.SourceConflict || s.ConflictWith == "" {
		return v, nil
	}
	var other core.ProjectSource
	if there, err := store.Find(ctx, db, &other, store.Eq("id", s.ConflictWith)); err != nil || !there || !reads(other.ProjectID) {
		return v, err
	}
	var p core.Project
	if there, err := store.Find(ctx, db, &p, store.Eq("id", other.ProjectID)); err != nil || !there {
		return v, err
	}
	v.ConflictWords = "overlaps project " + p.Key + "'s source"
	return v, nil
}

// HeldBinding is the hold's binding: 0 before any machine held the agents.
func HeldBinding(ctx context.Context, db store.DB) (int64, error) {
	hold, err := heldBy(ctx, db.Install())
	return hold.Binding, err
}

// SourceExpect is the source a person's write was made against: its id
// and rev (none: no source).
type SourceExpect struct {
	ID  string `json:"id"`
	Rev int    `json:"rev"`
}

type sourceSetArgs struct {
	Project   string        `json:"project" quadit:"required,handler"`
	Expect    *SourceExpect `json:"expect"`
	Kind      string        `json:"kind"`
	Path      string        `json:"path"`
	URL       string        `json:"url"`
	SecretID  string        `json:"secret_id"`
	Subfolder string        `json:"subfolder"`
	Mode      string        `json:"mode" quadit:"required,handler"`
	Base      string        `json:"base"`
	Merge     string        `json:"merge"`
	Push      string        `json:"push"`
	Abandon   []string      `json:"abandon"`
}

type sourceEndArgs struct {
	Project string        `json:"project" quadit:"required,handler"`
	Expect  *SourceExpect `json:"expect" quadit:"required,handler"`
	Abandon []string      `json:"abandon"`
}

type sourceCheckArgs struct {
	Project string        `json:"project" quadit:"required,handler"`
	Expect  *SourceExpect `json:"expect" quadit:"required,handler"`
}

// SourceRequestArgs are a source_* request's arguments: the runner's
// (seam.SourceArgs), and what the engine completes it with.
type SourceRequestArgs struct {
	seam.SourceArgs
	Project        string        `json:"project"`
	Expect         *SourceExpect `json:"expect"`
	SecretID       string        `json:"secret_id,omitempty"`
	Merge          string        `json:"merge,omitempty"`
	Push           string        `json:"push,omitempty"`
	Abandon        []string      `json:"abandon,omitempty"`
	ByInstallAdmin bool          `json:"by_install_admin,omitempty"`
}

var scpGitURL = regexp.MustCompile(`^[A-Za-z0-9._-]+@[A-Za-z0-9._-]+:[^/\s].*$`)

// validateGitURL validates a git source remote URL. Credentials in the URL and
// ext:: transports are always refused; file:// is allowed only for install admins.
func validateGitURL(raw string, installAdmin bool) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" || strings.HasPrefix(u, "-") || strings.ContainsFunc(u, func(r rune) bool { return r <= 0x20 || r == 0x7f }) {
		return "", invalid("url", "give a valid git repository URL (https://, ssh://, or git@host:path)")
	}
	if rplace.CredentialURL(u) {
		return "", invalid("url", "do not embed credentials in the git URL; select a workspace secret instead")
	}
	lower := strings.ToLower(u)
	switch {
	case strings.HasPrefix(lower, "ext::"):
		return "", invalid("url", "ext:: git URLs are not allowed")
	case strings.HasPrefix(lower, "https://"), strings.HasPrefix(lower, "http://"), strings.HasPrefix(lower, "ssh://"):
		parsed, err := url.Parse(u)
		if err != nil || parsed.Host == "" {
			return "", invalid("url", "give a valid git repository URL with a host")
		}
		return u, nil
	case strings.HasPrefix(lower, "file://"):
		if !installAdmin {
			return "", &Error{Code: CodeOutsideRoots, Message: "only an install admin can clone a local file:// repository"}
		}
		return u, nil
	case scpGitURL.MatchString(u):
		return u, nil
	default:
		return "", invalid("url", "git URL must use https://, ssh://, or git@host:path")
	}
}

// validateSubfolder validates and normalizes a relative subfolder inside a git source.
func validateSubfolder(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if strings.ContainsFunc(raw, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", invalid("subfolder", "subfolder contains control characters")
	}
	slashed := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(slashed, "/") {
		return "", invalid("subfolder", "subfolder must be a relative path inside the repository")
	}
	clean := path.Clean(slashed)
	if clean == "." || !filepath.IsLocal(filepath.FromSlash(clean)) {
		return "", invalid("subfolder", "subfolder must be a relative path inside the repository")
	}
	return clean, nil
}

// secretHostAllowed reports whether workspace secret sec may be sent as an HTTP(S)
// git credential to rawURL. With no hosts configured on the secret, only https://
// URLs are allowed; when sec.Hosts is set, rawURL must match one of those entries
// (using the same scheme/host rules as internal/server/secrets.go).
func secretHostAllowed(sec core.Secret, rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return false
	}
	if len(sec.Hosts) == 0 {
		return scheme == "https"
	}
	host := strings.ToLower(u.Host)
	name := strings.ToLower(u.Hostname())
	for _, h := range sec.Hosts {
		plain := strings.HasPrefix(h, "http://")
		h = strings.TrimPrefix(h, "http://")
		if (scheme == "http") != plain {
			continue
		}
		switch {
		case h == host, h == name && !strings.Contains(h, ":") && (u.Port() == "" || u.Port() == "443" || u.Port() == "80"):
			return true
		case strings.HasPrefix(h, "*.") && strings.HasSuffix(name, h[1:]) && u.Port() == "":
			return true
		}
	}
	return false
}

// unpushedMerges counts base branches of a git source that still have done merge
// operations whose commits were not confirmed pushed to origin (E46). A later
// merged_pushed on the same base branch reconciles earlier unpushed merges on it.
func (c *cx) unpushedMerges(sourceID string) (int, error) {
	var ops []core.Operation
	if err := c.tx.List(c.ctx, &ops, store.Q{
		Where: []store.Cond{
			store.Eq("source_id", sourceID),
			store.Eq("kind", core.OpMerge),
			store.Eq("state", core.OpDone),
			store.In("outcome", []string{seam.MergedPushed, seam.MergedNotPushed, seam.MergedPushUnknown}),
		},
		Order: "ended_at,id",
	}); err != nil {
		return 0, err
	}
	if len(ops) == 0 {
		return 0, nil
	}
	opIDs := make([]string, len(ops))
	for i, op := range ops {
		opIDs[i] = op.ID
	}
	merges, err := store.ListIn[core.OperationMerge](c.ctx, c.tx, "operation_id", opIDs)
	if err != nil {
		return 0, err
	}
	baseByOp := make(map[string]string, len(merges))
	for _, m := range merges {
		baseByOp[m.OperationID] = m.Base
	}
	unpushed := map[string]bool{}
	for _, op := range ops {
		base := baseByOp[op.ID]
		switch op.Outcome {
		case seam.MergedPushed:
			delete(unpushed, base)
		case seam.MergedNotPushed, seam.MergedPushUnknown:
			unpushed[base] = true
		}
	}
	return len(unpushed), nil
}

// outsideRootsError is the refusal when a workspace admin who is not an
// install admin asks for a source folder outside the workspace's roots.
// showRoots matches workspace_agents root visibility: project-limited
// admins are refused without disclosing the configured root paths.
func outsideRootsError(roots []string, showRoots bool) error {
	if len(roots) == 0 {
		return &Error{Code: CodeOutsideRoots, Message: "only an install admin can set this project's folder: this workspace has no allowed folders"}
	}
	if !showRoots {
		return &Error{Code: CodeOutsideRoots, Message: "the folder is outside the folders this workspace may use"}
	}
	return &Error{Code: CodeOutsideRoots, Message: "the folder is outside the folders this workspace may use: " + strings.Join(roots, ", ")}
}

// checkSourceRoot enforces the workspace's allowed folders (roots) for a
// caller who is not an install admin. canonical, if non-empty, is checked
// too.
func (c *cx) checkSourceRoot(path, canonical string) error {
	if c.installAdmin {
		return nil
	}
	var wa core.WorkspaceAgents
	if _, err := store.Find(c.ctx, c.tx, &wa); err != nil {
		return err
	}
	showRoots := c.scope.Projects == nil && (c.actor.Scope == nil || c.actor.Scope.Projects == nil)
	if !core.PathInRoots(path, wa.Roots) {
		return outsideRootsError(wa.Roots, showRoots)
	}
	if canonical != "" && !core.CanonicalInRoots(canonical, wa.Roots) {
		return outsideRootsError(wa.Roots, showRoots)
	}
	return nil
}

// sourceOf is a project's live source, read for the write.
func (c *cx) sourceOf(projectID string) (core.ProjectSource, bool, error) {
	var s core.ProjectSource
	there, err := store.Find(c.ctx, c.tx, &s, store.Eq("project_id", projectID), store.Null("retired_at"))
	return s, there, err
}

// personAdmin opens a source write: a person (no run's token), with the
// project in reach; the project and its live source.
func (c *cx) personAdmin(ref string) (core.Project, core.ProjectSource, bool, error) {
	p, err := c.project(ref)
	if err != nil {
		return p, core.ProjectSource{}, false, err
	}
	if err := c.projectAdmin(p.ID, "setting a project's source"); err != nil {
		return p, core.ProjectSource{}, false, err
	}
	s, there, err := c.sourceOf(p.ID)
	return p, s, there, err
}

// expected refuses a write made against another source than the live
// one: source_changed, with the current one.
func (c *cx) expected(expect *SourceExpect, s core.ProjectSource, there bool) error {
	switch {
	case !there && expect == nil:
		return nil
	case there && expect != nil && expect.ID == s.ID && expect.Rev == s.Rev:
		return nil
	}
	e := &Error{Code: CodeSourceChanged, Message: "the project's source changed since it was read: read it again"}
	if there {
		hold, err := heldBy(c.ctx, c.tx.Install())
		if err != nil {
			return err
		}
		e.Current = ViewSource(s, hold.Binding, false)
	}
	return e
}

// liveTrees are the ids of a source's live trees.
func (c *cx) liveTrees(sourceID string) ([]string, error) {
	var trees []core.Worktree
	if err := c.tx.List(c.ctx, &trees, store.Where(store.Eq("source_id", sourceID), store.Eq("end_state", ""))); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(trees))
	for _, t := range trees {
		ids = append(ids, t.ID)
	}
	return ids, nil
}

// placeFree refuses a change of s's place while anything uses it (in_use)
// or its live trees are not abandon exactly (worktrees_live).
func (c *cx) placeFree(s core.ProjectSource, abandon []string) ([]string, error) {
	hold, err := heldBy(c.ctx, c.tx.Install())
	if err != nil {
		return nil, err
	}
	trees, err := c.liveTrees(s.ID)
	if err != nil {
		return nil, err
	}
	use, err := c.tx.Install().InUse(c.ctx, hold.Binding, s.ID, trees)
	if err != nil {
		return nil, err
	}
	if use.Busy() {
		return nil, &Error{Code: CodeInUse, Message: "the source is in use: runs, operations or quarantined places hold it", Counts: use}
	}
	if !sameSet(trees, abandon) {
		return nil, &Error{Code: CodeWorktreesLive, Message: "the source has live worktrees: abandon each of them with the change", Trees: trees}
	}
	return trees, nil
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(slices.Compact(a), slices.Compact(b))
}

// noOpenRequest refuses a write while a change of the project's source is
// asked and not answered under the agents' binding: one an earlier
// binding left open is answered by no one (asOf).
func (c *cx) noOpenRequest(projectID string) error {
	hold, err := heldBy(c.ctx, c.tx.Install())
	if err != nil {
		return err
	}
	_, open, err := c.tx.Install().OpenSourceRequest(c.ctx, projectID, hold.Binding)
	if err == nil && open {
		return &Error{Code: CodeSourceChanging, Message: "a change of the project's source is under way: wait for its answer"}
	}
	return err
}

// sourceSet is project.source.set: a change of policy at once, a change
// of place as a request.
func sourceSet(c *cx, a sourceSetArgs) error {
	p, s, there, err := c.personAdmin(a.Project)
	if err != nil {
		return err
	}
	if err := c.expected(a.Expect, s, there); err != nil {
		return err
	}
	if err := c.noOpenRequest(p.ID); err != nil {
		return err
	}
	kind := cmp.Or(strings.TrimSpace(a.Kind), core.SourceKindLocal)
	if !slices.Contains(core.SourceKinds, kind) {
		return oneOf("kind", "kind", kind, core.SourceKinds)
	}
	if kind == core.SourceKindGit {
		return c.sourceSetGit(p, s, there, a)
	}
	a.Path = strings.TrimSpace(a.Path)
	if !filepath.IsAbs(a.Path) {
		return invalid("path", "the source's path is the folder's full path on the computer that runs the agents")
	}
	a.Path = filepath.Clean(a.Path)
	if !slices.Contains(core.FolderModes, a.Mode) {
		return oneOf("mode", "mode", a.Mode, core.FolderModes)
	}
	if a.Mode == core.FolderInPlace {
		if a.Base != "" || a.Merge != "" || a.Push != "" {
			return invalid("mode", "a source worked in place has no base, merge or push")
		}
	} else {
		// Not sent: kept from the source it changes, else the defaults
		// (S2): merged by itself and pushed after.
		if there && s.Mode == core.FolderWorktree {
			a.Merge, a.Push = cmp.Or(a.Merge, s.MergePolicy), cmp.Or(a.Push, s.PushPolicy)
		}
		a.Merge, a.Push = cmp.Or(a.Merge, core.MergeAuto), cmp.Or(a.Push, core.PushAfterMerge)
		if !slices.Contains(core.MergeModes, a.Merge) {
			return oneOf("merge", "merge", a.Merge, core.MergeModes)
		}
		if !slices.Contains(core.PushModes, a.Push) {
			return oneOf("push", "push", a.Push, core.PushModes)
		}
		if strings.ContainsAny(a.Base, " \t\n~^:?*[\\") || strings.HasPrefix(a.Base, "-") {
			return invalid("base", "the base is a branch's name")
		}
	}
	if there && cmp.Or(s.Kind, core.SourceKindLocal) == core.SourceKindLocal && s.Path == a.Path && s.Mode == a.Mode {
		// Policy only: written at once, the state kept. No root check.
		if a.Mode == core.FolderWorktree {
			a.Base = cmp.Or(a.Base, s.Base) // none sent: the one it has
		}
		set := map[string]any{"base": nullable(a.Base), "merge_policy": nullable(a.Merge), "push_policy": nullable(a.Push), "rev": s.Rev + 1}
		return c.sourceUpdated(s, set)
	}
	if err := c.checkSourceRoot(a.Path, ""); err != nil {
		return err
	}
	if there && s.Kind != core.SourceKindGit {
		if err := c.checkSourceRoot(s.Path, s.Canonical); err != nil {
			return err
		}
	}
	if there && s.Kind == core.SourceKindGit {
		if n, err := c.unpushedMerges(s.ID); err != nil {
			return err
		} else if n > 0 {
			return &Error{Code: CodeUnpushedWork, Message: "this git source has unpushed merged commits; push or resolve them before replacing it"}
		}
	}
	if !there || s.Path != a.Path {
		if taken, err := c.tx.Install().PathTaken(c.ctx, a.Path); err != nil || taken {
			return cmpErr(err, conflictErr("the folder %s is another project's source already", a.Path))
		}
	}
	args := SourceRequestArgs{SourceArgs: seam.SourceArgs{Kind: core.SourceKindLocal, Path: a.Path, Mode: a.Mode, Base: a.Base}, Project: p.ID, Expect: a.Expect,
		Merge: a.Merge, Push: a.Push, ByInstallAdmin: c.installAdmin}
	if there {
		trees, err := c.placeFree(s, a.Abandon)
		if err != nil {
			return err
		}
		args.Source, args.Main, args.Trees, args.Abandon = s.ID, s.Path, trees, trees
	} else if len(a.Abandon) > 0 {
		return invalid("abandon", "the project has no source: nothing to abandon")
	}
	return c.askSource(p.ID, core.RequestSourceSet, args)
}

// sourceSetGit handles project.source.set for kind == "git". Git sources always
// use worktree mode and push_policy == after_merge.
func (c *cx) sourceSetGit(p core.Project, s core.ProjectSource, there bool, a sourceSetArgs) error {
	if a.Mode != core.FolderWorktree {
		return invalid("mode", "a git source always works in worktree mode")
	}
	gitURL, err := validateGitURL(a.URL, c.installAdmin)
	if err != nil {
		return err
	}
	subfolder, err := validateSubfolder(a.Subfolder)
	if err != nil {
		return err
	}
	if a.SecretID != "" {
		if !id.Valid(a.SecretID) {
			return invalid("secret_id", "secret_id must be a valid secret ID")
		}
		var sec core.Secret
		if ok, err := store.Find(c.ctx, c.tx, &sec, store.Eq("id", a.SecretID), store.Live); err != nil {
			return err
		} else if !ok {
			return notFound("secret", a.SecretID)
		}
		if !secretHostAllowed(sec, gitURL) {
			return invalid("secret_id", "secret %s is not allowed for git URL %s (requires https:// and matching allowed hosts)", sec.Name, gitURL)
		}
	}
	if there && s.Mode == core.FolderWorktree {
		a.Merge = cmp.Or(a.Merge, s.MergePolicy)
	}
	a.Merge = cmp.Or(a.Merge, core.MergeAuto)
	if !slices.Contains(core.MergeModes, a.Merge) {
		return oneOf("merge", "merge", a.Merge, core.MergeModes)
	}
	a.Push = cmp.Or(a.Push, core.PushAfterMerge)
	if a.Push != core.PushAfterMerge {
		return invalid("push", "a git source must push after merge (after_merge)")
	}
	if strings.ContainsAny(a.Base, " \t\n~^:?*[\\") || strings.HasPrefix(a.Base, "-") {
		return invalid("base", "the base is a branch's name")
	}
	if there && s.Kind == core.SourceKindGit {
		var sg core.SourceGit
		if ok, err := store.Find(c.ctx, c.tx, &sg, store.Eq("source_id", s.ID)); err != nil {
			return err
		} else if ok && sg.URL == gitURL && sg.Subfolder == subfolder && (a.Base == "" || a.Base == s.Base) {
			// Policy / secret update on the existing git clone (same URL, subfolder, and base): written at once.
			if sg.SecretID != a.SecretID {
				if _, err := c.tx.Update(c.ctx, "source_git", map[string]any{"secret_id": nullable(a.SecretID)}, store.Eq("source_id", s.ID)); err != nil {
					return err
				}
			}
			set := map[string]any{"merge_policy": nullable(a.Merge), "push_policy": core.PushAfterMerge, "rev": s.Rev + 1}
			return c.sourceUpdated(s, set)
		}
		if n, err := c.unpushedMerges(s.ID); err != nil {
			return err
		} else if n > 0 {
			return &Error{Code: CodeUnpushedWork, Message: "this git source has unpushed merged commits; push or resolve them before replacing it"}
		}
	} else if there {
		// Replacing a local source with a git source still requires root access for the old local source.
		if err := c.checkSourceRoot(s.Path, s.Canonical); err != nil {
			return err
		}
	}
	newID := id.New()
	args := SourceRequestArgs{
		SourceArgs: seam.SourceArgs{
			Kind:        core.SourceKindGit,
			NewSourceID: newID,
			URL:         gitURL,
			Subfolder:   subfolder,
			Mode:        core.FolderWorktree,
			Base:        a.Base,
		},
		Project:        p.ID,
		Expect:         a.Expect,
		SecretID:       a.SecretID,
		Merge:          a.Merge,
		Push:           core.PushAfterMerge,
		ByInstallAdmin: c.installAdmin,
	}
	if there {
		trees, err := c.placeFree(s, a.Abandon)
		if err != nil {
			return err
		}
		args.Source, args.Main, args.Trees, args.Abandon = s.ID, s.Path, trees, trees
	} else if len(a.Abandon) > 0 {
		return invalid("abandon", "the project has no source: nothing to abandon")
	}
	return c.askSource(p.ID, core.RequestSourceSet, args)
}

// sourceEnd is project.source.clear and .repin: a request.
func (c *cx) sourceEnd(kind string, a sourceEndArgs) error {
	p, s, there, err := c.personAdmin(a.Project)
	if err != nil {
		return err
	}
	if !there {
		return notFound("source", a.Project)
	}
	if a.Expect == nil {
		return invalid("expect", "say which source: {id, rev}")
	}
	if err := c.expected(a.Expect, s, there); err != nil {
		return err
	}
	if err := c.noOpenRequest(p.ID); err != nil {
		return err
	}
	if kind == core.RequestSourceRepin && s.State != core.SourceChanged {
		return invalid("expect", "a source is re-pinned when its folder changed (state changed); this one is %s", s.State)
	}
	if s.Kind != core.SourceKindGit {
		if err := c.checkSourceRoot(s.Path, s.Canonical); err != nil {
			return err
		}
	}
	if s.Kind == core.SourceKindGit {
		if n, err := c.unpushedMerges(s.ID); err != nil {
			return err
		} else if n > 0 {
			return &Error{Code: CodeUnpushedWork, Message: "this git source has unpushed merged commits; push or resolve them before changing or clearing it"}
		}
	}
	trees, err := c.placeFree(s, a.Abandon)
	if err != nil {
		return err
	}
	args := SourceRequestArgs{SourceArgs: seam.SourceArgs{Kind: s.Kind, Source: s.ID, Path: s.Path, Mode: s.Mode, Base: s.Base, Main: s.Path, Trees: trees},
		Project: p.ID, Expect: a.Expect, Merge: s.MergePolicy, Push: s.PushPolicy, Abandon: trees, ByInstallAdmin: c.installAdmin}
	return c.askSource(p.ID, kind, args)
}

// askSource writes a source_* request; the change's answer is its id.
func (c *cx) askSource(projectID, kind string, args SourceRequestArgs) error {
	q, err := askHost(c.ctx, c.tx, c.at, c.actor.UserID, c.ws, projectID, kind, args)
	if err != nil {
		return err
	}
	c.ref, c.key = q.ID, "request"
	return nil
}

// sourceCheck is project.source.check: the holder is asked to check the
// source again.
func sourceCheck(c *cx, a sourceCheckArgs) error {
	_, s, there, err := c.personAdmin(a.Project)
	if err != nil {
		return err
	}
	if !there {
		return notFound("source", a.Project)
	}
	if a.Expect == nil {
		return invalid("expect", "say which source: {id, rev}")
	}
	if err := c.expected(a.Expect, s, there); err != nil {
		return err
	}
	return c.sourceUpdated(s, map[string]any{"asked_seq": s.AskedSeq + 1})
}

// sourceUpdated writes set on s, with the feed's event.
func (c *cx) sourceUpdated(s core.ProjectSource, set map[string]any) error {
	seq := c.tx.NextSeq()
	set["updated_seq"] = seq
	if _, err := c.tx.Update(c.ctx, "project_sources", set, store.Eq("id", s.ID)); err != nil {
		return err
	}
	if err := c.tx.Get(c.ctx, &s, store.Eq("id", s.ID)); err != nil {
		return err
	}
	c.ref, c.key = s.ID, "source"
	return c.sourceEvent(seq, "project_source.updated", s)
}

// sourceEvent emits a source's event with its projection, as every
// reader of the project may see it.
func (c *cx) sourceEvent(seq int64, typ string, s core.ProjectSource) error {
	hold, err := heldBy(c.ctx, c.tx.Install())
	if err != nil {
		return err
	}
	v := ViewSource(s, hold.Binding, false)
	if s.Kind == core.SourceKindGit {
		var sg core.SourceGit
		if there, err := store.Find(c.ctx, c.tx, &sg, store.Eq("source_id", s.ID)); err != nil {
			return err
		} else if there {
			v.URL, v.Subfolder = sg.URL, sg.Subfolder
		}
	}
	return c.emit(event{seq: seq, typ: typ, entity: "project_source", entityID: s.ID, place: inProject(s.ProjectID),
		data: core.EventData{Row: v}})
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ReadSource is GET /projects/{p}/source's: the live source, the newest
// request, what uses it, and its trees.
type ReadSource struct {
	Source    *SourceView        `json:"source"`
	Request   *HostRequestView   `json:"request,omitempty"`
	InUse     store.InUse        `json:"in_use"`
	Worktrees []SourceTreeView   `json:"worktrees"`
	Raw       core.ProjectSource `json:"-"`
}

// SourceTreeView is one of a source's trees as its page lists it.
type SourceTreeView struct {
	ID         string `json:"id"`
	TaskKey    string `json:"task_key,omitempty"`
	EndState   string `json:"end_state,omitempty"`
	Disk       string `json:"disk"`
	Generation int    `json:"generation"`
	Foreign    bool   `json:"foreign"`
	Branch     string `json:"branch"`
	Base       string `json:"base"`
	UpdatedSeq int64  `json:"updated_seq"`
}

// ReadProjectSource reads a project's source for its page; admin adds
// what only its admins see, installAdmin adds outside_roots.
func (e *Engine) ReadProjectSource(ctx context.Context, workspaceID, projectID string, admin, installAdmin bool, reads func(projectID string) bool) (ReadSource, error) {
	out := ReadSource{Worktrees: []SourceTreeView{}}
	db, in := e.st.In(workspaceID), e.st.Install()
	err := func() error {
		hold, err := heldBy(ctx, in)
		if err != nil {
			return err
		}
		var s core.ProjectSource
		there, err := store.Find(ctx, db, &s, store.Eq("project_id", projectID), store.Null("retired_at"))
		if err != nil {
			return err
		}
		if q, ok, err := in.ProjectRequest(ctx, projectID); err != nil {
			return err
		} else if ok {
			v := ViewRequestFor(asOf(q, hold.Binding), admin)
			out.Request = &v
		}
		if !there {
			return nil
		}
		v, err := SourceFor(ctx, db, s, hold.Binding, admin, installAdmin, reads)
		if err != nil {
			return err
		}
		out.Source, out.Raw = &v, s
		var trees []core.Worktree
		if err := db.List(ctx, &trees, store.Q{Where: []store.Cond{store.Eq("source_id", s.ID)}, Order: "-created_at", Limit: 200}); err != nil {
			return err
		}
		var live, taskIDs []string
		for _, t := range trees {
			if t.Live() {
				live = append(live, t.ID)
			}
			if t.TaskID != "" {
				taskIDs = append(taskIDs, t.TaskID)
			}
		}
		tasks, err := store.ListIn[core.Task](ctx, db, "id", taskIDs)
		if err != nil {
			return err
		}
		// A tree's task and branch (which names the task) only for a
		// reader of the task's project as it is now: a task moved to
		// another project is that one's (A8).
		keys := map[string]string{}
		for _, t := range tasks {
			if reads == nil || reads(t.ProjectID) {
				keys[t.ID] = t.Key
			}
		}
		for _, t := range trees {
			v := SourceTreeView{ID: t.ID, TaskKey: keys[t.TaskID], EndState: t.EndState, Disk: t.Disk,
				Generation: t.Generation, Foreign: t.Binding != hold.Binding, Base: t.Base, UpdatedSeq: t.UpdatedSeq}
			if v.TaskKey != "" {
				v.Branch = t.Branch
			}
			out.Worktrees = append(out.Worktrees, v)
		}
		out.InUse, err = in.InUse(ctx, hold.Binding, s.ID, live)
		return err
	}()
	return out, err
}
