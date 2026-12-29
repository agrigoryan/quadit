// A run's transcript as this computer holds it: the program's events made
// items (ordinals, parents, titles, cuts, times), and each item's latest
// state kept until the server has it.

package runner

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// transcript makes a run's items of its program's events and holds what
// the engine does not have yet. Safe for one writer of events and one
// sender at once. Past maxBuffered bytes not yet written, the reader of
// the program's lines waits for the sender (waitRoom; §3: backpressure on
// the program's pipe, nothing dropped), until the transcript is closed.
type transcript struct {
	mask func(string) string // the run token out of a text, before any cut
	// unfinished is a masked text still being said without an end that
	// may be the first letters of a secret (heldBack).
	unfinished func(string) string
	now        func() time.Time

	mu     sync.Mutex
	folder string // the paths in it are made relative to
	next   int    // the next item's ordinal
	// open are the items of the tool calls and subagents still running,
	// by the program's id of them; parents the subagents' items by the
	// program's id of their call, which what they do names.
	open    map[string]openItem
	parents map[string]int
	// growing are the texts still being said, by the program's id of
	// their block: each take puts what came of them in their items.
	// growingBytes is what they hold, counted with heldBytes against
	// MaxHeld. thinking are the thinkings begun, their items by the
	// program's id of their block.
	growing      map[string]*growingText
	growingBytes int
	// growingNew is what came of the texts being said and is in no item
	// yet: the part of growingBytes not written (what is kept to be cut
	// and masked whole is not what waits for the sender).
	growingNew int
	thinking   map[string]int
	plan       int // the plan's item: 0 until the run first changed the list
	// suspects are the items of the last write refused, while it is cut
	// in halves: the next writes are of them alone, but those the server
	// took meanwhile.
	suspects  []int
	held      map[int]*heldItem // what the server does not have as it is, and what still runs
	heldBytes int
	lost      int  // items let go of before they were sent as they are, not said yet
	full      bool // the ordinals are spent: the notice said so, nothing more is kept
	// writeMost is the most items the next write holds: fewer while a
	// write the server refused is cut in halves to find the item it
	// refuses, with the usage and the stage sent apart.
	writeMost    int
	usage        *wire.Usage
	usageChanged bool
	stage        string
	stageChanged bool
	billedByKey  bool   // the program's cost is told: it is billed by its key, not a plan
	lastWords    string // the agent's last words at the top, masked
	lastWordsAt  int    // the ordinal of the item they are of
	limitSaid    bool
	room         *sync.Cond // signaled as bytes are written, and on close
	closed       bool       // no sender any more: nothing waits for room
}

// maxBuffered is what a run's transcript holds not yet written before its
// program's output waits (§3).
const maxBuffered = 8 << 20

// unsent is what the items not written as they are weigh, with the texts
// still being said.
func (t *transcript) unsent() int {
	n := t.growingNew
	for _, h := range t.held {
		if h.sent != h.version {
			n += itemBytes(h.item)
		}
	}
	return n
}

// waitRoom waits while more than maxBuffered is not written, until the
// transcript is closed: the program's lines are read no further
// meanwhile, so its output waits in its pipe.
func (t *transcript) waitRoom() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for !t.closed && t.heldBytes+t.growingBytes > maxBuffered && t.unsent() > maxBuffered {
		t.room.Wait()
	}
}

// close says no sender takes more: nothing waits for room again.
func (t *transcript) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
	t.room.Broadcast()
}

// openItem is a running item, and the kind of work its tool does.
type openItem struct {
	ordinal int
	class   agent.ToolClass
	timed   bool // its begin and its end were told apart in time: its ms is how long it took
}

// growingText is a text still being said: what came of it so far, and
// its item, made once its first letters came.
type growingText struct {
	ordinal int
	top     bool // the agent's words, not a subagent's
	said    strings.Builder
	cut     bool // more came than MaxGrowing
	changed bool // what came is not in its item yet
	pending int  // the bytes that came since it was last put in its item
}

// heldItem is an item as it is now, and whether the server has it so.
type heldItem struct {
	item    wire.RunItem
	version int  // counts its changes
	sent    int  // the version the server has (0: none)
	open    bool // its end is awaited: held until it ended and was sent
}

