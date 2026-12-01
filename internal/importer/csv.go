// Reading CSV exports of tasks.

package importer

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// csvRow is one row of a CSV export, its cells found by column name in
// lower case. An export may repeat a column's name, one column for each
// of a field's values (Jira's labels and comments).
type csvRow struct {
	rec []string
	col map[string][]int // a name -> where its columns are, in order
}

// get gives the first cell with a value of the named columns, or "".
func (r csvRow) get(names ...string) string {
	for _, n := range names {
		if all := r.all(n); len(all) > 0 {
			return all[0]
		}
	}
	return ""
}

// has says whether the export has a column of that name.
func (r csvRow) has(name string) bool { return len(r.col[name]) > 0 }

// all gives every cell with a value of the columns of that name.
func (r csvRow) all(name string) []string {
	var out []string
	for _, i := range r.col[name] {
		if i < len(r.rec) && strings.TrimSpace(r.rec[i]) != "" {
			out = append(out, strings.TrimSpace(r.rec[i]))
		}
	}
	return out
}

// newCSV opens a reader that takes what exports really hold: rows of
// uneven length, stray quotes.
func newCSV(in io.Reader) *csv.Reader {
	r := csv.NewReader(in)
	r.FieldsPerRecord, r.LazyQuotes = -1, true
	return r
}

// readCSV reads a CSV export of tasks, one row a task, as row makes it. A
// row that gives no title is skipped; one that row cannot read stops the
// reading, with its line named.
func readCSV(path, source string, row func(csvRow) (Task, error)) (Plan, error) {
	plan := Plan{Source: source}
	f, err := os.Open(path)
	if err != nil {
		return plan, err
	}
	defer f.Close()
	r := newCSV(f)
	head, err := r.Read()
	if err != nil {
		return plan, fmt.Errorf("%s: %w", path, err)
	}
	col := map[string][]int{}
	for i, h := range head {
		name := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))
		col[name] = append(col[name], i)
	}
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			return plan, nil
		}
		if err != nil {
			return plan, fmt.Errorf("%s: %w", path, err)
		}
		t, err := row(csvRow{rec, col})
		if err != nil {
			line, _ := r.FieldPos(0)
			return plan, fmt.Errorf("%s, line %d: %w", path, line, err)
		}
		if t.Title != "" {
			plan.Tasks = append(plan.Tasks, t)
		}
	}
}
