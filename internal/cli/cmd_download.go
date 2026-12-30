// The download command: a file the member may see, saved on this computer.

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/runfiles"
)

// download saves a file, named by its id or by the address quadit show
// prints, and prints the path it wrote. The file is read from the server
// of the connection, so its token goes nowhere else: an address on another
// host is refused. Without out= the file goes in the current folder under
// its own name, or the first free one beside it (run-2.log), so nothing is
// written over; in an agent's run it goes in the run's own folder instead
// (inRunFolder). out= names the file to write, or the folder to write it in.
// preview=1 saves the small preview of an image or a clip instead. A dry
// run says where the file would go and saves nothing.
func (r *runner) download(in input) error {
	fileID, address, err := fileOf(in.pos[0])
	if err != nil {
		return err
	}
	raw, err := r.c.JSON(r.ctx, "/files/"+url.PathEscape(fileID), nil)
	var f struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	}
	if err == nil {
		err = json.Unmarshal(raw, &f)
	}
	// The address the server gives a file may name it otherwise than the
	// connection does (localhost for 127.0.0.1, a public name): either is
	// this server. The token was sent only to the connection's own.
	if address != nil && !sameServerAs(address, r.c.URL) && (err != nil || !sameServerAs(address, f.URL)) {
		return fmt.Errorf("%s is on %s, not on %s where this connection signs in: quadit sends its sign-in only there", in.pos[0], address.Host, r.c.URL)
	}
	if err != nil {
		return err
	}

	// Any name but preview is the file itself: one of the server's own
	// asks for it whatever the file is called, even preview.
	path, name := "/f/"+url.PathEscape(fileID)+"/original", safeFileName(f.Name, fileID)
	preview := slices.Contains([]string{"1", "true", "yes"}, strings.ToLower(firstValue(in.f["preview"])))
	if preview {
		path = "/f/" + url.PathEscape(fileID) + "/preview"
	}
	out := firstValue(in.f["out"])
	if out != "" {
		if st, err := os.Stat(out); err == nil && st.IsDir() {
			name, out = filepath.Join(out, name), ""
		}
	} else if name, err = r.inRunFolder(name); err != nil {
		return err
	}
	if r.dry {
		target := out
		if target == "" {
			if preview {
				// Only the preview's type says its name: a clip's is a JPEG.
				head, err := r.c.download(r.ctx, path, http.MethodHead)
				if err != nil {
					return err
				}
				head.Body.Close()
				name = previewName(name, head.Header.Get("Content-Type"))
			}
			target = freeName(name)
		}
		fmt.Fprintf(r.out, "would save %s to %s\n", f.Name, target)
		return nil
	}

	resp, err := r.c.download(r.ctx, path, http.MethodGet)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var written string
	switch {
	case out != "":
		written, err = saveOver(out, resp.Body)
	case preview:
		written, err = saveBeside(previewName(name, resp.Header.Get("Content-Type")), resp.Body)
	default:
		written, err = saveBeside(name, resp.Body)
	}
	if err != nil {
		return err
	}
	if abs, err := filepath.Abs(written); err == nil {
		written = abs
	}
	fmt.Fprintln(r.out, written)
	return nil
}

// inRunFolder is where a file saved with no out= goes: name itself, in the
// current folder; in an agent's run, name in the run's own folder of
// temporary files (runfiles), as the current one is a project's and what an
// agent saves to look at is no change to it. A dry run makes no folder.
func (r *runner) inRunFolder(name string) (string, error) {
	dir := runfiles.Dir(os.Getenv("QUADIT_RUN"))
	if dir == "" {
		return name, nil
	}
	if !r.dry {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
	}
	return filepath.Join(dir, name), nil
}

// fileOf reads what names a file: its id, or its address (/f/ID/NAME),
// which is given back to be checked against the server.
func fileOf(ref string) (fileID string, address *url.URL, err error) {
	if !strings.Contains(ref, "://") {
		return ref, nil, nil
	}
	address, err = url.Parse(ref)
	if err != nil {
		return "", nil, fmt.Errorf("%s is not an address: %w", ref, err)
	}
	_, rest, found := strings.Cut(address.Path, "/f/")
	fileID, _, _ = strings.Cut(rest, "/")
	if !found || fileID == "" {
		return "", nil, fmt.Errorf("%s is not a file's address (…/f/ID/NAME): give the address quadit show prints, or the file's id", ref)
	}
	return fileID, address, nil
}

// sameServerAs reports whether address is on the server at base.
func sameServerAs(address *url.URL, base string) bool {
	u, err := url.Parse(base)
	return err == nil && sameServer(address, u)
}

// safeFileName is a file's name as one name in this folder: separators
// are taken out, and a name that would still be elsewhere (on Windows, on
// another drive, D:report.txt, or a device's, CON) or is empty is the
// file's id, with the extension when that is a plain one.
func safeFileName(name, fileID string) string {
	name = strings.NewReplacer("/", "_", `\`, "_").Replace(name)
	if name != "." && filepath.IsLocal(name) {
		return name
	}
	if ext := filepath.Ext(name); plainExtension.MatchString(ext) {
		return fileID + ext
	}
	return fileID
}

// plainExtension is an extension a file named by its id may keep.
var plainExtension = regexp.MustCompile(`^\.[A-Za-z0-9]{1,10}$`)

// previewName is where a file's preview is saved beside it: screen.png's
// is screen-preview.png, with the extension of the preview's own type when
// it has one of its own (a clip's sheet of stills is a JPEG).
func previewName(name, contentType string) string {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if own, known := pictureExtensions[strings.TrimSpace(strings.Split(contentType, ";")[0])]; known {
		ext = own
	}
	return stem + "-preview" + ext
}

// pictureExtensions are the extensions of the types a preview is made in.
var pictureExtensions = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}

// saveOver writes body to path, in place of any file there, and gives the
// path; a download that stops half way leaves the file as it was.
func saveOver(path string, body io.Reader) (string, error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".quadit-download-*")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(tmp, body)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name()) // a part written is of no use
		return "", err
	}
	return path, nil
}

// besideNames are the names a file called name is saved under, in turn,
// until one is free: name, then name-2, name-3 … (before the extension).
func besideNames(name string) func(yield func(string) bool) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	return func(yield func(string) bool) {
		if !yield(name) {
			return
		}
		for n := 2; ; n++ {
			if !yield(fmt.Sprintf("%s-%d%s", stem, n, ext)) {
				return
			}
		}
	}
}

// freeName is the name saveBeside would save a file called name under now.
func freeName(name string) string {
	for path := range besideNames(name) {
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			return path
		}
	}
	return name
}

// saveBeside writes body to a new file named name, or, when that is taken,
// the first free one of besideNames, and gives the path it wrote; a
// download that stops half way leaves nothing.
func saveBeside(name string, body io.Reader) (string, error) {
	var file *os.File
	var path string
	for path = range besideNames(name) {
		var err error
		file, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	_, err := io.Copy(file, body)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path) // a part written is of no use
		return "", err
	}
	return path, nil
}