// gone counts an item let go of that the server does not have as
// they are: never sent, or sent before their end. A notice is not
// counted: one refused makes no other.
func (h *heldItem) gone() int {
	if h.sent == h.version || h.item.Kind == wire.ItemNotice {
		return 0
	}
	return 1
}

// newTranscript is the transcript of a run that goes on from ordinal
// next (an earlier claim of it wrote those before).
func newTranscript(next int, mask, unfinished func(string) string, now func() time.Time) *transcript {
	t := &transcript{mask: mask, unfinished: unfinished, now: now, next: max(next, 1), writeMost: wire.MaxItemsWrite, open: map[string]openItem{}, parents: map[string]int{}, growing: map[string]*growingText{}, thinking: map[string]int{}, held: map[int]*heldItem{}}
	t.room = sync.NewCond(&t.mu)
	return t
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
func (t *transcript) notice(text string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.noticeLocked(text, nil)
}

func (t *transcript) noticeLocked(text string, meta *wire.Meta) {
	now := t.now().UnixMilli()
	t.add(wire.RunItem{Kind: wire.ItemNotice, State: wire.ItemOK, Title: wire.OneLine(text, wire.MaxTitle), Meta: meta, StartedAt: now, EndedAt: now})
}

// said takes what the program's output said: the program works from
// its first event on.
func (t *transcript) said(events []agent.Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(events) > 0 && t.stage != wire.StageWorking {
		t.stage, t.stageChanged = wire.StageWorking, true
	}
	now := t.now()
	for _, ev := range events {
		switch ev := ev.(type) {
		case agent.TextSaid:
			if g := t.growing[ev.ID]; g != nil && ev.ID != "" {
				t.dropGrowing(ev.ID)
				if t.held[g.ordinal] != nil {
					t.endText(g, ev.Text, now)
					continue
				}
			}
			text, cut := cutHead(t.text(ev.Text), wire.MaxTextBody)
			if strings.TrimSpace(text) == "" {
				continue
			}
			ordinal := t.add(wire.RunItem{Kind: wire.ItemText, Parent: t.parents[ev.Parent], State: wire.ItemOK, Body: text, Meta: cutMeta(cut), StartedAt: now.UnixMilli(), EndedAt: now.UnixMilli()})
			if ev.Parent == "" {
				t.saidLast(ordinal, text)
			}
		case agent.TextGrew:
			t.grew(ev, now)
		case agent.PlanSaid:
			t.planned(ev, now)
		case agent.ThoughtBegun:
			t.thinkingBegun(ev, now)
		case agent.BlockLeft:
			if g := t.growing[ev.ID]; g != nil {
				t.dropGrowing(ev.ID)
				if t.held[g.ordinal] != nil {
					t.endText(g, "", now)
				}
			}
			t.thought(ev.ID, 0, now)
		case agent.ToolBegun:
			item := wire.RunItem{Kind: wire.ItemTool, Parent: t.parents[ev.Parent], State: wire.ItemRunning, Tool: t.title(ev.Call.Tool), Title: t.toolTitle(ev.Call), StartedAt: now.UnixMilli()}
			if ev.Call.Class == agent.ToolEdit {
				if path := t.path(ev.Call.Path); path != "" {
					item.Meta = &wire.Meta{Path: path}
				}
			}
			t.opened(ev.ID, openItem{ordinal: t.add(item), class: ev.Call.Class, timed: ev.Timed})
		case agent.ToolEnded:
			t.ended(ev.ID, now, func(item *wire.RunItem, class agent.ToolClass) {
				t.toolResult(item, class, ev.Result)
				if ev.Result.Failed {
					item.State = wire.ItemFailed
				}
			})
		case agent.SubagentBegun:
			ordinal := t.add(wire.RunItem{Kind: wire.ItemSubagent, Parent: t.parents[ev.Parent], State: wire.ItemRunning, Tool: t.title(ev.Tool), Title: cmp.Or(t.title(ev.Task), "Subagent"), StartedAt: now.UnixMilli()})
			t.opened(ev.ID, openItem{ordinal: ordinal, timed: ev.Timed})
			if ev.ID == "" || ordinal == 0 {
				continue // what it does, named by no id, goes at the top
			}
			if len(t.parents) >= wire.MaxOpen {
				clear(t.parents) // their children, if any come, go at the top
			}
			t.parents[ev.ID] = ordinal
		case agent.SubagentEnded:
			t.ended(ev.ID, now, func(item *wire.RunItem, _ agent.ToolClass) {
				body, cut := cutHead(t.text(ev.Result), wire.MaxTextBody)
				item.Body = body
				item.Meta = mergeMeta(item.Meta, cutMeta(cut))
				if ev.Failed {
					item.State = wire.ItemFailed
				}
			})
		case agent.Thought:
			if t.thought(ev.ID, ev.MS, now) {
				continue
			}
			item := wire.RunItem{Kind: wire.ItemThinking, Parent: t.parents[ev.Parent], State: wire.ItemOK, StartedAt: now.UnixMilli() - ev.MS, EndedAt: now.UnixMilli()}
			if ev.MS > 0 {
				item.Meta = &wire.Meta{MS: ev.MS}
			}
			t.add(item)
		case agent.Compacted:
			words := "Compacted"
			if ev.Before > 0 && ev.After > 0 {
				words = fmt.Sprintf("Compacted: %s to %s tokens", tokens(ev.Before), tokens(ev.After))
			}
			t.noticeLocked(words, &wire.Meta{Before: ev.Before, After: ev.After})
		case agent.UsageSaid:
			u := saneUsage(ev.Usage)
			u.Model = t.title(u.Model)
			if !t.billedByKey {
				u.CostUSD = 0
			}
			if t.usage == nil || *t.usage != u {
				t.usage, t.usageChanged = &u, true
			}
		case agent.LimitNear:
			if t.limitSaid {
				continue
			}
			t.limitSaid = true
			words := "Close to the usage limit"
			if !ev.ResetsAt.IsZero() {
				words += ", which resets " + ev.ResetsAt.Local().Format("Jan 2 at 15:04")
			}
			t.noticeLocked(words, nil)
		case agent.MessageTaken:
			t.noticeLocked("Read a message sent while it worked", nil)
		case agent.Noticed:
			t.noticeLocked(t.text(ev.Text), nil)
		}
	}
}

// endOpen ends what still runs as the run ends: a tool or a subagent
// failed, its end will not come; a text still being said ok, with what
// came of it, its words true as far as they go; the plan ok.
func (t *transcript) endOpen() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.endGrowing()
	now := t.now().UnixMilli()
	for _, h := range t.held {
		if h.item.State == wire.ItemRunning {
			h.item.State, h.item.EndedAt, h.open = wire.ItemFailed, now, false
			if h.item.Kind == wire.ItemPlan || h.item.Kind == wire.ItemThinking {
				h.item.State = wire.ItemOK // not a failure: it was as far as it got
			}
			h.version++
		}
	}
	clear(t.open)
	clear(t.thinking)
	t.letGoOver()
}

