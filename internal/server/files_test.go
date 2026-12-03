package server_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/blob"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// failingFiles is file storage that refuses to store a whole file (any key
// that is not one part of an upload) while failing is set, and to read
// anything while unreadable is.
type failingFiles struct {
	blob.Store
	failing, unreadable atomic.Bool
}

func (f *failingFiles) Open(ctx context.Context, key string) (io.ReadSeekCloser, time.Time, error) {
	if f.unreadable.Load() {
		return nil, time.Time{}, errors.New("the storage is down")
	}
	return f.Store.Open(ctx, key)
}

func (f *failingFiles) Put(ctx context.Context, key string, r io.Reader, ct string) error {
	if f.failing.Load() && !strings.Contains(key, ".parts/") {
		return errors.New("the storage is down")
	}
	return f.Store.Put(ctx, key, r, ct)
}

// keys lists what file storage holds under a prefix.
func (f *failingFiles) keys(t *testing.T, prefix string) []string {
	t.Helper()
	var out []string
	if err := f.List(context.Background(), prefix, func(k string, _ int64) error { out = append(out, k); return nil }); err != nil {
		t.Fatal(err)
	}
	return out
}

// uploaded is a file as the upload answers give it.
type uploaded struct {
	ID, State, SHA256 string
	Received          int64
}

// sumOf is the checksum an upload of data must end with.
func sumOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// TestAnUploadWhoseStoringFailsCanBeFinishedLater: when the whole file
// cannot be stored at the end of an upload, nothing that arrived is
// thrown away; asking again once storage is back finishes it, with the
// bytes that were sent.
func TestAnUploadWhoseStoringFailsCanBeFinishedLater(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		disk, err := blob.NewDisk(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		files := &failingFiles{Store: disk}
		s := newSiteWithFiles(t, st, files)
		data := []byte(strings.Repeat("0123456789", 600))

		t.Run("in parts", func(t *testing.T) {
			var f uploaded
			s.call(t, s.owner, "", "POST", fmt.Sprintf(w+"/files?name=clip.bin&size=%d", len(data)), data[:2000], 201, &f)
			files.failing.Store(true)
			s.call(t, s.owner, "", "PATCH", w+"/files/"+f.ID+"?offset=2000", data[2000:], 500, nil)
			files.failing.Store(false)
			s.call(t, s.owner, "", "GET", w+"/files/"+f.ID, nil, 200, &f)
			if f.State != "uploading" || f.Received != int64(len(data)) {
				t.Fatalf("after storing failed the file is %+v", f)
			}
			s.call(t, s.owner, "", "PATCH", fmt.Sprintf(w+"/files/%s?offset=%d", f.ID, len(data)), nil, 200, &f)
			if f.State != "ready" || f.SHA256 != sumOf(data) {
				t.Fatalf("finished again, the file is %+v, want the sum %s", f, sumOf(data))
			}
			if left := files.keys(t, ""); strings.Contains(strings.Join(left, " "), ".parts/") {
				t.Fatalf("parts left behind once the file is stored: %v", left)
			}
		})

		t.Run("its parts cannot be read for a moment", func(t *testing.T) {
			var f uploaded
			s.call(t, s.owner, "", "POST", fmt.Sprintf(w+"/files?name=clip.bin&size=%d", len(data)), data[:2000], 201, &f)
			files.unreadable.Store(true)
			s.call(t, s.owner, "", "PATCH", w+"/files/"+f.ID+"?offset=2000", data[2000:], 500, nil)
			files.unreadable.Store(false)
			s.call(t, s.owner, "", "PATCH", fmt.Sprintf(w+"/files/%s?offset=%d", f.ID, len(data)), nil, 200, &f)
			if f.State != "ready" || f.SHA256 != sumOf(data) {
				t.Fatalf("finished again, the file is %+v, want the sum %s", f, sumOf(data))
			}
		})

		t.Run("in one request", func(t *testing.T) {
			fid := id.New()
			files.failing.Store(true)
			path := fmt.Sprintf(w+"/files?name=notes.txt&size=%d&id=%s", len(data), fid)
			s.call(t, s.owner, "", "POST", path, data, 500, nil)
			files.failing.Store(false)
			var f uploaded
			s.call(t, s.owner, "", "POST", path, data, 200, &f)
			if f.State != "ready" || f.SHA256 != sumOf(data) {
				t.Fatalf("finished again, the file is %+v, want the sum %s", f, sumOf(data))
			}
		})
	})
}

