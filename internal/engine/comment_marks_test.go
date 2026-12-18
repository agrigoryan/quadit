package engine_test

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/md"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// blocksOf is a page's live blocks in reading order.
func (w *world) blocksOf(page string) []core.Block {
	w.t.Helper()
	var blocks []core.Block
	if err := w.db().List(context.Background(), &blocks, store.Q{Where: []store.Cond{store.Eq("doc_id", page), store.Live}, Order: "rank"}); err != nil {
		w.t.Fatal(err)
	}
	return blocks
}

// comment is a comment as stored.
func (w *world) comment(id string) core.Message {
	w.t.Helper()
	var cm core.Message
	if err := w.db().Get(context.Background(), &cm, store.Eq("id", id)); err != nil {
		w.t.Fatal(err)
	}
	return cm
}

// markedOn is the words a thread is on in each of a page's blocks, as
// "block: words", in reading order.
func (w *world) markedOn(page, thread string) []string {
	w.t.Helper()
	var out []string
	for _, b := range w.blocksOf(page) {
		for _, words := range md.Marked(b.Content, thread) {
			out = append(out, b.ID+": "+words)
		}
	}
	return out
}

// plainContent is inline content of one run of plain text.
func plainContent(text string) json.RawMessage {
	raw, _ := json.Marshal([]md.Inline{{Type: "text", Text: text}})
	return raw
}

// TestAThreadOnWordsMarksThem: message.create given the words of a block
// starts a thread on them: in the same change the words get the thread's
// marker, the comment keeps them as its quote, and the page's editors hear
// of the block. The words are found by themselves, or checked against
// where the caller says they are, and may run over several blocks.
func TestAThreadOnWordsMarksThem(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		page := w.do(w.owner.ID, "doc.create", M{"title": "Boss", "markdown": "The boss has three phases.\n\nThen it runs, and a cat and a cat.\n"}).Ref
		first, second := w.blocksOf(page)[0].ID, w.blocksOf(page)[1].ID

		t.Run("found by the words", func(t *testing.T) {
			res := w.do(w.owner.ID, "message.create", M{"doc": page, "block": first, "quote": "three phases", "body": "Four?"})
			var types []string
			for _, ev := range res.Events {
				types = append(types, ev.Type)
			}
			if !slices.Equal(types, []string{"message.created", "doc.edited"}) {
				t.Errorf("events %v, want the comment and the block", types)
			}
			cm := w.comment(res.Ref)
			if cm.Quote != "three phases" || cm.BlockID != first {
				t.Errorf("comment %+v, want on block %s quoting the words", cm, first)
			}
			if got := w.markedOn(page, cm.ID); !slices.Equal(got, []string{first + ": three phases"}) {
				t.Errorf("marked %v", got)
			}
		})
		t.Run("checked where the caller says they are", func(t *testing.T) {
			cm := w.do(w.owner.ID, "message.create", M{"doc": page, "block": first, "start": 4, "end": 8, "quote": "boss", "body": "Big?"}).Ref
			if got := w.markedOn(page, cm); !slices.Equal(got, []string{first + ": boss"}) {
				t.Errorf("marked %v", got)
			}
			// The page moved on since the words were chosen: they are found where they are now.
			moved := w.do(w.owner.ID, "message.create", M{"doc": page, "block": second, "start": 0, "end": 4, "quote": "runs", "body": "Where?"}).Ref
			if got := w.markedOn(page, moved); !slices.Equal(got, []string{second + ": runs"}) {
				t.Errorf("marked %v", got)
			}
			w.refused(engine.CodeConflict, w.owner.ID, "message.create", M{"doc": page, "block": first, "start": 0, "end": 3, "quote": "dragon", "body": "?"})
		})
		t.Run("words there more than once need which", func(t *testing.T) {
			if ee := w.refused(engine.CodeInvalid, w.owner.ID, "message.create", M{"doc": page, "block": second, "quote": "a cat", "body": "?"}); ee.Field != "occurrence" || !strings.Contains(ee.Message, "2 times") {
				t.Errorf("refusal %+v, want one naming occurrence", ee)
			}
			cm := w.do(w.owner.ID, "message.create", M{"doc": page, "block": second, "quote": "a cat", "occurrence": 2, "body": "Which cat?"}).Ref
			text := []rune(md.Plain(md.Block{Type: "paragraph", Content: w.blocksOf(page)[1].Content}))
			if ranges := md.Find(w.blocksOf(page)[1].Content, "a cat"); len(ranges) != 2 || string(text[ranges[1]:ranges[1]+5]) != "a cat" {
				t.Fatalf("found %v", ranges)
			}
			if got := w.markedOn(page, cm); !slices.Equal(got, []string{second + ": a cat"}) {
				t.Errorf("marked %v", got)
			}
			if ee := w.refused(engine.CodeInvalid, w.owner.ID, "message.create", M{"doc": page, "block": second, "quote": "a dog", "body": "?"}); ee.Field != "quote" {
				t.Errorf("refusal %+v, want one naming quote", ee)
			}
		})
		t.Run("over several blocks", func(t *testing.T) {
			cm := w.do(w.owner.ID, "message.create", M{"doc": page, "block": first, "start": 19, "end_block": second, "end": 4, "quote": "phases.\nThen", "body": "Join them?"}).Ref
			if got := w.markedOn(page, cm); !slices.Equal(got, []string{first + ": phases.", second + ": Then"}) {
				t.Errorf("marked %v", got)
			}
			if c := w.comment(cm); c.BlockID != first || c.Quote != "phases.\nThen" {
				t.Errorf("comment %+v", c)
			}
		})
		t.Run("by an agent that may not edit the page", func(t *testing.T) {
			reviewer := w.do(w.owner.ID, "agent.create", M{"program": "claude", "name": "Reviewer", "handle": "reviewer", "scope": M{"needs_approval": []string{"doc.edit", "doc.write"}}}).Ref
			w.refused(engine.CodeNeedsApproval, reviewer, "doc.write", M{"doc": page, "markdown": "Gone."})
			cm := w.do(reviewer, "message.create", M{"doc": page, "block": first, "quote": "The", "body": "Article?"}).Ref
			if got := w.markedOn(page, cm); !slices.Equal(got, []string{first + ": The"}) {
				t.Errorf("marked %v", got)
			}
		})
		t.Run("a reply or a code block takes no words", func(t *testing.T) {
			root := w.do(w.owner.ID, "message.create", M{"doc": page, "body": "On the page."}).Ref
			w.refused(engine.CodeInvalid, w.owner.ID, "message.create", M{"parent": root, "block": first, "quote": "boss", "body": "?"})
			code := w.do(w.owner.ID, "doc.create", M{"title": "Code", "markdown": "```\nhp = 300\n```\n"}).Ref
			w.refused(engine.CodeInvalid, w.owner.ID, "message.create", M{"doc": code, "block": w.blocksOf(code)[0].ID, "quote": "hp", "body": "?"})
		})
	})
}

