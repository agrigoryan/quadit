// The file commands: attach and upload.

package cli

import (
	"fmt"
	"os"
	"strconv"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/plainjson"
)

// attach uploads files and attaches each to a task, or to the decision or
// option named with decision=ID or option=ID. A dry run uploads nothing:
// it checks the files can be read and says where each would go. A chat's
// file goes on a message or a decision, never on the chat itself.
func (r *runner) attach(in input) error {
	_, onOption := in.f["option"]
	if _, onDecision := in.f["decision"]; ownerArg(in.pos[0]) == "chat" && !onOption && !onDecision {
		return fmt.Errorf("%s is a chat: a chat's file goes on a message, quadit comment %s \"…\" file=PATH", in.pos[0], in.pos[0])
	}
	if r.dry {
		if err := readable(in.pos[1:]); err != nil {
			return err
		}
		for _, p := range in.pos[1:] {
			fmt.Fprintf(r.out, "would upload %s and attach it to %s\n", p, in.pos[0])
		}
		return nil
	}
	for _, p := range in.pos[1:] {
		fid, furl, err := r.c.Upload(r.ctx, p)
		if err != nil {
			return err
		}
		a, err := argsFrom(in.f)
		if err != nil {
			return err
		}
		a["file"] = fid
		if _, on := a["option"]; !on {
			if _, on := a["decision"]; !on {
				a["task"] = in.pos[0]
			}
		}
		if err := r.change("attachment.add", a, in.approval); err != nil {
			return err
		}
		fmt.Fprintln(r.out, furl)
	}
	return nil
}

// upload sends files and prints where each one is. A dry run sends
// nothing: it checks the files can be read.
func (r *runner) upload(in input) error {
	if r.dry {
		if err := readable(in.pos); err != nil {
			return err
		}
		for _, p := range in.pos {
			fmt.Fprintf(r.out, "would upload %s\n", p)
		}
		return nil
	}
	for _, p := range in.pos {
		fid, furl, err := r.c.Upload(r.ctx, p)
		if err != nil {
			return err
		}
		if r.json {
			raw := plainjson.Marshal(map[string]string{"id": fid, "url": furl})
			fmt.Fprintln(r.out, string(raw))
			continue
		}
		fmt.Fprintf(r.out, "%s id=%s\n", furl, fid)
	}
	return nil
}

// uploads sends files and gives them back as the attachments of a new
// comment or task; given --id, a command sent again sends them under the
// same ids, so it is the same change. A dry run sends none and gives none
// back: it checks the files can be read and says each would be attached.
func (r *runner) uploads(paths []string) ([]map[string]any, error) {
	if r.dry {
		if err := readable(paths); err != nil {
			return nil, err
		}
		for _, p := range paths {
			fmt.Fprintf(r.out, "would upload and attach %s\n", p)
		}
		return nil, nil
	}
	ids := retryIDs{base: r.c.ChangeID}
	var out []map[string]any
	for i, p := range paths {
		fid, _, err := r.c.UploadAs(r.ctx, ids.uploadName(i), p)
		if err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"file": fid})
	}
	return out, nil
}

// readable says whether every file can be read, so that nothing is sent
// when one of them cannot.
func readable(paths []string) error {
	for _, p := range paths {
		h, err := os.Open(p)
		if err != nil {
			return fmt.Errorf("file %s: %w", p, err)
		}
		st, err := h.Stat()
		h.Close()
		if err != nil {
			return fmt.Errorf("file %s: %w", p, err)
		}
		if st.IsDir() {
			return fmt.Errorf("file %s is a folder", p)
		}
	}
	return nil
}

// retryIDs makes the ids of the parts of a write that sends files: their
// uploads, and the changes and rows made with them. Given --id (base), they
// all come from it, so the same command sent again, after an answer that
// was lost, uploads and makes nothing twice.
type retryIDs struct{ base string }

// make is the id of one part: a new one, or, given --id, the same one each
// time the same command is sent.
func (k retryIDs) make(parts ...string) string {
	if k.base == "" {
		return id.New()
	}
	return id.From(append([]string{k.base}, parts...)...)
}

// uploadName is the id of the i-th file's upload; empty lets the server
// make one.
func (k retryIDs) uploadName(i int) string {
	if k.base == "" {
		return ""
	}
	return k.make("file", strconv.Itoa(i))
}
