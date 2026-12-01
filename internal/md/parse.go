// Reading Markdown into blocks: headings, lists, quotes, code, tables,
// pictures and paragraphs.

package md

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/agrigoryan/quadit/internal/plainjson"
)

// The patterns of the lines that start a block.
var (
	headingRE = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)
	bulletRE  = regexp.MustCompile(`^(\s*)([-*+])\s+(.*)$`)
	numberRE  = regexp.MustCompile(`^(\s*)(\d+)[.)]\s+(.*)$`)
	checkRE   = regexp.MustCompile(`^\[( |x|X)\]\s+(.*)$`)
	fenceRE   = regexp.MustCompile("^\\s*(```+|~~~+)\\s*([A-Za-z0-9_+#.-]*)\\s*$")
	ruleRE    = regexp.MustCompile(`^\s*([-*_])(\s*[-*_]){2,}\s*$`)
	imageRE   = regexp.MustCompile(`^!\[([^\]]*)\]\(([^)\s]+)(?:\s+"([^"]*)")?\)\s*$`)
	tableSep  = regexp.MustCompile(`^\s*\|?\s*:?-{1,}:?\s*(\|\s*:?-{1,}:?\s*)*\|?\s*$`)
)

// inline is the inline content of a run of Markdown, as JSON.
func (p *parser) inline(text string) json.RawMessage {
	return plainjson.Marshal(parseInline(text, p.comments))
}

// Parse turns Markdown into blocks, as a file holds a page (Render): what
// reads as a comment span is text.
func Parse(src string) []Block {
	return parse(src, false)
}

// ParseWithComments turns Markdown into blocks as agents write a page
// (RenderWithComments): the words in a comment span carry its threads.
func ParseWithComments(src string) []Block {
	return parse(src, true)
}

func parse(src string, comments bool) []Block {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	p := &parser{lines: lines, comments: comments}
	return p.blocks(0, codeIndent)
}

// parser reads one page of Markdown, a line at a time; comments says
// whether it reads comment spans.
type parser struct {
	lines    []string
	pos      int
	comments bool
}

// indentOf is how far a line is indented, a tab counting four spaces.
func indentOf(s string) int {
	n := 0
	for _, r := range s {
		switch r {
		case ' ':
			n++
		case '\t':
			n += 4
		default:
			return n
		}
	}
	return n
}

// codeIndent is how much further in than the text around it a line is
// indented to be code.
const codeIndent = 4

// blocks reads blocks until a line indented less than minIndent; a line
// indented codeAt or more after a blank line starts a code block.
func (p *parser) blocks(minIndent, codeAt int) []Block {
	var out []Block
	for p.pos < len(p.lines) {
		line := p.lines[p.pos]
		if strings.TrimSpace(line) == "" {
			p.pos++
			continue
		}
		if indentOf(line) < minIndent {
			return out
		}
		out = append(out, p.block(codeAt))
	}
	return out
}

// block reads the block that starts at the current line; a line indented
// codeAt or more after a blank line starts a code block. Without the blank
// line it is not code: a list item nested deep straight under another
// stays a list item.
func (p *parser) block(codeAt int) Block {
	line := p.lines[p.pos]
	trimmed := strings.TrimSpace(line)
	if indentOf(line) >= codeAt && (p.pos == 0 || strings.TrimSpace(p.lines[p.pos-1]) == "") {
		return p.indentedCode(codeAt)
	}
	if m := fenceRE.FindStringSubmatch(line); m != nil {
		return p.code(indentOf(line), m[1], m[2])
	}
	if m := headingRE.FindStringSubmatch(trimmed); m != nil {
		p.pos++
		return Block{Type: "heading", Props: map[string]any{"level": len(m[1])}, Content: p.inline(m[2])}
	}
	if ruleRE.MatchString(line) && !bulletRE.MatchString(line) {
		p.pos++
		return Block{Type: "divider"}
	}
	if m := imageRE.FindStringSubmatch(trimmed); m != nil {
		// A picture or video on a line of its own.
		p.pos++
		return media(m[1], m[2])
	}
	if strings.HasPrefix(trimmed, ">") {
		return p.quote()
	}
	if p.tableStarts(line) {
		return p.table()
	}
	if m := bulletRE.FindStringSubmatch(line); m != nil {
		return p.item(len(m[1]), m[3], "bulletListItem")
	}
	if m := numberRE.FindStringSubmatch(line); m != nil {
		return p.item(len(m[1]), m[3], "numberedListItem")
	}
	return p.paragraph()
}