// TestAnEditKeepsTheMarkers: whoever edits a page, and however (the
// editor's block saves, Markdown, an undo), the words a thread is on keep
// its marker while they are there. Words gone take the thread off them: it
// stays open, on the page as a whole with its quote, and the edit says so.
// An edit that brings the marker back puts the thread on its words again.
func TestAnEditKeepsTheMarkers(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		start := func(t *testing.T) (page, block, thread string) {
			t.Helper()
			page = w.do(w.owner.ID, "doc.create", M{"title": "Boss", "markdown": "The boss has three phases.\n\nThen it runs.\n"}).Ref
			block = w.blocksOf(page)[0].ID
			thread = w.do(w.owner.ID, "message.create", M{"doc": page, "block": block, "quote": "three phases", "body": "Four?"}).Ref
			return page, block, thread
		}
		save := func(t *testing.T, page, block string, content json.RawMessage) []string {
			t.Helper()
			return w.do(w.owner.ID, "doc.edit", M{"doc": page, "ops": []M{{"op": "update", "id": block, "content": content}}}).Warnings
		}

		t.Run("a save without the marker keeps it on the words still there", func(t *testing.T) {
			page, block, thread := start(t)
			save(t, page, block, plainContent("The big boss has three phases!"))
			if got := w.markedOn(page, thread); !slices.Equal(got, []string{block + ": three phases"}) {
				t.Errorf("marked %v", got)
			}
		})
		t.Run("typing inside the words keeps them marked", func(t *testing.T) {
			page, block, thread := start(t)
			save(t, page, block, plainContent("The boss has three short phases."))
			if got := w.markedOn(page, thread); !slices.Equal(got, []string{block + ": three short phases"}) {
				t.Errorf("marked %v", got)
			}
		})
		t.Run("a resolved thread keeps its marker too", func(t *testing.T) {
			page, block, thread := start(t)
			w.do(w.owner.ID, "message.update", M{"id": thread, "resolved": true})
			save(t, page, block, plainContent("The boss has three phases."))
			if got := w.markedOn(page, thread); !slices.Equal(got, []string{block + ": three phases"}) {
				t.Errorf("marked %v", got)
			}
			if warnings := save(t, page, block, plainContent("The boss is gone.")); len(warnings) != 1 || !strings.Contains(warnings[0], "stays resolved") {
				t.Errorf("warnings %q, want one saying the thread stays resolved", warnings)
			}
		})
		t.Run("words taken out detach the thread, and an undo puts it back", func(t *testing.T) {
			page, block, thread := start(t)
			marked := w.blocksOf(page)[0].Content
			warnings := save(t, page, block, plainContent("The boss is gone."))
			cm := w.comment(thread)
			if cm.DetachedAt == 0 || cm.BlockID != "" || cm.ResolvedAt != 0 || cm.Quote != "three phases" {
				t.Errorf("comment %+v, want it open on the page with its quote", cm)
			}
			if len(warnings) != 1 || !strings.Contains(warnings[0], thread) || !strings.Contains(warnings[0], "three phases") {
				t.Errorf("warnings %q, want one naming the thread and its words", warnings)
			}
			save(t, page, block, marked)
			cm = w.comment(thread)
			if cm.DetachedAt != 0 || cm.BlockID != block {
				t.Errorf("comment %+v, want it on its block again", cm)
			}
		})
		t.Run("a block taken out detaches its threads", func(t *testing.T) {
			page, block, thread := start(t)
			w.do(w.owner.ID, "doc.edit", M{"doc": page, "ops": []M{{"op": "delete", "id": block}}})
			if cm := w.comment(thread); cm.DetachedAt == 0 || cm.BlockID != "" {
				t.Errorf("comment %+v, want it detached", cm)
			}
		})
		t.Run("words moved to another block take the marker with them", func(t *testing.T) {
			page, block, thread := start(t)
			other := w.blocksOf(page)[1].ID
			w.do(w.owner.ID, "doc.edit", M{"doc": page, "ops": []M{
				{"op": "update", "id": block, "content": plainContent("The boss has.")},
				{"op": "update", "id": other, "content": plainContent("Then it runs three phases.")},
			}})
			if got := w.markedOn(page, thread); !slices.Equal(got, []string{other + ": three phases"}) {
				t.Errorf("marked %v", got)
			}
			if cm := w.comment(thread); cm.BlockID != other || cm.DetachedAt != 0 {
				t.Errorf("comment %+v, want it on the block the words went to", cm)
			}
		})
		t.Run("Markdown written back keeps the marker on words it keeps", func(t *testing.T) {
			page, block, thread := start(t)
			w.do(w.owner.ID, "doc.write", M{"doc": page, "markdown": "The boss has three phases.\n\nThen it runs and hides.\n"})
			if got := w.markedOn(page, thread); !slices.Equal(got, []string{block + ": three phases"}) {
				t.Errorf("an unchanged paragraph: marked %v", got)
			}
			w.do(w.owner.ID, "doc.write", M{"doc": page, "markdown": "Now the boss has three phases, sadly.\n\nThen it runs and hides.\n"})
			now := w.blocksOf(page)[0].ID
			if got := w.markedOn(page, thread); !slices.Equal(got, []string{now + ": three phases"}) {
				t.Errorf("a rewritten paragraph: marked %v", got)
			}
			if cm := w.comment(thread); cm.BlockID != now || cm.DetachedAt != 0 {
				t.Errorf("comment %+v, want it on the new paragraph", cm)
			}
		})
		t.Run("a span written places the marker, and one of no thread here is dropped", func(t *testing.T) {
			page, block, thread := start(t)
			written := `The boss has <span data-comment="` + thread + `">three</span> <span data-comment="nobody">phases</span>.` + "\n\nThen it runs.\n"
			w.do(w.owner.ID, "doc.write", M{"doc": page, "markdown": written})
			if got := w.markedOn(page, thread); !slices.Equal(got, []string{block + ": three"}) {
				t.Errorf("marked %v", got)
			}
			if got := w.markedOn(page, "nobody"); len(got) != 0 {
				t.Errorf("an unknown thread is on %v", got)
			}
		})
		t.Run("deleting the thread takes its marker off, or hands it to the thread's next head", func(t *testing.T) {
			page, block, thread := start(t)
			w.do(w.owner.ID, "message.delete", M{"id": thread})
			if got := w.markedOn(page, thread); len(got) != 0 {
				t.Errorf("a deleted thread is still on %v", got)
			}
			second := w.do(w.owner.ID, "message.create", M{"doc": page, "block": block, "quote": "boss", "body": "Big?"}).Ref
			reply := w.do(w.owner.ID, "message.create", M{"parent": second, "body": "Bigger."}).Ref
			w.do(w.owner.ID, "message.delete", M{"id": second})
			if got := w.markedOn(page, reply); !slices.Equal(got, []string{block + ": boss"}) {
				t.Errorf("the reply heading the thread now is on %v", got)
			}
			if cm := w.comment(reply); cm.Quote != "boss" || cm.BlockID != block {
				t.Errorf("the new head %+v, want the thread's words", cm)
			}
		})
	})
}

