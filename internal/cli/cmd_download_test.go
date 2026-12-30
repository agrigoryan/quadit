package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runfiles"
)

// fileServer answers for files as the server does: a file's details, its
// bytes under any name but preview, and its preview, keeping what it was
// asked.
type fileServer struct {
	mu    sync.Mutex
	asked []string
	name  string                                       // the file's name
	body  func(w http.ResponseWriter, r *http.Request) // the file's bytes
	base  string
}

const testFileID = "01a238e1-188f-7780-a3e1-b9a36c697619"

func (f *fileServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.asked = append(f.asked, r.Method+" "+r.URL.Path)
	f.mu.Unlock()
	switch {
	case r.URL.Path == "/api/v1/w/-/files/"+testFileID:
		json.NewEncoder(w).Encode(map[string]string{"name": f.name, "url": f.base + "/f/" + testFileID + "/" + url.PathEscape(f.name)})
	case r.URL.Path == "/f/"+testFileID+"/preview":
		w.Header().Set("Content-Type", "image/jpeg")
		io.WriteString(w, "the sheet")
	case strings.HasPrefix(r.URL.Path, "/f/"+testFileID+"/"):
		f.body(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (f *fileServer) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.asked...)
}

// downloadFrom runs quadit download with args in a folder of its own
// against f, and gives what it printed.
func downloadFrom(t *testing.T, f *fileServer, dry bool, args ...string) (string, error) {
	t.Helper()
	c := testClient(t, f)
	f.base = c.URL
	t.Chdir(t.TempDir())
	out := &syncBuffer{}
	r := &runner{ctx: context.Background(), c: c, out: out, dry: dry}
	err := r.download(readInput("download", args))
	return strings.TrimSpace(out.String()), err
}

func plainFile(body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, body) }
}

func TestDownloadAsksForTheFileItselfWhateverItsName(t *testing.T) {
	f := &fileServer{name: "preview", body: plainFile("the original")}
	out, err := downloadFrom(t, f, false, testFileID)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(out); string(got) != "the original" {
		t.Fatalf("%s holds %q; asked %v", out, got, f.requests())
	}
}

func TestADryRunNamesTheFileTheDownloadWouldWrite(t *testing.T) {
	t.Run("beside one of the same name", func(t *testing.T) {
		f := &fileServer{name: "run.log", body: plainFile("x")}
		c := testClient(t, f)
		f.base = c.URL
		t.Chdir(t.TempDir())
		os.WriteFile("run.log", nil, 0o600)
		out := &syncBuffer{}
		r := &runner{ctx: context.Background(), c: c, out: out, dry: true}
		if err := r.download(readInput("download", []string{testFileID})); err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(out.String()); got != "would save run.log to run-2.log" {
			t.Fatalf("%q", got)
		}
	})
	t.Run("a preview in its own type, asked without its bytes", func(t *testing.T) {
		f := &fileServer{name: "clip.mp4", body: plainFile("x")}
		out, err := downloadFrom(t, f, true, testFileID, "preview=1")
		if err != nil || out != "would save clip.mp4 to clip-preview.jpg" {
			t.Fatalf("%q %v", out, err)
		}
		for _, asked := range f.requests() {
			if asked == "GET /f/"+testFileID+"/preview" {
				t.Fatalf("the preview was read: %v", f.requests())
			}
		}
	})
}

func TestADownloadThatKeepsComingIsNotCutOff(t *testing.T) {
	was := downloadIdle
	defer func() { downloadIdle = was }()
	downloadIdle = 300 * time.Millisecond
	dribble := func(pause time.Duration) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, _ *http.Request) {
			for range 5 {
				io.WriteString(w, "part ")
				w.(http.Flusher).Flush()
				time.Sleep(pause)
			}
		}
	}
	t.Run("slow, but never still for long", func(t *testing.T) {
		f := &fileServer{name: "big.bin", body: dribble(100 * time.Millisecond)}
		c := testClient(t, f)
		c.HTTP.Timeout = 250 * time.Millisecond // shorter than the whole download
		f.base = c.URL
		t.Chdir(t.TempDir())
		out := &syncBuffer{}
		r := &runner{ctx: context.Background(), c: c, out: out}
		if err := r.download(readInput("download", []string{testFileID})); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(strings.TrimSpace(out.String())); string(got) != strings.Repeat("part ", 5) {
			t.Fatalf("saved %q", got)
		}
	})
	t.Run("still for too long", func(t *testing.T) {
		f := &fileServer{name: "big.bin", body: dribble(700 * time.Millisecond)}
		_, err := downloadFrom(t, f, false, testFileID)
		if err == nil || !strings.Contains(err.Error(), "nothing for") {
			t.Fatalf("%v", err)
		}
		if left, _ := filepath.Glob("big*"); len(left) != 0 {
			t.Fatalf("left %v", left)
		}
	})
}

