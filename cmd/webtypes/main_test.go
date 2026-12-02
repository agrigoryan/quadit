package main

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

// TestGeneratedFilesAreCurrent holds the web app's generated types to the
// server: a change or an argument, or a row's field, added, renamed or
// retyped in Go fails here until the files are written again.
func TestGeneratedFilesAreCurrent(t *testing.T) {
	for target, source := range files {
		have, err := os.ReadFile("../../" + target)
		if err != nil {
			t.Fatal(err)
		}
		if string(have) != source() {
			t.Errorf("%s is out of date with the server: run \"make generate\" and commit the result", target)
		}
	}
}

// TestARowFieldIsOptionalAsEncodingJSONLeavesItOut: a field is "?" where
// encoding/json may leave it out (omitempty on what is not a struct,
// omitzero on anything, a pointer), and null only where it writes a nil
// one as null.
func TestARowFieldIsOptionalAsEncodingJSONLeavesItOut(t *testing.T) {
	type when struct{ At int64 }
	var row struct {
		Plain     string         `json:"plain"`
		Empty     string         `json:"empty,omitempty"`
		Zero      string         `json:"zero,omitzero"`
		ZeroWhen  when           `json:"zero_when,omitzero"`
		EmptyWhen when           `json:"empty_when,omitempty"` //nolint:modernize // the case under test: omitempty that encoding/json ignores
		Tags      []string       `json:"tags"`
		ZeroTags  []string       `json:"zero_tags,omitzero"`
		Mark      *int           `json:"mark,omitzero"`
		Extra     map[string]int `json:"extra"`
	}
	typ := reflect.TypeOf(row)
	w := &writer{named: map[string]reflect.Type{}, rows: true}
	for i, want := range []string{
		"plain: string;",
		"empty?: string;",
		"zero?: string;",
		"zero_when?: When;",
		"empty_when: When;",
		"tags: string[] | null;",
		"zero_tags?: string[];",
		"mark?: number;",
		"extra: Record<string, number> | null;",
	} {
		f := typ.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if got := strings.TrimSpace(w.rowField(f, name, "", 0)); got != want {
			t.Errorf("%s: %q, want %q", f.Name, got, want)
		}
	}
}