// TestAPartSentWhileFileStorageCannotBeUsedIsAskedForLater: a part of an
// upload sent while the file store that is set cannot be used (it is
// still being opened) is answered "try again later", as the first part
// would be, not taken for a request sent wrong; once the store can be
// used, the part sent again goes on from the same place.
func TestAPartSentWhileFileStorageCannotBeUsedIsAskedForLater(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		disk, err := blob.NewDisk(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		files := &awayFiles{Store: disk}
		s := newSiteWithFiles(t, st, files)
		data := []byte(strings.Repeat("0123456789", 600))
		var f uploaded
		s.call(t, s.owner, "", "POST", fmt.Sprintf(w+"/files?name=clip.bin&size=%d", len(data)), data[:2000], 201, &f)

		files.away.Store(true)
		req, _ := http.NewRequest(http.MethodPatch, s.url+w+"/files/"+f.ID+"?offset=2000", bytes.NewReader(data[2000:]))
		resp, err := s.owner.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		said, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
			t.Fatalf("a part sent while file storage cannot be used: %d, Retry-After %q: %s; want 503 with Retry-After", resp.StatusCode, resp.Header.Get("Retry-After"), said)
		}

		files.away.Store(false)
		s.call(t, s.owner, "", "PATCH", w+"/files/"+f.ID+"?offset=2000", data[2000:], 200, &f)
		if f.State != "ready" || f.SHA256 != sumOf(data) {
			t.Fatalf("sent again once file storage can be used, the file is %+v", f)
		}
	})
}

// TestAnUploadStartedWithNoBytesKeepsItsPlace: a first request of an
// upload in parts that carries no bytes makes the upload, at 0, and stores
// nothing; the parts sent after it make the file.
func TestAnUploadStartedWithNoBytesKeepsItsPlace(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		disk, err := blob.NewDisk(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		files := &failingFiles{Store: disk}
		s := newSiteWithFiles(t, st, files)
		var f uploaded
		s.call(t, s.owner, "", "POST", w+"/files?name=clip.bin&size=10", nil, 201, &f)
		if f.State != "uploading" || f.Received != 0 {
			t.Fatalf("started with no bytes, the upload is %+v", f)
		}
		if kept := files.keys(t, ""); len(kept) > 0 {
			t.Fatalf("a first request with no bytes stored %v", kept)
		}
		s.call(t, s.owner, "", "PATCH", w+"/files/"+f.ID+"?offset=0", []byte("0123456789"), 200, &f)
		if f.State != "ready" || f.SHA256 != sumOf([]byte("0123456789")) {
			t.Fatalf("its parts sent, the file is %+v", f)
		}
	})
}

// awayFiles is file storage that, while away is set, stores nothing, as
// a cloud store that is set but still being opened answers.
type awayFiles struct {
	blob.Store
	away atomic.Bool
}

func (f *awayFiles) Put(ctx context.Context, key string, r io.Reader, ct string) error {
	if f.away.Load() {
		return blob.Unusable{Set: "s3", Err: errors.New("it is being opened")}.Put(ctx, key, r, ct)
	}
	return f.Store.Put(ctx, key, r, ct)
}

// meetingFiles is file storage where parts of an upload after the first
// wait for each other: a part is stored once `together` of them have come
// (or a moment has passed), so they are all under way at once.
type meetingFiles struct {
	blob.Store
	together int32
	arrived  atomic.Int32
	all      chan struct{}
}

func (f *meetingFiles) Put(ctx context.Context, key string, r io.Reader, ct string) error {
	if strings.Contains(key, ".parts/") && !strings.Contains(key, ".parts/00000000000000000000") {
		if f.arrived.Add(1) == f.together {
			close(f.all)
		}
		select {
		case <-f.all:
		case <-time.After(5 * time.Second):
		}
	}
	return f.Store.Put(ctx, key, r, ct)
}

