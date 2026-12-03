// source.*: the repositories pages are mirrored from.

package engine

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/gitremote"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("source.create", core.RoleAdmin, sourceCreate)
	register("source.update", core.RoleAdmin, sourceUpdate)
	register("source.delete", core.RoleAdmin, sourceDelete)
}

type sourceArgs struct {
	ID string `json:"id"`
	// Root is the page the repository's files appear under. Leave it out on
	// create to have one made, named by Title.
	Root  string `json:"root"`
	Title string `json:"title"`
	// Repo is an https or ssh address git can clone; an install admin may
	// also give a path on the server, or a host on a private network.
	Repo   Opt[string] `json:"repo"`
	Branch Opt[string] `json:"branch"`
	Subdir Opt[string] `json:"subdir"`
	// Authority says who wins when a file and its page both changed since
	// the last sync: repo (default) or pages.
	Authority Opt[string] `json:"authority"`
	// WriteMode says what happens to page edits: commit (default) pushes
	// them to the branch, propose pushes them to a side branch for review,
	// none leaves the repository alone (pages are read-only).
	WriteMode Opt[string] `json:"write_mode"`
}

var (
	authorities = []string{core.AuthorityRepo, core.AuthorityPages}
	writeModes  = []string{core.WriteCommit, core.WritePropose, core.WriteNone}
)

