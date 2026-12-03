package server_test

import (
	"archive/zip"
	"encoding/csv"
	"io"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestADatabaseExportRunsNothingInASpreadsheet: a database's title, column
// names and text cells that start like a formula, in full-width letters
// too or on a second line, are exported as text; its numbers, negative ones included, stay
// numbers.
func TestADatabaseExportRunsNothingInASpreadsheet(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		db := s.change(t, s.owner, "", "doc.create", M{"title": "Sprites", "kind": "database"})["ref"].(string)
		for _, p := range []M{{"name": "=Note", "type": "text"}, {"name": "Frames", "type": "number"}} {
			p["database"] = db
			s.change(t, s.owner, "", "property.create", p)
		}
		s.change(t, s.owner, "", "doc.create", M{"parent": db, "title": `=HYPERLINK("https://evil.example","x")`, "props": M{"=Note": "＝1+1", "Frames": -5}})
		s.change(t, s.owner, "", "doc.create", M{"parent": db, "title": "＠SUM(1)", "props": M{"=Note": "+cmd", "Frames": 3}})
		s.change(t, s.owner, "", "doc.create", M{"parent": db, "title": "\n=1+1", "props": M{"=Note": "\n=HYPERLINK(\"https://evil.example\")", "Frames": 4}})

		raw := s.call(t, s.owner, "", "GET", w+"/export", nil, 200, nil)
		zr, err := zip.NewReader(strings.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatal(err)
		}
		var rows [][]string
		for _, zf := range zr.File {
			if zf.Name == "docs/Sprites.csv" {
				f, err := zf.Open()
				if err != nil {
					t.Fatal(err)
				}
				body, _ := io.ReadAll(f)
				f.Close()
				if rows, err = csv.NewReader(strings.NewReader(string(body))).ReadAll(); err != nil {
					t.Fatal(err)
				}
			}
		}
		if len(rows) != 4 {
			t.Fatalf("the database exported as %q", rows)
		}
		if rows[0][1] != "'=Note" {
			t.Errorf("the column name exported as %q", rows[0][1])
		}
		numbers := map[string]bool{}
		for _, row := range rows[1:] {
			for _, cell := range row[:2] {
				if !strings.HasPrefix(cell, "'") {
					t.Errorf("a cell a spreadsheet would run: %q", cell)
				}
			}
			numbers[row[2]] = true
		}
		if !numbers["-5"] || !numbers["3"] || !numbers["4"] {
			t.Errorf("the numbers exported as %v", numbers)
		}
	})
}