// grew takes a block's words as they are said: its item is made at its
// first letters, and changed at each take, never by the words alone.
// What comes of it is kept up to MaxGrowing, and while all that is held
// stays under MaxHeld: past either, nothing more of it is (its whole, if
// it comes, still ends it).
func (t *transcript) grew(ev agent.TextGrew, now time.Time) {
	if ev.ID == "" {
		return
	}
	g := t.growing[ev.ID]
	if g == nil {
		if len(t.growing) >= wire.MaxOpen {
			t.endGrowing() // their wholes, if they come, are items of their own
		}
		g = &growingText{top: ev.Parent == ""}
		t.growing[ev.ID] = g
	}
	if g.cut {
		return // what came after a cut would leave a hole
	}
	if t.heldBytes+t.growingBytes+len(ev.Text) > wire.MaxHeld {
		t.letGoOver()
	}
	text := ev.Text
	if room := min(wire.MaxGrowing-g.said.Len(), wire.MaxHeld-t.heldBytes-t.growingBytes); len(text) > room {
		text, g.cut, g.changed = agent.CutText(text, max(room, 0)), true, true
	}
	if text == "" {
		return
	}
	g.said.WriteString(text)
	t.growingBytes += len(text)
	g.pending += len(text)
	t.growingNew += len(text)
	g.changed = true
	if g.ordinal == 0 && strings.TrimSpace(text) != "" {
		g.ordinal = t.add(wire.RunItem{Kind: wire.ItemText, Parent: t.parents[ev.Parent], State: wire.ItemRunning, StartedAt: now.UnixMilli()})
		if h := t.held[g.ordinal]; h != nil {
			h.open = true
		}
	}
}