// TestPartsOfOneUploadSentAtOnceTakeTurns: parts sent at the same time
// for the same place are taken one at a time. One is kept, the others are
// told where to continue from, and the file ends as the bytes that were
// kept, every one counted once.
func TestPartsOfOneUploadSentAtOnceTakeTurns(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		disk, err := blob.NewDisk(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		s := newSiteWithFiles(t, st, &meetingFiles{Store: disk, together: 8, all: make(chan struct{})})
		data := []byte(strings.Repeat("abcdefghij", 300))
		var f uploaded
		s.call(t, s.owner, "", "POST", fmt.Sprintf(w+"/files?name=clip.bin&size=%d", len(data)), data[:1000], 201, &f)
		// Some send the next thousand bytes, some the next fifteen hundred;
		// none of them the last.
		var wg sync.WaitGroup
		var kept, refused atomic.Int32
		for i := range 8 {
			wg.Go(func() {
				body := data[1000:2000]
				if i%2 == 1 {
					body = data[1000:2500]
				}
				req, _ := http.NewRequest(http.MethodPatch, s.url+w+"/files/"+f.ID+"?offset=1000", strings.NewReader(string(body)))
				resp, err := s.owner.Do(req)
				if err != nil {
					t.Error(err)
					return
				}
				resp.Body.Close()
				switch resp.StatusCode {
				case http.StatusOK:
					kept.Add(1)
				case http.StatusConflict:
					refused.Add(1)
				default:
					t.Errorf("a part sent at once with others: %d", resp.StatusCode)
				}
			})
		}
		wg.Wait()
		if kept.Load() != 1 || refused.Load() != 7 {
			t.Fatalf("%d parts kept and %d refused, want 1 and 7", kept.Load(), refused.Load())
		}
		s.call(t, s.owner, "", "GET", w+"/files/"+f.ID, nil, 200, &f)
		if f.Received != 2000 && f.Received != 2500 {
			t.Fatalf("received %d, which is no part's end", f.Received)
		}
		s.call(t, s.owner, "", "PATCH", fmt.Sprintf(w+"/files/%s?offset=%d", f.ID, f.Received), data[f.Received:], 200, &f)
		if f.State != "ready" || f.SHA256 != sumOf(data) {
			t.Fatalf("the file ended as %+v, want the sum %s", f, sumOf(data))
		}
	})
}

// TestAnUploadWhoseBytesAreGoneStartsAgain: an upload whose bytes all came
// but are no longer kept where it was received (on another server, or on a
// disk that was lost or restored without them) is not stuck: the caller is
// told to send it again from the start, and that makes the file.
func TestAnUploadWhoseBytesAreGoneStartsAgain(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		disk, err := blob.NewDisk(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		files := &failingFiles{Store: disk}
		s := newSiteWithFiles(t, st, files)
		data := []byte("hello")

		t.Run("received in one request", func(t *testing.T) {
			fid := id.New()
			path := fmt.Sprintf(w+"/files?name=notes.txt&size=%d&id=%s", len(data), fid)
			files.failing.Store(true)
			s.call(t, s.owner, "", "POST", path, data, 500, nil)
			files.failing.Store(false)
			if err := os.Remove(filepath.Join(s.dir, "uploads", fid+".part")); err != nil {
				t.Fatal(err)
			}
			if out := s.call(t, s.owner, "", "POST", path, data, 409, nil); !strings.Contains(out, "continue from 0") {
				t.Fatalf("asked again once its bytes are gone: %s", out)
			}
			var f uploaded
			s.call(t, s.owner, "", "PATCH", w+"/files/"+fid+"?offset=0", data, 200, &f)
			if f.State != "ready" || f.SHA256 != sumOf(data) {
				t.Fatalf("sent again from the start, the file is %+v", f)
			}
		})

		t.Run("one of its parts is gone", func(t *testing.T) {
			var f uploaded
			s.call(t, s.owner, "", "POST", w+"/files?name=clip.bin&size=10", []byte("hello"), 201, &f)
			for _, key := range files.keys(t, "") {
				if strings.Contains(key, f.ID+".parts/") {
					if err := files.Delete(context.Background(), key); err != nil {
						t.Fatal(err)
					}
				}
			}
			if out := s.call(t, s.owner, "", "PATCH", w+"/files/"+f.ID+"?offset=5", []byte("world"), 409, nil); !strings.Contains(out, "continue from 0") {
				t.Fatalf("finished with a part gone: %s", out)
			}
			s.call(t, s.owner, "", "PATCH", w+"/files/"+f.ID+"?offset=0", []byte("helloworld"), 200, &f)
			if f.State != "ready" || f.SHA256 != sumOf([]byte("helloworld")) {
				t.Fatalf("sent again from the start, the file is %+v", f)
			}
		})
	})
}

