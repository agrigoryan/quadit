// attachment.*: files on tasks, comments, decisions and pages.

package engine

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("attachment.add", core.RoleMember, attachmentAdd)
	register("attachment.remove", core.RoleMember, attachmentRemove)
	register("attachment.restore", core.RoleMember, attachmentRestore)
}

type attachArgs struct {
	ID      string `json:"id"`
	File    string `json:"file" quadit:"required,handler"`
	Role    string `json:"role"` // "", before, after
	Caption string `json:"caption"`
	// One of these says what the file is shown on.
	Task     string `json:"task"`
	Comment  string `json:"comment"`
	Decision string `json:"decision"`
	Option   string `json:"option"`
	Doc      string `json:"doc"`
}

// attachable finds, by its id, a ready file the actor may show somewhere
// new. Attaching shows a file to whoever may see where it goes, so a file id
// learned elsewhere (one on a private page, or on a task of a project some
// may not read) is not a way to pass it on: the file must be the actor's
// own upload, or one a template holds (c.templateFiles), or the actor sees
// every file already (an admin limited to no projects) and it is on no page
// hidden from them. Any other is answered as not there.
func (c *cx) attachable(ref string) (core.File, error) {
	f, err := loadLive[core.File](c, "file", "file", ref)
	if err != nil {
		return f, err
	}
	own := f.UploadedBy == c.actor.UserID
	if own && c.run != nil && !c.system {
		if own, err = c.runMayShow(f.ID); err != nil {
			return f, err
		}
	}
	may := c.system || own || c.templateFiles[f.ID]
	if !may && c.actor.Role.AtLeast(core.RoleAdmin) && c.scope.Projects == nil {
		var atts []core.Attachment
		if err := c.tx.List(c.ctx, &atts, store.Where(store.Eq("file_id", f.ID))); err != nil {
			return f, err
		}
		may = !FileOnHiddenPage(c.ctx, c.tx, atts, c.actor.UserID)
	}
	if !may {
		e := notFound("upload of yours", ref)
		e.Field = "file"
		return f, e
	}
	if f.State != core.FileReady {
		return f, conflictErr("file %s is still uploading", f.Name)
	}
	return f, nil
}

// attach links an uploaded file to a subject (see attachable for which
// files). task may be zero for docs.
func (c *cx) attach(a attachArgs, subjectType, subjectID string, t core.Task) (core.Attachment, error) {
	var at core.Attachment
	aid, err := newID("attachments.id", a.ID)
	if err != nil {
		return at, err
	}
	f, err := c.attachable(a.File)
	if err != nil {
		return at, err
	}
	if !slices.Contains([]string{"", "before", "after"}, a.Role) {
		return at, oneOf("role", "role", a.Role, []string{"before", "after"})
	}
	rk, err := nextRank[core.Attachment](c, store.Eq("subject_id", subjectID))
	if err != nil {
		return at, err
	}
	at = core.Attachment{ID: aid, WorkspaceID: c.ws, FileID: f.ID, SubjectType: subjectType, SubjectID: subjectID, TaskID: t.ID,
		Role: a.Role, Caption: a.Caption, Rank: rk, CreatedBy: c.actor.UserID, CreatedAt: c.at}
	if err := c.tx.Insert(c.ctx, at); err != nil {
		return at, alreadyInUse(err, "id", aid)
	}
	// The event carries the file with where to fetch it, so a client can
	// show it without asking.
	f.URL = "/f/" + f.ID + "/" + url.PathEscape(f.Name)
	if f.PreviewKey != "" {
		f.PreviewURL = "/f/" + f.ID + "/preview"
	}
	at.File = &f
	return at, nil
}

// attachmentAdd attaches an uploaded file to an option, a decision, a
// comment, a page or a task.
func attachmentAdd(c *cx, a attachArgs) error {
	var t core.Task
	var subjectType, subjectID string
	var err error
	switch {
	case a.Option != "":
		o, err := loadLive[core.Option](c, "option", "option", a.Option)
		if err != nil {
			return err
		}
		decision, err := loadLive[core.Decision](c, "decision", "option", o.DecisionID)
		if err != nil {
			return err
		}
		subjectType, subjectID, a.Task = "decision_option", o.ID, decision.TaskID
	case a.Decision != "":
		decision, err := loadLive[core.Decision](c, "decision", "decision", a.Decision)
		if err != nil {
			return err
		}
		subjectType, subjectID, a.Task = "decision", decision.ID, decision.TaskID
	case a.Comment != "":
		cm, err := loadLive[core.Comment](c, "comment", "comment", a.Comment)
		if err != nil {
			return err
		}
		if cm.DocID != "" {
			// A comment on a page someone else keeps private is not there.
			if _, err := c.loadDoc("comment", cm.DocID); err != nil {
				return err
			}
		}
		subjectType, subjectID, a.Task = "comment", cm.ID, cm.TaskID
	case a.Doc != "":
		doc, err := c.loadDoc("doc", a.Doc)
		if err != nil {
			return err
		}
		subjectType, subjectID = "doc", doc.ID
	case a.Task != "":
	default:
		return invalid("task", "say what the file is shown on: task, comment, decision, option or doc")
	}
	if a.Task != "" {
		if t, err = c.task("task", a.Task); err != nil {
			return err
		}
		if subjectType == "" {
			subjectType, subjectID = "task", t.ID
		}
	}
	at, err := c.attach(a, subjectType, subjectID, t)
	if err != nil {
		return err
	}
	seq := c.tx.NextSeq()
	c.ref = at.ID
	if t.ID != "" {
		if err := c.touchTask(t.ID, seq); err != nil {
			return err
		}
		return c.emit(event{seq: seq, typ: "attachment.created", entity: "attachment", entityID: at.ID, place: inTask(t), data: core.EventData{Row: at, Key: &t.Key}})
	}
	where, audience, err := c.placeOf(at)
	if err != nil {
		return err
	}
	return c.emit(event{seq: seq, typ: "attachment.created", entity: "attachment", entityID: at.ID, place: where, audience: audience, data: core.EventData{Row: at}})
}

