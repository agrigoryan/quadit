package md

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sample = `# Boss fight

The boss has **three** phases, each *harder* than the last. See [the plan](https://example.com/plan) and ` + "`boss.gd`" + `.

## Phases

1. Laser sweep
2. Summon drones
   - two at a time
   - never more than six
3. Enrage

- [x] sprite
- [ ] music with snake_case_name

> Keep it readable at 1x.

` + "```gdscript\nfunc _ready():\n    hp = 300\n```" + `

| Phase | HP |
| --- | --- |
| One | 100 |
| Two \| late | 200 |

![the boss](https://example.com/boss.png)

---

Done.
`

func TestRoundTrip(t *testing.T) {
	blocks := Parse(sample)
	var types []string
	for _, b := range blocks {
		types = append(types, b.Type)
	}
	want := "heading paragraph heading numberedListItem numberedListItem numberedListItem checkListItem checkListItem quote codeBlock table image divider paragraph"
	if got := strings.Join(types, " "); got != want {
		t.Fatalf("blocks:\n got %s\nwant %s", got, want)
	}
	if len(blocks[4].Children) != 2 || blocks[4].Children[0].Type != "bulletListItem" {
		t.Fatalf("nested list = %+v", blocks[4].Children)
	}
	if blocks[6].Props["checked"] != true || blocks[7].Props["checked"] != false {
		t.Fatalf("checklist = %+v %+v", blocks[6].Props, blocks[7].Props)
	}
	out := Render(blocks)
	// Rendering what was parsed and parsing it again gives the same page.
	if again := Render(Parse(out)); again != out {
		t.Fatalf("not stable:\n--- first\n%s\n--- second\n%s", out, again)
	}
	for _, keep := range []string{"**three**", "*harder*", "[the plan](https://example.com/plan)", "`boss.gd`", "snake_case_name", "   - two at a time",
		"- [x] sprite", "> Keep it readable", "```gdscript", "    hp = 300", "| Two \\| late | 200 |", "![the boss](https://example.com/boss.png)", "---"} {
		if !strings.Contains(out, keep) {
			t.Errorf("lost %q in:\n%s", keep, out)
		}
	}
	if p := Plain(blocks[1]); !strings.Contains(p, "three phases") || strings.Contains(p, "*") {
		t.Fatalf("plain = %q", p)
	}
}

