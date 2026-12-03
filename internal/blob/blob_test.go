package blob

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/container"
	gcblob "gocloud.dev/blob"
	"gocloud.dev/blob/memblob"
)

// every store must behave the same: this runs once per kind.
func testStore(t *testing.T, s Store) {
	ctx := context.Background()
	data := bytes.Repeat([]byte("0123456789"), 1000)
	if err := s.Put(ctx, "ws/file-1", bytes.NewReader(data), "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "ws/file-2.preview", strings.NewReader("small"), ""); err != nil {
		t.Fatal(err)
	}
	r, _, err := s.Open(ctx, "ws/file-1")
	if err != nil {
		t.Fatal(err)
	}
	// Ranges: seek into the middle and read a slice, as a video player does.
	if _, err := r.Seek(5005, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	part := make([]byte, 10)
	if _, err := io.ReadFull(r, part); err != nil || string(part) != "5678901234" {
		t.Fatalf("range read = %q, %v", part, err)
	}
	if end, err := r.Seek(0, io.SeekEnd); err != nil || end != int64(len(data)) {
		t.Fatalf("size by seek = %d, %v", end, err)
	}
	r.Close()
	if _, _, err := s.Open(ctx, "ws/missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing key: %v", err)
	}
	var keys []string
	if err := s.List(ctx, "ws/", func(k string, n int64) error { keys = append(keys, k); return nil }); err != nil {
		t.Fatal(err)
	}
	sort.Strings(keys)
	if strings.Join(keys, ",") != "ws/file-1,ws/file-2.preview" {
		t.Fatalf("list = %v", keys)
	}
	for _, key := range []string{"top", "ws/deep/file-3"} {
		if err := s.Put(ctx, key, strings.NewReader("x"), ""); err != nil {
			t.Fatal(err)
		}
	}
	listed := func(list func(context.Context, string, func(string, int64) error) error, prefix string) string {
		t.Helper()
		var keys []string
		if err := list(ctx, prefix, func(k string, _ int64) error { keys = append(keys, k); return nil }); err != nil {
			t.Fatalf("%q: %v", prefix, err)
		}
		sort.Strings(keys)
		return strings.Join(keys, ",")
	}
	for prefix, want := range map[string]string{"ws/file-2": "ws/file-2.preview", "ws/deep/": "ws/deep/file-3", "missing/": "", "ws/missing/x": ""} {
		if got := listed(s.List, prefix); got != want {
			t.Errorf("list %q = %q, want %q", prefix, got, want)
		}
	}
	for dir, want := range map[string]string{"": "top", "ws/": "ws/file-1,ws/file-2.preview", "missing/": ""} {
		if got := listed(s.Files, dir); got != want {
			t.Errorf("files in %q = %q, want %q", dir, got, want)
		}
	}
	if err := s.Delete(ctx, "ws/file-1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, "ws/file-1"); err != nil {
		t.Fatalf("deleting twice: %v", err)
	}
	if _, _, err := s.Open(ctx, "ws/file-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted key: %v", err)
	}
}

func TestDisk(t *testing.T) {
	d, err := NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	testStore(t, d)
	for _, key := range []string{"../escape", "", "/", "ws/.."} {
		if err := d.Put(context.Background(), key, strings.NewReader("x"), ""); err == nil {
			t.Fatalf("the key %q, out of the store or the store itself, was accepted", key)
		}
	}
}

// TestADiskListReadsOnlyItsFolder: listing a folder of a disk store reads
// that folder alone: one beside it that cannot be read is no matter.
func TestADiskListReadsOnlyItsFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a folder is made unreadable by its mode on Unix only")
	}
	ctx := context.Background()
	d, err := NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"backups/quadit-1.tar.gz", "ws/file-1"} {
		if err := d.Put(ctx, key, strings.NewReader("x"), ""); err != nil {
			t.Fatal(err)
		}
	}
	shut := filepath.Join(d.Root, "ws")
	if err := os.Chmod(shut, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(shut, 0o750) })
	n := 0
	if err := d.List(ctx, "backups/", func(string, int64) error { n++; return nil }); err != nil || n != 1 {
		t.Fatalf("listed %d, %v", n, err)
	}
	if err := d.Files(ctx, "", func(string, int64) error { n++; return nil }); err != nil {
		t.Fatalf("the files at the top: %v", err)
	}
}