// dropGrowing forgets a text being said: its item ends now.
func (t *transcript) dropGrowing(id string) {
	if g := t.growing[id]; g != nil {
		t.growingBytes -= g.said.Len()
		t.inItem(g)
		delete(t.growing, id)
	}
}

// shown puts what came of a text still being said in its item: without an
// end that may begin a secret (heldBack), unless the text ended there
// (final), as the program said it.
func (t *transcript) shown(g *growingText, final bool) {
	t.inItem(g) // from now on what came is counted in its item, or is none (white space)
	h := t.held[g.ordinal]
	if !g.changed || h == nil {
		return
	}
	g.changed = false
	body, cut := cutHead(t.text(g.said.String()), wire.MaxTextBody)
	if !final || g.cut {
		body = t.unfinished(body) // what came last may go on as a secret
	}
	cut = cut || g.cut
	if body == h.item.Body && cut == (h.item.Meta != nil && h.item.Meta.Cut) {
		return
	}
	t.heldBytes -= itemBytes(h.item)
	h.item.Body, h.item.Meta = body, cutMeta(cut)
	h.version++
	t.heldBytes += itemBytes(h.item)
	if g.top {
		t.saidLast(g.ordinal, body)
	}
	t.letGoOver()
}

// inItem says what came of g is put in its item now: no longer counted
// as new.
func (t *transcript) inItem(g *growingText) {
	t.growingNew -= g.pending
	g.pending = 0
}

// endText ends a text said as it grew, ok: with its whole words, masked
// whole; with what came of it when there is no whole.
func (t *transcript) endText(g *growingText, text string, now time.Time) {
	h := t.held[g.ordinal]
	body, cut := cutHead(t.text(text), wire.MaxTextBody)
	if strings.TrimSpace(body) == "" {
		g.changed = true
		t.shown(g, true)
		body, cut = h.item.Body, h.item.Meta != nil && h.item.Meta.Cut
	}
	t.heldBytes -= itemBytes(h.item)
	h.item.Body, h.item.Meta = body, cutMeta(cut)
	h.item.State, h.item.EndedAt, h.open = wire.ItemOK, now.UnixMilli(), false
	h.version++
	t.heldBytes += itemBytes(h.item)
	if g.top {
		t.saidLast(g.ordinal, h.item.Body)
	}
	t.letGoOver()
}

// endGrowing ends every text still being said, ok, with what came of it.
func (t *transcript) endGrowing() {
	now := t.now()
	for id, g := range t.growing {
		t.dropGrowing(id)
		if t.held[g.ordinal] != nil {
			t.endText(g, "", now)
		}
	}
}

// thinkingBegun makes a thinking's item, running until its thought.
func (t *transcript) thinkingBegun(ev agent.ThoughtBegun, now time.Time) {
	if _, ok := t.thinking[ev.ID]; ok || ev.ID == "" {
		return
	}
	if len(t.thinking) >= wire.MaxOpen {
		for id := range t.thinking {
			t.thought(id, 0, now)
		}
	}
	ordinal := t.add(wire.RunItem{Kind: wire.ItemThinking, Parent: t.parents[ev.Parent], State: wire.ItemRunning, StartedAt: now.UnixMilli()})
	if h := t.held[ordinal]; h != nil {
		h.open = true
		t.thinking[ev.ID] = ordinal
	}
}

// thought ends the thinking begun as id, ok, for ms (else as long as it
// ran); false when none was.
func (t *transcript) thought(id string, ms int64, now time.Time) bool {
	ordinal, ok := t.thinking[id]
	h := t.held[ordinal]
	if !ok || id == "" || h == nil {
		return false
	}
	delete(t.thinking, id)
	h.item.State, h.item.EndedAt, h.open = wire.ItemOK, now.UnixMilli(), false
	h.item.Meta = fitMeta(&wire.Meta{MS: cmp.Or(ms, max(h.item.EndedAt-h.item.StartedAt, 0))})
	h.version++
	t.letGoOver()
	return true
}

// saidLast keeps the agent's words at the top as its last, unless words
// of a later item are.
func (t *transcript) saidLast(ordinal int, text string) {
	if ordinal == 0 {
		ordinal = wire.MaxOrdinal // past the last ordinal: the latest
	}
	if ordinal >= t.lastWordsAt {
		t.lastWords, t.lastWordsAt = text, ordinal
	}
}