// TestAnUploadIsCheckedBeforeItIsReady: a file is made ready only when the
// bytes put together are as many as the size it was given, and match the
// checksum when one was given. When they do not, what was kept is let go
// and the caller is told to send the file again from the start.
func TestAnUploadIsCheckedBeforeItIsReady(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		disk, err := blob.NewDisk(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		files := &failingFiles{Store: disk}
		s := newSiteWithFiles(t, st, files)

		t.Run("a part cut short in storage", func(t *testing.T) {
			var f uploaded
			s.call(t, s.owner, "", "POST", w+"/files?name=clip.bin&size=10", []byte("hello"), 201, &f)
			for _, key := range files.keys(t, "") {
				if strings.Contains(key, f.ID+".parts/") {
					if err := files.Put(context.Background(), key, strings.NewReader("hel"), ""); err != nil {
						t.Fatal(err)
					}
				}
			}
			if out := s.call(t, s.owner, "", "PATCH", w+"/files/"+f.ID+"?offset=5", []byte("world"), 409, nil); !strings.Contains(out, "continue from 0") {
				t.Fatalf("finishing with a part short: %s", out)
			}
			var after uploaded // received is left out of the answer when it is 0
			s.call(t, s.owner, "", "GET", w+"/files/"+f.ID, nil, 200, &after)
			if after.State != "uploading" || after.Received != 0 {
				t.Fatalf("after the check failed the file is %+v", after)
			}
			s.call(t, s.owner, "", "PATCH", w+"/files/"+f.ID+"?offset=0", []byte("helloworld"), 200, &f)
			if f.State != "ready" || f.SHA256 != sumOf([]byte("helloworld")) {
				t.Fatalf("sent again, the file is %+v", f)
			}
		})

		t.Run("a checksum given", func(t *testing.T) {
			fid := id.New()
			sum := sumOf([]byte("hello"))
			if out := s.call(t, s.owner, "", "POST", w+"/files?name=a.txt&size=5&sha256="+sum+"&id="+fid, []byte("hellO"), 409, nil); !strings.Contains(out, "continue from 0") {
				t.Fatalf("bytes that do not match the checksum: %s", out)
			}
			var f uploaded
			s.call(t, s.owner, "", "PATCH", w+"/files/"+fid+"?offset=0", []byte("hello"), 200, &f)
			if f.State != "ready" || f.SHA256 != sum {
				t.Fatalf("sent again, the file is %+v", f)
			}
			s.call(t, s.owner, "", "POST", w+"/files?name=b.txt&sha256="+sum, []byte("hello"), 201, &f)
			if f.State != "ready" {
				t.Fatalf("bytes that match the checksum: %+v", f)
			}
			s.call(t, s.owner, "", "POST", w+"/files?name=c.txt&sha256=nope", []byte("hello"), 400, nil)
		})
	})
}

