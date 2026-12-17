// A run's transcript as this computer holds it: the program's events made
// items (ordinals, parents, titles, cuts, times), and each item's latest
// state kept until the server has it.

package runner

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The cuts of what an item carries: a server refuses more, and memory is
// bounded by them.
const (
	maxTitle      = 200      // characters
	maxTextBody   = 64 << 10 // the agent's words, a subagent's answer: the start kept
	maxOutputBody = 4 << 10  // a command's output, any other tool's: the end kept
	maxDiffBody   = 16 << 10 // an edit's diff: the start kept
	maxMetaPath   = 1 << 10
	maxItemsWrite = 100 // items in one write
	// maxHeld is the most bytes of items not yet sent that are kept: past
	// it the oldest that ended are let go of, and a notice says how many.
	maxHeld = 16 << 20
	// maxOpen is the most tool calls and subagents kept as running: past
	// it the ones kept are forgotten (their ends not known here), and are
	// held no longer than the server takes them.
	maxOpen = 1024
)

// transcript makes a run's items of its program's events and holds what
// the server does not have yet. Safe for one writer of events and one
// sender at once.
type transcript struct {
	mask func(string) string // the run token out of a text, before any cut
	now  func() time.Time

	mu     sync.Mutex
	folder string // the paths in it are made relative to
	next   int    // the next item's ordinal
	// open are the items of the tool calls and subagents still running,
	// by the program's id of them; parents the subagents' items by the
	// program's id of their call, which what they do names.
	open         map[string]openItem
	parents      map[string]int
	held         map[int]*heldItem // what the server does not have as it is, and what still runs
	heldBytes    int
	lost         int // items let go of before they were sent, not said yet
	usage        *Usage
	usageChanged bool
	stage        string
	stageChanged bool
	billedByKey  bool   // the program's cost is told: it is billed by its key, not a plan
	lastWords    string // the agent's last words at the top, masked
	limitSaid    bool
}

// openItem is a running item, and the kind of work its tool does.
type openItem struct {
	ordinal int
	class   toolClass
}

// heldItem is an item as it is now, and whether the server has it so.
type heldItem struct {
	item    RunItem
	version int  // counts its changes
	sent    int  // the version the server has (0: none)
	open    bool // its end is awaited: held until it ended and was sent
}

// newTranscript is the transcript of a run that goes on from ordinal
// next (an earlier claim of it wrote those before).
func newTranscript(next int, mask func(string) string, now func() time.Time) *transcript {
	return &transcript{mask: mask, now: now, next: max(next, 1), open: map[string]openItem{}, parents: map[string]int{}, held: map[int]*heldItem{}}
}

// workIn says the folder the program works in, which the paths of its
// items are made relative to, and whether it is billed by its key (its
// cost then told): known once its folder and its sign-in are.
func (t *transcript) workIn(folder string, billedByKey bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.folder, t.billedByKey = folder, billedByKey
}

// setStage sets the run's stage; told the server once it changed.
func (t *transcript) setStage(stage string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stage != stage {
		t.stage, t.stageChanged = stage, true
	}
}

// notice adds a line of the runner's own.
func (t *transcript) notice(text string, meta *Meta) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.noticeLocked(text, meta)
}

func (t *transcript) noticeLocked(text string, meta *Meta) {
	now := t.now().UnixMilli()
	t.add(RunItem{Kind: ItemNotice, State: ItemOK, Title: oneLine(text, maxTitle), Meta: meta, StartedAt: now, EndedAt: now})
}

