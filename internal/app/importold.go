package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/agrigoryan/quadit/internal/backup"
	"github.com/agrigoryan/quadit/internal/importold"
)

// importOldHelp is the help of quadit import-old.
const importOldHelp = `quadit import-old FILE [--workspace SLUG]... [--dry-run]
                                bring over a backup made by Quadit 0.12.1

On the server's machine, with the server stopped, into a fresh install:
make a backup with the old version (quadit backup), start this version on
a fresh data folder, and import the backup. --workspace brings only the
workspaces named, with their members; without it all come. --dry-run says
what comes and what does not, and writes nothing.

Sealed values (two-step sign-in, the vault, tokens, the passwords of
settings) come only when this install's secret is the old one's: copy the
old data folder's secret.key into the fresh one first (or set QUADIT_SECRET
as it was). Takes --data and --db like "quadit serve".
`

// importOldArgs are the arguments of quadit import-old.
type importOldArgs struct {
	o          Options
	file       string
	workspaces []string
	dryRun     bool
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
	fs.Usage = func() { fmt.Fprint(os.Stderr, importOldHelp) }
	var flags []string
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "-") {
			ia.file = args[i]
			continue
		}
		flags = append(flags, args[i])
		if !strings.Contains(args[i], "=") && strings.TrimLeft(args[i], "-") != "dry-run" && i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	fs.Parse(flags)
	return ia
}

// ImportOld brings the data of Quadit 0.12.1 into a fresh install from a
// backup that version made (package importold), printing what comes and
// what does not.
func ImportOld(args []string, _ string) int {
	ia := parseImportOldArgs(args)
	if ia.file == "" {
		fmt.Fprint(os.Stderr, importOldHelp)
		return 2
	}
	ctx := context.Background()
	st, sealer, err := ia.o.Open(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer st.Close()
	f, err := os.Open(ia.file)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer f.Close()
	im, err := importold.Read(ctx, st, sealer, f, ia.workspaces)
	switch {
	case errors.Is(err, backup.ErrNotEmpty):
		fmt.Fprintf(os.Stderr, "import failed: %v; nothing was imported.\nImport into a fresh install: start this version on a new, empty data folder (--data) or database (--db).\n", err)
		return 1
	case err != nil:
		fmt.Fprintf(os.Stderr, "import failed: %v; nothing was imported.\n", err)
		return 1
	}
	if ia.dryRun {
		fmt.Print(im.Report())
		fmt.Println("\nThis was a dry run: nothing was written. Run it again without --dry-run to import.")
		return 0
	}
	files, err := OpenFiles(ctx, st, sealer, ia.o.Data)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := im.Write(ctx, st, files); err != nil {
		if backup.Empty(ctx, st) == nil {
			fmt.Fprintf(os.Stderr, "import failed: %v; nothing was imported.\n", err)
		} else {
			fmt.Fprintf(os.Stderr, "imported, but: %v\n", err)
		}
		return 1
	}
	shellAudit(ctx, st, shellAction{action: "install.imported_from_old", targetType: "backup", data: map[string]string{"archive": ia.file}})
	fmt.Print(im.Report())
	fmt.Println("\nImported.")
	return 0
}
