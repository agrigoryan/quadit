// The cloud stores through gocloud.dev, the Config that picks one, and
// Layered and Move for going from one store to another.

package blob

import (
	"bytes"
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	gcblob "gocloud.dev/blob"
	"gocloud.dev/gcerrors"
)

// Config says where files are kept. It is the "files" setting of the
// admin area.
type Config struct {
	// Kind is disk (default), s3 (AWS S3, Cloudflare R2, MinIO and anything
	// else that speaks S3), gcs (Google Cloud Storage) or azure (Azure Blob).
	Kind   string `json:"kind"`
	Bucket string `json:"bucket"` // the bucket, or the Azure container
	Prefix string `json:"prefix"` // a folder inside it, optional

	// s3
	Region    string `json:"region"`
	Endpoint  string `json:"endpoint"` // for R2, MinIO and others; empty for AWS
	AccessKey string `json:"access_key"`
	SecretKey string `json:"secret_key"`
	PathStyle bool   `json:"path_style"`

	// gcs: a service account key as JSON; empty uses the machine's identity
	Credentials string `json:"credentials"`

	// azure
	Account    string `json:"account"`
	AccountKey string `json:"account_key"`
}

// Kinds lists the kinds of file store.
var Kinds = []string{"disk", "s3", "gcs", "azure"}

// Open returns the file store a Config describes. Disk keeps files under
// dataDir/files; each cloud kind is opened in its own file.
func Open(ctx context.Context, c Config, dataDir string) (Store, error) {
	var b *gcblob.Bucket
	var err error
	switch c.Kind {
	case "", "disk":
		return NewDisk(filepath.Join(dataDir, "files"))
	case "s3":
		b, err = openS3(ctx, c)
	case "gcs":
		b, err = openGCS(ctx, c)
	case "azure":
		b, err = openAzure(ctx, c)
	default:
		return nil, fmt.Errorf("file storage: unknown kind %q; kinds are: %s", c.Kind, strings.Join(Kinds, ", "))
	}
	if err != nil {
		return nil, err
	}
	prefix := strings.Trim(c.Prefix, "/")
	if prefix != "" {
		prefix += "/"
	}
	return &cloud{b: b, kind: c.Kind, prefix: prefix}, nil
}

// need says that a kind of store cannot be opened without a setting.
func (c Config) need(what, v string) error {
	if v == "" {
		return fmt.Errorf("file storage: %s needs %s", c.Kind, what)
	}
	return nil
}

// orDefault is v, or def when v is empty.
func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// cloud is a bucket in a cloud store.
type cloud struct {
	b      *gcblob.Bucket
	kind   string
	prefix string
}

// FromBucket wraps an open bucket. Tests use it with an in-memory bucket.
func FromBucket(b *gcblob.Bucket, kind, prefix string) Store {
	return &cloud{b: b, kind: kind, prefix: prefix}
}

// Kind names the cloud: s3, gcs or azure.
func (c *cloud) Kind() string { return c.kind }

// Check lists one key of the bucket: the bucket is there and the
// credentials may read it.
func (c *cloud) Check(ctx context.Context) error {
	there, err := c.b.IsAccessible(ctx)
	if err != nil {
		return err
	}
	if !there {
		return fmt.Errorf("blob: the %s bucket is not there", c.kind)
	}
	return nil
}

// Put writes everything read from r under key. A read that fails partway
// stores nothing: the write is called off before it is closed, as closing
// it would keep what was written so far.
func (c *cloud) Put(ctx context.Context, key string, r io.Reader, contentType string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w, err := c.b.NewWriter(ctx, c.prefix+key, &gcblob.WriterOptions{ContentType: contentType})
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, r); err != nil {
		cancel()
		return errors.Join(err, w.Close())
	}
	return w.Close()
}

// copyKey copies src to dst within the bucket, by the cloud itself.
func (c *cloud) copyKey(ctx context.Context, dst, src string) error {
	return c.b.Copy(ctx, c.prefix+dst, c.prefix+src, nil)
}

// Open reads key, with the time it was last written.
func (c *cloud) Open(ctx context.Context, key string) (io.ReadSeekCloser, time.Time, error) {
	// The reader outlives this call, so it must not die with the request
	// that opened it being a little slow: the caller closes it.
	r, err := c.b.NewReader(ctx, c.prefix+key, nil)
	if err != nil {
		if gcerrors.Code(err) == gcerrors.NotFound {
			return nil, time.Time{}, ErrNotFound
		}
		return nil, time.Time{}, err
	}
	return r, r.ModTime(), nil
}