// TestFirstRequestsUnderOneIDDoNotShareWhatTheyReceive: two first requests
// under the same id, one still arriving when the other comes, do not write
// into, or clean up, what the other received. The first to come is the
// upload; the other is told how far it has got. When storing the file then
// fails, asking again finishes it from what the first request brought.
func TestFirstRequestsUnderOneIDDoNotShareWhatTheyReceive(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		disk, err := blob.NewDisk(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		files := &failingFiles{Store: disk}
		s := newSiteWithFiles(t, st, files)
		data := []byte(strings.Repeat("0123456789", 1000))
		fid := id.New()
		path := fmt.Sprintf(w+"/files?name=notes.txt&size=%d&id=%s", len(data), fid)
		files.failing.Store(true)

		// The slow one: half its bytes, then a pause while the other comes.
		body, send := io.Pipe()
		t.Cleanup(func() { send.Close() }) // a test that fails half way leaves no request hanging
		slow := make(chan int, 1)
		go func() {
			req, _ := http.NewRequest(http.MethodPost, s.url+path, body)
			req.Header.Set("Content-Type", "text/plain") // a body with no type is read whole before it is sent
			resp, err := s.owner.Do(req)
			if err != nil {
				t.Error(err)
				slow <- 0
				return
			}
			resp.Body.Close()
			slow <- resp.StatusCode
		}()
		if _, err := send.Write(data[:len(data)/2]); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			resp, err := s.owner.Get(s.url + w + "/files/" + fid)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("the first request is not there: %d", resp.StatusCode)
			}
		}
		var other uploaded
		s.call(t, s.owner, "", "POST", path, data, 200, &other)
		if other.State != "uploading" || other.Received != 0 {
			t.Fatalf("the second first request, while the first is arriving: %+v", other)
		}
		if _, err := send.Write(data[len(data)/2:]); err != nil {
			t.Fatal(err)
		}
		send.Close()
		if code := <-slow; code != http.StatusInternalServerError {
			t.Fatalf("the first request, with storage down: %d", code)
		}

		files.failing.Store(false)
		var f uploaded
		s.call(t, s.owner, "", "POST", path, data, 200, &f)
		if f.State != "ready" || f.SHA256 != sumOf(data) {
			t.Fatalf("finished again, the file is %+v, want the sum %s", f, sumOf(data))
		}
		if left, _ := os.ReadDir(filepath.Join(s.dir, "uploads")); len(left) > 0 {
			t.Fatalf("left on this machine once the file is stored: %v", left)
		}
	})
}

// heldFiles is file storage that holds the first whole file stored (not a
// part of an upload) until release is closed, as a server slow to publish
// an upload would: held is closed once that store has begun.
type heldFiles struct {
	blob.Store
	once    sync.Once
	held    chan struct{}
	release chan struct{}
}

func (f *heldFiles) Put(ctx context.Context, key string, r io.Reader, ct string) error {
	if !strings.Contains(key, ".parts/") {
		first := false
		f.once.Do(func() { first = true })
		if first {
			close(f.held)
			<-f.release
		}
	}
	return f.Store.Put(ctx, key, r, ct)
}

// TestAnUploadStartedAgainIsNotOverwrittenByOneStillBeingStored: while one
// request is storing an upload whole, another (as on a server without its
// bytes) starts it again and the caller sends different bytes, which are
// stored and made ready. The first store, landing late, does not replace
// them: the file served is the bytes its checksum says, and the late copy
// is not left behind in file storage.
func TestAnUploadStartedAgainIsNotOverwrittenByOneStillBeingStored(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		disk, err := blob.NewDisk(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		files := &heldFiles{Store: disk, held: make(chan struct{}), release: make(chan struct{})}
		s := newSiteWithFiles(t, st, files)
		before, after := []byte("the first bytes"), []byte("the other bytes")
		fid := id.New()
		path := fmt.Sprintf(w+"/files?name=notes.txt&size=%d&id=%s", len(before), fid)

		slow := make(chan int, 1)
		go func() {
			resp, err := s.owner.Post(s.url+path, "text/plain", bytes.NewReader(before))
			if err != nil {
				t.Error(err)
				slow <- 0
				return
			}
			resp.Body.Close()
			slow <- resp.StatusCode
		}()
		<-files.held
		// A failure below still lets the slow request end, so the test ends.
		release := sync.OnceFunc(func() { close(files.release) })
		defer release()
		// The bytes the slow request is storing are open already; asked
		// again, this server no longer has them, as another would not.
		if err := os.Remove(filepath.Join(s.dir, "uploads", fid+".part")); err != nil {
			t.Fatal(err)
		}
		s.call(t, s.owner, "", "POST", path, before, 409, nil)
		var f struct {
			uploaded
			URL string
		}
		s.call(t, s.owner, "", "PATCH", w+"/files/"+fid+"?offset=0", after, 200, &f)
		if f.State != "ready" || f.SHA256 != sumOf(after) {
			t.Fatalf("sent again from the start, the file is %+v", f)
		}
		release()
		<-slow

		s.call(t, s.owner, "", "GET", w+"/files/"+fid, nil, 200, &f)
		if got := s.call(t, s.owner, "", "GET", strings.TrimPrefix(f.URL, s.url), nil, 200, nil); got != string(after) || f.SHA256 != sumOf(after) {
			t.Fatalf("the file serves %q with the sum %s, want %q with %s", got, f.SHA256, after, sumOf(after))
		}
		var stored []string
		if err := disk.List(context.Background(), "", func(k string, _ int64) error { stored = append(stored, k); return nil }); err != nil {
			t.Fatal(err)
		}
		if len(stored) != 1 {
			t.Fatalf("file storage holds %v, want the file alone", stored)
		}
	})
}