// said takes what the program's output said: the program works from
// its first event on.
func (t *transcript) said(events []programEvent) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(events) > 0 && t.stage != StageWorking {
		t.stage, t.stageChanged = StageWorking, true
	}
	now := t.now()
	for _, ev := range events {
		switch ev := ev.(type) {
		case textSaid:
			text, cut := cutHead(t.mask(ev.Text), maxTextBody)
			if strings.TrimSpace(text) == "" {
				continue
			}
			if ev.Parent == "" {
				t.lastWords = text
			}
			t.add(RunItem{Kind: ItemText, Parent: t.parents[ev.Parent], State: ItemOK, Body: text, Meta: cutMeta(cut), StartedAt: now.UnixMilli(), EndedAt: now.UnixMilli()})
		case toolBegun:
			item := RunItem{Kind: ItemTool, Parent: t.parents[ev.Parent], State: ItemRunning, Tool: t.title(ev.Call.Tool), Title: t.toolTitle(ev.Call), StartedAt: now.UnixMilli()}
			if ev.Call.Class == toolEdit {
				if path := t.path(ev.Call.Path); path != "" {
					item.Meta = &Meta{Path: path}
				}
			}
			t.opened(ev.ID, openItem{t.add(item), ev.Call.Class})
		case toolEnded:
			t.ended(ev.ID, now, func(item *RunItem, class toolClass) {
				t.toolResult(item, class, ev.Result)
				if ev.Result.Failed {
					item.State = ItemFailed
				}
			})
		case subagentBegun:
			ordinal := t.add(RunItem{Kind: ItemSubagent, Parent: t.parents[ev.Parent], State: ItemRunning, Tool: t.title(ev.Tool), Title: cmp.Or(t.title(ev.Task), "Subagent"), StartedAt: now.UnixMilli()})
			t.opened(ev.ID, openItem{ordinal: ordinal})
			if len(t.parents) >= maxOpen {
				clear(t.parents) // their children, if any come, go at the top
			}
			t.parents[ev.ID] = ordinal
		case subagentEnded:
			t.ended(ev.ID, now, func(item *RunItem, _ toolClass) {
				body, cut := cutHead(t.mask(ev.Result), maxTextBody)
				item.Body = body
				item.Meta = mergeMeta(item.Meta, cutMeta(cut))
				if ev.Failed {
					item.State = ItemFailed
				}
			})
		case thought:
			item := RunItem{Kind: ItemThinking, Parent: t.parents[ev.Parent], State: ItemOK, StartedAt: now.UnixMilli() - ev.MS, EndedAt: now.UnixMilli()}
			if ev.MS > 0 {
				item.Meta = &Meta{MS: ev.MS}
			}
			t.add(item)
		case compacted:
			words := "Compacted"
			if ev.Before > 0 && ev.After > 0 {
				words = fmt.Sprintf("Compacted: %s to %s tokens", tokens(ev.Before), tokens(ev.After))
			}
			t.noticeLocked(words, &Meta{Before: ev.Before, After: ev.After})
		case usageSaid:
			u := saneUsage(ev.Usage)
			if !t.billedByKey {
				u.CostUSD = 0
			}
			if t.usage == nil || *t.usage != u {
				t.usage, t.usageChanged = &u, true
			}
		case limitNear:
			if t.limitSaid {
				continue
			}
			t.limitSaid = true
			words := "Close to the usage limit"
			if !ev.ResetsAt.IsZero() {
				words += ", which resets " + ev.ResetsAt.Local().Format("Jan 2 at 15:04")
			}
			t.noticeLocked(words, nil)
		case noticed:
			t.noticeLocked(t.mask(ev.Text), nil)
		}
	}
}

// endOpen ends, failed, what still runs as the run ends: its end will
// not come.
func (t *transcript) endOpen() {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now().UnixMilli()
	for _, h := range t.held {
		if h.item.State == ItemRunning {
			h.item.State, h.item.EndedAt, h.open = ItemFailed, now, false
			h.version++
		}
	}
	clear(t.open)
}

// opened keeps a running item by the program's id of it.
func (t *transcript) opened(id string, item openItem) {
	if id == "" {
		return
	}
	if len(t.open) >= maxOpen {
		for _, forgotten := range t.open {
			if h := t.held[forgotten.ordinal]; h != nil {
				h.open = false
				if h.sent == h.version { // the server has it as it is: nothing more to send
					delete(t.held, forgotten.ordinal)
					t.heldBytes -= itemBytes(h.item)
				}
			}
		}
		clear(t.open) // what ran is left running on the server: its end is not known here
	}
	t.open[id] = item
	if h := t.held[item.ordinal]; h != nil {
		h.open = true
	}
}

// ended changes the running item of id as its end says; an end of
// nothing begun, or already ended, changes nothing.
func (t *transcript) ended(id string, now time.Time, change func(item *RunItem, class toolClass)) {
	open, ok := t.open[id]
	h := t.held[open.ordinal]
	if !ok || h == nil {
		return
	}
	delete(t.open, id)
	h.open = false
	t.heldBytes -= itemBytes(h.item)
	change(&h.item, open.class)
	if h.item.State == ItemRunning {
		h.item.State = ItemOK
	}
	h.item.EndedAt = now.UnixMilli()
	if ms := h.item.EndedAt - h.item.StartedAt; ms > 0 {
		h.item.Meta = mergeMeta(h.item.Meta, &Meta{MS: ms})
	}
	h.version++
	t.heldBytes += itemBytes(h.item)
}

