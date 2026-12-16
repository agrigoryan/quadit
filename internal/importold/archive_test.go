package importold_test

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/backup"
)

// member is one member of an archive, as it is stored.
type member struct {
	name string
	body []byte
}

// unpack gives an archive's members in their order, but for the manifest,
// which it gives apart.
func unpack(t *testing.T, raw []byte) ([]member, backup.Manifest) {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var ms []member
	var m backup.Manifest
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if h.Name == "manifest.json" {
			if err := json.Unmarshal(body, &m); err != nil {
				t.Fatal(err)
			}
			continue
		}
		ms = append(ms, member{h.Name, body})
	}
	return ms, m
}

// pack makes an archive of members and a manifest that lists them with
// their checksums as they now are (manifest's other fields as given).
func pack(t *testing.T, ms []member, m backup.Manifest) []byte {
	t.Helper()
	m.Entries = nil
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	tw := tar.NewWriter(gz)
	write := func(name string, body []byte) {
		if err := tw.WriteHeader(&tar.Header{Name: name, Size: int64(len(body)), Mode: 0o600, Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	for _, mb := range ms {
		sum := sha256.Sum256(mb.body)
		e := backup.Entry{Name: mb.name, Size: int64(len(mb.body)), SHA256: hex.EncodeToString(sum[:])}
		if strings.HasPrefix(mb.name, "db/") {
			e.Rows = bytes.Count(mb.body, []byte("\n"))
		}
		m.Entries = append(m.Entries, e)
		write(mb.name, mb.body)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	write("manifest.json", raw)
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// rowsIn are the rows of a table's member.
func rowsIn(t *testing.T, mb member) []M {
	t.Helper()
	var rows []M
	sc := bufio.NewScanner(bytes.NewReader(mb.body))
	sc.Buffer(nil, 1<<24)
	for sc.Scan() {
		var row M
		if err := json.Unmarshal(sc.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, row)
	}
	return rows
}

// tableMember is a table's member holding rows.
func tableMember(t *testing.T, table string, rows []M) member {
	t.Helper()
	var body bytes.Buffer
	for _, row := range rows {
		raw, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		body.Write(raw)
		body.WriteByte('\n')
	}
	return member{"db/" + table + ".jsonl", body.Bytes()}
}

// edited is the archive with the rows of each table named in change
// changed by it, its manifest made again to match: a backup of 0.12.1
// holding what the old version's API could not make.
func edited(t *testing.T, raw []byte, change map[string]func(rows []M) []M) []byte {
	t.Helper()
	ms, m := unpack(t, raw)
	for i, mb := range ms {
		table, ok := strings.CutSuffix(strings.TrimPrefix(mb.name, "db/"), ".jsonl")
		if fn := change[table]; ok && strings.HasPrefix(mb.name, "db/") && fn != nil {
			ms[i] = tableMember(t, table, fn(rowsIn(t, mb)))
		}
	}
	return pack(t, ms, m)
}

// rowOf is the first row of a table of the archive whose col is value.
func rowOf(t *testing.T, raw []byte, table, col string, value any) M {
	t.Helper()
	ms, _ := unpack(t, raw)
	for _, mb := range ms {
		if mb.name == "db/"+table+".jsonl" {
			for _, row := range rowsIn(t, mb) {
				if row[col] == value {
					return row
				}
			}
		}
	}
	t.Fatalf("no row of %s with %s %v", table, col, value)
	return nil
}

// rowsWhere are the rows of a table whose col is value.
func rowsWhere(t *testing.T, raw []byte, table, col string, value any) []M {
	t.Helper()
	ms, _ := unpack(t, raw)
	var out []M
	for _, mb := range ms {
		if mb.name == "db/"+table+".jsonl" {
			for _, row := range rowsIn(t, mb) {
				if row[col] == value {
					out = append(out, row)
				}
			}
		}
	}
	return out
}
