// The report of an import: what comes and what does not, printed before
// anything is written (quadit import-old --dry-run) and again after.

package importold

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/store"
)

// Report is what an import brings and what it does not.
type Report struct {
	Version string // the Quadit that made the archive
	MadeAt  int64  // when it was made, Unix ms
	// Sealed is how many of the archive's sealed values come: each that
	// this install's secret opens. LeftOut names those that do not.
	Sealed int
	// Rows are the rows that come, by workspace slug ("" for the install's
	// own: people, settings, the audit log) and table. Every workspace that
	// comes is there.
	Rows map[string]map[string]int
	// StoredFiles are the stored files that come, by workspace slug.
	StoredFiles map[string]int
	// NotCarried are the rows of what comes that do not come, by table:
	// the tables not carried, and the rows named below (people of no
	// workspace that comes, recovery codes and vault secrets left out,
	// settings that do not come).
	NotCarried map[string]int
	// PeopleLeft are the people who do not come, in no workspace that does.
	PeopleLeft []string
	// MakerLeft is how many people and agents come without who made them,
	// who does not come.
	MakerLeft int
	// LeasesLetGo are the tasks whose lease comes let go of.
	LeasesLetGo []string
	// UploadsRestart is how many uploads still arriving at the backup come
	// set back to their start.
	UploadsRestart int
	// What the people who come have to sign in with, whether or not it
	// works here (that depends on this install's settings and address): a
	// password, a passkey (some both), neither; and among them, those with
	// a two-step sign-in, a connected account, or turned off.
	Password, Passkey, Neither    int
	TwoStep, Connected, TurnedOff int
	// NoAdminSignsIn: no administrator who comes, and is not turned off,
	// has a password or a passkey.
	NoAdminSignsIn bool

	// HistoryOnly are the people who come only for what they did in the
	// workspaces that come, which they are no longer members of: they come
	// unable to sign in.
	HistoryOnly []string
	SlugTaken   []string // the workspaces in the trash whose slug another took, as the report names them
	Agents      []string // the agents, which come suspended with no program ("@artist in games")
	Helpers     []string // the helpers made for one task, which come removed
	Approvals   []string // the approvals still open, and questions asked of helpers, which come closed (`OPS-1 "Delete the old notes?" in games`)
	// HelperTasks are the open tasks a helper had or that waited on one,
	// which come no one's and waiting on no one ("SVA-5 (assigned to @helper)").
	HelperTasks []string
	// ClaimsLetGo is how many claims on resources held or waited for one
	// at the backup, and come let go of then.
	ClaimsLetGo int
	// WaitsCleared are the tasks that waited on an answer to a question no
	// longer open after the import, which come waiting on no one.
	WaitsCleared []string
	LeftOut      []string // the sealed values that do not come, each named
	// OldFileStorage is where the old install kept its files, if its
	// setting said ("s3 bucket b"): the setting does not come.
	OldFileStorage string
	// MetricsTokenNew: the metrics token did not open, and a new one takes
	// its place.
	MetricsTokenNew bool
	Missing         []string // the stored files the archive already lacked, by key
	Strays          []string // the stored files no ready file row names, which do not come, by key
}

// finish puts the report's lists in a steady order.
func (r *Report) finish() {
	for _, list := range [][]string{r.PeopleLeft, r.LeasesLetGo, r.HistoryOnly, r.SlugTaken, r.Agents, r.Helpers, r.HelperTasks, r.WaitsCleared, r.Approvals, r.LeftOut, r.Missing, r.Strays} {
		slices.Sort(list)
	}
}