func TestAFileNameStaysInTheFolder(t *testing.T) {
	for name, want := range map[string]string{
		"run.log":   "run.log",
		"a/b.txt":   "a_b.txt",
		`..\..\x`:   ".._.._x",
		"..":        testFileID,
		".":         testFileID,
		"":          testFileID,
		"../x.conf": ".._x.conf",
	} {
		if got := safeFileName(name, testFileID); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

func TestTheSameServerWhateverItsPortIsWrittenAs(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"https://quadit.example", "https://quadit.example:443/f/x", true},
		{"http://quadit.example:80", "http://QUADIT.example/f/x", true},
		{"http://127.0.0.1:4781", "http://127.0.0.1:4781/f/x", true},
		{"https://quadit.example", "http://quadit.example/f/x", false},
		{"https://quadit.example", "https://quadit.example:8443/f/x", false},
		{"https://quadit.example", "https://files.quadit.example/f/x", false},
	} {
		a, _ := url.Parse(c.a)
		b, _ := url.Parse(c.b)
		if got := sameServer(a, b); got != c.same {
			t.Errorf("%s and %s: %v", c.a, c.b, got)
		}
	}
}

func TestTheSignInFollowsARedirectOnlyOnItsServer(t *testing.T) {
	for _, c := range []struct {
		from, to string
		follows  bool
	}{
		{"http://quadit.example/api/v1/me", "http://quadit.example/api/v1/me/", true},
		{"http://quadit.example/api/v1/me", "https://quadit.example/api/v1/me", true},
		{"http://quadit.example:8080/api", "https://quadit.example:8080/api", true},
		{"https://quadit.example/api", "http://quadit.example/api", false},
		{"https://quadit.example/f/x", "https://files.quadit.example/f/x", false},
		{"http://127.0.0.1:4781/f/x", "http://127.0.0.1:4782/f/x", false},
		{"http://quadit.example:8080/api", "https://quadit.example:8443/api", false},
	} {
		from, _ := http.NewRequest(http.MethodGet, c.from, nil)
		to, _ := http.NewRequest(http.MethodGet, c.to, nil)
		err := onlyToTheSameServer(to, []*http.Request{from})
		if (err == nil) != c.follows {
			t.Errorf("%s to %s: %v", c.from, c.to, err)
		}
	}

	var otherAsked atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { otherAsked.Add(1) }))
	defer other.Close()
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	_, err := c.JSON(context.Background(), "/files/x", nil)
	if err == nil || !strings.Contains(err.Error(), strings.TrimPrefix(other.URL, "http://")) || strings.Contains(err.Error(), "cannot reach") {
		t.Fatalf("%v", err)
	}
	if otherAsked.Load() != 0 {
		t.Fatal("the other server was asked")
	}
}

// syncBuffer is a bytes.Buffer a command can write to while the test reads.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestARunsFilesStayOutOfTheProject: what an agent's run saves to look at,
// a file or a picture of a task, goes in the run's own folder, not in the
// folder it works in, a project's; out= still says where.
func TestARunsFilesStayOutOfTheProject(t *testing.T) {
	run := "01a27e00-0000-7000-8000-000000000001"
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("QUADIT_RUN", run)
	f := &fileServer{name: "boss.png", body: plainFile("a picture")}

	out, err := downloadFrom(t, f, true, testFileID)
	if want := "would save boss.png to " + filepath.Join(runfiles.Dir(run), "boss.png"); err != nil || out != want {
		t.Fatalf("a dry run said %q (%v), want %q", out, err, want)
	}
	if _, err := os.Stat(runfiles.Dir(run)); !os.IsNotExist(err) {
		t.Fatalf("a dry run made the folder: %v", err)
	}
	for _, name := range []string{"boss.png", "boss-2.png"} {
		out, err = downloadFrom(t, f, false, testFileID)
		if want := filepath.Join(runfiles.Dir(run), name); err != nil || out != want {
			t.Fatalf("saved %q (%v), want %q", out, err, want)
		}
		if left, _ := os.ReadDir("."); len(left) != 0 {
			t.Fatalf("left in the folder it works in: %v", left)
		}
	}
	if out, err = downloadFrom(t, f, false, testFileID, "out=asset.png"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile("asset.png"); string(got) != "a picture" {
		t.Fatalf("out= wrote %q, said %s", got, out)
	}
}
