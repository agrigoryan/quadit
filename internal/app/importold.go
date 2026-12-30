package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/backup"
	"github.com/agrigoryan/quadit/internal/importold"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/store/postgres"
	"github.com/agrigoryan/quadit/internal/store/sqlite"
)

// importOldHelp is the help of quadit import-old.
const importOldHelp = `quadit import-old FILE [--workspace SLUG]... [--dry-run] [--without-secrets]
                                bring over a backup made by Quadit 0.12.1

On the server's machine, with the server stopped, into a fresh install:
make a backup with the old version (quadit backup), and import it into
this version's new data folder (--data, --db). --workspace brings only the
workspaces named, with their members; without it all come. --dry-run says
what comes and what does not, and makes and writes nothing.

Sealed values (two-step sign-in, the vault, tokens, the passwords of
settings) come only when this install's secret opens them: copy the old
data folder's secret.key into the new one first (or set QUADIT_SECRET as
it was). When one would not come, the import is refused and names it;
--without-secrets imports without it.
`

// importOldArgs are the arguments of quadit import-old.
type importOldArgs struct {
	o          Options
	file       string
	workspaces []string
	dryRun     bool
	// withoutSecrets goes on although sealed values of the backup cannot
	// come: they are left out.
	withoutSecrets bool
}

// slugs is a flag given once per workspace.
type slugs []string

func (s *slugs) String() string     { return strings.Join(*s, ",") }
func (s *slugs) Set(v string) error { *s = append(*s, v); return nil }

// parseImportOldArgs reads quadit import-old's arguments. The archive may
// come before or after the flags.
func parseImportOldArgs(args []string) importOldArgs {
	var ia importOldArgs
	fs := flag.NewFlagSet("import-old", flag.ExitOnError)
	ia.o.registerFlags(fs)
	fs.Var((*slugs)(&ia.workspaces), "workspace", "bring only this workspace of the old install, by slug (again for more)")
	fs.BoolVar(&ia.dryRun, "dry-run", false, "say what comes and what does not, and write nothing")
	fs.BoolVar(&ia.withoutSecrets, "without-secrets", false, "import although sealed values of the backup cannot come; they are left out")
	fs.Usage = func() { fmt.Fprint(os.Stderr, importOldHelp) }
	var flags []string
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "-") {
			ia.file = args[i]
			continue
		}
		flags = append(flags, args[i])
		if !strings.Contains(args[i], "=") && !slices.Contains([]string{"dry-run", "without-secrets"}, strings.TrimLeft(args[i], "-")) && i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	ia.o.parseFlags(fs, flags)
	return ia
}

