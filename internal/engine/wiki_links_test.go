package engine_test

import (
	"context"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// titleReads counts the reads of pages made inside writes, but for those
// of one page.
type titleReads struct {
	store.Store
	n *int
}

func (s titleReads) Write(ctx context.Context, workspaceID string, fn func(store.Tx) error) error {
	return s.Store.Write(ctx, workspaceID, func(tx store.Tx) error { return fn(titleReadsTx{tx, s.n}) })
}

type titleReadsTx struct {
	store.Tx
	n *int
}

func (tx titleReadsTx) List(ctx context.Context, dst any, q store.Q) error {
	if _, pages := dst.(*[]core.Doc); pages && q.Limit == 0 { // not the read of the last page, for a new one's rank
		*tx.n++
	}
	return tx.Tx.List(ctx, dst, q)
}

// TestAPageNamedByItsTitle: [[Title]] links the one page of that title,
// written in its case or another (beyond ASCII too), the page written in
// the same case first; a title two pages have links neither. However many
// titles a text names, and however often, the pages are read once.
func TestAPageNamedByItsTitle(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		page := func(title string) string { return w.do(w.owner.ID, "doc.create", M{"title": title}).Ref }
		art, upper, lower, angst := page("Art guide"), page("Plan"), page("plan"), page("Ärger")
		page("Twice")
		page("Twice")
		links := func(from string) map[string]bool {
			var refs []core.Ref
			if err := w.db().List(context.Background(), &refs, store.Where(store.Eq("from_id", from))); err != nil {
				t.Fatal(err)
			}
			out := map[string]bool{}
			for _, r := range refs {
				out[r.ToID] = true
			}
			return out
		}

		reads := 0
		w.e = engine.New(titleReads{Store: st, n: &reads}, nil)
		text := strings.Repeat("[[art GUIDE]] [[plan]] [[ärger]] [[Twice]] [[Nowhere]] ", 20)
		got := links(w.do(w.owner.ID, "doc.create", M{"title": "Links", "markdown": text + "\n"}).Ref)
		if len(got) != 3 || !got[art] || !got[lower] || !got[angst] || got[upper] {
			t.Fatalf("linked %v; want the art guide, plan as written and Ärger", got)
		}
		if reads > 2 { // the ASCII titles in one read; the one beyond ASCII that none matched in a second
			t.Fatalf("the pages were read %d times for one text", reads)
		}
	})
}

// TestATitleBeyondASCIITwoPagesShareInAnotherCaseLinksNeither: [[ÉCOLE]]
// with pages École and école names two pages, as [[Twice]] does, and links
// neither; [[École]] names the one written so.
func TestATitleBeyondASCIITwoPagesShareInAnotherCaseLinksNeither(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		page := func(title string) string { return w.do(w.owner.ID, "doc.create", M{"title": title}).Ref }
		upper, _ := page("École"), page("école")
		linked := func(text string) []core.Ref {
			from := w.do(w.owner.ID, "doc.create", M{"title": "Links", "markdown": text + "\n"}).Ref
			var refs []core.Ref
			if err := w.db().List(context.Background(), &refs, store.Where(store.Eq("from_id", from), store.Eq("to_type", "doc"))); err != nil {
				t.Fatal(err)
			}
			return refs
		}
		if refs := linked("[[ÉCOLE]]"); len(refs) != 0 {
			t.Fatalf("[[ÉCOLE]] linked %v; two pages have that title in another case", refs)
		}
		if refs := linked("[[École]]"); len(refs) != 1 || refs[0].ToID != upper {
			t.Fatalf("[[École]] linked %v, want the page written so", refs)
		}
	})
}
