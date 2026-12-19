// attachment.*: files in threads: on tasks, chats' messages, comments,
// decisions and pages.

package engine

import (
	"context"
	"encoding/json"
	"errors"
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
	// What the file is shown on: a task, a chat (on a message of it only),
	// a page; or a message, a decision or an option, which say their
	// thread themselves.
	Task     string `json:"task"`
	Chat     string `json:"chat"`
	Message  string `json:"message"`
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
	if own && !c.system {
		if c.run != nil {
			if own, err = c.runMayShow(f.ID); err != nil {
				return f, err
			}
		} else {
			var atts []core.Attachment
			if err := c.tx.List(c.ctx, &atts, store.Where(store.Eq("file_id", f.ID))); err != nil {
				return f, err
			}
			// An uploader who lost access to a private page or an agent outside
			// a run may not re-attach a file from a hidden page or private chat.
			if len(atts) > 0 && (FileOnHiddenPage(c.ctx, c.tx, atts, c.actor.UserID) ||
				FileOnHiddenChat(c.ctx, c.tx, atts, c.actor.UserID, "")) {
				own = false
			}
		}
	}
	may := c.system || own || c.templateFiles[f.ID]
	if !may && c.actor.Role.AtLeast(core.RoleAdmin) && c.scope.Projects == nil {
		var atts []core.Attachment
		if err := c.tx.List(c.ctx, &atts, store.Where(store.Eq("file_id", f.ID))); err != nil {
			return f, err
		}
		var runThread core.ThreadID
		if c.run != nil {
			runThread = c.run.ThreadID
		}
		may = !FileOnHiddenPage(c.ctx, c.tx, atts, c.actor.UserID) &&
			!FileOnHiddenChat(c.ctx, c.tx, atts, c.actor.UserID, runThread)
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

// attach links an uploaded file (see attachable for which files) into
// the thread on says, on the anchor it says, if any.
func (c *cx) attach(a attachArgs, on core.Attachment) (core.Attachment, error) {
	var at core.Attachment
	aid, err := c.claimID("attachments.id", "attachment", a.ID)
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
	rk, err := nextRank[core.Attachment](c, store.Eq("thread_id", on.ThreadID))
	if err != nil {
		return at, err
	}
	at = core.Attachment{ID: aid, WorkspaceID: c.ws, FileID: f.ID, ThreadID: on.ThreadID, MessageID: on.MessageID, DecisionID: on.DecisionID, OptionID: on.OptionID,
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

// oneFileOwner refuses a file named on more than one owner (task, chat,
// doc), or on a message and a decision or option at once: it is shown in
// one place (5.1).
func oneFileOwner(a attachArgs) error {
	var named []string
	for _, o := range []struct{ field, ref string }{{"task", a.Task}, {"chat", a.Chat}, {"doc", a.Doc}} {
		if o.ref != "" {
			named = append(named, o.field)
		}
	}
	if len(named) > 1 {
		return invalid(named[1], "a file is shown in one place: give one of task, chat or doc, not %s", strings.Join(named, " and "))
	}
	if a.Message != "" && (a.Decision != "" || a.Option != "") {
		return invalid("message", "a file is on a message, a decision or an option: give one")
	}
	return nil
}

// attachmentAdd attaches an uploaded file to an option, a decision, a
// comment, a page or a task. An anchor (comment, decision, option) says
// its thread; an owner named with it must be that thread's. In a chat a
// file is on a message.
func attachmentAdd(c *cx, a attachArgs) error {
	if err := oneFileOwner(a); err != nil {
		return err
	}
	var on core.Attachment
	field := ""
	switch {
	case a.Option != "":
		o, err := loadLive[core.Option](c, "option", "option", a.Option)
		if err != nil {
			return err
		}
		d, err := loadLive[core.Decision](c, "decision", "option", o.DecisionID)
		if err != nil {
			return err
		}
		if a.Decision != "" {
			named, err := loadLive[core.Decision](c, "decision", "decision", a.Decision)
			if err != nil {
				return err
			}
			if named.ID != d.ID {
				return invalid("option", "that option is another decision's: give the option alone")
			}
		}
		on.ThreadID, on.DecisionID, on.OptionID, field = d.ThreadID, d.ID, o.ID, "option"
	case a.Decision != "":
		d, err := loadLive[core.Decision](c, "decision", "decision", a.Decision)
		if err != nil {
			return err
		}
		on.ThreadID, on.DecisionID, field = d.ThreadID, d.ID, "decision"
	case a.Message != "":
		cm, err := loadLive[core.Message](c, "message", "message", a.Message)
		if err != nil {
			return err
		}
		on.ThreadID, on.MessageID, field = cm.ThreadID, cm.ID, "message"
	}
	var o owner
	var err error
	switch {
	case a.Task != "":
		var t core.Task
		t, err = c.task("task", a.Task)
		o = owner{kind: core.ThreadTask, work: TaskWork(t)}
	case a.Chat != "":
		var ch core.Chat
		ch, err = c.liveChat("chat", a.Chat)
		o = owner{kind: core.ThreadChat, work: ChatWork(ch)}
	case a.Doc != "":
		var d core.Doc
		d, err = c.loadDoc("doc", a.Doc)
		o = owner{kind: core.ThreadDoc, doc: d}
	case on.ThreadID != "":
		o, err = c.readableOwner(field, map[string]string{"option": a.Option, "decision": a.Decision, "message": a.Message}[field], on.ThreadID)
	default:
		return invalid("task", "say what the file is shown on: task, chat, message, decision, option or doc")
	}
	if err != nil {
		return err
	}
	if on.ThreadID != "" && on.ThreadID != o.thread() {
		e := notFound(field, map[string]string{"option": a.Option, "decision": a.Decision, "message": a.Message}[field])
		e.Field = field
		return e
	}
	if o.kind == core.ThreadChat && on.ThreadID == "" {
		return invalid("chat", "a file in a chat is on a message: attach it to one (quadit comment %s ... file=PATH)", o.work.Key)
	}
	on.ThreadID = o.thread()
	at, err := c.attach(a, on)
	if err != nil {
		return err
	}
	seq := c.tx.NextSeq()
	c.ref = at.ID
	if o.kind == core.ThreadTask || o.kind == core.ThreadChat {
		if err := c.touchWork(o.work, seq); err != nil {
			return err
		}
	}
	return c.emit(event{seq: seq, typ: "attachment.created", entity: "attachment", entityID: at.ID, place: o.place(), audience: o.audience(), data: core.EventData{Row: at, Key: o.key()}})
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
		o, err := c.ownerOf(a.ThreadID)
		if err != nil {
			return false, err
		}
		projectID := ""
		switch o.kind {
		case core.ThreadTask, core.ThreadChat:
			projectID = o.work.ProjectID
		case core.ThreadEpic:
			projectID = o.epic.ProjectID
		case core.ThreadDoc:
			projectID = o.doc.ProjectID
		}
		if !c.reaches(o) {
			continue
		}
		if o.kind == core.ThreadChat {
			if projectID == "" || c.reach.MayRead(projectID) {
				return true, nil
			}
			continue
		}
		if projectID == "" || c.reach.MayRead(projectID) {
			return true, nil
		}
	}
	return false, nil
}

// placeOf is where the events of an attachment belong: its thread's
// owner, with that owner's audience (a private page's) and key.
func (c *cx) placeOf(at core.Attachment) (owner, error) {
	return c.ownerInReach(at.ThreadID, "attachment", at.ID)
}

// attachmentRemove puts an attachment in the trash; its file stays until the
// trash is purged.
func attachmentRemove(c *cx, a idArgs) error {
	at, err := loadLive[core.Attachment](c, "attachment", "id", a.ID)
	if err != nil {
		return err
	}
	// Out of reach is as not there, before anything is said of it.
	o, err := c.placeOf(at)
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
	return c.trash(target{table: "attachments", entity: "attachment", id: at.ID, place: o.place(), audience: o.audience()})
}

// attachmentRestore puts a removed file back where it was, within the 30
// days its trash is kept.
func attachmentRestore(c *cx, a idArgs) error {
	var at core.Attachment
	if a.ID == "" {
		return invalid("id", "id is required")
	}
	if err := c.tx.Get(c.ctx, &at, store.Eq("id", a.ID)); err != nil {
		if e, ok := errors.AsType[*Error](missing(err, "attachment", a.ID)); ok {
			e.Field = "id"
			return e
		}
		return err
	}
	// Out of reach is as not there, before anything is said of it.
	o, err := c.placeOf(at)
	if err != nil {
		return err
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
	if o.kind == core.ThreadTask || o.kind == core.ThreadChat {
		if err := c.touchWork(o.work, seq); err != nil {
			return err
		}
	}
	return c.emit(event{seq: seq, typ: "attachment.restored", entity: "attachment", entityID: at.ID, place: o.place(), audience: o.audience(), data: core.EventData{Row: at}})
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

// AttachmentPage finds the page an attachment is shown in: the page
// whose thread it is in (on the page itself, or on a comment of it).
// there is false when its thread is no page's, or the page is gone for
// good.
func AttachmentPage(ctx context.Context, db store.DB, a core.Attachment) (page core.Doc, there bool, err error) {
	there, err = store.Find(ctx, db, &page, store.Eq("thread_id", a.ThreadID))
	return page, there, err
}

// FileOnHiddenPage reports whether a file, by its attachments, is on a
// page the user cannot see, or on one that cannot be read.
func FileOnHiddenPage(ctx context.Context, db store.DB, atts []core.Attachment, userID string) bool {
	for _, a := range atts {
		d, there, err := AttachmentPage(ctx, db, a)
		if err != nil || (there && !CanSeeDoc(d, userID)) {
			return true // a page that cannot be read is taken to be one the user cannot see
		}
	}
	return false
}

// FileOnHiddenChat reports whether a file, by its attachments, is on a
// projectless chat the actor cannot see (C18b), or on one that cannot be read.
func FileOnHiddenChat(ctx context.Context, db store.DB, atts []core.Attachment, userID string, runThread core.ThreadID) bool {
	for _, a := range atts {
		var ch core.Chat
		there, err := store.Find(ctx, db, &ch, store.Eq("thread_id", a.ThreadID))
		if err != nil || (there && ch.ProjectID == "" && !OwnChat(userID, runThread, ch)) {
			return true
		}
	}
	return false
}
