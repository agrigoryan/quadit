// An edit as a unified diff's hunks, for the transcript: made of the lines
// a program tells, or of a file's text before and after when it tells those.

package agent

import (
	"fmt"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// addedHunk is a new file's text as a diff's hunk: every line added.
func addedHunk(text string) *DiffWriter { return wholeHunk(text, "@@ -0,0 +1,%d @@", "+") }

// deletedHunk is a deleted file's text as a diff's hunk: every line removed.
func deletedHunk(text string) *DiffWriter { return wholeHunk(text, "@@ -1,%d +0,0 @@", "-") }

// wholeHunk is a hunk of every line of text, each with mark, under a head
// that counts them.
func wholeHunk(text, head, mark string) *DiffWriter {
	d := &DiffWriter{}
	if text == "" {
		return d
	}
	text = strings.TrimSuffix(text, "\n")
	d.Line(fmt.Sprintf(head, strings.Count(text, "\n")+1))
	for line := range strings.SplitSeq(text, "\n") {
		d.Line(mark + line)
	}
	return d
}

// DiffWriter makes an edit's diff line by line, counting the lines it
// adds and removes, and keeping at most twice what an item carries of it
// (the rest counted, not kept): the transcript masks it, then cuts it.
type DiffWriter struct {
	b              strings.Builder
	added, removed int
	cut            bool
}

// Line adds a line of the diff.
func (d *DiffWriter) Line(s string) {
	switch {
	case strings.HasPrefix(s, "+"):
		d.added++
	case strings.HasPrefix(s, "-"):
		d.removed++
	}
	if d.cut || d.b.Len()+len(s)+1 > 2*wire.MaxDiffBody {
		d.cut = true
		return
	}
	if d.b.Len() > 0 {
		d.b.WriteByte('\n')
	}
	d.b.WriteString(s)
}

func (d *DiffWriter) empty() bool { return d.b.Len() == 0 && !d.cut }

// Told puts the diff in a tool's result.
func (d *DiffWriter) Told(res *ToolResult) {
	res.Diff, res.Added, res.Removed, res.DiffCut = d.b.String(), d.added, d.removed, d.cut
}

// hunkContext is how many lines a hunk keeps around what changed.
const hunkContext = 3

// maxCompared is the most pairs of lines compared to find what stayed
// between the first and the last line changed: past it, all of it is
// removed and added.
const maxCompared = 4 << 20

// changedHunks is what made a file's text before into after.
func changedHunks(before, after string) *DiffWriter {
	switch {
	case before == after:
		return &DiffWriter{}
	case before == "":
		return addedHunk(after)
	case after == "":
		return deletedHunk(before)
	}
	was, is := strings.Split(strings.TrimSuffix(before, "\n"), "\n"), strings.Split(strings.TrimSuffix(after, "\n"), "\n")
	edits := editsOf(was, is)
	d := &DiffWriter{}
	for len(edits) > 0 {
		// Edits whose lines around them touch are one hunk's.
		n := 1
		for n < len(edits) && edits[n].was-edits[n-1].wasEnd <= 2*hunkContext {
			n++
		}
		hunk := edits[:n]
		edits = edits[n:]
		first, last := hunk[0], hunk[n-1]
		lead, trail := min(hunkContext, first.was), min(hunkContext, len(was)-last.wasEnd)
		d.Line(fmt.Sprintf("@@ -%d,%d +%d,%d @@", first.was-lead+1, last.wasEnd+trail-first.was+lead, first.is-lead+1, last.isEnd+trail-first.is+lead))
		from := first.was - lead
		for _, e := range hunk {
			marked(d, " ", was[from:e.was])
			marked(d, "-", was[e.was:e.wasEnd])
			marked(d, "+", is[e.is:e.isEnd])
			from = e.wasEnd
		}
		marked(d, " ", was[from:from+trail])
	}
	return d
}

func marked(d *DiffWriter, mark string, lines []string) {
	for _, line := range lines {
		d.Line(mark + line)
	}
}

// edit is lines [was, wasEnd) of the one text replaced by [is, isEnd) of
// the other.
type edit struct{ was, wasEnd, is, isEnd int }

// editsOf are the edits that make was into is, in order, the most lines
// kept (their longest common subsequence).
func editsOf(was, is []string) []edit {
	head := 0
	for head < min(len(was), len(is)) && was[head] == is[head] {
		head++
	}
	tail := 0
	for tail < min(len(was), len(is))-head && was[len(was)-1-tail] == is[len(is)-1-tail] {
		tail++
	}
	a, b := was[head:len(was)-tail], is[head:len(is)-tail]
	switch {
	case len(a) == 0 && len(b) == 0:
		return nil
	case len(a)*len(b) > maxCompared || len(a) == 0 || len(b) == 0:
		return []edit{{head, head + len(a), head, head + len(b)}}
	}
	// kept[i][j] is how many lines a[i:] and b[j:] have in common, in order.
	kept := make([][]int32, len(a)+1)
	for i := range kept {
		kept[i] = make([]int32, len(b)+1)
	}
	for i, was := range slices.Backward(a) {
		for j, is := range slices.Backward(b) {
			if was == is {
				kept[i][j] = kept[i+1][j+1] + 1
			} else {
				kept[i][j] = max(kept[i+1][j], kept[i][j+1])
			}
		}
	}
	var edits []edit
	for i, j := 0, 0; i < len(a) || j < len(b); {
		if i < len(a) && j < len(b) && a[i] == b[j] {
			i, j = i+1, j+1
			continue
		}
		e := edit{was: head + i, is: head + j}
		for i < len(a) || j < len(b) {
			if i < len(a) && j < len(b) && a[i] == b[j] {
				break
			}
			if j == len(b) || i < len(a) && kept[i+1][j] >= kept[i][j+1] {
				i++
			} else {
				j++
			}
		}
		e.wasEnd, e.isEnd = head+i, head+j
		edits = append(edits, e)
	}
	return edits
}
