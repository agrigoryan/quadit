// An archive opened to be read by something else than a restore: the rows
// of its tables and its stored files, as a restore would load them, for a
// reader that decides what to make of them (quadit import-old).

package backup

import (
	"io"
	"strings"

	"github.com/agrigoryan/quadit/internal/auth"
)

// Archive is an archive read whole and checked (Open), to be read again.
type Archive struct {
	Manifest Manifest
	// Schema and Version are what made it: the schema version of its
	// database and the version of Quadit, as its first member says. An
	// archive made before the first member existed says schema 0.
	Schema  int
	Version string

	made madeBy
	r    io.ReadSeeker
}

// Open reads a whole archive and checks it as Verify does: a damaged one is
// ErrDamaged. It says nothing of whether this Quadit can restore it.
func Open(r io.ReadSeeker) (*Archive, error) {
	a := &Archive{r: r}
	m, err := check(r, func(made madeBy) error { a.made = made; return nil })
	if err != nil {
		return nil, err
	}
	a.Manifest, a.Schema, a.Version = m, a.made.Schema, a.made.Version
	return a, nil
}

// SealedWith says whether the archive's stored secrets were sealed with
// sealer's install secret, so that sealer opens them. An archive that does
// not say which secret sealed them was not.
func (a *Archive) SealedWith(sealer *auth.Sealer) bool { return a.made.sealedWith(sealer) }

// Read reads the archive again from its start. It hands table the rows of
// each table, a table's rows in one call or several, in the order a
// restore loads them: the tables in the order the archive holds them (the
// order of the version that made it), and within a table a row after the
// row of the same table it points at. An upload that was still arriving
// comes set back to its start, as its parts are not in an archive. It
// hands file each stored file, by its key in file storage, to be read
// before it returns. Either stops the reading by returning an error, which
// Read returns.
func (a *Archive) Read(table func(name string, rows []map[string]any) error, file func(key string, body io.Reader) error) error {
	if _, err := a.r.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err := read(a.r, func(name string, body io.Reader) error {
		if key, ok := strings.CutPrefix(name, "files/"); ok {
			return file(key, body)
		}
		if name, ok := tableOf(name); ok {
			return rowsOf(name, body, func(rows []map[string]any) error { return table(name, rows) })
		}
		return nil
	})
	return err
}