// TestAClipGetsItsSheetReadingOnlyItself: a clip uploaded gets its length
// and a sheet of stills, in each container clips come in (MP4, MPEG program
// streams, WMV, DV, Matroska, AVI, MPEG-TS, Ogg), with ffmpeg kept
// to the file itself (an old one would follow what a crafted clip names).
func TestAClipGetsItsSheetReadingOnlyItself(t *testing.T) {
	t.Parallel()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is not installed")
	}
	clips := map[string][]byte{}
	widths := map[string]int{"clip.mp4": 64, "clip.mpg": 64, "clip.wmv": 64, "clip.mkv": 64, "clip.avi": 64, "clip.ts": 64, "clip.ogv": 64, "clip.dv": 720}
	for name, width := range widths {
		path := filepath.Join(t.TempDir(), name)
		size := map[int]string{64: "64x48", 720: "720x576"}[width]
		if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc=duration=1:rate=25:size="+size, "-pix_fmt", "yuv420p", path).CombinedOutput(); err != nil {
			t.Skipf("ffmpeg cannot make %s here: %v %s", name, err, out)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		clips[name] = data
	}
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		var f struct {
			DurationMS int64  `json:"duration_ms"`
			Width      int    `json:"width"`
			PreviewURL string `json:"preview_url"`
		}
		for name, data := range clips {
			f.DurationMS, f.Width, f.PreviewURL = 0, 0, ""
			// Sent as a browser sends a clip: with the type its name gives.
			ctype := mime.TypeByExtension(filepath.Ext(name))
			if !strings.HasPrefix(ctype, "video/") {
				ctype = "video/" + strings.TrimPrefix(filepath.Ext(name), ".")
			}
			req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf(s.url+w+"/files?name=%s&size=%d", name, len(data)), bytes.NewReader(data))
			req.Header.Set("Content-Type", ctype)
			resp, err := s.owner.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			json.NewDecoder(resp.Body).Decode(&f)
			resp.Body.Close()
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("%s: %d", name, resp.StatusCode)
			}
			if f.DurationMS <= 0 || f.Width != widths[name] || f.PreviewURL == "" {
				t.Errorf("%s (%s) was read as %+v", name, ctype, f)
			}
		}
		// A list that names another file beside it (ffmpeg's concat) is
		// not a clip: nothing of the file it names is read.
		if err := os.WriteFile(filepath.Join(s.dir, "uploads", "beside.mp4"), clips["clip.mp4"], 0o600); err != nil {
			t.Fatal(err)
		}
		list := []byte("ffconcat version 1.0\nfile beside.mp4\nduration 1\n")
		f.DurationMS, f.Width, f.PreviewURL = 0, 0, ""
		s.call(t, s.owner, "", "POST", fmt.Sprintf(w+"/files?name=list.mp4&size=%d", len(list)), list, 201, &f)
		if f.DurationMS != 0 || f.Width != 0 || f.PreviewURL != "" {
			t.Fatalf("a list naming another file was read as %+v", f)
		}
	})
}