// add holds a new item, given the next ordinal, and gives that ordinal.
func (t *transcript) add(item RunItem) int {
	item.Ordinal = t.next
	t.next++
	t.held[item.Ordinal] = &heldItem{item: item, version: 1}
	t.heldBytes += itemBytes(item)
	t.letGoOver()
	return item.Ordinal
}

// letGoOver lets go of the oldest items that ended and are not sent while
// more than maxHeld bytes are held: a server away a long while gets the
// newest.
func (t *transcript) letGoOver() {
	if t.heldBytes <= maxHeld {
		return
	}
	for _, ordinal := range slices.Sorted(maps.Keys(t.held)) {
		if t.heldBytes <= maxHeld {
			return
		}
		h := t.held[ordinal]
		if h.open {
			continue
		}
		delete(t.held, ordinal)
		t.heldBytes -= itemBytes(h.item)
		if h.sent == 0 {
			t.lost++
		}
	}
}

// toolResult puts a tool's result in its item, as its kind of work
// calls for: an edit's diff; nothing of a read; a search's count in its
// title; of anything else, a command's above all, its output's end.
func (t *transcript) toolResult(item *RunItem, class toolClass, res toolResult) {
	meta := item.Meta
	if meta == nil {
		meta = &Meta{}
	}
	if res.Exit != nil {
		exit := *res.Exit
		meta.Exit = &exit
	}
	switch {
	case class == toolEdit && res.Diff != "":
		added, removed := diffLines(res.Diff)
		meta.Added, meta.Removed = &added, &removed
		item.Body, meta.Cut = cutHead(t.mask(res.Diff), maxDiffBody)
	case class == toolRead || class == toolEdit:
	case class == toolSearch:
		if res.Found > 0 {
			item.Title = oneLine(fmt.Sprintf("%s (%d found)", item.Title, res.Found), maxTitle)
		}
	case res.Output != "":
		item.Body, meta.Cut = cutTail(t.mask(res.Output), maxOutputBody)
	}
	if *meta != (Meta{}) {
		item.Meta = meta
	}
}

// toolTitle is a tool's call in one line: its command, its file, what it
// looks for, else its name and the first words of its input.
func (t *transcript) toolTitle(c toolCall) string {
	switch {
	case c.Class == toolCommand && c.Command != "":
		return t.title(c.Command)
	case (c.Class == toolEdit || c.Class == toolRead) && c.Path != "":
		return t.title(t.path(c.Path))
	case c.Class == toolSearch && c.Pattern != "":
		return t.title(c.Pattern)
	}
	return t.title(strings.TrimSpace(c.Tool + " " + firstLine(c.Input)))
}

// title is a text masked and made a title.
func (t *transcript) title(s string) string { return oneLine(t.mask(s), maxTitle) }

// path is a file's path as an item names it: in the folder, relative to
// it; outside, by its name alone (the rest of a person's paths is theirs).
func (t *transcript) path(path string) string {
	if path == "" {
		return ""
	}
	rel, ok := relativeIn(t.folder, path)
	if !ok {
		rel = filepath.Base(filepath.FromSlash(path))
	}
	s, _ := cutHead(t.mask(rel), maxMetaPath)
	return s
}

// lastText is the agent's last words at the top of its transcript: of a
// run that did not end done, its final message.
func (t *transcript) lastText() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastWords
}

// usageNow is the program's use as last told, nil if never.
func (t *transcript) usageNow() *Usage {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.usage == nil {
		return nil
	}
	u := *t.usage
	return &u
}

// itemsWrite is a write taken to send, and what it holds of each item.
type itemsWrite struct {
	ItemsWrite
	versions map[int]int
}

