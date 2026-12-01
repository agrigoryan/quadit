package server_test

import (
	"bytes"
	"image"
	"image/png"
	"testing"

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

		var copy struct {
			Emoji []struct {
				ID     string
				FileID string `json:"file_id"`
			}
			Projects []struct{ Key, Icon string }
		}
		s.call(t, nil, narrow, "GET", w+"/bootstrap", nil, 200, &copy)
		if len(copy.Emoji) != 1 || copy.Emoji[0].ID != lion || copy.Emoji[0].FileID != f.ID {
			t.Errorf("the starting copy has the emoji %+v", copy.Emoji)
		}
		if len(copy.Projects) != 1 || copy.Projects[0].Icon != "emoji:"+lion {
			t.Errorf("the starting copy has the projects %+v", copy.Projects)
		}
		if body := s.call(t, nil, narrow, "GET", "/f/"+f.ID+"/lion.png", nil, 200, nil); body != picture.String() {
			t.Errorf("the image is served as %d bytes", len(body))
		}

		s.change(t, s.owner, "", "emoji.delete", M{"id": lion})
		s.call(t, nil, narrow, "GET", "/f/"+f.ID+"/lion.png", nil, 404, nil)
	})
}