// planned takes the agent's to-do list as it is now: one item a run,
// made at the run's first change to the list, showing all of it, and
// changed as the list is; running until the run ends.
func (t *transcript) planned(ev agent.PlanSaid, now time.Time) {
	if t.plan == 0 && !ev.Changed {
		return // read, not changed: nothing to show yet
	}
	body, done := t.planBody(ev.Tasks, ev.More)
	title := fmt.Sprintf("%d of %d done", done, len(ev.Tasks)+ev.More)
	if t.plan == 0 {
		t.plan = t.add(wire.RunItem{Kind: wire.ItemPlan, State: wire.ItemRunning, Title: title, Body: body, StartedAt: now.UnixMilli()})
		if h := t.held[t.plan]; h != nil {
			h.open = true
		}
		return
	}
	h := t.held[t.plan]
	if h == nil || h.item.Kind != wire.ItemPlan || (h.item.Title == title && h.item.Body == body) {
		return
	}
	t.heldBytes -= itemBytes(h.item)
	h.item.Title, h.item.Body = title, body
	h.version++
	t.heldBytes += itemBytes(h.item)
	t.letGoOver()
}

// planMarks are how an entry's status reads: any other as pending.
var planMarks = map[string]string{agent.PlanPending: "[ ] ", agent.PlanDoing: "[~] ", agent.PlanDone: "[x] "}

// planBody is the plan's body, an entry a line, and how many are done:
// past MaxTextBody, or past the entries kept (more), the last line says
// how many more there are.
func (t *transcript) planBody(tasks []agent.PlanTask, more int) (string, int) {
	done := 0
	for _, task := range tasks {
		if task.Status == agent.PlanDone {
			done++
		}
	}
	const room = len("… and 9999999999 more") // kept for the last line
	lines := []string{}
	size := 0
	for i, task := range tasks {
		line := cmp.Or(planMarks[task.Status], planMarks[agent.PlanPending]) + t.title(task.Subject)
		last := i == len(tasks)-1 && more == 0
		if size+len(line) > wire.MaxTextBody || (!last && size+len(line)+1+room > wire.MaxTextBody) {
			more += len(tasks) - i
			break
		}
		lines = append(lines, line)
		size += len(line) + 1
	}
	if more > 0 {
		lines = append(lines, fmt.Sprintf("… and %d more", more))
	}
	return strings.Join(lines, "\n"), done
}

// opened keeps a running item by the program's id of it. An id already
// running ends the item it named, failed: its end, if one comes, is the
// new one's. Past MaxOpen the running items are forgotten: they stay
// running until the run's end (endOpen), and may be let go of first,
// counted.
func (t *transcript) opened(id string, item openItem) {
	if id == "" || item.ordinal == 0 {
		return
	}
	if _, ok := t.open[id]; ok {
		t.ended(id, t.now(), func(item *wire.RunItem, _ agent.ToolClass) { item.State = wire.ItemFailed })
	}
	if len(t.open) >= wire.MaxOpen {
		for _, forgotten := range t.open {
			if h := t.held[forgotten.ordinal]; h != nil {
				h.open = false
			}
		}
		clear(t.open)
		t.letGoOver()
	}
	t.open[id] = item
	if h := t.held[item.ordinal]; h != nil {
		h.open = true
	}
}

// ended changes the running item of id as its end says; an end of
// nothing begun, or already ended, changes nothing.
func (t *transcript) ended(id string, now time.Time, change func(item *wire.RunItem, class agent.ToolClass)) {
	open, ok := t.open[id]
	h := t.held[open.ordinal]
	if !ok || h == nil {
		return
	}
	delete(t.open, id)
	h.open = false
	t.heldBytes -= itemBytes(h.item)
	change(&h.item, open.class)
	if h.item.State == wire.ItemRunning {
		h.item.State = wire.ItemOK
	}
	h.item.EndedAt = now.UnixMilli()
	if ms := h.item.EndedAt - h.item.StartedAt; ms > 0 && open.timed {
		h.item.Meta = mergeMeta(h.item.Meta, &wire.Meta{MS: ms})
	}
	h.item.Meta = fitMeta(h.item.Meta)
	h.version++
	t.heldBytes += itemBytes(h.item)
	t.letGoOver()
}