func TestCloudBucket(t *testing.T) {
	b := memblob.OpenBucket(nil)
	defer b.Close()
	testStore(t, FromBucket(b, "s3", "quadit/"))
}

func TestMoveAndLayers(t *testing.T) {
	ctx := context.Background()
	disk, _ := NewDisk(t.TempDir())
	b := memblob.OpenBucket(nil)
	defer b.Close()
	cloud := FromBucket(b, "s3", "")
	disk.Put(ctx, "ws/old", strings.NewReader("old file"), "")
	both := Layered{Primary: cloud, Old: disk}
	both.Put(ctx, "ws/new", strings.NewReader("new file"), "")
	// Old files are still found before they are moved.
	r, _, err := both.Open(ctx, "ws/old")
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	if n, err := Move(ctx, disk, cloud, func(string) string { return "text/plain" }); err != nil || n != 1 {
		t.Fatalf("move = %d, %v", n, err)
	}
	if _, _, err := disk.Open(ctx, "ws/old"); !errors.Is(err, ErrNotFound) {
		t.Fatal("the moved file is still on disk")
	}
	r, _, err = cloud.Open(ctx, "ws/old")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(r)
	r.Close()
	if string(got) != "old file" {
		t.Fatalf("moved content = %q", got)
	}
}

// cutShort is a store that keeps only the first half of what is put.
type cutShort struct{ Store }

func (c cutShort) Put(ctx context.Context, key string, r io.Reader, contentType string) error {
	all, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	return c.Store.Put(ctx, key, bytes.NewReader(all[:len(all)/2]), contentType)
}

// TestAMoveKeepsWhatItCopies: a file moved to a cloud store keeps its media
// type, given or read from its first bytes; one whose copy comes out
// shorter than it is stays where it was, and the move says so.
func TestAMoveKeepsWhatItCopies(t *testing.T) {
	ctx := context.Background()
	b := memblob.OpenBucket(nil)
	defer b.Close()
	cloud := FromBucket(b, "s3", "")
	disk, _ := NewDisk(t.TempDir())
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 100)...)
	disk.Put(ctx, "ws/notes", strings.NewReader("# Notes"), "")
	disk.Put(ctx, "ws/picture.preview", bytes.NewReader(png), "")
	if _, err := Move(ctx, disk, cloud, func(key string) string { return map[string]string{"ws/notes": "text/markdown"}[key] }); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"ws/notes": "text/markdown", "ws/picture.preview": "image/png"} {
		a, err := b.Attributes(ctx, key)
		if err != nil || a.ContentType != want {
			t.Errorf("%s is stored as %q (%v), want %q", key, a.ContentType, err, want)
		}
	}

	disk.Put(ctx, "ws/long", strings.NewReader(strings.Repeat("x", 1000)), "")
	if n, err := Move(ctx, disk, cutShort{cloud}, func(string) string { return "" }); err == nil || n != 0 {
		t.Fatalf("moved %d, %v: a copy cut short was taken as the file", n, err)
	}
	if r, _, err := disk.Open(ctx, "ws/long"); err != nil {
		t.Fatalf("the file whose copy was cut short is gone: %v", err)
	} else {
		r.Close()
	}
	// The bad copy never reaches the key, where a store that looks in the
	// new place first would serve it, and the move removes no file there:
	// one put there meanwhile is good.
	if ok, err := b.Exists(ctx, "ws/long"); err != nil || ok {
		t.Fatalf("the copy cut short reached the key (%v)", err)
	}
	disk.Put(ctx, "ws/other", strings.NewReader(strings.Repeat("y", 1000)), "")
	watched := &deletes{Store: cutShort{cloud}}
	if _, err := Move(ctx, disk, watched, func(string) string { return "" }); err == nil {
		t.Fatal("a copy cut short was taken as the file")
	}
	for _, key := range watched.keys {
		if !strings.HasPrefix(key, ".moving/") {
			t.Fatalf("the move removed %s from the new store", key)
		}
	}
	if left := keysIn(t, b); slices.ContainsFunc(left, func(k string) bool { return strings.HasPrefix(k, ".moving/") }) {
		t.Fatalf("working copies left: %v", left)
	}
}