// runMayShow says whether a run may show its agent's upload fileID
// somewhere new: while it is shown nowhere yet, or once it is shown (or
// was) on a task or a page the run may read. The agent's upload in a run
// for someone else, shown out of this run's reach, is not this run's to
// pass on.
func (c *cx) runMayShow(fileID string) (bool, error) {
	var atts []core.Attachment
	if err := c.tx.List(c.ctx, &atts, store.Where(store.Eq("file_id", fileID))); err != nil {
		return false, err
	}
	if len(atts) == 0 {
		return true, nil
	}
	for _, a := range atts {
		if a.TaskID != "" {
			var t core.Task
			there, err := store.Find(c.ctx, c.tx, &t, store.Eq("id", a.TaskID))
			if err != nil {
				return false, err
			}
			if there && c.reach.MayRead(t.ProjectID) {
				return true, nil
			}
			continue
		}
		d, there, err := AttachmentPage(c.ctx, c.tx, a)
		if err != nil {
			return false, err
		}
		if there && d.ProjectID != "" && c.reach.MayRead(d.ProjectID) {
			return true, nil
		}
	}
	return false, nil
}

// placeOf is where the events of an attachment on no task belong: the epic
// of the comment it is on, or the page it is shown on (the page itself, or
// the page of the comment it is on), and then only those who may see the
// page (audience) see them.
func (c *cx) placeOf(at core.Attachment) (where place, audience string, err error) {
	docID := at.SubjectID
	if at.SubjectType == "comment" {
		var cm core.Comment
		if err := c.tx.Get(c.ctx, &cm, store.Eq("id", at.SubjectID)); err != nil {
			return where, "", err
		}
		if cm.EpicID != "" {
			var e core.Epic
			err := c.tx.Get(c.ctx, &e, store.Eq("id", cm.EpicID))
			return inEpic(e), "", err
		}
		docID = cm.DocID
	}
	var d core.Doc
	if err := c.tx.Get(c.ctx, &d, store.Eq("id", docID)); err != nil {
		return where, "", err
	}
	return inDoc(d), docAudience(d), nil
}

// attachmentRemove puts an attachment in the trash; its file stays until the
// trash is purged.
func attachmentRemove(c *cx, a idArgs) error {
	at, err := loadLive[core.Attachment](c, "attachment", "id", a.ID)
	if err != nil {
		return err
	}
	if at.CreatedBy != c.actor.UserID && !c.actor.Role.AtLeast(core.RoleAdmin) {
		return forbidden("only the one who attached a file, or an admin, can remove it")
	}
	// A file nothing shows any more goes to the trash with its last use; an
	// emoji's image is shown wherever the emoji is an icon.
	if shown, err := c.fileUses(at.FileID); err != nil {
		return err
	} else if shown <= 1 {
		if _, err := c.tx.Update(c.ctx, "files", map[string]any{"deleted_at": c.at}, store.Eq("id", at.FileID)); err != nil {
			return err
		}
	}
	if at.TaskID != "" {
		var t core.Task
		if err := c.tx.Get(c.ctx, &t, store.Eq("id", at.TaskID)); err != nil {
			return err
		}
		return c.trash(target{table: "attachments", entity: "attachment", id: at.ID, place: inTask(t)})
	}
	where, audience, err := c.placeOf(at)
	if err != nil {
		return err
	}
	return c.trash(target{table: "attachments", entity: "attachment", id: at.ID, place: where, audience: audience})
}