// add holds a new item, given the next ordinal, and gives that ordinal;
// 0 once the ordinals are spent, the last given to a notice that says
// so.
func (t *transcript) add(item wire.RunItem) int {
	if t.full {
		return 0
	}
	if t.next >= wire.MaxOrdinal {
		t.full = true
		now := t.now().UnixMilli()
		item = wire.RunItem{Kind: wire.ItemNotice, State: wire.ItemOK, Title: "This run made more items than are kept: the rest is not shown", StartedAt: now, EndedAt: now}
	}
	item.Ordinal = t.next
	item.Meta = fitMeta(item.Meta)
	t.next++
	t.held[item.Ordinal] = &heldItem{item: item, version: 1}
	t.heldBytes += itemBytes(item)
	t.letGoOver()
	if t.full {
		return 0
	}
	return item.Ordinal
}

// letGoOver lets go of the oldest items that ended while more than
// MaxHeld bytes are held (the texts being said counted too): a server away a long while gets the newest.
// What the server does not have of them is counted, said in a notice; a
// subagent the server never had takes what happened inside it along.
func (t *transcript) letGoOver() {
	if t.heldBytes+t.growingBytes <= wire.MaxHeld {
		return
	}
	for _, ordinal := range slices.Sorted(maps.Keys(t.held)) {
		if t.heldBytes+t.growingBytes <= wire.MaxHeld {
			return
		}
		if h := t.held[ordinal]; h != nil && !h.open {
			t.letGo(ordinal)
		}
	}
}

// letGo lets go of a held item, counted when the server does not have it
// as it is; a subagent the server never had, with the items held inside
// it, which the server would refuse without it.
func (t *transcript) letGo(ordinal int) {
	h := t.held[ordinal]
	delete(t.held, ordinal)
	t.heldBytes -= itemBytes(h.item)
	t.lost += h.gone()
	if h.item.Kind != wire.ItemSubagent || h.sent > 0 {
		return
	}
	for id, parent := range t.parents {
		if parent == ordinal {
			delete(t.parents, id) // what comes of it later goes at the top
		}
	}
	for child, c := range t.held {
		if c.item.Parent == ordinal {
			for id, o := range t.open {
				if o.ordinal == child {
					delete(t.open, id)
				}
			}
			t.letGo(child)
		}
	}
}

// ToolResult puts a tool's result in its item, as its kind of work
// calls for: an edit's diff; nothing of a read; a search's count in its
// title; of anything else, a command's above all, its output's end.
func (t *transcript) toolResult(item *wire.RunItem, class agent.ToolClass, res agent.ToolResult) {
	// A copy: a write taken to send may still hold the meta it had.
	meta := &wire.Meta{}
	if item.Meta != nil {
		*meta = *item.Meta
	}
	if res.Exit != nil {
		exit := *res.Exit
		meta.Exit = &exit
	}
	switch {
	case class == agent.ToolEdit && res.Diff != "":
		added, removed := res.Added, res.Removed
		meta.Added, meta.Removed = &added, &removed
		item.Body, meta.Cut = cutHead(t.text(res.Diff), wire.MaxDiffBody)
		meta.Cut = meta.Cut || res.DiffCut
	case class == agent.ToolRead || class == agent.ToolEdit:
	case class == agent.ToolSearch:
		if res.Found > 0 {
			item.Title = wire.OneLine(fmt.Sprintf("%s (%d found)", item.Title, res.Found), wire.MaxTitle)
		}
	case res.Output != "":
		item.Body, meta.Cut = cutTail(t.text(res.Output), wire.MaxOutputBody)
	}
	if *meta != (wire.Meta{}) {
		item.Meta = meta
	}
}

// toolTitle is a tool's call in one line: its command, its file, what it
// looks for, else its name and the first words of its input.
func (t *transcript) toolTitle(c agent.ToolCall) string {
	switch {
	case c.Class == agent.ToolCommand && c.Command != "":
		return t.title(c.Command)
	case (c.Class == agent.ToolEdit || c.Class == agent.ToolRead) && c.Path != "":
		if c.Change != "" {
			return t.title(t.path(c.Path) + " (" + c.Change + ")")
		}
		return t.title(t.path(c.Path))
	case c.Class == agent.ToolSearch && c.Pattern != "":
		return t.title(c.Pattern)
	}
	return t.title(strings.TrimSpace(c.Tool + " " + wire.FirstLine(c.Input)))
}