// TestMovedWordsTakeTheMarkerWhereTheyWent: words a thread is on that an
// edit takes out of their block and puts in another (a cut and a paste
// sent together) take its marker to where they were put, never to the
// same words that were in that block already; words that were only taken
// out detach the thread even when another block the edit changed has them.
func TestMovedWordsTakeTheMarkerWhereTheyWent(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		start := func(t *testing.T) (page, from, to, thread string) {
			t.Helper()
			page = w.do(w.owner.ID, "doc.create", M{"title": "Boss", "markdown": "The boss has three phases.\n\nThen three phases run.\n"}).Ref
			blocks := w.blocksOf(page)
			thread = w.do(w.owner.ID, "message.create", M{"doc": page, "block": blocks[0].ID, "quote": "three phases", "occurrence": 1, "body": "Four?"}).Ref
			return page, blocks[0].ID, blocks[1].ID, thread
		}
		// withSpans is each block of the page as Markdown with its markers.
		withSpans := func(t *testing.T, page string) []string {
			t.Helper()
			var out []string
			for _, b := range w.blocksOf(page) {
				out = append(out, strings.TrimSpace(md.RenderWithComments([]md.Block{{Type: b.Type, Content: b.Content}})))
			}
			return out
		}

		t.Run("pasted after the same words", func(t *testing.T) {
			page, from, to, thread := start(t)
			w.do(w.owner.ID, "doc.edit", M{"doc": page, "ops": []M{
				{"op": "update", "id": from, "content": plainContent("The boss has.")},
				{"op": "update", "id": to, "content": plainContent("Then three phases run. three phases")},
			}})
			want := []string{"The boss has.", `Then three phases run. <span data-comment="` + thread + `">three phases</span>`}
			if got := withSpans(t, page); !slices.Equal(got, want) {
				t.Errorf("page %q, want %q", got, want)
			}
		})
		t.Run("taken out, while a block that had the words is edited", func(t *testing.T) {
			page, from, to, thread := start(t)
			w.do(w.owner.ID, "doc.edit", M{"doc": page, "ops": []M{
				{"op": "update", "id": from, "content": plainContent("The boss has.")},
				{"op": "update", "id": to, "content": plainContent("Then three phases run fast.")},
			}})
			if got := w.markedOn(page, thread); len(got) != 0 {
				t.Errorf("marked %v, want the thread detached", got)
			}
			if cm := w.comment(thread); cm.DetachedAt == 0 {
				t.Errorf("comment %+v, want it detached", cm)
			}
		})
	})
}