// deletes is a store that writes down the keys removed from it.
type deletes struct {
	Store
	keys []string
}

func (d *deletes) Delete(ctx context.Context, key string) error {
	d.keys = append(d.keys, key)
	return d.Store.Delete(ctx, key)
}

// keysIn lists a bucket's keys.
func keysIn(t *testing.T, b *gcblob.Bucket) []string {
	t.Helper()
	var keys []string
	it := b.List(nil)
	for {
		obj, err := it.Next(context.Background())
		if errors.Is(err, io.EOF) {
			return keys
		}
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, obj.Key)
	}
}

// failsMidway is a reader that gives some bytes and then an error.
type failsMidway struct{ n int }

func (f *failsMidway) Read(p []byte) (int, error) {
	if f.n == 0 {
		return 0, errors.New("the reader failed midway")
	}
	n := min(len(p), f.n)
	f.n -= n
	return n, nil
}

// TestACloudPutWhoseReaderFailsStoresNothing: a file whose reading fails
// partway is not kept in a cloud store cut short.
func TestACloudPutWhoseReaderFailsStoresNothing(t *testing.T) {
	ctx := context.Background()
	b := memblob.OpenBucket(nil)
	defer b.Close()
	cloud := FromBucket(b, "s3", "")
	if err := cloud.Put(ctx, "ws/cut", &failsMidway{n: 100}, "text/plain"); err == nil {
		t.Fatal("a put whose reader failed succeeded")
	}
	if ok, err := b.Exists(ctx, "ws/cut"); err != nil || ok {
		t.Fatalf("a cut file was stored (%v)", err)
	}
}

// movedMeanwhile is an old store whose file is moved to the new one just as
// it is looked for, between the layered store's two looks.
type movedMeanwhile struct {
	Store
	to Store
}

func (m movedMeanwhile) Open(ctx context.Context, key string) (io.ReadSeekCloser, time.Time, error) {
	if _, err := Move(ctx, m.Store, m.to, func(string) string { return "" }); err != nil {
		return nil, time.Time{}, err
	}
	return m.Store.Open(ctx, key)
}

func TestALayeredStoreFindsAFileMovedWhileItLooks(t *testing.T) {
	ctx := context.Background()
	disk, _ := NewDisk(t.TempDir())
	b := memblob.OpenBucket(nil)
	defer b.Close()
	cloud := FromBucket(b, "s3", "")
	disk.Put(ctx, "ws/old", strings.NewReader("old file"), "")
	both := Layered{Primary: cloud, Old: movedMeanwhile{Store: disk, to: cloud}}
	r, _, err := both.Open(ctx, "ws/old")
	if err != nil {
		t.Fatalf("a file moved while it was looked for: %v", err)
	}
	r.Close()
}