// media is a picture, or a video when the address names a video file.
func media(caption, url string) Block {
	props := map[string]any{"url": url}
	if caption != "" {
		props["caption"] = caption
	}
	typ := "image"
	if low := strings.ToLower(url); strings.HasSuffix(low, ".mp4") || strings.HasSuffix(low, ".webm") || strings.HasSuffix(low, ".mov") {
		typ = "video"
	}
	return Block{Type: typ, Props: props}
}

// quote reads the lines of a quote, each starting with >.
func (p *parser) quote() Block {
	var lines []string
	for p.pos < len(p.lines) && strings.HasPrefix(strings.TrimSpace(p.lines[p.pos]), ">") {
		lines = append(lines, strings.TrimPrefix(strings.TrimLeft(p.lines[p.pos], " \t"), ">"))
		p.pos++
	}
	return Block{Type: "quote", Content: p.inline(joinLines(lines))}
}

// tableStarts says whether line is a table's header: it has a | and the
// line under it is a line of dashes.
func (p *parser) tableStarts(line string) bool {
	return strings.Contains(line, "|") && p.pos+1 < len(p.lines) && tableSep.MatchString(p.lines[p.pos+1]) && strings.Contains(p.lines[p.pos+1], "-")
}

// paragraph reads a paragraph: it runs until a blank line or the start of
// another block.
func (p *parser) paragraph() Block {
	var lines []string
	for p.pos < len(p.lines) {
		l := p.lines[p.pos]
		t := strings.TrimSpace(l)
		if t == "" || (len(lines) > 0 && startsBlock(l, t)) {
			break
		}
		lines = append(lines, l)
		p.pos++
	}
	return Block{Type: "paragraph", Content: p.inline(joinLines(lines))}
}