// TestThreadsThroughSplitsAndMerges: a block split in the middle of a
// thread's words (Enter) keeps the thread on both halves when the editor
// keeps the marker on both, as the web editor does; one that sends the
// halves without it leaves too few of the words in one place, and the
// thread is detached. Words over two blocks joined into one keep the
// thread, with or without the marker. Of two threads on the same words,
// taking out the words only one of them was on detaches that one alone.
func TestThreadsThroughSplitsAndMerges(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		start := func(t *testing.T) (page, block, next string) {
			t.Helper()
			page = w.do(w.owner.ID, "doc.create", M{"title": "Boss", "markdown": "The boss has three phases.\n\nThen it runs.\n"}).Ref
			return page, w.blocksOf(page)[0].ID, w.blocksOf(page)[1].ID
		}
		styled := func(runs ...M) json.RawMessage {
			raw, _ := json.Marshal(runs)
			return raw
		}
		text := func(s string) M { return M{"type": "text", "text": s} }
		on := func(s, threads string) M { return M{"type": "text", "text": s, "styles": M{"comment": threads}} }

		t.Run("split with the marker on both halves", func(t *testing.T) {
			page, block, _ := start(t)
			thread := w.do(w.owner.ID, "message.create", M{"doc": page, "block": block, "quote": "three phases", "body": "Four?"}).Ref
			w.do(w.owner.ID, "doc.edit", M{"doc": page, "ops": []M{
				{"op": "update", "id": block, "content": styled(text("The boss has "), on("three", thread))},
				{"op": "insert", "after": block, "block": M{"type": "paragraph", "content": styled(on(" phases", thread), text("."))}},
			}})
			blocks := w.blocksOf(page)
			if got := w.markedOn(page, thread); !slices.Equal(got, []string{block + ": three", blocks[1].ID + ":  phases"}) {
				t.Errorf("marked %v", got)
			}
			if cm := w.comment(thread); cm.BlockID != block || cm.DetachedAt != 0 {
				t.Errorf("comment %+v, want it on the first half", cm)
			}
		})
		t.Run("split without the marker", func(t *testing.T) {
			page, block, _ := start(t)
			thread := w.do(w.owner.ID, "message.create", M{"doc": page, "block": block, "quote": "three phases", "body": "Four?"}).Ref
			w.do(w.owner.ID, "doc.edit", M{"doc": page, "ops": []M{
				{"op": "update", "id": block, "content": plainContent("The boss has three")},
				{"op": "insert", "after": block, "block": M{"type": "paragraph", "content": plainContent(" phases.")}},
			}})
			if cm := w.comment(thread); cm.DetachedAt == 0 {
				t.Errorf("comment %+v, want it detached", cm)
			}
		})
		for _, marker := range []bool{true, false} {
			name := "joined without the marker"
			if marker {
				name = "joined with the marker"
			}
			t.Run(name, func(t *testing.T) {
				page, block, next := start(t)
				thread := w.do(w.owner.ID, "message.create", M{"doc": page, "block": block, "start": 19, "end_block": next, "end": 4, "quote": "phases.\nThen", "body": "Join?"}).Ref
				content := plainContent("The boss has three phases. Then it runs.")
				if marker {
					content = styled(text("The boss has three "), on("phases. Then", thread), text(" it runs."))
				}
				w.do(w.owner.ID, "doc.edit", M{"doc": page, "ops": []M{
					{"op": "update", "id": block, "content": content},
					{"op": "delete", "id": next},
				}})
				want := []string{block + ": phases. Then"}
				if !marker {
					want = []string{block + ": phases.", block + ": Then"} // each part found apart
				}
				if got := w.markedOn(page, thread); !slices.Equal(got, want) {
					t.Errorf("marked %v, want %v", got, want)
				}
				if cm := w.comment(thread); cm.BlockID != block || cm.DetachedAt != 0 {
					t.Errorf("comment %+v, want it on the joined block", cm)
				}
			})
		}
		t.Run("two threads on the same words, one's words taken out", func(t *testing.T) {
			page, block, _ := start(t)
			wide := w.do(w.owner.ID, "message.create", M{"doc": page, "block": block, "quote": "boss has three", "body": "?"}).Ref
			narrow := w.do(w.owner.ID, "message.create", M{"doc": page, "block": block, "quote": "three", "body": "Four?"}).Ref
			w.do(w.owner.ID, "doc.edit", M{"doc": page, "ops": []M{{"op": "update", "id": block, "content": styled(text("The "), on("boss has", wide), text(" phases."))}}})
			if got := w.markedOn(page, wide); !slices.Equal(got, []string{block + ": boss has"}) {
				t.Errorf("the wide thread is on %v", got)
			}
			if cm := w.comment(narrow); cm.DetachedAt == 0 {
				t.Errorf("the narrow thread %+v, want it detached", cm)
			}
			if cm := w.comment(wide); cm.DetachedAt != 0 {
				t.Errorf("the wide thread %+v, want it on its words", cm)
			}
		})
	})
}