// title is a text masked and made a title.
func (t *transcript) title(s string) string { return wire.OneLine(t.text(s), wire.MaxTitle) }

// text is a program's text as it is sent: the run's secrets masked, and
// a NUL or a byte that is no character made U+FFFD, as the server makes
// them, before anything is cut to the server's bounds.
func (t *transcript) text(s string) string { return validText(t.mask(s)) }

// validText is s with each NUL and each byte that is no character made
// U+FFFD (strings.Map does the latter), as JSON and the server make them.
func validText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == 0 {
			return utf8.RuneError
		}
		return r
	}, s)
}

// path is a file's path as an item names it: in the folder, relative to
// it; outside, by its name alone (the rest of a person's paths is theirs).
func (t *transcript) path(path string) string {
	if path == "" {
		return ""
	}
	rel, ok := agent.RelativeIn(t.folder, path)
	if !ok {
		rel = filepath.Base(filepath.FromSlash(path))
	}
	s, _ := cutHead(t.text(rel), wire.MaxMetaPath)
	return s
}

// lastText is the agent's last words at the top of its transcript: of a
// run that did not end done, its final message. Asked once the program
// ended: a text still being said is shown as it ended.
func (t *transcript) lastText() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, g := range t.growing {
		g.changed = true
		t.shown(g, true) // the program ended: what it said is as far as it got
	}
	return t.lastWords
}

// usageNow is the program's use as last told, nil if never.
func (t *transcript) usageNow() *wire.Usage {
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
	wire.ItemsWrite
	versions map[int]int
}

// take is the next write to send: the items the server does not have as
// they are, oldest first, at most writeMost and MaxWriteBytes as JSON,
// with the usage and the stage when they changed (a notice first when
// items were let go of); a text still being said as what came of it by
// now. While a refused write is cut in halves, the
// usage and the stage go in a write of their own. False when there is
// nothing to send.
func (t *transcript) take() (itemsWrite, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if lost := t.lost; lost > 0 {
		t.lost = 0 // first: the notice may let go of more, said next
		t.noticeLocked(fmt.Sprintf("%d items of this run could not be sent", lost), nil)
	}
	for _, g := range t.growing {
		t.shown(g, false)
	}
	w := itemsWrite{ItemsWrite: wire.ItemsWrite{Items: []wire.RunItem{}}, versions: map[int]int{}}
	if t.usageChanged {
		u := *t.usage
		w.Usage = &u
	}
	if t.stageChanged {
		w.Stage = t.stage
	}
	if t.writeMost < wire.MaxItemsWrite && (w.Usage != nil || w.Stage != "") {
		return w, true
	}
	ordinals := slices.Sorted(maps.Keys(t.held))
	if t.suspects != nil {
		// Of the refused write alone, until the item it is refused for is
		// found: an item changing all along (a text being said) does not
		// take the place of the rest.
		ordinals = slices.DeleteFunc(slices.Clone(t.suspects), func(o int) bool { h := t.held[o]; return h == nil || h.sent == h.version })
		if len(ordinals) == 0 {
			t.suspects, t.writeMost = nil, wire.MaxItemsWrite
			ordinals = slices.Sorted(maps.Keys(t.held))
		}
	}
	size := 0
	for _, ordinal := range ordinals {
		h := t.held[ordinal]
		if h.sent == h.version {
			continue
		}
		if len(w.Items) == t.writeMost {
			break
		}
		item := h.item
		if item.Meta != nil {
			m := *item.Meta
			item.Meta = &m
		}
		n := encodedSize(item)
		if len(w.Items) > 0 && size+n > wire.MaxWriteBytes {
			break
		}
		size += n
		w.Items = append(w.Items, item)
		w.versions[ordinal] = h.version
	}
	return w, len(w.Items) > 0 || w.Usage != nil || w.Stage != ""
}

// encodedSize is what an item weighs as JSON, with a comma.
func encodedSize(item wire.RunItem) int {
	raw, _ := json.Marshal(item) // nothing in an item fails to encode
	return len(raw) + 1
}

// sent marks a write taken by the server: what it held of each item, its
// usage and stage, are the server's; an item that ended and was not
// changed since is let go of.
func (t *transcript) sent(w itemsWrite) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.done(w)
	t.room.Broadcast()
}

