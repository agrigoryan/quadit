package sqlstore

import "testing"

// TestTheNewestRowChangeIsFoundByTheTableWritten: what an upgrade did to
// stored rows is found by the table it wrote, also when a WITH ahead of it
// reads others; a table no upgrade wrote has none. When a new migration
// changes rows of one of these tables, its version is the one to expect.
func TestTheNewestRowChangeIsFoundByTheTableWritten(t *testing.T) {
	for _, d := range []Dialect{SQLite, Postgres} {
		st := New(nil, d)
		for want, tables := range map[int][]string{
			0:  {"custom_emoji", "no_such_table"},
			9:  {"doc_presence", "search_index"},
			25: {"listeners"},
			33: {"statuses", "listeners"},
		} {
			got, err := st.NewestRowChange(tables)
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("%s: newest change to rows of %v = %d, want %d", d.Name, tables, got, want)
			}
		}
	}
	with := "WITH RECURSIVE heir (id) AS (\n    SELECT k.id FROM docs k\n)\nUPDATE docs SET owner_id = NULL WHERE id IN (SELECT id FROM heir);\n"
	if m := writesTo.FindStringSubmatch(with); m == nil || m[1] != "docs" {
		t.Errorf("a WITH ahead of an UPDATE writes %v, want docs", m)
	}
}