// TestSavingKeepsWhatWasWritten: each testdata/roundtrip/NAME.md is
// Markdown as agents write it. Read into blocks and written back, it is
// NAME.golden: the same page, at most spelled more plainly. Saved again,
// and again, it does not change. Both ways a page is saved are checked: as
// a file holds it and as agents write it. QUADIT_UPDATE_MD=1 writes the
// goldens again.
func TestSavingKeepsWhatWasWritten(t *testing.T) {
	files, err := filepath.Glob("testdata/roundtrip/*.md")
	if err != nil || len(files) == 0 {
		t.Fatalf("no fixtures: %v", err)
	}
	saves := map[string]func(string) string{
		"file":  func(s string) string { return Render(Parse(s)) },
		"agent": func(s string) string { return RenderWithComments(ParseWithComments(s)) },
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".md")
		golden := strings.TrimSuffix(file, ".md") + ".golden"
		t.Run(name, func(t *testing.T) {
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if os.Getenv("QUADIT_UPDATE_MD") != "" {
				if err := os.WriteFile(golden, []byte(saves["file"](string(src))), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			for way, save := range saves {
				once := save(string(src))
				if once != string(want) {
					t.Errorf("saved as %s once:\n%s\nwant:\n%s", way, once, want)
				}
				if again := save(save(once)); again != once {
					t.Errorf("saved as %s three times:\n%s\nonce:\n%s", way, again, once)
				}
			}
		})
	}
}

// TestAlignedColumnsAreCellProps: a column the Markdown centers or aligns
// right has its cells so aligned, written as the editor keeps a cell that
// is not as cells are by default; the other cells stay plain inline
// content.
func TestAlignedColumnsAreCellProps(t *testing.T) {
	blocks := Parse("| a | b | c |\n|:--|:-:|--:|\n| 1 | 2 | 3 |\n")
	var table Table
	if err := json.Unmarshal(blocks[0].Content, &table); err != nil {
		t.Fatal(err)
	}
	want := `[{"type":"text","text":"1"}] {"type":"tableCell","props":{"textAlignment":"center"},"content":[{"type":"text","text":"2"}]} {"type":"tableCell","props":{"textAlignment":"right"},"content":[{"type":"text","text":"3"}]}`
	var got []string
	for _, c := range table.Rows[1].Cells {
		got = append(got, string(c))
	}
	if strings.Join(got, " ") != want {
		t.Fatalf("cells:\n got %s\nwant %s", strings.Join(got, " "), want)
	}
}

func TestInlineEdges(t *testing.T) {
	for in, want := range map[string]string{
		"2 * 3 * 4":               "2 * 3 * 4",
		"a_b_c and __init__":      "a_b_c and **init**",
		"see https://x.io/a, ok":  "see https://x.io/a, ok",
		"**bold *both* end**":     "**bold** ***both*** **end**",
		"unclosed ** star":        "unclosed ** star",
		"[not a link] here":       "[not a link] here",
		"literal [x](y) kept":     "literal [x](y) kept",
		"[docs/a.md](docs/a.md)":  "[docs/a.md](docs/a.md)",
		"a*b":                     "a\\*b",
		"~~gone~~ and `code *x*`": "~~gone~~ and `code *x*`",
	} {
		if got := renderInlines(ParseInline(in), false); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

// TestMarksAroundCodeRoundTrip: code inside bold, italic, strike or a link
// keeps every mark around it, read and written back, as in
// "**bold `code` bold**".
func TestMarksAroundCodeRoundTrip(t *testing.T) {
	for in, want := range map[string]string{
		"**bold `code` bold**":            "**bold** **`code`** **bold**",
		"*it `code` it*":                  "*it* *`code`* *it*",
		"~~gone `code` gone~~":            "~~gone~~ ~~`code`~~ ~~gone~~",
		"***both `code`***":               "***both*** ***`code`***",
		"[see `code`](https://x.io)":      "[see `code`](https://x.io)",
		"**[bold `code`](https://x.io)**": "[**bold** **`code`**](https://x.io)",
	} {
		parsed := ParseInline(in)
		got := renderInlines(parsed, false)
		if got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
		if a, b := styled(parsed), styled(ParseInline(got)); a != b {
			t.Errorf("%q read back from %q is\n %s\nwant\n %s", in, got, b, a)
		}
		if !strings.Contains(styled(parsed), "code") {
			t.Errorf("%q lost its code: %s", in, styled(parsed))
		}
	}
}

// styled is each character of inline content with the marks on it and the
// link it is in, so two readings can be compared whatever their runs.
func styled(ins []Inline) string {
	var b strings.Builder
	var walk func(ins []Inline, href string)
	walk = func(ins []Inline, href string) {
		for _, in := range ins {
			if in.Type == "link" {
				walk(in.Content, in.Href)
				continue
			}
			var marks []string
			for _, m := range []string{"bold", "italic", "strike", "code"} {
				if in.Styles.On(m) {
					marks = append(marks, m)
				}
			}
			for _, r := range in.Text {
				if r == ' ' {
					b.WriteString(" ")
					continue
				}
				b.WriteString(string(r) + "(" + strings.Join(marks, "+") + href + ")")
			}
		}
	}
	walk(ins, "")
	return b.String()
}

// TestPlainTextStripsMarkdown: headings, bold/italic/code, links, lists and
// fenced code blocks become plain text for single-line previews.
func TestPlainTextStripsMarkdown(t *testing.T) {
	src := "**SVA is playable end-to-end.**\n\n### Overall progress\n- **137 tasks done**, `16` open, [notes](https://example.com)\n  - Nested *item*\n"
	got := PlainText(src)
	want := "SVA is playable end-to-end. Overall progress 137 tasks done, 16 open, notes Nested item"
	if got != want {
		t.Fatalf("PlainText = %q, want %q", got, want)
	}
	if got := PlainText("plain message"); got != "plain message" {
		t.Fatalf("plain message = %q", got)
	}
}
