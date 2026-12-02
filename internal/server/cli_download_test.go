package server_test

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestQuaditDownloadSavesAFileTheAgentMaySee: quadit download takes a
// file's id or the address quadit show prints, saves the file under its
// own name in the folder it runs in without writing over anything (out=
// names the file to write), saves the small preview with preview=1, and
// never sends its token to another host.
func TestQuaditDownloadSavesAFileTheAgentMaySee(t *testing.T) {
	s := newSite(t, testdb.SQLite(t))
	narrow := oneProjectOnly(t, s)
	attached := func(name string, body []byte, key string) string {
		t.Helper()
		var f struct{ ID string }
		s.call(t, s.owner, "", "POST", w+"/files?name="+name, body, 201, &f)
		s.change(t, s.owner, "", "attachment.add", M{"file": f.ID, "task": key})
		return f.ID
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 1600, 900))); err != nil {
		t.Fatal(err)
	}
	screen := attached("screen.png", picture.Bytes(), "SVA-1")
	logID := attached("run.log", []byte("step 3 failed"), "SVA-1")
	hidden := attached("keys.txt", []byte("not for the narrow agent"), "OPS-1")
	work := t.TempDir()
	t.Chdir(work)
	saved := func(t *testing.T, out string, want []byte) string {
		t.Helper()
		path := strings.TrimSpace(out)
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%q holds %d bytes, %v", out, len(got), err)
		}
		return path
	}

	t.Run("by its id, under its own name", func(t *testing.T) {
		out, code := s.quadit(t, narrow, "download", logID)
		if code != 0 || filepath.Base(saved(t, out, []byte("step 3 failed"))) != "run.log" {
			t.Fatalf("%d %s", code, out)
		}
	})
	t.Run("by the address show prints, beside the first without writing over it", func(t *testing.T) {
		shown, _ := s.quadit(t, narrow, "show", "SVA-1")
		address := regexp.MustCompile(`file: run\.log (\S+)`).FindStringSubmatch(shown)
		if address == nil {
			t.Fatalf("show printed no address: %s", shown)
		}
		out, code := s.quadit(t, narrow, "download", address[1])
		if code != 0 || filepath.Base(saved(t, out, []byte("step 3 failed"))) != "run-2.log" {
			t.Fatalf("%d %s", code, out)
		}
	})
	t.Run("out= names the file, and writes over it", func(t *testing.T) {
		target := filepath.Join(work, "mine.txt")
		os.WriteFile(target, []byte("old"), 0o600)
		out, code := s.quadit(t, narrow, "download", logID, "out="+target)
		if code != 0 || saved(t, out, []byte("step 3 failed")) != target {
			t.Fatalf("%d %s", code, out)
		}
	})
	t.Run("preview=1 saves the small preview", func(t *testing.T) {
		out, code := s.quadit(t, narrow, "download", screen, "preview=1")
		if code != 0 || filepath.Base(strings.TrimSpace(out)) != "screen-preview.png" {
			t.Fatalf("%d %s", code, out)
		}
		raw, _ := os.ReadFile(strings.TrimSpace(out))
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil || img.Bounds().Dx() != 720 {
			t.Fatalf("not the preview: %v", err)
		}
	})
	t.Run("an address on another host is refused, and sent nothing", func(t *testing.T) {
		var asked atomic.Int32
		other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
		defer other.Close()
		out, code := s.quadit(t, narrow, "download", other.URL+"/f/"+logID+"/run.log")
		if code == 0 || !strings.Contains(out, strings.TrimPrefix(other.URL, "http://")) || asked.Load() != 0 {
			t.Fatalf("%d %s (the other host was asked %d times)", code, out, asked.Load())
		}
		if strings.Contains(out, narrow) {
			t.Fatal("the token was printed")
		}
	})
	t.Run("a file the agent may not see is not there", func(t *testing.T) {
		out, code := s.quadit(t, narrow, "download", hidden)
		if code == 0 || strings.Contains(out, "narrow agent") {
			t.Fatalf("%d %s", code, out)
		}
		if _, err := os.Stat(filepath.Join(work, "keys.txt")); err == nil {
			t.Fatal("a file was written")
		}
	})
}
