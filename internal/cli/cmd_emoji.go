// The emoji commands: the workspace's custom emoji, and adding one.

package cli

import (
	"fmt"

	"github.com/agrigoryan/quadit/internal/id"
)

const emojiUsage = "emoji [add NAME FILE]"

// emoji lists the workspace's custom emoji, or, as "emoji add NAME FILE",
// uploads the image and makes an emoji of it, which a project, an epic or
// a page then takes as its icon by :NAME:. A file that is not a small
// picture is refused by the server once uploaded, in its words. A dry run sends nothing: it
// checks the file can be read.
func (r *runner) emoji(in input) error {
	if len(in.pos) == 0 {
		return r.printRead("/list/emoji", nil)
	}
	if in.pos[0] != "add" || len(in.pos) != 3 {
		return fmt.Errorf("usage: quadit %s", emojiUsage)
	}
	name, path := in.pos[1], in.pos[2]
	if r.dry {
		if err := readable([]string{path}); err != nil {
			return err
		}
		fmt.Fprintf(r.out, "would upload %s and add it as :%s:\n", path, name)
		return nil
	}
	// Given --id, the image goes up under an id made from it, so the same
	// command sent again sends the same change, of the same file, once.
	upload := ""
	if r.c.ChangeID != "" {
		upload = id.From(r.c.ChangeID, "emoji", "file")
	}
	fid, _, err := r.c.UploadAs(r.ctx, upload, path)
	if err != nil {
		return err
	}
	return r.change("emoji.create", map[string]any{"name": name, "file": fid}, in.approval)
}