// TestASpanPlacesOnlyThisPagesThreads: Markdown written with a span moves
// one of the page's threads to the words it is around, a resolved one too,
// which stays resolved; a span naming a thread of another page is dropped,
// and that thread stays where it is.
func TestASpanPlacesOnlyThisPagesThreads(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		page := w.do(w.owner.ID, "doc.create", M{"title": "Boss", "markdown": "The boss has three phases.\n"}).Ref
		block := w.blocksOf(page)[0].ID
		thread := w.do(w.owner.ID, "message.create", M{"doc": page, "block": block, "quote": "three phases", "body": "Four?"}).Ref
		w.do(w.owner.ID, "message.update", M{"id": thread, "resolved": true})
		other := w.do(w.owner.ID, "doc.create", M{"title": "Other", "markdown": "Lights low.\n"}).Ref
		otherBlock := w.blocksOf(other)[0].ID
		foreign := w.do(w.owner.ID, "message.create", M{"doc": other, "block": otherBlock, "quote": "Lights", "body": "Why?"}).Ref

		w.do(w.owner.ID, "doc.write", M{"doc": page, "markdown": `The <span data-comment="` + thread + `">boss</span> has <span data-comment="` + foreign + `">three phases</span>.` + "\n"})
		if got := w.markedOn(page, thread); !slices.Equal(got, []string{block + ": boss"}) {
			t.Errorf("the page's thread is on %v", got)
		}
		if cm := w.comment(thread); cm.ResolvedAt == 0 || cm.DetachedAt != 0 {
			t.Errorf("the page's thread %+v, want it resolved, on its words", cm)
		}
		if got := w.markedOn(page, foreign); len(got) != 0 {
			t.Errorf("another page's thread is on %v here", got)
		}
		if got := w.markedOn(other, foreign); !slices.Equal(got, []string{otherBlock + ": Lights"}) {
			t.Errorf("another page's thread is on %v there", got)
		}
		if cm := w.comment(foreign); cm.ThreadID != w.threadOf(other) || cm.BlockID != otherBlock || cm.DetachedAt != 0 {
			t.Errorf("another page's thread %+v, want it as it was", cm)
		}
	})
}