// joinLines is the lines of a paragraph, a list item or a quote as one
// text, a line apiece, without their indent or the spaces they end in. A
// line that ends in a hard break (two spaces, or a backslash) keeps it as
// two spaces before the newline: the editor shows every line break alike,
// and the spaces carry this one back out to Markdown, where a plain
// newline reads as a space.
func joinLines(lines []string) string {
	var b strings.Builder
	for i, l := range lines {
		text := strings.TrimSpace(l)
		if i == len(lines)-1 {
			b.WriteString(text)
			break
		}
		if slashes := len(text) - len(strings.TrimRight(text, `\`)); slashes%2 == 1 {
			text = text[:len(text)-1] + "  " // a backslash not itself escaped
		} else if strings.HasSuffix(l, "  ") && text != "" {
			text += "  "
		}
		b.WriteString(text + "\n")
	}
	return b.String()
}

// startsBlock says whether a line (and its trimmed form) starts a block
// that ends a paragraph before it.
func startsBlock(l, t string) bool {
	return headingRE.MatchString(t) || fenceRE.MatchString(l) || bulletRE.MatchString(l) || numberRE.MatchString(l) ||
		strings.HasPrefix(t, ">") || ruleRE.MatchString(l) || imageRE.MatchString(t)
}

// code reads a fenced code block, up to its closing fence. Its lines are
// read from where the fence is indented to: a fence in a list item is
// written indented with the item, and the code is not.
func (p *parser) code(indent int, fence, lang string) Block {
	p.pos++
	var body []string
	for p.pos < len(p.lines) {
		l := p.lines[p.pos]
		p.pos++
		// Only a fence as long as the opening one or longer closes it.
		if t := strings.TrimSpace(l); len(t) >= len(fence) && strings.Trim(t, fence[:1]) == "" {
			break
		}
		body = append(body, dedent(l, indent))
	}
	return codeBlock(body, lang)
}

// indentedCode reads a code block written indented instead of fenced: the
// lines indented by indent or more, and the blank lines between them, with
// that indent taken off.
func (p *parser) indentedCode(indent int) Block {
	var body []string
	for p.pos < len(p.lines) && (strings.TrimSpace(p.lines[p.pos]) == "" || indentOf(p.lines[p.pos]) >= indent) {
		body = append(body, dedent(p.lines[p.pos], indent))
		p.pos++
	}
	// Blank lines after the code are not part of it.
	for strings.TrimSpace(body[len(body)-1]) == "" {
		body = body[:len(body)-1]
		p.pos--
	}
	return codeBlock(body, "")
}

// codeBlock is a block of code: its lines, and the language they are in
// when one is named.
func codeBlock(lines []string, lang string) Block {
	b := Block{Type: "codeBlock", Content: plainjson.Marshal([]Inline{{Type: "text", Text: strings.Join(lines, "\n")}})}
	if lang != "" {
		b.Props = map[string]any{"language": lang}
	}
	return b
}

// dedent takes up to n columns of indent off the start of a line.
func dedent(line string, n int) string {
	for i, r := range line {
		if n <= 0 || r != ' ' && r != '\t' {
			return line[i:]
		}
		if r == '\t' {
			n -= 4
		} else {
			n--
		}
	}
	return ""
}

// item reads one list item and the blocks nested under it.
func (p *parser) item(indent int, text, typ string) Block {
	// Code under the item is indented past where the item's text starts,
	// counted as indentOf counts, so a tab is as wide in both.
	line := p.lines[p.pos]
	codeAt := indentOf(line) + len(strings.TrimLeft(line, " \t")) - len(text) + codeIndent
	p.pos++
	b := Block{Type: typ}
	if m := checkRE.FindStringSubmatch(text); m != nil && typ == "bulletListItem" {
		b.Type, text = "checkListItem", m[2]
		b.Props = map[string]any{"checked": m[1] != " "}
	}
	// Lines indented under the item that are not list items continue it.
	lines := []string{text}
	for p.pos < len(p.lines) {
		l := p.lines[p.pos]
		if strings.TrimSpace(l) == "" || indentOf(l) <= indent || bulletRE.MatchString(l) || numberRE.MatchString(l) || fenceRE.MatchString(l) {
			break
		}
		lines = append(lines, l)
		p.pos++
	}
	b.Content = p.inline(joinLines(lines))
	// Skip blank lines only if something more deeply indented follows.
	save := p.pos
	for p.pos < len(p.lines) && strings.TrimSpace(p.lines[p.pos]) == "" {
		p.pos++
	}
	if p.pos < len(p.lines) && indentOf(p.lines[p.pos]) > indent {
		b.Children = p.blocks(indent+1, codeAt)
	} else {
		p.pos = save
	}
	return b
}

// splitRow splits a table row into its cells; \| is a | inside a cell.
func splitRow(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "|")
	line = strings.TrimSuffix(line, "|")
	var cells []string
	var cur strings.Builder
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '\\' && i+1 < len(line) && line[i+1] == '|':
			cur.WriteByte('|')
			i++
		case line[i] == '|':
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteByte(line[i])
		}
	}
	return append(cells, strings.TrimSpace(cur.String()))
}

// table reads a table: its header, the line of dashes, and the rows. A
// column the dashes center or align right has its cells so aligned; one
// aligned left is as cells are by default.
func (p *parser) table() Block {
	t := Table{Type: "tableContent"}
	var align []string
	for _, dashes := range splitRow(p.lines[p.pos+1]) {
		switch {
		case strings.HasPrefix(dashes, ":") && strings.HasSuffix(dashes, ":"):
			align = append(align, "center")
		case strings.HasSuffix(dashes, ":"):
			align = append(align, "right")
		default:
			align = append(align, "")
		}
	}
	row := func(line string) {
		var r TableRow
		for i, c := range splitRow(line) {
			cell := p.inline(c)
			if i < len(align) && align[i] != "" {
				cell = plainjson.Marshal(TableCell{Type: "tableCell", Props: map[string]any{"textAlignment": align[i]}, Content: cell})
			}
			r.Cells = append(r.Cells, cell)
		}
		t.Rows = append(t.Rows, r)
	}
	row(p.lines[p.pos])
	p.pos += 2 // the header and the line of dashes
	for p.pos < len(p.lines) && strings.Contains(p.lines[p.pos], "|") && strings.TrimSpace(p.lines[p.pos]) != "" {
		row(p.lines[p.pos])
		p.pos++
	}
	return Block{Type: "table", Content: plainjson.Marshal(t)}
}