// ImportOld brings the data of Quadit 0.12.1 into a fresh install from a
// backup that version made (package importold), printing what comes and
// what does not. A dry run opens nothing of the install to write: a data
// folder that is not there stays so, and one that is is left as it was.
func ImportOld(args []string, _ string) int {
	ia := parseImportOldArgs(args)
	if ia.file == "" {
		fmt.Fprint(os.Stderr, importOldHelp)
		return 2
	}
	ctx := context.Background()
	secret, err := ia.o.existingSecret()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	var sealer *auth.Sealer
	if secret != nil {
		if sealer, err = auth.NewSealer(secret); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	f, err := os.Open(ia.file)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer f.Close()
	im, err := importold.Read(f, sealer, ia.workspaces)
	if err != nil {
		fmt.Fprintf(os.Stderr, "import failed: %v; nothing was imported.\n", err)
		return 1
	}
	if ia.dryRun {
		return dryRun(ctx, ia, im, secret != nil)
	}
	if left := im.Report().LeftOut; len(left) > 0 && !ia.withoutSecrets {
		// Nothing sealed is left behind unless it is asked for.
		if secret == nil {
			fmt.Fprint(os.Stderr, "import refused: this install has no secret yet, so these sealed values of the backup would not come:\n")
		} else {
			fmt.Fprint(os.Stderr, "import refused: this install's secret does not open these sealed values of the backup, which would not come:\n")
		}
		for _, v := range left {
			fmt.Fprintf(os.Stderr, "  - %s\n", v)
		}
		fmt.Fprintf(os.Stderr, "Nothing was imported. To bring them, import into a fresh install whose data folder holds the old install's secret.key (here %s), or with QUADIT_SECRET set as it was set there; or run it with --without-secrets to import without them.\n",
			filepath.Join(ia.o.Data, "secret.key"))
		return 1
	}
	// The data folder is the import's alone, as it is a server's: one
	// running on it is told to stop first.
	release, err := lockData(ia.o.Data)
	if err != nil {
		fmt.Fprintf(os.Stderr, "import failed: %v; nothing was imported.\n", err)
		return 1
	}
	defer release()
	st, sealer, err := ia.o.Open(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer st.Close()
	if secret == nil {
		// The install made its secret just now: what opens is read again
		// with it (none of what was sealed with another).
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if im, err = importold.Read(f, sealer, ia.workspaces); err != nil {
			fmt.Fprintf(os.Stderr, "import failed: %v; nothing was imported.\n", err)
			return 1
		}
	}
	if err := backup.Empty(ctx, st); err != nil {
		fmt.Fprintf(os.Stderr, "import failed: %v; nothing was imported.\n%s\n", err, freshInstall)
		return 1
	}
	files, err := OpenFiles(ctx, st, sealer, ia.o.Data)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	written, err := im.Write(ctx, st, files)
	switch written {
	case importold.NotWritten:
		fmt.Fprintf(os.Stderr, "import failed: %v; nothing was imported.\n", err)
		return 1
	case importold.Unsure:
		fmt.Fprintf(os.Stderr, "import failed: %v\n", err)
		return 1
	}
	shellAudit(ctx, st, shellAction{action: "install.imported_from_old", targetType: "backup", data: map[string]string{"archive": ia.file}})
	fmt.Print(im.Report())
	fmt.Println("\nImported.")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Imported, but %v\n", err)
		return 1
	}
	return 0
}

// freshInstall is what to do when the install is not empty.
const freshInstall = "Import into a fresh install: start this version on a new, empty data folder (--data) or database (--db)."

// dryRun prints what an import would bring into the install, which it
// only looks at: an absent data folder is an empty install, and nothing is
// made or written.
func dryRun(ctx context.Context, ia importOldArgs, im *importold.Import, hasSecret bool) int {
	fmt.Print(im.Report())
	fmt.Println()
	if !hasSecret {
		fmt.Printf("This install has no secret yet. To bring the sealed values, copy the old install's secret.key to %s (or set QUADIT_SECRET as it was set there) before importing.\n",
			filepath.Join(ia.o.Data, "secret.key"))
	}
	if len(im.Report().LeftOut) > 0 && !ia.withoutSecrets {
		fmt.Println("The import would need --without-secrets to go on without the sealed values listed above.")
	}
	if err := ia.o.emptyToRead(ctx); err != nil {
		fmt.Printf("The import would be refused: %v.\n%s\n", err, freshInstall)
	}
	fmt.Println("This was a dry run: nothing was written. Run it again without --dry-run to import.")
	return 0
}

// emptyToRead says whether the install is empty, as import-old requires,
// changing nothing of it: no folder, database or secret is made, and the
// database's schema is not brought up to date. A data folder or database
// file that is not there is an empty install.
func (o *Options) emptyToRead(ctx context.Context) error {
	var st store.Store
	var err error
	if strings.HasPrefix(o.DB, "postgres://") || strings.HasPrefix(o.DB, "postgresql://") {
		st, err = postgres.OpenToRead(ctx, o.DB)
	} else {
		path := o.DB
		if path == "" {
			path = filepath.Join(o.Data, "quadit.sqlite")
		}
		if _, serr := os.Stat(path); errors.Is(serr, fs.ErrNotExist) {
			return nil
		}
		st, err = sqlite.OpenToRead(ctx, path)
	}
	if err != nil {
		return err
	}
	defer st.Close()
	if v, err := st.SchemaVersion(ctx); err != nil || v == 0 {
		return err // a database with no schema yet is empty
	}
	return backup.Empty(ctx, st)
}