// String is the report as a person reads it, ending with what to do next.
func (r Report) String() string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("A backup made by Quadit %s on %s.", r.Version, time.UnixMilli(r.MadeAt).UTC().Format("2006-01-02 15:04 UTC"))
	line("")
	line("What comes:")
	for _, slug := range slices.Sorted(maps.Keys(r.Rows)) {
		if slug == "" {
			continue
		}
		line("  %s: %s, stored files %d", slug, counts(r.Rows[slug]), r.StoredFiles[slug])
	}
	line("  the install: %s", counts(r.Rows[""]))
	if len(r.SlugTaken) > 0 {
		line("Workspaces in the trash whose slug a workspace took since come too, still in the trash: %s.", strings.Join(r.SlugTaken, ", "))
	}
	line("People, by what each has to sign in with (whether it works here depends on this install's settings and address): a password %d, a passkey %d, neither %d; two-step sign-in %d, a connected account %d (once its provider is set up here); turned off %d. Everyone signs in again.",
		r.Password, r.Passkey, r.Neither, r.TwoStep, r.Connected, r.TurnedOff)
	if r.NoAdminSignsIn {
		line("Warning: no administrator who comes, and is not turned off, has a password or a passkey. After the import, give one a password with \"quadit admin reset-password EMAIL\".")
	}
	if len(r.PeopleLeft) > 0 {
		line("People in no workspace that comes do not come: %s.", strings.Join(r.PeopleLeft, ", "))
	}
	if r.MakerLeft > 0 {
		line("People and agents whose maker does not come come with no maker: %d.", r.MakerLeft)
	}
	if len(r.HistoryOnly) > 0 {
		line("No longer members of what comes, these come for what they did, unable to sign in (no password, passkey, connected account or two-step sign-in; turned off): %s.", strings.Join(r.HistoryOnly, ", "))
	}
	if len(r.Agents) > 0 {
		line("Agents come suspended, with no program: %s.", strings.Join(r.Agents, ", "))
	}
	if len(r.Helpers) > 0 {
		line("Helpers made for one task come removed: %s.", strings.Join(r.Helpers, ", "))
	}
	if len(r.HelperTasks) > 0 {
		line("Their open tasks come as a removal leaves them, no one's and waiting on no one: %s.", strings.Join(r.HelperTasks, ", "))
	}
	if len(r.LeasesLetGo) > 0 {
		line("Tasks held under a lease come let go of: %s.", strings.Join(r.LeasesLetGo, ", "))
	}
	if r.UploadsRestart > 0 {
		line("Uploads still arriving at the backup come set back to their start: %d.", r.UploadsRestart)
	}
	if r.ClaimsLetGo > 0 {
		line("Claims on resources held or waiting at the backup come let go of then: %d.", r.ClaimsLetGo)
	}
	if len(r.WaitsCleared) > 0 {
		line("Tasks that waited on an answer to a question no longer open come waiting on no one: %s.", strings.Join(r.WaitsCleared, ", "))
	}
	if len(r.Approvals) > 0 {
		line("Approvals still open, and questions asked of helpers, come closed as not needed (to ask again): %s.", strings.Join(r.Approvals, ", "))
	}
	if r.Sealed > 0 {
		line("Sealed values (two-step sign-in, the vault, tokens, passwords of settings) that come, as this install's secret opens them: %d.", r.Sealed)
	}
	if r.OldFileStorage != "" {
		line("Stored files are written into this install's own file storage, as it is set when the import runs. The old install's file storage setting (%s) does not come: set a bucket up again in the admin area if one is wanted.", r.OldFileStorage)
	}
	if r.MetricsTokenNew {
		line("The metrics token does not open with this install's secret: a new one takes its place, so /metrics stays closed. Set metrics.token again in the admin area for whatever reads /metrics.")
	}
	if len(r.LeftOut) > 0 {
		line("Sealed values this install's secret does not open, which do not come:")
		for _, v := range r.LeftOut {
			line("  - %s", v)
		}
		line("To bring them, start again with a fresh data folder holding the old install's secret.key (or QUADIT_SECRET set as it was).")
	}
	if len(r.Missing) > 0 {
		line("Stored files the backup already lacked, which do not come: %s.", strings.Join(r.Missing, ", "))
	}
	if len(r.Strays) > 0 {
		line("Stored files no finished upload names, which do not come: %s.", strings.Join(r.Strays, ", "))
	}
	line("Not carried: %s.", cmp.Or(counts(r.NotCarried), "nothing"))
	if r.NotCarried["audit_log"] > 0 {
		line("  (with --workspace the install's audit log stays behind: it names people and what they did that do not come)")
	}
	line("  (the activity history, the inbox, sign-in sessions, invitations, API tokens, and what agents listened and connected with; and the rows named above)")
	line("")
	line("Next: start the server and sign in with your old password. Agents have no program: give each one a program in Settings, Agents, and turn it on.")
	return b.String()
}

// counts is "table rows" for each table with rows, in the order tables
// load, and the tables this version no longer has last.
func counts(rows map[string]int) string {
	place := func(table string) int {
		if i := tableIndex(table); i >= 0 {
			return i
		}
		return len(store.Tables())
	}
	tables := slices.Collect(maps.Keys(rows))
	slices.SortFunc(tables, func(a, b string) int { return cmp.Or(cmp.Compare(place(a), place(b)), strings.Compare(a, b)) })
	var out []string
	for _, t := range tables {
		if rows[t] > 0 {
			out = append(out, fmt.Sprintf("%s %d", t, rows[t]))
		}
	}
	return strings.Join(out, ", ")
}
