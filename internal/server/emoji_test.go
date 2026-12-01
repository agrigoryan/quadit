package server_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestACustomEmojiIsEveryMembersIcon: the image of one of the workspace's
// emoji is served to a member limited to one project, who did not upload
// it and sees it as that project's icon, and the emoji comes with their
// starting copy; once it is in the trash, its image is theirs no more.
func TestACustomEmojiIsEveryMembersIcon(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		narrow := oneProjectOnly(t, s)
		var picture bytes.Buffer
		if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
			t.Fatal(err)
		}
		var f struct{ ID string }
		s.call(t, s.owner, "", "POST", w+"/files?name=lion.png", picture.Bytes(), 201, &f)
		lion, _ := s.change(t, s.owner, "", "emoji.create", M{"name": "lion", "file": f.ID})["ref"].(string)
		s.change(t, s.owner, "", "project.update", M{"id": "SVA", "icon": ":lion:"})

		var starting struct {
			Emoji []struct {
				ID     string
				FileID string `json:"file_id"`
			}
			Projects []struct{ Key, Icon string }
		}
		s.call(t, nil, narrow, "GET", w+"/bootstrap", nil, 200, &starting)
		if len(starting.Emoji) != 1 || starting.Emoji[0].ID != lion || starting.Emoji[0].FileID != f.ID {
			t.Errorf("the starting copy has the emoji %+v", starting.Emoji)
		}
		if len(starting.Projects) != 1 || starting.Projects[0].Icon != "emoji:"+lion {
			t.Errorf("the starting copy has the projects %+v", starting.Projects)
		}
		if body := s.call(t, nil, narrow, "GET", "/f/"+f.ID+"/lion.png", nil, 200, nil); body != picture.String() {
			t.Errorf("the image is served as %d bytes", len(body))
		}

		s.change(t, s.owner, "", "emoji.delete", M{"id": lion})
		s.call(t, nil, narrow, "GET", "/f/"+f.ID+"/lion.png", nil, 404, nil)
	})
}

// TestAnEmojisImageIsAPictureWhateverItIsSentAs: an SVG uploaded as a PNG
// does not decode as a picture, so no emoji is made of it.
func TestAnEmojisImageIsAPictureWhateverItIsSentAs(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		svg := `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`
		req, _ := http.NewRequest(http.MethodPost, s.url+w+"/files?name=logo.png", strings.NewReader(svg))
		req.Header.Set("Content-Type", "image/png")
		resp, err := s.owner.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var f struct {
			ID          string
			ContentType string `json:"content_type"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&f) // a body that is not this shape leaves f empty, and the check below says so
		resp.Body.Close()
		if resp.StatusCode != http.StatusCreated || f.ContentType != "image/png" {
			t.Fatalf("the upload: %d %+v", resp.StatusCode, f)
		}
		answer := s.call(t, s.owner, "", "POST", w+"/changes", M{"id": id.New(), "type": "emoji.create", "args": M{"name": "logo", "file": f.ID}}, 400, nil)
		if !strings.Contains(answer, `"field":"file"`) {
			t.Errorf("an SVG sent as a PNG: %s", answer)
		}
	})
}

// TestAnExportHasEveryEmojisImage: an emoji's image is in files/ of an
// export, also once an attachment of the same file was removed.
func TestAnExportHasEveryEmojisImage(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Savanna"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Logo"})
		var picture bytes.Buffer
		if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
			t.Fatal(err)
		}
		var f struct{ ID string }
		s.call(t, s.owner, "", "POST", w+"/files?name=lion.png", picture.Bytes(), 201, &f)
		s.change(t, s.owner, "", "emoji.create", M{"name": "lion", "file": f.ID})
		at, _ := s.change(t, s.owner, "", "attachment.add", M{"task": "SVA-1", "file": f.ID})["ref"].(string)
		s.change(t, s.owner, "", "attachment.remove", M{"id": at})

		raw := s.call(t, s.owner, "", "GET", w+"/export", nil, 200, nil)
		zr, err := zip.NewReader(strings.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatal(err)
		}
		for _, zf := range zr.File {
			if strings.HasPrefix(zf.Name, "files/"+f.ID+"/") {
				return
			}
		}
		t.Error("the export has no files/ entry for the emoji's image")
	})
}

// TestAnAgentAddsAnEmojiFromTheCommandLine: quadit emoji add uploads the
// image and makes the emoji of it, which quadit emoji then lists; a file
// that is not a picture is refused in the server's words, a dry run adds
// nothing, the same command sent again with --id adds it once, and a call
// short of its name or file says its usage.
func TestAnAgentAddsAnEmojiFromTheCommandLine(t *testing.T) {
	// Not in parallel: the command line it runs reads the process's environment (t.Setenv).
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		agent := s.agentToken(t, "coder")
		var picture bytes.Buffer
		if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		logo, notes := filepath.Join(dir, "acme.png"), filepath.Join(dir, "notes.txt")
		if err := os.WriteFile(logo, picture.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(notes, []byte("not a picture"), 0o600); err != nil {
			t.Fatal(err)
		}

		if out, code := s.quadit(t, agent, "--dry-run", "emoji", "add", "acme-logo", logo); code != 0 || !strings.Contains(out, "would upload") {
			t.Fatalf("a dry run: %d %s", code, out)
		}
		if out, _ := s.quadit(t, agent, "emoji"); strings.Contains(out, "acme-logo") {
			t.Fatalf("a dry run added the emoji: %s", out)
		}
		if out, code := s.quadit(t, agent, "emoji", "add", "acme-logo", logo); code != 0 || !strings.Contains(out, "ok emoji.create") {
			t.Fatalf("emoji add: %d %s", code, out)
		}
		if out, code := s.quadit(t, agent, "emoji"); code != 0 || !strings.HasPrefix(out, "acme-logo ") {
			t.Errorf("the list: %d %s", code, out)
		}
		// Sent again with the same --id, it is made once, of the same upload.
		again := "--id=" + id.New()
		for range 2 {
			if out, code := s.quadit(t, agent, again, "emoji", "add", "twice", logo); code != 0 {
				t.Fatalf("emoji add with --id: %d %s", code, out)
			}
		}
		if out, code := s.quadit(t, agent, "emoji", "add", "notes", notes); code == 0 || !strings.Contains(out, "notes.txt is not one") {
			t.Errorf("a text file: %d %s", code, out)
		}
		if out, code := s.quadit(t, agent, "emoji", "add", "acme"); code == 0 || !strings.Contains(out, "usage: quadit emoji") {
			t.Errorf("no file: %d %s", code, out)
		}
	})
}