// sourceCreate adds a repository whose files are mirrored as pages.
func sourceCreate(c *cx, a sourceArgs) error {
	sid, err := newID("id", a.ID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(a.Repo.V) == "" {
		return invalid("repo", "give the repository: an https or ssh address git can clone")
	}
	a.Subdir.V = strings.Trim(a.Subdir.V, "/") // checked as it is stored: /-docs is kept as -docs
	if err := checkSubdir(a.Subdir.V); err != nil {
		return err
	}
	if err := checkBranch(a.Branch.V); err != nil {
		return err
	}
	reach, err := c.actorsReach()
	if err != nil {
		return err
	}
	if err := reach.Check(c.ctx, strings.TrimSpace(a.Repo.V)); err != nil {
		return invalid("repo", "%s", err)
	}
	src := core.DocSource{ID: sid, WorkspaceID: c.ws, Repo: strings.TrimSpace(a.Repo.V), Branch: a.Branch.V, Subdir: a.Subdir.V,
		Authority: cmp.Or(a.Authority.V, core.AuthorityRepo), WriteMode: cmp.Or(a.WriteMode.V, core.WriteCommit), CreatedBy: c.actor.UserID, CreatedAt: c.at}
	if !slices.Contains(authorities, src.Authority) {
		return oneOf("authority", "authority", src.Authority, authorities)
	}
	if !slices.Contains(writeModes, src.WriteMode) {
		return oneOf("write_mode", "write mode", src.WriteMode, writeModes)
	}
	if a.Root != "" {
		root, err := c.loadDoc("root", a.Root)
		if err != nil {
			return err
		}
		src.RootDocID = root.ID
	} else {
		title := a.Title
		if title == "" {
			title = strings.TrimSuffix(src.Repo[strings.LastIndexAny(src.Repo, "/:")+1:], ".git")
		}
		if err := c.applyNested("doc.create", docCreateArgs{Title: title, Icon: "git"}); err != nil {
			return err
		}
		src.RootDocID = c.subRef
	}
	seq := c.tx.NextSeq()
	src.UpdatedSeq = seq
	if err := c.tx.Insert(c.ctx, src); err != nil {
		return alreadyInUse(err, "id", sid)
	}
	if _, err := c.tx.Update(c.ctx, "docs", map[string]any{"source_id": src.ID}, store.Eq("id", src.RootDocID)); err != nil {
		return err
	}
	where, audience, err := c.sourceSeenBy(src)
	if err != nil {
		return err
	}
	c.ref = src.ID
	return c.emit(event{seq: seq, typ: "source.created", entity: "source", entityID: src.ID, place: where, audience: audience, data: core.EventData{Row: src}})
}

// sourceSeenBy is where a source's events go: in its root page, to those
// who may see that page (its owner alone when it is private, its project's
// members when it is in one), as the page's own events do. Its address and
// its pages are that page's.
func (c *cx) sourceSeenBy(src core.DocSource) (place, string, error) {
	var root core.Doc
	there, err := store.Find(c.ctx, c.tx, &root, store.Eq("id", src.RootDocID))
	if err != nil || !there {
		return place{scopeType: "doc", scopeID: src.RootDocID}, "", err
	}
	return inDoc(root), docAudience(root), nil
}

// sourceUpdate changes how a repository is mirrored. It refuses a new
// title or root: a source keeps the page it was made under, which
// doc.update renames.
func sourceUpdate(c *cx, a sourceArgs) error {
	src, err := loadLive[core.DocSource](c, "source", "id", a.ID)
	if err != nil {
		return err
	}
	if a.Title != "" || a.Root != "" {
		return invalid("title", "a source keeps the page it was made under; to rename that page use doc.update {\"id\": %q, \"title\": …}", src.RootDocID)
	}
	p := newPatch()
	was := src.Repo
	if err := p.name("repo", a.Repo, &src.Repo); err != nil {
		return err
	}
	if src.Repo != was {
		if err := c.checkNewRepo(src); err != nil {
			return err
		}
		// The old address may hold a token, from before those were refused.
		p.changes["repo"] = core.FieldChange{From: nullIfEmpty(core.ShownRepo(was)), To: nullIfEmpty(core.ShownRepo(src.Repo))}
	}
	if err := checkBranch(a.Branch.V); err != nil {
		return err
	}
	p.setText("branch", a.Branch, &src.Branch)
	if a.Subdir.Set {
		// Checked as it is stored: /-docs is kept as -docs.
		a.Subdir.V = strings.Trim(a.Subdir.V, "/")
		if err := checkSubdir(a.Subdir.V); err != nil {
			return err
		}
	}
	p.setText("subdir", a.Subdir, &src.Subdir)
	if a.Authority.Set {
		if !slices.Contains(authorities, a.Authority.V) {
			return oneOf("authority", "authority", a.Authority.V, authorities)
		}
		p.setText("authority", a.Authority, &src.Authority)
	}
	if a.WriteMode.Set {
		if !slices.Contains(writeModes, a.WriteMode.V) {
			return oneOf("write_mode", "write mode", a.WriteMode.V, writeModes)
		}
		p.setText("write_mode", a.WriteMode, &src.WriteMode)
	}
	where, audience, err := c.sourceSeenBy(src)
	if err != nil {
		return err
	}
	return c.save(p, target{table: "doc_sources", entity: "source", id: src.ID, place: where, audience: audience})
}

// sourceDelete stops mirroring a repository. The pages stay as ordinary pages.
func sourceDelete(c *cx, a idArgs) error {
	src, err := loadLive[core.DocSource](c, "source", "id", a.ID)
	if err != nil {
		return err
	}
	if _, err := c.tx.Update(c.ctx, "docs", map[string]any{"source_id": "", "source_path": "", "source_hash": ""}, store.Eq("source_id", src.ID)); err != nil {
		return err
	}
	where, audience, err := c.sourceSeenBy(src)
	if err != nil {
		return err
	}
	return c.trash(target{table: "doc_sources", entity: "source", id: src.ID, place: where, audience: audience})
}

// checkNewRepo refuses a source the repository address it now has, when it
// leads further than both the person changing it and the source's creator
// may reach: a sync reaches as far as its creator may (SourceReach), and a
// change of address does not reach further than whoever makes it.
func (c *cx) checkNewRepo(src core.DocSource) error {
	reach, err := c.actorsReach()
	if err != nil {
		return err
	}
	creators, err := c.e.SourceReach(c.ctx, c.tx, src.CreatedBy)
	if err != nil {
		return err
	}
	reach.Local = reach.Local && creators.Local
	if err := reach.Check(c.ctx, src.Repo); err != nil {
		return invalid("repo", "%s", err)
	}
	return nil
}

// SourceReach is how far the repository of a source set by the account
// userID may lead (package gitremote): anywhere the server's git can go
// for a person who runs the install and whose account is live, public
// addresses and the operator's private networks for anyone else. db is
// any that reads accounts; an account that cannot be read is an error.
func (e *Engine) SourceReach(ctx context.Context, db store.DB, userID string) (gitremote.Reach, error) {
	var u core.User
	there, err := store.Find(ctx, db, &u, store.Eq("id", userID), store.Live)
	if err != nil {
		return gitremote.Reach{}, err
	}
	return gitremote.Reach{Local: there && u.IsAdmin && u.Kind == core.KindPerson && u.DisabledAt == 0, Networks: e.PrivateNetworks}, nil
}

// actorsReach is how far the change's actor may have a source lead: as
// far as its account may (SourceReach) when the credential is an install
// admin's own and not narrowed (cx.installAdmin), public addresses
// otherwise.
func (c *cx) actorsReach() (gitremote.Reach, error) {
	if !c.installAdmin {
		return gitremote.Reach{Networks: c.e.PrivateNetworks}, nil
	}
	return c.e.SourceReach(c.ctx, c.tx, c.actor.UserID)
}

// checkSubdir keeps a source's folder inside its repository: no way up and
// out of it, nothing of git's own, and nothing git would read as an option.
func checkSubdir(dir string) error {
	if strings.HasPrefix(dir, "-") {
		return invalid("subdir", "the folder is a path inside the repository, such as docs; it cannot start with -")
	}
	for _, part := range strings.FieldsFunc(dir, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." || part == ".git" {
			return invalid("subdir", "the folder is a path inside the repository, such as docs or docs/handbook; %q leads out of it", dir)
		}
	}
	return nil
}

