// emoji.create, emoji.delete and emoji.restore: the workspace's own emoji,
// and how an icon argument names one.

package engine

import (
	"regexp"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	// Anyone adds an emoji for everyone; the one who added it, or an admin,
	// takes it away or puts it back.
	register("emoji.create", core.RoleMember, emojiCreate)
	register("emoji.delete", core.RoleMember, emojiDelete)
	register("emoji.restore", core.RoleMember, emojiRestore)
}

// An emoji's name, kept in lower case, and what its image may be: a small
// picture a browser draws (no SVG, which can carry script).
var emojiNameRE = regexp.MustCompile(`^[a-z0-9_-]{1,40}$`)

const maxEmojiBytes = 512 << 10

var emojiTypes = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

type emojiCreateArgs struct {
	ID   string `json:"id"`
	Name string `json:"name" quadit:"required,handler"`
	File string `json:"file" quadit:"required,handler"`
}

// emojiCreate adds an emoji under a name that no other emoji out of the
// trash has, from an uploaded image of this workspace.
func emojiCreate(c *cx, a emojiCreateArgs) error {
	eid, err := c.claimID("id", "emoji", a.ID)
	if err != nil {
		return err
	}
	name := strings.ToLower(strings.Trim(strings.TrimSpace(a.Name), ":"))
	if !emojiNameRE.MatchString(name) {
		return invalid("name", "an emoji's name is 1 to 40 letters, digits, _ or -")
	}
	if err := c.emojiNameFree(name, ""); err != nil {
		return err
	}
	f, err := c.emojiFile(a.File)
	if err != nil {
		return err
	}
	// The upload read its size only if it decoded as a picture, whatever
	// type it was sent as: one that did not (an SVG sent as a PNG) is none.
	if !slices.Contains(emojiTypes, f.ContentType) || f.Width <= 0 || f.Height <= 0 {
		return invalid("file", "an emoji is a PNG, JPEG, GIF or WebP image; %s is not one", f.Name)
	}
	if f.Size > maxEmojiBytes {
		return invalid("file", "an emoji's image is at most %d KB; %s is %d KB", maxEmojiBytes>>10, f.Name, f.Size>>10)
	}
	seq := c.tx.NextSeq()
	e := core.CustomEmoji{ID: eid, WorkspaceID: c.ws, Name: name, FileID: f.ID, CreatedBy: c.actor.UserID, CreatedAt: c.at, UpdatedSeq: seq}
	if err := c.tx.Insert(c.ctx, e); err != nil {
		return alreadyInUse(err, "name", name)
	}
	return c.created(seq, "emoji", e.ID, inWorkspace(c.ws), e)
}

// emojiDelete puts an emoji in the trash. What shows it as an icon keeps
// the icon and falls back to its letters until it is put back.
func emojiDelete(c *cx, a idArgs) error {
	e, err := loadLive[core.CustomEmoji](c, "custom emoji", "id", a.ID)
	if err != nil {
		return err
	}
	if err := c.mayChangeEmoji(e); err != nil {
		return err
	}
	return c.trash(target{table: "custom_emoji", entity: "emoji", id: e.ID, place: inWorkspace(c.ws)})
}

// emojiRestore takes an emoji back out of the trash, unless another has
// taken its name meanwhile.
func emojiRestore(c *cx, a idArgs) error {
	e, err := loadAny[core.CustomEmoji](c, "custom emoji", "id", a.ID)
	if err != nil {
		return err
	}
	c.ref = e.ID
	if e.DeletedAt == 0 {
		return nil // not in the trash: nothing to do
	}
	if err := c.mayChangeEmoji(e); err != nil {
		return err
	}
	if err := c.emojiNameFree(e.Name, e.ID); err != nil {
		return err
	}
	return c.untrash(target{table: "custom_emoji", entity: "emoji", id: e.ID, place: inWorkspace(c.ws)})
}

// emojiFile finds, by its id, the file an emoji is to show: one the actor
// uploaded, ready, and shown nowhere else. An emoji's image is every
// member's, so it may not be a file someone else put on a private page, a
// task of a project some may not read, or anywhere at all.
func (c *cx) emojiFile(ref string) (core.File, error) {
	var f core.File
	if ref == "" {
		return f, invalid("file", "file is required")
	}
	there, err := store.Find(c.ctx, c.tx, &f, store.Eq("id", ref), store.Live)
	if err != nil {
		return f, err
	}
	if !there || f.UploadedBy != c.actor.UserID {
		e := notFound("upload of yours", ref)
		e.Field = "file"
		return f, e
	}
	if f.State != core.FileReady {
		return f, conflictErr("file %s is still uploading", f.Name)
	}
	if n, err := c.tx.Count(c.ctx, "attachments", store.Eq("file_id", f.ID)); err != nil {
		return f, err
	} else if n > 0 {
		return f, invalid("file", "%s is shown elsewhere already; upload the image again to make an emoji of it", f.Name)
	}
	return f, nil
}

func (c *cx) mayChangeEmoji(e core.CustomEmoji) error {
	if e.CreatedBy != c.actor.UserID && !c.actor.Role.AtLeast(core.RoleAdmin) {
		return forbidden("only the one who added an emoji, or an admin, can take it away or put it back")
	}
	return nil
}

// emojiNameFree refuses a name another emoji out of the trash has (except
// the one being put back, self).
func (c *cx) emojiNameFree(name, self string) error {
	var other core.CustomEmoji
	there, err := store.Find(c.ctx, c.tx, &other, store.Eq("name", name), store.Live)
	if err != nil {
		return err
	}
	if there && other.ID != self {
		return conflictErr("there is already an emoji called :%s:", name)
	}
	return nil
}

// icon reads an icon argument as it is kept: an emoji or other short text
// as it was sent, and a custom emoji as core.CustomEmojiIcon and its id,
// named by that or by its name between colons (":rocket-cat:"). A custom
// emoji must be one of this workspace's, out of the trash.
func (c *cx) icon(field, value string) (string, error) {
	value = strings.TrimSpace(value)
	ref, custom := strings.CutPrefix(value, core.CustomEmojiIcon)
	byName := len(value) > 2 && strings.HasPrefix(value, ":") && strings.HasSuffix(value, ":")
	if !custom && !byName {
		return value, nil
	}
	cond := store.Eq("id", ref)
	if byName {
		ref = strings.ToLower(strings.Trim(value, ":"))
		cond = store.Eq("name", ref)
	}
	var e core.CustomEmoji
	there, err := store.Find(c.ctx, c.tx, &e, cond, store.Live)
	if err != nil {
		return "", err
	}
	if !there {
		return "", invalid(field, "there is no custom emoji %q in this workspace", value)
	}
	return core.CustomEmojiIcon + e.ID, nil
}

// iconArg is icon for an argument that may be left out or cleared, read
// only when it changes the icon kept now (current): an icon whose emoji has
// gone to the trash since does not stop the rest of an edit sent with it.
func (c *cx) iconArg(field string, o *Opt[string], current string) error {
	if !o.Set || o.Null || o.V == current {
		return nil
	}
	v, err := c.icon(field, o.V)
	o.V = v
	return err
}