// TestAReplyIsOnWhatItsRootIsOn: a reply takes its root's anchor, through
// a reply too; one that names another option, decision or block is
// refused; and a root's words moved or taken out of the page take its
// replies with it in the same change.
func TestAReplyIsOnWhatItsRootIsOn(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		me := w.owner.ID
		w.do(me, "project.create", M{"key": "SVA", "name": "Samurai vs Aliens"})
		w.do(me, "task.create", M{"project": "SVA", "title": "Arena"})
		w.do(me, "decision.open", M{"task": "SVA-1", "question": "Which arena?", "options": []M{{"label": "Old"}, {"label": "New"}}})
		other := w.do(me, "decision.open", M{"task": "SVA-1", "question": "Which sky?", "options": []M{{"label": "Day"}, {"label": "Night"}}}).Ref
		var options []core.Option
		if err := w.db().List(w.ctx(), &options, store.Q{Where: []store.Cond{store.Ne("decision_id", other)}, Order: "rank"}); err != nil {
			t.Fatal(err)
		}
		old, newer := options[0], options[1]
		root := w.do(me, "message.create", M{"task": "SVA-1", "option": old.ID, "body": "Old is darker"}).Ref
		if e := w.refused(engine.CodeInvalid, me, "message.create", M{"parent": root, "option": newer.ID, "body": "No"}); e.Field != "option" {
			t.Errorf("a reply on another option: %+v", e)
		}
		if e := w.refused(engine.CodeInvalid, me, "message.create", M{"parent": root, "decision": other, "body": "No"}); e.Field != "decision" {
			t.Errorf("a reply on another decision: %+v", e)
		}
		reply := w.do(me, "message.create", M{"parent": root, "option": old.ID, "body": "Yes"}).Ref
		deeper := w.do(me, "message.create", M{"parent": reply, "body": "Agreed"}).Ref
		for _, id := range []string{reply, deeper} {
			if cm := w.comment(id); cm.OptionID != old.ID || cm.DecisionID != old.DecisionID || cm.ParentID != root {
				t.Errorf("reply %s: %+v", id, cm)
			}
		}

		page := w.do(me, "doc.create", M{"title": "Boss", "markdown": "The boss has three phases.\n\nThen it runs.\n"}).Ref
		blocks := w.blocksOf(page)
		thread := w.do(me, "message.create", M{"doc": page, "block": blocks[0].ID, "quote": "three phases", "body": "Four?"}).Ref
		if e := w.refused(engine.CodeInvalid, me, "message.create", M{"parent": thread, "block": blocks[1].ID, "body": "No"}); e.Field != "block" {
			t.Errorf("a reply on another block: %+v", e)
		}
		answer := w.do(me, "message.create", M{"parent": thread, "body": "Three"}).Ref
		w.do(me, "doc.edit", M{"doc": page, "ops": []M{
			{"op": "update", "id": blocks[0].ID, "content": plainContent("The boss has.")},
			{"op": "update", "id": blocks[1].ID, "content": plainContent("Then it runs. three phases")},
		}})
		if cm := w.comment(answer); cm.BlockID != blocks[1].ID {
			t.Errorf("the reply stayed on %s when its root moved to %s", cm.BlockID, blocks[1].ID)
		}
		w.do(me, "doc.edit", M{"doc": page, "ops": []M{{"op": "update", "id": blocks[1].ID, "content": plainContent("Then it runs.")}}})
		if root, cm := w.comment(thread), w.comment(answer); root.DetachedAt == 0 || cm.BlockID != "" {
			t.Errorf("detached: root %+v, reply on %q", root, cm.BlockID)
		}
	})
}