// attachmentRestore puts a removed file back where it was, within the 30
// days its trash is kept.
func attachmentRestore(c *cx, a idArgs) error {
	var at core.Attachment
	if a.ID == "" {
		return invalid("id", "id is required")
	}
	if err := c.tx.Get(c.ctx, &at, store.Eq("id", a.ID)); err != nil {
		return missing(err, "attachment", a.ID)
	}
	c.ref = at.ID
	if at.DeletedAt == 0 {
		return nil
	}
	if at.CreatedBy != c.actor.UserID && !c.actor.Role.AtLeast(core.RoleAdmin) {
		return forbidden("only the one who attached a file, or an admin, can put it back")
	}
	var f core.File
	ok, err := store.Find(c.ctx, c.tx, &f, store.Eq("id", at.FileID))
	if err != nil {
		return err
	}
	if !ok {
		return conflictErr("the file itself is gone for good; it was removed more than 30 days ago")
	}
	if f.DeletedAt != 0 {
		if _, err := c.tx.Update(c.ctx, "files", map[string]any{"deleted_at": int64(0)}, store.Eq("id", f.ID)); err != nil {
			return err
		}
		f.DeletedAt = 0
	}
	seq := c.tx.NextSeq()
	set := map[string]any{"deleted_at": int64(0)}
	if tb, ok := store.TableNamed("attachments"); ok {
		if _, has := tb.Type.FieldByName("UpdatedSeq"); has {
			set["updated_seq"] = seq
		}
	}
	if _, err := c.tx.Update(c.ctx, "attachments", set, store.Eq("id", at.ID)); err != nil {
		return err
	}
	at.DeletedAt, at.File = 0, &f
	var where place
	var audience string
	if at.TaskID != "" {
		var t core.Task
		if err := c.tx.Get(c.ctx, &t, store.Eq("id", at.TaskID)); err != nil {
			return err
		}
		where = inTask(t)
		if err := c.touchTask(t.ID, seq); err != nil {
			return err
		}
	} else if where, audience, err = c.placeOf(at); err != nil {
		return err
	}
	return c.emit(event{seq: seq, typ: "attachment.restored", entity: "attachment", entityID: at.ID, place: where, audience: audience, data: core.EventData{Row: at}})
}

// fileUses counts where a file is shown: its attachments out of the
// trash, and the emoji whose image it is and the templates that hold it,
// out of the trash or in it (one can be put back).
func (c *cx) fileUses(fileID string) (int, error) {
	attached, err := c.tx.Count(c.ctx, "attachments", store.Eq("file_id", fileID), store.Live)
	if err != nil {
		return 0, err
	}
	emoji, err := c.tx.Count(c.ctx, "custom_emoji", store.Eq("file_id", fileID))
	if err != nil {
		return 0, err
	}
	held, err := c.templatesHolding(fileID)
	return attached + emoji + held, err
}

// templatesHolding counts the templates, in the trash too (they can be put
// back), whose preset shows the file: whoever uses one attaches it. A
// preset written before files were kept by id may name it by its name, or
// by its id in other case: either holds it.
func (c *cx) templatesHolding(fileID string) (int, error) {
	var tps []core.Template
	if err := c.tx.List(c.ctx, &tps, store.Where(store.NotNull("preset"))); err != nil {
		return 0, err
	}
	if len(tps) == 0 {
		return 0, nil
	}
	var f core.File
	if _, err := store.Find(c.ctx, c.tx, &f, store.Eq("id", fileID)); err != nil {
		return 0, err
	}
	n := 0
	for _, tp := range tps {
		var ps Preset
		if json.Unmarshal(tp.Preset, &ps) != nil {
			continue
		}
		for ref := range ps.files() {
			if strings.EqualFold(ref, fileID) || f.Name != "" && strings.EqualFold(ref, f.Name) {
				n++
				break
			}
		}
	}
	return n, nil
}

// AttachmentPage finds the page an attachment on no task is shown on: the
// page itself, or the page of the comment it is on. there is false when it
// is on neither, or the page is gone for good.
func AttachmentPage(ctx context.Context, db store.DB, a core.Attachment) (page core.Doc, there bool, err error) {
	pageID := a.SubjectID
	if a.SubjectType == "comment" {
		var comment core.Comment
		if there, err := store.Find(ctx, db, &comment, store.Eq("id", a.SubjectID)); err != nil || !there {
			return page, false, err
		}
		pageID = comment.DocID
	}
	if pageID == "" {
		return page, false, nil
	}
	there, err = store.Find(ctx, db, &page, store.Eq("id", pageID))
	return page, there, err
}

// FileOnHiddenPage reports whether a file, by its attachments, is on a
// page the user cannot see, or on one that cannot be read.
func FileOnHiddenPage(ctx context.Context, db store.DB, atts []core.Attachment, userID string) bool {
	for _, a := range atts {
		if a.TaskID == "" && a.SubjectID != "" {
			d, there, err := AttachmentPage(ctx, db, a)
			if err != nil || (there && !CanSeeDoc(d, userID)) {
				return true // a page that cannot be read is taken to be one the user cannot see
			}
		}
	}
	return false
}