// Delete removes key; a key that holds nothing is not an error.
func (c *cloud) Delete(ctx context.Context, key string) error {
	if err := c.b.Delete(ctx, c.prefix+key); err != nil && gcerrors.Code(err) != gcerrors.NotFound {
		return err
	}
	return nil
}

// List calls each with every key under prefix, and its size.
func (c *cloud) List(ctx context.Context, prefix string, each func(string, int64) error) error {
	it := c.b.List(&gcblob.ListOptions{Prefix: c.prefix + prefix})
	for {
		obj, err := it.Next(ctx)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if obj.IsDir {
			continue
		}
		if err := each(strings.TrimPrefix(obj.Key, c.prefix), obj.Size); err != nil {
			return err
		}
	}
}

// Files calls each with every key directly in dir, and its size.
func (c *cloud) Files(ctx context.Context, dir string, each func(string, int64) error) error {
	it := c.b.List(&gcblob.ListOptions{Prefix: c.prefix + dir, Delimiter: "/"})
	for {
		obj, err := it.Next(ctx)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if obj.IsDir {
			continue
		}
		if err := each(strings.TrimPrefix(obj.Key, c.prefix), obj.Size); err != nil {
			return err
		}
	}
}

// Layered reads from the first store that has a key and writes to the
// first. It is how an install moves from disk to a cloud store without a
// gap: new files go to the cloud, old ones are still found on disk until
// they are copied over.
type Layered struct {
	Primary Store
	Old     Store
}

// Kind is the kind of the store written to.
func (l Layered) Kind() string { return l.Primary.Kind() }

// Check checks the store written to; the old one is only read from.
func (l Layered) Check(ctx context.Context) error { return l.Primary.Check(ctx) }

// Put writes to the primary store.
func (l Layered) Put(ctx context.Context, key string, r io.Reader, ct string) error {
	return l.Primary.Put(ctx, key, r, ct)
}

// Open reads from the primary store, or from the old one when the primary
// has nothing under key. A key neither has is looked for once more in the
// primary: a move (Move) may have taken it there between the two looks, so
// ErrNotFound means the key is truly gone.
func (l Layered) Open(ctx context.Context, key string) (io.ReadSeekCloser, time.Time, error) {
	r, t, err := l.Primary.Open(ctx, key)
	if !errors.Is(err, ErrNotFound) {
		return r, t, err
	}
	r, t, err = l.Old.Open(ctx, key)
	if errors.Is(err, ErrNotFound) {
		return l.Primary.Open(ctx, key)
	}
	return r, t, err
}

// Delete removes key from both stores.
func (l Layered) Delete(ctx context.Context, key string) error {
	return errors.Join(l.Primary.Delete(ctx, key), l.Old.Delete(ctx, key))
}

// List lists the keys of both stores, each once.
func (l Layered) List(ctx context.Context, prefix string, each func(string, int64) error) error {
	seen := map[string]bool{}
	if err := l.Primary.List(ctx, prefix, func(k string, n int64) error { seen[k] = true; return each(k, n) }); err != nil {
		return err
	}
	return l.Old.List(ctx, prefix, func(k string, n int64) error {
		if seen[k] {
			return nil
		}
		return each(k, n)
	})
}

// Files lists the files directly in dir of both stores, each once.
func (l Layered) Files(ctx context.Context, dir string, each func(string, int64) error) error {
	seen := map[string]bool{}
	if err := l.Primary.Files(ctx, dir, func(k string, n int64) error { seen[k] = true; return each(k, n) }); err != nil {
		return err
	}
	return l.Old.Files(ctx, dir, func(k string, n int64) error {
		if seen[k] {
			return nil
		}
		return each(k, n)
	})
}

// ErrUnusable is what every call of an Unusable store returns, with why:
// the store that is set cannot be used now, and may be later.
var ErrUnusable = errors.New("file storage cannot be used")

// Unusable stands in for a file store that is set but cannot be used: it
// is still being opened, could not be opened, or refused a test write.
// Every call answers why, so that meanwhile nothing is written to, or
// looked for in, another store.
type Unusable struct {
	Set string // the kind of store that is set: s3, gcs or azure, or unknown while the setting cannot be read
	Err error  // why it cannot be used
}

func (u Unusable) why() error {
	return fmt.Errorf("%w: the %s store: %w", ErrUnusable, u.Set, u.Err)
}

// Kind is the kind of store that is set.
func (u Unusable) Kind() string { return u.Set }

// Check says why the store cannot be used.
func (u Unusable) Check(context.Context) error { return u.why() }

