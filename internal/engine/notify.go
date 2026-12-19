// The inbox, watchers, what a text mentions, and the search index.

package engine

import (
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// notify puts an item in a member's inbox and tells only them, in the feed.
// The actor is never notified of their own change, and a member gets at most
// one item per change and subject: callers notify the most specific reason
// first. A quiet change (history being imported) notifies nobody, and a
// member is not told of a task, a page or an epic of a project they may not
// read, nor of a private page not shared with them. An agent's item may
// ask it to work: the wake rule decides then (wakeFor).
func (c *cx) notify(userID, typ string, n core.Notification) error {
	if userID == "" || (userID == c.actor.UserID && !c.selfNotify) || c.quiet || c.noNews {
		return nil
	}
	key := noteKey(userID, n)
	if c.notified[key] {
		return nil
	}
	var m core.Member
	if ok, err := store.Find(c.ctx, c.tx, &m, store.Eq("user_id", userID), store.Null("removed_at"), store.Null("suspended_at")); !ok {
		return err // nil when they are not a member any more, or suspended: nobody to tell
	}
	// The item's event belongs to the project of the task, the page or the
	// epic it is about, so that a feed kept to other projects (a token made
	// for them) leaves it out.
	where := inWorkspace(c.ws)
	var on owner
	if n.ThreadID != "" {
		var err error
		if on, err = c.ownerOf(n.ThreadID); err != nil {
			return err
		}
		if on.kind == core.ThreadDoc && !CanSeeDoc(on.doc, userID) {
			return nil // a private page not shared with them: not even its title
		}
		if on.kind == core.ThreadChat && on.work.Chat != nil && on.work.Chat.ProjectID == "" &&
			userID != on.work.Chat.CreatedBy && userID != on.work.Chat.AgentID {
			return nil // a chat of no project is its starter's and its agent's alone (C18b)
		}
		where = on.place()
	}
	if !m.Scope.MayRead(where.projectID) {
		return nil
	}
	c.notified[key] = true
	seq := c.tx.NextSeq()
	n.ID, n.WorkspaceID, n.UserID, n.Seq, n.Type, n.ActorID, n.CreatedAt = id.New(), c.ws, userID, seq, typ, c.actor.UserID, c.at
	n.Snippet = snippet(n.Snippet, 200)
	// What the item asks of an agent is decided now, by the wake rule.
	var start *core.Run
	if m.Kind == core.KindAgent {
		var err error
		if start, err = c.wakeFor(m, &n, on.work); err != nil {
			return err
		}
	}
	if err := c.tx.Insert(c.ctx, n); err != nil {
		return err
	}
	// Telling someone is not a write to the task or the page: the actor's
	// own limits are not asked of it (resource.release tells the next in
	// line, whose task may be of a project the actor does not have).
	err := c.asEngine(func() error {
		return c.emit(event{seq: seq, typ: "notification.created", entity: "notification", entityID: n.ID, place: where, audience: userID, data: core.EventData{Row: n}})
	})
	if err != nil || start == nil {
		return err
	}
	return c.openRun(*start)
}

// noteKey is what notify keeps a member to one item by in a change: the
// member and what the item is in.
func noteKey(userID string, n core.Notification) string {
	return userID + "|" + string(n.ThreadID)
}

// toldLater runs fn with the members given told nothing of task t by it:
// each is told of t by an item of their own the caller makes after.
func (c *cx) toldLater(t core.Task, userIDs []string, fn func() error) error {
	var held []string
	for _, userID := range userIDs {
		if key := noteKey(userID, core.Notification{ThreadID: t.ThreadID}); userID != "" && !c.notified[key] {
			c.notified[key] = true
			held = append(held, key)
		}
	}
	err := fn()
	for _, key := range held {
		delete(c.notified, key)
	}
	return err
}

// undoWindow is how long after a change its undo still takes its news back.
const undoWindow = 5 * time.Minute

// takeBackNews is for a change that undoes an earlier one (Change.Undoes).
// A mistake put right at once is news to nobody: when the earlier change
// was this member's own and no older than undoWindow, the inbox items it
// made that are still unread are removed (a push or a mail not yet sent
// for them is then never sent), and this change makes none. An undo that
// comes later, or of someone else's change, is a change like any other:
// what the first one said has been read or acted on by then.
func (c *cx) takeBackNews() error {
	if c.change.Undoes == "" {
		return nil
	}
	var undone core.AppliedChange
	found, err := store.Find(c.ctx, c.tx, &undone, store.Eq("id", c.change.Undoes))
	if err != nil || !found || undone.ActorID != c.actor.UserID || c.at-undone.CreatedAt > undoWindow.Milliseconds() {
		return err
	}
	c.noNews = true
	// The earlier change's events are the feed from its first position to its last.
	told, err := c.tx.Events(c.ctx, store.EventFilter{After: undone.FirstSeq - 1, Types: []string{"notification.created"},
		ActorID: c.actor.UserID, Limit: int(undone.LastSeq - undone.FirstSeq + 1)})
	if err != nil {
		return err
	}
	for _, ev := range told {
		if ev.Seq > undone.LastSeq || ev.ChangeID != undone.ID {
			continue
		}
		n, err := c.tx.Delete(c.ctx, "notifications", store.Eq("id", ev.EntityID), store.Null("read_at"), store.Null("archived_at"))
		if err != nil {
			return err
		}
		if n == 0 {
			continue // read or put away already: it stays as it is
		}
		// Like the item itself, its going is told to its owner alone, whatever the actor's own limits.
		was := c.system
		c.system = true
		err = c.emit(event{seq: c.tx.NextSeq(), typ: "notification.deleted", entity: "notification", entityID: ev.EntityID,
			place: place{scopeType: ev.ScopeType, scopeID: ev.ScopeID, projectID: ev.ProjectID}, audience: ev.AudienceID,
			data: core.EventData{ID: ev.EntityID, Gone: true}})
		c.system = was
		if err != nil {
			return err
		}
	}
	return nil
}

// about is what in a task or a chat a notification is about: a message, a
// decision, or the task itself, with the text to show from it.
type about struct {
	entity, id, text string
}

// notifyTask notifies a member about something in a task that is for them
// (Notification.Addressed): they were assigned, handed, mentioned, asked,
// answered, or the task is theirs.
func (c *cx) notifyTask(userID, typ string, t Work, what about) error {
	return c.notify(userID, typ, taskNote(t, what, true))
}

// taskNote is the inbox item of something in a task or a chat.
func taskNote(t Work, what about, addressed bool) core.Notification {
	return core.Notification{ThreadID: t.ThreadID, EntityType: what.entity, EntityID: what.id, Title: t.Key + " " + t.Title, Snippet: what.text, Addressed: addressed}
}

// notifyWatchers notifies everyone watching a task, as followers: their
// items are not addressed to them. Called after the members a change is
// for, so that one who is both keeps the addressed item (notify keeps the
// first per member and subject).
func (c *cx) notifyWatchers(t Work, typ string, what about) error {
	// Watching a task's epic or its project is watching the task; watching
	// a project is watching its chats. Match (subject_type, subject_id) pairs
	// directly so a legacy id collision across kinds cannot hide a watcher.
	type subjectKey struct{ kind, id string }
	subjects := []string{t.ID}
	want := map[subjectKey]bool{{t.Kind(), t.ID}: true}
	if t.ProjectID != "" {
		subjects = append(subjects, t.ProjectID)
		want[subjectKey{"project", t.ProjectID}] = true
	}
	if t.Task != nil && t.Task.EpicID != "" {
		subjects = append(subjects, t.Task.EpicID)
		want[subjectKey{"epic", t.Task.EpicID}] = true
	}
	var ws []core.Watcher
	if err := c.tx.List(c.ctx, &ws, store.Where(store.In("subject_id", subjects))); err != nil {
		return err
	}
	ws = slices.DeleteFunc(ws, func(w core.Watcher) bool { return !want[subjectKey{w.SubjectType, w.SubjectID}] })
	for _, w := range ws {
		if err := c.notify(w.UserID, typ, taskNote(t, what, false)); err != nil {
			return err
		}
	}
	return nil
}

// notifyEpicWatchers tells everyone watching an epic, as followers, of
// something in epic e itself (n, on its thread): a change to it or a
// milestone, a comment on it. Watching its project is not watching it:
// that hears of the project's tasks.
func (c *cx) notifyEpicWatchers(typ string, e core.Epic, n core.Notification) error {
	var ws []core.Watcher
	if err := c.tx.List(c.ctx, &ws, store.Where(store.Eq("subject_type", "epic"), store.Eq("subject_id", e.ID))); err != nil {
		return err
	}
	n.Addressed = false
	for _, w := range ws {
		if err := c.notify(w.UserID, typ, n); err != nil {
			return err
		}
	}
	return nil
}

// watch makes a member a watcher of a task, epic, project, view or doc, for
// something they did or were given there. Only a person is made one so: an
// agent follows only what it chose to (watch.set), and hears of the rest
// when it is for it (a mention, a hand-off, a question), so that it is not
// woken for every later comment on a task it once touched.
func (c *cx) watch(userID, subjectType, subjectID string) error {
	if userID == "" {
		return nil
	}
	if agent, err := c.isAgent(userID); err != nil || agent {
		return err
	}
	return c.tx.Upsert(c.ctx, core.Watcher{WorkspaceID: c.ws, UserID: userID, SubjectType: subjectType, SubjectID: subjectID, CreatedAt: c.at},
		"workspace_id", "subject_type", "subject_id", "user_id")
}

var markup = strings.NewReplacer("**", "", "__", "", "`", "", "~~", "", "# ", "", "> ", "", "- [ ] ", "", "- [x] ", "")

// snippet is the start of some text on one line, at most n characters (not
// bytes: a line of Chinese is as long as one of English), with its
// Markdown marks taken out, for showing in an inbox row or a notification.
func snippet(s string, n int) string {
	s = strings.Join(strings.Fields(markup.Replace(s)), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

var (
	mentionRE = regexp.MustCompile(`(^|[^A-Za-z0-9_@/])@([a-z0-9][a-z0-9_-]{1,31})`)
	keyRE     = regexp.MustCompile(`\b([A-Z][A-Z0-9]{1,9}-\d+)\b`)
	docRefRE  = regexp.MustCompile(`(?:doc:|/docs?/)([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`)
	// A decision is named by its id ("decision:<id>", or a link to it) or by
	// its task and number ("SVA-7#2").
	decisionRefRE = regexp.MustCompile(`(?:decision:|/decisions?/|#decision-)([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`)
	decisionNthRE = regexp.MustCompile(`\b([A-Z][A-Z0-9]{1,9}-\d+)#(\d+)\b`)
	// A page is also named by its title in double brackets: [[Art guide]].
	wikiRefRE = regexp.MustCompile(`\[\[([^\[\]\n]{1,200})\]\]`)
)

// link records what a piece of text mentions (members by @handle, tasks by
// key, docs by link), replacing what the same text mentioned before. It
// returns the members mentioned now that were not mentioned before, who are
// the ones to notify.
func (c *cx) link(fromType, fromID, scopeType, scopeID, text string) ([]core.Member, error) {
	var old []core.Ref
	if err := c.tx.List(c.ctx, &old, store.Where(store.Eq("from_id", fromID))); err != nil {
		return nil, err
	}
	l := &linker{c: c, from: core.Ref{WorkspaceID: c.ws, FromType: fromType, FromID: fromID, FromScopeType: scopeType, FromScopeID: scopeID},
		had: map[string]bool{}, want: map[string]core.Ref{}}
	for _, r := range old {
		l.had[r.ToID] = true
	}
	for _, step := range []func(string) error{l.members, l.tasks, l.docs, l.decisions, l.numberedDecisions, l.wikiLinks} {
		if err := step(text); err != nil {
			return nil, err
		}
	}
	if err := l.save(old); err != nil {
		return nil, err
	}
	return l.fresh, nil
}

// linker is one run of link: what a text mentions, found kind by kind.
type linker struct {
	c     *cx
	from  core.Ref            // the mentioning side, the same for every ref
	had   map[string]bool     // ids the text mentioned before
	want  map[string]core.Ref // what it mentions now, by id
	fresh []core.Member       // members mentioned now and not before
}

// add records a mention of toID, unless it is the text's own subject.
func (l *linker) add(toType, toID string) {
	if toID != l.from.FromID && toID != l.from.FromScopeID {
		r := l.from
		r.ToType, r.ToID = toType, toID
		l.want[toID] = r
	}
}

// members finds @handles of current members.
func (l *linker) members(text string) error {
	for _, m := range mentionRE.FindAllStringSubmatch(text, -1) {
		var mem core.Member
		ok, err := store.Find(l.c.ctx, l.c.tx, &mem, store.Eq("handle", m[2]), store.Null("removed_at"))
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if _, dup := l.want[mem.UserID]; !dup && !l.had[mem.UserID] {
			l.fresh = append(l.fresh, mem)
		}
		l.add("member", mem.UserID)
	}
	return nil
}

// tasks links the tasks named by key (SVA-12) that exist; a key followed
// by #N names a decision, and is left to numberedDecisions.
func (l *linker) tasks(text string) error {
	for _, loc := range keyRE.FindAllStringSubmatchIndex(text, -1) {
		if rest := text[loc[1]:]; len(rest) > 1 && rest[0] == '#' && rest[1] >= '0' && rest[1] <= '9' {
			continue // "SVA-7#2" names a decision, taken in numberedDecisions
		}
		var t core.Task
		ok, err := store.Find(l.c.ctx, l.c.tx, &t, store.Eq("key", text[loc[2]:loc[3]]))
		if err != nil {
			return err
		}
		if ok {
			l.add("task", t.ID)
		}
	}
	return nil
}

// docs finds links to pages by id.
func (l *linker) docs(text string) error {
	for _, m := range docRefRE.FindAllStringSubmatch(text, -1) {
		var doc core.Doc
		ok, err := store.Find(l.c.ctx, l.c.tx, &doc, store.Eq("id", m[1]))
		if err != nil {
			return err
		}
		if ok {
			l.add("doc", doc.ID)
		}
	}
	return nil
}

// decisions finds links to decisions by id.
func (l *linker) decisions(text string) error {
	for _, m := range decisionRefRE.FindAllStringSubmatch(text, -1) {
		var decision core.Decision
		ok, err := store.Find(l.c.ctx, l.c.tx, &decision, store.Eq("id", m[1]), store.Live)
		if err != nil {
			return err
		}
		if ok {
			l.add("decision", decision.ID)
		}
	}
	return nil
}

// numberedDecisions finds decisions named by their task and number (SVA-7#2).
func (l *linker) numberedDecisions(text string) error {
	for _, m := range decisionNthRE.FindAllStringSubmatch(text, -1) {
		decisionID, err := l.c.decisionOnTask(m[1] + "#" + m[2])
		if isRefusal(err) {
			continue // names no decision
		}
		if err != nil {
			return err
		}
		l.add("decision", decisionID)
	}
	return nil
}

// wikiLinks finds pages named by their title in double brackets, when the
// title names exactly one page: the one of that title as written, or else
// the one of that title in another case (not a database's row). The pages
// of every title are read at once, by the index on lower(title).
func (l *linker) wikiLinks(text string) error {
	var titles []string
	for _, m := range wikiRefRE.FindAllStringSubmatch(text, -1) {
		if title := strings.TrimSpace(m[1]); !slices.Contains(titles, title) {
			titles = append(titles, title)
		}
	}
	if len(titles) == 0 {
		return nil
	}
	var named []core.Doc
	if err := l.c.tx.List(l.c.ctx, &named, store.Where(store.InAnyCase("title", titles), store.Live)); err != nil {
		return err
	}
	var every []core.Doc // read only when needed, below
	for _, title := range titles {
		ds := titled(named, title)
		if !isASCII(title) && (len(ds) == 0 || ds[0].Title != title) {
			// SQLite's LOWER knows the case of ASCII only: a title beyond it
			// that no page has as written is compared with every page, as
			// the read found only those whose case differs in ASCII.
			if every == nil {
				if err := l.c.tx.List(l.c.ctx, &every, store.Where(store.Live, store.Ne("kind", core.DocRow))); err != nil {
					return err
				}
			}
			ds = titled(every, title)
		}
		if len(ds) == 1 {
			l.add("doc", ds[0].ID)
		}
	}
	return nil
}

// titled is the pages of ds with title as written, or, when none has it,
// those with it in another case that are not a database's rows.
func titled(ds []core.Doc, title string) []core.Doc {
	var same, folded []core.Doc
	for _, d := range ds {
		switch {
		case d.Title == title:
			same = append(same, d)
		case d.Kind != core.DocRow && strings.EqualFold(d.Title, title):
			folded = append(folded, d)
		}
	}
	if len(same) > 0 {
		return same
	}
	return folded
}

// isASCII reports whether s is ASCII only.
func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// save deletes the refs the text no longer makes and inserts the new ones.
func (l *linker) save(old []core.Ref) error {
	for _, r := range old {
		if _, keep := l.want[r.ToID]; !keep {
			if _, err := l.c.tx.Delete(l.c.ctx, "refs", store.Eq("from_id", l.from.FromID), store.Eq("to_id", r.ToID)); err != nil {
				return err
			}
		}
	}
	for toID, r := range l.want {
		if !l.had[toID] {
			if err := l.c.tx.Insert(l.c.ctx, r); err != nil {
				return err
			}
		}
	}
	return nil
}

// index puts text in the full-text index.
func (c *cx) index(entry store.SearchDoc) error {
	// A chat is not searched for, nor what is said in it.
	if entry.ScopeType == core.ThreadChat {
		return nil
	}
	return c.tx.Index(c.ctx, entry)
}