// checkBranch refuses a branch name git would read as an option.
func checkBranch(branch string) error {
	if strings.HasPrefix(branch, "-") {
		return invalid("branch", "a branch's name cannot start with -")
	}
	return nil
}

// BlankRepoTokens takes the tokens out of the addresses the stored events
// of repository sources tell (core.ShownRepo): those made before addresses
// with one were refused told them to the feed and to webhooks. Sources are
// few, and so are their events; it runs as the server starts. An event is
// not changed after it is written, so one read is one to write over.
func (e *Engine) BlankRepoTokens(ctx context.Context) error {
	var sources []core.DocSource
	if err := e.st.List(ctx, &sources, store.Q{}); err != nil || len(sources) == 0 {
		return err
	}
	ids := make([]string, len(sources))
	for i, src := range sources {
		ids[i] = src.ID
	}
	var events []core.Event
	if err := e.st.List(ctx, &events, store.Where(store.Eq("entity_type", "source"), store.In("entity_id", ids))); err != nil {
		return err
	}
	var errs []error
	for _, ev := range events {
		var data any
		if json.Unmarshal(ev.Data, &data) != nil {
			continue
		}
		shown, err := json.Marshal(shownRepos(data))
		if err != nil || bytes.Equal(shown, ev.Data) || !strings.Contains(string(ev.Data), "@") {
			continue
		}
		_, err = e.st.Update(ctx, "events", map[string]any{"data": json.RawMessage(shown)},
			store.Eq("workspace_id", ev.WorkspaceID), store.Eq("seq", ev.Seq))
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// shownRepos is a decoded JSON value with every string in it as
// core.ShownRepo shows it.
func shownRepos(v any) any {
	switch x := v.(type) {
	case string:
		return core.ShownRepo(x)
	case map[string]any:
		for k, e := range x {
			x[k] = shownRepos(e)
		}
	case []any:
		for i, e := range x {
			x[i] = shownRepos(e)
		}
	}
	return v
}