// TestAMessageAndAFileAreInOnePlace: two owners, an anchor with an owner it
// cannot be in, or an option with another decision, are refused (5.1).
func TestAMessageAndAFileAreInOnePlace(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		me := w.owner.ID
		w.do(me, "project.create", M{"key": "SVA", "name": "Samurai vs Aliens"})
		w.do(me, "task.create", M{"project": "SVA", "title": "Arena"})
		first := w.do(me, "decision.open", M{"task": "SVA-1", "question": "Which arena?", "options": []M{{"label": "Old"}, {"label": "New"}}}).Ref
		second := w.do(me, "decision.open", M{"task": "SVA-1", "question": "Which sky?", "options": []M{{"label": "Day"}, {"label": "Night"}}}).Ref
		var options []core.Option
		if err := w.db().List(w.ctx(), &options, store.Where(store.Eq("decision_id", second))); err != nil {
			t.Fatal(err)
		}
		page := w.do(me, "doc.create", M{"title": "Boss", "markdown": "Three phases.\n"}).Ref
		block := w.blocksOf(page)[0].ID
		for _, tc := range []struct {
			args  M
			field string
		}{
			{M{"task": "SVA-1", "doc": page}, "doc"},
			{M{"task": "SVA-1", "block": block}, "block"},
			{M{"doc": page, "decision": first}, "decision"},
			{M{"task": "SVA-1", "decision": first, "option": options[0].ID}, "option"},
		} {
			tc.args["body"] = "where?"
			if e := w.refused(engine.CodeInvalid, me, "message.create", tc.args); e.Field != tc.field {
				t.Errorf("message.create %v: %+v", tc.args, e)
			}
		}
		file := w.uploaded(me, "notes.txt", "text/plain", 10)
		for _, tc := range []struct {
			args  M
			field string
		}{
			{M{"task": "SVA-1", "doc": page}, "doc"},
			{M{"decision": first, "option": options[0].ID}, "option"},
		} {
			tc.args["file"] = file
			if e := w.refused(engine.CodeInvalid, me, "attachment.add", tc.args); e.Field != tc.field {
				t.Errorf("attachment.add %v: %+v", tc.args, e)
			}
		}
	})
}

