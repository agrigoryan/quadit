// Jira's wiki markup, which its CSV export writes descriptions and comments
// in, made Markdown: only the common cases (headings, bold, italic,
// monospace, code blocks, lists, links). The rest stays as written, which
// reads well enough as text.

package importer

import (
	"regexp"
	"strings"
)

var (
	jiraCodeOpen = regexp.MustCompile(`^\s*\{(code|noformat)(?::([^}]*))?\}(.*)$`)
	jiraHeading  = regexp.MustCompile(`^h([1-6])\.\s+(.*)$`)
	jiraList     = regexp.MustCompile(`^([*#]+|-)\s+(.*)$`)
	jiraMono     = regexp.MustCompile(`\{\{(.+?)\}\}`)
	// Inline marks open at the start of a line or after a space or a
	// bracket, so that snake_case and 2*3*4 stay as they are.
	jiraInline = []struct {
		re   *regexp.Regexp
		with string
	}{
		{regexp.MustCompile(`\[([^|\]]+)\|([^\]]+)\]`), "[$1]($2)"},
		{regexp.MustCompile(`\[((?:https?|mailto):[^\]|]+)\]`), "<$1>"},
		{regexp.MustCompile(`(^|[\s(\[])\*([^*\s](?:[^*]*[^*\s])?)\*`), "$1**$2**"},
		{regexp.MustCompile(`(^|[\s(\[])_([^_\s](?:[^_]*[^_\s])?)_`), "$1*$2*"},
	}
)

// jiraMarkdown turns wiki markup into Markdown. What is inside {code} and
// {noformat} is kept as it is, in a fenced block.
func jiraMarkdown(wiki string) string {
	var out []string
	closer := "" // the tag that ends the block being read, or "" outside one
	for line := range strings.SplitSeq(strings.ReplaceAll(wiki, "\r\n", "\n"), "\n") {
		if closer == "" {
			m := jiraCodeOpen.FindStringSubmatch(line)
			if m == nil {
				out = append(out, jiraLine(line))
				continue
			}
			lang, _, _ := strings.Cut(m[2], "|")
			if strings.Contains(lang, "=") { // {code:title=a.go}: options, no language
				lang = ""
			}
			out = append(out, "```"+lang)
			closer, line = "{"+m[1]+"}", m[3]
			if line == "" {
				continue
			}
		}
		before, after, closed := strings.Cut(line, closer)
		if before != "" || !closed {
			out = append(out, before)
		}
		if closed {
			out, closer = append(out, "```"), ""
			if after = strings.TrimSpace(after); after != "" {
				out = append(out, jiraLine(after))
			}
		}
	}
	if closer != "" {
		out = append(out, "```")
	}
	return strings.Join(out, "\n")
}

// jiraLine turns one line outside a code block into Markdown.
func jiraLine(line string) string {
	if m := jiraHeading.FindStringSubmatch(line); m != nil {
		return strings.Repeat("#", int(m[1][0]-'0')) + " " + jiraInlineMarks(m[2])
	}
	if m := jiraList.FindStringSubmatch(line); m != nil {
		mark := "- "
		if strings.HasSuffix(m[1], "#") {
			mark = "1. "
		}
		return strings.Repeat("  ", len(m[1])-1) + mark + jiraInlineMarks(m[2])
	}
	return jiraInlineMarks(line)
}

// jiraInlineMarks turns the marks within a line into Markdown. What is
// between {{ and }} is code, kept as it is.
func jiraInlineMarks(text string) string {
	marks := func(text string) string {
		for _, mark := range jiraInline {
			text = mark.re.ReplaceAllString(text, mark.with)
		}
		return text
	}
	var out strings.Builder
	for {
		at := jiraMono.FindStringSubmatchIndex(text)
		if at == nil {
			return out.String() + marks(text)
		}
		out.WriteString(marks(text[:at[0]]) + "`" + text[at[2]:at[3]] + "`")
		text = text[at[1]:]
	}
}
