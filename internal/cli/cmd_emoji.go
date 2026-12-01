// The emoji commands: the workspace's custom emoji, and adding one.

package cli

import (
	"fmt"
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
	fid, _, err := r.c.Upload(r.ctx, path)
	if err != nil {
		return err
	}
	return r.change("emoji.create", map[string]any{"name": name, "file": fid}, in.approval)
}
