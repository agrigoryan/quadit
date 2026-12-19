// Package md converts between Markdown and the editor's blocks. Agents and
// the command-line tool read and write pages as Markdown; the editor works
// in blocks; the server converts, so both see the same page.
//
// A block is {id, type, props, content, children}, the shape the BlockNote
// editor uses. Inline content is a list of {type:"text", text, styles} and
// {type:"link", href, title, content}; the editor has no link titles, and
// drops one from a block a person edits.
//
// The words a comment thread is on carry the thread in their styles
// ("comment": "THREAD_ID"), so the marker moves with the text. Agents read
// and write it as <span data-comment="THREAD_ID">words</span>
// (RenderWithComments, ParseWithComments); a page as a file holds it
// (Render, Parse) has no spans, and text that looks like one is text.
//
// How the package is laid out:
//
//	md.go        the types: blocks, inline content, styles, tables; and Plain
//	parse.go     blocks from Markdown
//	inline.go    inline content (marks, links, comment spans) from Markdown
//	render.go    Markdown from blocks and inline content
//	comments.go  the comment markers in inline content: where they are,
//	             putting them on, moving and taking them off
//	mention.go   @handle of a member as a mention
package md

import (
	"encoding/json"
	"strings"
)

// Block is one block of a page with its nested blocks.
type Block struct {
	ID       string          `json:"id,omitempty"`
	Type     string          `json:"type"`
	Props    map[string]any  `json:"props,omitempty"`
	Content  json.RawMessage `json:"content,omitempty"`
	Children []Block         `json:"children,omitempty"`
}

// Inline is one run of text or a link.
type Inline struct {
	Type    string   `json:"type"`
	Text    string   `json:"text,omitempty"`
	Styles  Styles   `json:"styles,omitempty"`
	Href    string   `json:"href,omitempty"`
	Title   string   `json:"title,omitempty"` // a link's title, [text](href "title")
	Content []Inline `json:"content,omitempty"`
	// Props belong to inline things that are not text: a mention carries
	// the member's handle, a task chip its key.
	Props map[string]any `json:"props,omitempty"`
}

// Styles are the marks on a run of text, as the editor keeps them: a mark
// that is on ("bold": true), one with a value ("textColor": "red"), and the
// comment threads on the text ("comment": "ID ID", see comments.go).
type Styles map[string]any

// On reports whether a mark is on: "bold", "italic", "strike", "code".
func (s Styles) On(name string) bool {
	on, _ := s[name].(bool)
	return on
}

// label is the text an inline thing that is not text stands for.
func (in Inline) label() string {
	if h, _ := in.Props["handle"].(string); h != "" {
		return "@" + strings.TrimPrefix(h, "@")
	}
	if k, _ := in.Props["key"].(string); k != "" {
		return k
	}
	if d, _ := in.Props["doc"].(string); d != "" {
		return "doc:" + d
	}
	return ""
}

// Table is the content of a table block.
type Table struct {
	Type string     `json:"type"`
	Rows []TableRow `json:"rows"`
}

// TableRow is one row of a table: a cell is inline content, or a
// TableCell holding it.
type TableRow struct {
	Cells []json.RawMessage `json:"cells"`
}

// TableCell is a cell with props, as the editor keeps one that is not as
// cells are by default: "textAlignment" is "center" or "right" for a cell
// in a column so aligned.
type TableCell struct {
	Type    string          `json:"type"` // "tableCell"
	Props   map[string]any  `json:"props,omitempty"`
	Content json.RawMessage `json:"content"`
}

// readCell reads a cell as a TableCell: a cell that is a list of inline
// content is one with no props.
func readCell(c json.RawMessage) TableCell {
	var cell TableCell
	if len(c) > 0 && c[0] == '{' && json.Unmarshal(c, &cell) == nil {
		return cell
	}
	return TableCell{Type: "tableCell", Content: c}
}

// PlainText turns Markdown into plain text with markup stripped, for
// single-line previews and snippets. When parsing yields no visible text
// (for example, a lone rule or blank image), it returns the original input
// trimmed so callers never lose a non-empty message.
func PlainText(src string) string {
	var parts []string
	var walk func([]Block)
	walk = func(blocks []Block) {
		for _, b := range blocks {
			if text := strings.TrimSpace(Plain(b)); text != "" {
				parts = append(parts, text)
			} else if caption, _ := b.Props["caption"].(string); strings.TrimSpace(caption) != "" {
				parts = append(parts, strings.TrimSpace(caption))
			}
			if len(b.Children) > 0 {
				walk(b.Children)
			}
		}
	}
	walk(Parse(src))
	if len(parts) == 0 {
		return strings.TrimSpace(src)
	}
	return strings.Join(parts, " ")
}

// Plain returns a block's text with no markup, for search and previews.
func Plain(b Block) string {
	if b.Type == "table" {
		var t Table
		if json.Unmarshal(b.Content, &t) != nil {
			return ""
		}
		var parts []string
		for _, r := range t.Rows {
			for _, c := range r.Cells {
				parts = append(parts, plainInline(readCell(c).Content))
			}
		}
		return strings.Join(parts, " ")
	}
	return plainInline(b.Content)
}

// plainInline is inline content's text, with labels for mentions and
// chips.
func plainInline(content json.RawMessage) string {
	var ins []Inline
	if len(content) == 0 || json.Unmarshal(content, &ins) != nil {
		var s string
		if err := json.Unmarshal(content, &s); err != nil {
			return "" // neither inline content nor text: nothing to show
		}
		return s
	}
	var b strings.Builder
	var walk func([]Inline)
	walk = func(list []Inline) {
		for _, in := range list {
			b.WriteString(in.Text)
			if in.Type != "text" && in.Type != "link" {
				b.WriteString(in.label())
			}
			walk(in.Content)
		}
	}
	walk(ins)
	return b.String()
}