// TestARootInTheTrashHandsItsThreadOn: a deleted root's thread goes to its
// first live reply, and every reply after it is on the new head's anchor,
// even one that was on another. A root in the trash that still has a live
// reply (an archive or an import may hold one) keeps its words through an
// edit, and a reply through its live reply hands the thread on first
// rather than answer the root in the trash.
func TestARootInTheTrashHandsItsThreadOn(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		me := w.owner.ID
		set := func(msg string, cols map[string]any) {
			t.Helper()
			if err := w.st.Write(w.ctx(), w.ws.ID, func(tx store.Tx) error {
				_, err := tx.Update(w.ctx(), "messages", cols, store.Eq("id", msg))
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}
		page := w.do(me, "doc.create", M{"title": "Boss", "markdown": "The boss has three phases.\n\nThen it runs.\n"}).Ref
		blocks := w.blocksOf(page)
		root := w.do(me, "message.create", M{"doc": page, "block": blocks[0].ID, "quote": "three phases", "body": "Four?"}).Ref
		first := w.do(me, "message.create", M{"parent": root, "body": "Three"}).Ref
		second := w.do(me, "message.create", M{"parent": root, "body": "Two"}).Ref
		set(second, map[string]any{"block_id": blocks[1].ID}) // as an old archive may have it
		w.do(me, "message.delete", M{"id": root})
		if head, next := w.comment(first), w.comment(second); head.ParentID != "" || head.BlockID != blocks[0].ID || head.Quote != "three phases" ||
			next.ParentID != first || next.BlockID != blocks[0].ID {
			t.Errorf("after the root's deletion: head %+v, next %+v", head, next)
		}

		// A root put in the trash with no hand-on, as an import may hold it.
		other := w.do(me, "message.create", M{"doc": page, "block": blocks[1].ID, "quote": "it runs", "body": "Where?"}).Ref
		answer := w.do(me, "message.create", M{"parent": other, "body": "Away"}).Ref
		set(other, map[string]any{"deleted_at": w.e.Now()})
		w.do(me, "doc.edit", M{"doc": page, "ops": []M{{"op": "update", "id": blocks[1].ID, "content": plainContent("Then it runs. Fast.")}}})
		if marks := md.Threads(w.blocksOf(page)[1].Content); !slices.Contains(marks, other) {
			t.Errorf("an edit took the words of a thread with a live reply off the page: %v", marks)
		}
		late := w.do(me, "message.create", M{"parent": answer, "body": "Far away"}).Ref
		if head, cm := w.comment(answer), w.comment(late); head.ParentID != "" || head.Quote != "it runs" || head.BlockID != blocks[1].ID ||
			cm.ParentID != answer || cm.BlockID != blocks[1].ID {
			t.Errorf("a reply through the live reply of a root in the trash: head %+v, reply %+v", head, cm)
		}
		if marks := md.Threads(w.blocksOf(page)[1].Content); !slices.Contains(marks, answer) || slices.Contains(marks, other) {
			t.Errorf("the thread's words are marked %v, want its new head's", marks)
		}
	})
}

// TestAFileGivenWithAMessageIsOnIt: a file in message.create's attachments
// that names a place of its own is refused, not quietly put on the message.
func TestAFileGivenWithAMessageIsOnIt(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		me := w.owner.ID
		w.do(me, "project.create", M{"key": "SVA", "name": "Samurai vs Aliens"})
		w.do(me, "task.create", M{"project": "SVA", "title": "Arena"})
		w.do(me, "task.create", M{"project": "SVA", "title": "Lights"})
		page := w.do(me, "doc.create", M{"title": "Boss", "markdown": "Three phases.\n"}).Ref
		for _, place := range []M{{"task": "SVA-2"}, {"doc": page}, {"task": "SVA-1"}} {
			file := M{"file": w.uploaded(me, "notes.txt", "text/plain", 10)}
			maps.Copy(file, place)
			if e := w.refused(engine.CodeInvalid, me, "message.create", M{"task": "SVA-1", "body": "See the file", "attachments": []M{file}}); e.Field != "attachments" {
				t.Errorf("a file naming %v: %+v", place, e)
			}
		}
		ok := w.do(me, "message.create", M{"task": "SVA-1", "body": "See the file", "attachments": []M{{"file": w.uploaded(me, "notes.txt", "text/plain", 10)}}}).Ref
		var atts []core.Attachment
		if err := w.db().List(w.ctx(), &atts, store.Where(store.Eq("message_id", ok))); err != nil || len(atts) != 1 {
			t.Errorf("a file given with a message: %+v, %v", atts, err)
		}
	})
}