// take is the next write to send: the items the server does not have as
// they are, oldest first, at most maxItemsWrite, with the usage and the
// stage when they changed (a notice first when items were let go of).
// False when there is nothing to send.
func (t *transcript) take() (itemsWrite, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.lost > 0 {
		t.noticeLocked(fmt.Sprintf("%d items of this run could not be sent", t.lost), nil)
		t.lost = 0
	}
	w := itemsWrite{ItemsWrite: ItemsWrite{Items: []RunItem{}}, versions: map[int]int{}}
	for _, ordinal := range slices.Sorted(maps.Keys(t.held)) {
		h := t.held[ordinal]
		if h.sent == h.version {
			continue
		}
		if len(w.Items) == maxItemsWrite {
			break
		}
		w.Items = append(w.Items, h.item)
		w.versions[ordinal] = h.version
	}
	if t.usageChanged {
		u := *t.usage
		w.Usage = &u
	}
	if t.stageChanged {
		w.Stage = t.stage
	}
	return w, len(w.Items) > 0 || w.Usage != nil || w.Stage != ""
}

// sent marks a write taken by the server: what it held of each item, its
// usage and stage, are the server's; an item that ended and was not
// changed since is let go of.
func (t *transcript) sent(w itemsWrite) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.done(w)
}

// refused marks a write the server refused as it is: its items that
// ended are let go of, and a notice says how many in the next write; one
// still running is sent again when it changes.
func (t *transcript) refused(w itemsWrite) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.done(w)
	for ordinal := range w.versions {
		if t.held[ordinal] == nil {
			t.lost++
		}
	}
}

func (t *transcript) done(w itemsWrite) {
	for ordinal, version := range w.versions {
		h := t.held[ordinal]
		if h == nil {
			continue
		}
		h.sent = max(h.sent, version)
		if h.sent == h.version && !h.open {
			delete(t.held, ordinal)
			t.heldBytes -= itemBytes(h.item)
		}
	}
	if w.Usage != nil && t.usage != nil && *w.Usage == *t.usage {
		t.usageChanged = false
	}
	if w.Stage != "" && w.Stage == t.stage {
		t.stageChanged = false
	}
}

// saneUsage is a usage as the server takes it: a count below 0 or past
// 2^53, a cost below 0 or not finite, is left out (0) as not told.
func saneUsage(u Usage) Usage {
	for _, n := range []*int64{&u.InputTokens, &u.OutputTokens, &u.CacheReadTokens, &u.CacheWriteTokens, &u.ContextTokens, &u.ContextWindow} {
		if *n < 0 || *n > 1<<53 {
			*n = 0
		}
	}
	if u.Turns < 0 {
		u.Turns = 0
	}
	if u.CostUSD < 0 || math.IsNaN(u.CostUSD) || math.IsInf(u.CostUSD, 0) {
		u.CostUSD = 0
	}
	return u
}

// itemBytes is about what an item weighs in memory.
func itemBytes(item RunItem) int {
	return len(item.Title) + len(item.Body) + len(item.Tool) + 128
}

// cutHead is s cut to its first most bytes, between two characters, and
// whether it was cut; cutTail its last.
func cutHead(s string, most int) (string, bool) {
	if len(s) <= most {
		return s, false
	}
	return cutText(s, most), true
}

func cutTail(s string, most int) (string, bool) {
	if len(s) <= most {
		return s, false
	}
	start := len(s) - most
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:], true
}

func cutMeta(cut bool) *Meta {
	if !cut {
		return nil
	}
	return &Meta{Cut: true}
}

// mergeMeta is a with the fields b tells set over it.
func mergeMeta(a, b *Meta) *Meta {
	if b == nil {
		return a
	}
	if a == nil {
		return b
	}
	m := *a
	m.Path = cmp.Or(b.Path, m.Path)
	m.Cut = m.Cut || b.Cut
	m.MS = cmp.Or(b.MS, m.MS)
	if b.Exit != nil {
		m.Exit = b.Exit
	}
	return &m
}

// diffLines counts the lines a diff's hunks add and remove.
func diffLines(diff string) (added, removed int) {
	for line := range strings.SplitSeq(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "+"):
			added++
		case strings.HasPrefix(line, "-"):
			removed++
		}
	}
	return added, removed
}

// firstLine is the first line of s that holds anything.
func firstLine(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		if strings.TrimSpace(line) != "" {
			return line
		}
	}
	return ""
}

// tokens is a count of tokens as a person reads it: 950, 31k, 1.2M.
func tokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1e6), ".0") + "M"
	case n >= 1000:
		return fmt.Sprintf("%dk", (n+500)/1000)
	}
	return fmt.Sprint(n)
}