// Put stores nothing, and says why.
func (u Unusable) Put(context.Context, string, io.Reader, string) error { return u.why() }

// Delete removes nothing, and says why.
func (u Unusable) Delete(context.Context, string) error { return u.why() }

// List lists nothing, and says why.
func (u Unusable) List(context.Context, string, func(string, int64) error) error {
	return u.why()
}

// Files lists nothing, and says why.
func (u Unusable) Files(context.Context, string, func(string, int64) error) error {
	return u.why()
}

// Open reads nothing, and says why.
func (u Unusable) Open(context.Context, string) (io.ReadSeekCloser, time.Time, error) {
	return nil, time.Time{}, u.why()
}

// Move copies every file from one store to another, and removes each from
// the first once its copy is there whole: as long as the original, and
// with the same MD5 where the store it went to keeps one. Each is stored
// with the media type typeOf gives its key, or, where that is "", the one
// its first bytes say. It returns how many files it moved; a file whose
// copy is not whole stays where it was, and the move stops there.
//
// A copy is written under a working key (movingPrefix) and checked there,
// then put under its own key whole: a store that looks in the new place
// first never serves one that is not whole, and the move never removes a
// file under its own key, where another may have put a good one since.
func Move(ctx context.Context, from, to Store, typeOf func(key string) string) (int, error) {
	sizes := map[string]int64{}
	var keys []string
	if err := from.List(ctx, "", func(k string, n int64) error { keys = append(keys, k); sizes[k] = n; return nil }); err != nil {
		return 0, err
	}
	moved := 0
	for _, k := range keys {
		if err := moveOne(ctx, from, to, k, sizes[k], typeOf(k)); err != nil {
			return moved, err
		}
		if err := from.Delete(ctx, k); err != nil {
			return moved, err
		}
		moved++
	}
	return moved, nil
}

// movingPrefix is where Move writes a copy before it is checked.
const movingPrefix = ".moving/"

// moveOne copies key, of size bytes, to its working key in to, checks it
// there, and puts it under key.
func moveOne(ctx context.Context, from, to Store, key string, size int64, contentType string) error {
	working := movingPrefix + key
	defer to.Delete(context.WithoutCancel(ctx), working) //nolint:errcheck // one left is only space, and is written over by the next try
	sum, err := copyOne(ctx, from, to, key, working, contentType)
	if err != nil {
		return fmt.Errorf("copy %s: %w", key, err)
	}
	got, stored, err := describe(ctx, to, working)
	if err != nil {
		return fmt.Errorf("check %s: %w", key, err)
	}
	if got != size || stored != nil && !bytes.Equal(stored, sum) {
		return fmt.Errorf("check %s: the copy is not the file (%d bytes of %d, or another checksum); the file is left where it was", key, got, size)
	}
	if c, ok := to.(interface {
		copyKey(ctx context.Context, dst, src string) error
	}); ok {
		err = c.copyKey(ctx, key, working)
	} else {
		// A store that cannot copy by itself (the disk) puts a file whole.
		_, err = copyOne(ctx, to, to, working, key, contentType)
	}
	if err != nil {
		return fmt.Errorf("put %s in place: %w", key, err)
	}
	return nil
}

// copyOne copies key from one store to dst in the other, as contentType
// or, when that is "", as what its first bytes are, and returns its MD5.
func copyOne(ctx context.Context, from, to Store, key, dst, contentType string) ([]byte, error) {
	r, _, err := from.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if contentType == "" {
		head := make([]byte, 512)
		n, err := io.ReadFull(r, head)
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			return nil, err
		}
		contentType = http.DetectContentType(head[:n])
		if _, err := r.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
	}
	// MD5, as that is the checksum the stores keep; it checks a copy, and
	// secures nothing.
	sum := md5.New()
	if err := to.Put(ctx, dst, io.TeeReader(r, sum), contentType); err != nil {
		return nil, err
	}
	return sum.Sum(nil), nil
}

// describe tells the size of what a store keeps under key, and its MD5
// when the store keeps one (nil when not).
func describe(ctx context.Context, s Store, key string) (int64, []byte, error) {
	if c, ok := s.(*cloud); ok {
		a, err := c.b.Attributes(ctx, c.prefix+key)
		if err != nil {
			return 0, nil, err
		}
		return a.Size, a.MD5, nil
	}
	r, _, err := s.Open(ctx, key)
	if err != nil {
		return 0, nil, err
	}
	defer r.Close()
	size, err := r.Seek(0, io.SeekEnd)
	return size, nil, err
}