// TestRealBuckets runs the same checks against real services. Each is on
// when its variable holds the store's settings as JSON, as the admin area
// saves them:
//
//	QUADIT_TEST_FILES_S3='{"kind":"s3","bucket":"quadit","endpoint":"http://127.0.0.1:59000","access_key":"…","secret_key":"…"}'
//	QUADIT_TEST_FILES_AZURE, QUADIT_TEST_FILES_GCS likewise.
func TestRealBuckets(t *testing.T) {
	for _, name := range []string{"S3", "AZURE", "GCS"} {
		raw := os.Getenv("QUADIT_TEST_FILES_" + name)
		if raw == "" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			var c Config
			if err := json.Unmarshal([]byte(raw), &c); err != nil {
				t.Fatal(err)
			}
			// A folder of its own, so runs do not see each other's files.
			c.Prefix = fmt.Sprintf("test-%d", time.Now().UnixNano())
			if c.Kind == "azure" {
				// Make the container if it is not there yet.
				if cred, err := azblob.NewSharedKeyCredential(c.Account, c.AccountKey); err == nil {
					if cl, err := container.NewClientWithSharedKeyCredential(strings.TrimRight(c.Endpoint, "/")+"/"+c.Bucket, cred, nil); err == nil {
						cl.Create(context.Background(), nil)
					}
				}
			}
			s, err := Open(context.Background(), c, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			testStore(t, s)
			// A file bigger than one part, as an upload of a video would be.
			big := bytes.Repeat([]byte("quadit-"), 3<<20/7)
			if err := s.Put(context.Background(), "ws/big", bytes.NewReader(big), "application/octet-stream"); err != nil {
				t.Fatal(err)
			}
			r, _, err := s.Open(context.Background(), "ws/big")
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(r)
			r.Close()
			if err != nil || !bytes.Equal(got, big) {
				t.Fatalf("a %d byte file came back as %d bytes, %v", len(big), len(got), err)
			}
			if err := s.Delete(context.Background(), "ws/big"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestWritable: a store that can be used and takes a write is writable,
// and the test write leaves nothing behind; a folder that is not there is
// not, and is not made by asking.
func TestWritable(t *testing.T) {
	ctx := context.Background()
	b := memblob.OpenBucket(nil)
	defer b.Close()
	there := t.TempDir()
	for name, s := range map[string]Store{"a folder": &Disk{Root: there}, "a bucket": FromBucket(b, "s3", "")} {
		t.Run(name, func(t *testing.T) {
			if err := Writable(ctx, s); err != nil {
				t.Fatal(err)
			}
			if err := s.List(ctx, "", func(k string, _ int64) error { return fmt.Errorf("the test write left %s", k) }); err != nil {
				t.Fatal(err)
			}
		})
	}
	t.Run("a folder that is not there", func(t *testing.T) {
		gone := there + "/gone"
		if err := Writable(ctx, &Disk{Root: gone}); err == nil {
			t.Fatal("a folder that is not there is writable")
		}
		if _, err := os.Stat(gone); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("asking made the folder: %v", err)
		}
	})
}

// TestAFileBeingReadCanBeRemovedOrReplaced: a file opened with OpenFile may
// be replaced by another (Replace), or removed, while it is read, and the
// reader reads on what it opened: as on Unix, so on Windows. A file served
// from the disk store is opened so, and stored so.
func TestAFileBeingReadCanBeRemovedOrReplaced(t *testing.T) {
	dir := t.TempDir()
	path, other := filepath.Join(dir, "file"), filepath.Join(dir, "other")
	for name, text := range map[string]string{path: "what was opened", other: "what replaces it"} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f, err := OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := Replace(other, path); err != nil {
		t.Fatalf("replacing a file being read: %v", err)
	}
	if raw, err := io.ReadAll(f); err != nil || string(raw) != "what was opened" {
		t.Fatalf("the reader of the file replaced read %q, %v", raw, err)
	}
	g, err := OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if err := os.Remove(path); err != nil {
		t.Fatalf("removing a file being read: %v", err)
	}
	if raw, err := io.ReadAll(g); err != nil || string(raw) != "what replaces it" {
		t.Fatalf("the reader of the file removed read %q, %v", raw, err)
	}
	if _, err := OpenFile(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a file that is not there opened with %v", err)
	}
}

// TestAFilePutInNewFoldersSyncsTheirParents: the folders a put makes are
// synced into their parents, as the file is into its folder; a power loss
// leaves no file whose folder is not there.
func TestAFilePutInNewFoldersSyncsTheirParents(t *testing.T) {
	root := t.TempDir()
	disk, err := NewDisk(root)
	if err != nil {
		t.Fatal(err)
	}
	var synced []string
	syncDir = func(dir string) error { synced = append(synced, dir); return SyncDir(dir) }
	t.Cleanup(func() { syncDir = SyncDir })
	if err := disk.Put(context.Background(), "ws/a/b", strings.NewReader("x"), ""); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{root, filepath.Join(root, "ws"), filepath.Join(root, "ws", "a")} {
		if !slices.Contains(synced, dir) {
			t.Fatalf("%s was not synced (synced %v)", dir, synced)
		}
	}
}