// refused takes a write the server refused as it is. Nothing of it is
// the server's: a write of more than one thing is cut in halves, the
// usage and the stage apart, until the one thing refused alone is found;
// that is let go of (an item counted, in a notice of the next write).
func (t *transcript) refused(w itemsWrite) {
	t.mu.Lock()
	defer t.mu.Unlock()
	defer t.room.Broadcast()
	switch {
	case len(w.Items) == 0:
		if w.Usage != nil && t.usage != nil && *w.Usage == *t.usage {
			t.usageChanged = false
		}
		if w.Stage != "" && w.Stage == t.stage {
			t.stageChanged = false
		}
	case len(w.Items) == 1 && w.Usage == nil && w.Stage == "":
		ordinal := w.Items[0].Ordinal
		if h := t.held[ordinal]; h != nil && h.version == w.versions[ordinal] {
			if h.open {
				h.sent = h.version // held as it is until its end, sent then
			} else {
				t.letGo(ordinal)
			}
		}
		t.writeMost, t.suspects = wire.MaxItemsWrite, nil
	default:
		t.writeMost = max(1, len(w.Items)/2)
		t.suspects = t.suspects[:0]
		for _, it := range w.Items {
			t.suspects = append(t.suspects, it.Ordinal)
		}
	}
}

func (t *transcript) done(w itemsWrite) {
	if t.suspects != nil {
		// What the server took is not what it refuses.
		t.suspects = slices.DeleteFunc(t.suspects, func(o int) bool { _, sent := w.versions[o]; return sent })
		if len(t.suspects) == 0 {
			t.suspects, t.writeMost = nil, wire.MaxItemsWrite
		}
	}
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
func saneUsage(u wire.Usage) wire.Usage {
	for _, n := range []*int64{&u.InputTokens, &u.OutputTokens, &u.CacheReadTokens, &u.CacheWriteTokens, &u.ContextTokens, &u.ContextWindow} {
		if *n < 0 || *n > 1<<53 {
			*n = 0
		}
	}
	if u.Turns < 0 || u.Turns > wire.MaxCount {
		u.Turns = 0
	}
	if u.CostUSD < 0 || math.IsNaN(u.CostUSD) || math.IsInf(u.CostUSD, 0) || u.CostUSD > wire.MaxCount {
		u.CostUSD = 0
	}
	return u
}

// fitMeta is a copy of m as the server takes it: a count past its range
// left out, an exit status that does not fit 32 bits left out, its path
// cut until it weighs at most MaxMeta as JSON; nil when it tells nothing.
func fitMeta(m *wire.Meta) *wire.Meta {
	if m == nil {
		return nil
	}
	c := *m
	for _, n := range []**int{&c.Added, &c.Removed} {
		if *n != nil && (**n < 0 || int64(**n) > wire.MaxCount) {
			*n = nil
		}
	}
	for _, n := range []*int64{&c.MS, &c.Before, &c.After} {
		if *n < 0 || *n > wire.MaxCount {
			*n = 0
		}
	}
	if c.Exit != nil && (*c.Exit < math.MinInt32 || *c.Exit > math.MaxInt32) {
		c.Exit = nil
	}
	for c.Path != "" {
		raw, _ := json.Marshal(c) // nothing in a meta fails to encode
		if len(raw) <= wire.MaxMeta {
			break
		}
		c.Path, _ = cutHead(c.Path, len(c.Path)/2)
	}
	if c == (wire.Meta{}) {
		return nil
	}
	return &c
}

// itemBytes is about what an item weighs in memory.
func itemBytes(item wire.RunItem) int {
	n := len(item.Title) + len(item.Body) + len(item.Tool) + 128
	if item.Meta != nil {
		n += len(item.Meta.Path) + 64
	}
	return n
}

// cutHead is s cut to its first most bytes, between two characters, and
// whether it was cut; cutTail its last.
func cutHead(s string, most int) (string, bool) {
	if len(s) <= most {
		return s, false
	}
	return strings.Clone(agent.CutText(s, most)), true // the whole is not kept by its part
}

func cutTail(s string, most int) (string, bool) {
	if len(s) <= most {
		return s, false
	}
	start := len(s) - most
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return strings.Clone(s[start:]), true
}

func cutMeta(cut bool) *wire.Meta {
	if !cut {
		return nil
	}
	return &wire.Meta{Cut: true}
}

// mergeMeta is a with the fields b tells set over it.
func mergeMeta(a, b *wire.Meta) *wire.Meta {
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
