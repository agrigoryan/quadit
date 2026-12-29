package runner

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// attachedFolder is a source open to a chat of no project, as the prompt
// names it, by its project's key.
type attachedFolder struct {
	Project string
	Path    string
	Label   string
	Mode    string // ModeInPlace or ModeWorktree
	Merge   string // how a done task's work goes into it (C8b)
}

// historyBudget is the most of a chat's history a prompt asks for: the
// rest of the prompt's own bound is the items'.
const historyBudget = maxPrompt / 2

// prompt is the attempt's prompt: the grant's facts, and of a chat what was
// said, all of it on a fresh session and what is new on one resumed, read
// in pages within the budget (§3: the
// cursor goes on only once a page is in the prompt); masked whole, as
// anything the program is told of others' words (a secret pasted in an
// item, a value the masker knows).
func (c *claim) prompt(resume string, lostHere bool) (string, error) {
	p, err := c.unmaskedPrompt(resume, lostHere)
	return c.masked(p), err
}

func (c *claim) unmaskedPrompt(resume string, lostHere bool) (string, error) {
	g := c.g
	f := promptFacts{Agent: g.Agent.Handle, AskedBy: g.AskedBy, Key: c.key, Run: c.ref.Run, Machine: c.r.d.Machine,
		Folder: c.place.label, Program: c.prog.Title(), Items: g.Items, Instructions: g.Agent.Instructions, Resuming: resume != "",
		ItemsLeft: g.ItemsLeft, Continues: g.ContinuesRun != "", Lost: resume == "" && (lostHere || g.Session.Generation > 0), Interrupted: g.Interrupted,
		Again: g.Attempt > 1}
	if t := c.place.tree; t != nil {
		f.Worktree = &promptWorktree{Branch: t.branch, Base: t.base, Siblings: g.Siblings}
	}
	if g.Chat.Key != "" {
		pc := &promptChat{Project: g.Chat.ProjectKey, Anywhere: c.place.chat, Main: c.place.inMain, Work: g.Work, WorkMore: g.WorkMore}
		if c.place.main != nil {
			pc.Base, pc.Merge = c.place.main.Base, c.place.main.Merge
		}
		if pc.Anywhere {
			pc.Folders = attachedFolders(c.place.attached, c.home)
		}
		told := g.History
		if resume != "" {
			told = g.Since
		}
		pc.History, pc.HistoryMore = c.history(told)
		f.Chat = pc
		return buildChatPrompt(f, nonce())
	}
	return buildPrompt(f, nonce())
}

// history reads a part of the chat's messages, page by page, within
// historyBudget; more says some of it is left out.
func (c *claim) history(of seam.GrantHistory) (items []wire.Item, more bool) {
	left, cursor := historyBudget, of.Cursor
	for cursor != "" && left > 0 {
		page, err := c.r.eng.History(c.ref, cursor, min(left, seam.MaxHistoryPage))
		if c.r.fenced(err) || err != nil {
			return items, true
		}
		for _, it := range page.Items {
			left -= len(it.Text) + len(it.Author) + 64
		}
		items = append(items, page.Items...)
		cursor = page.Next
	}
	return items, of.Older || cursor != ""
}

// attachedFolders are the sources open to a chat of no project, by
// project key: one whose key is not of a project's form, or whose path
// the prompt cannot name on one line, is left out.
func attachedFolders(sources []seam.GrantSource, home string) []attachedFolder {
	var out []attachedFolder
	for _, s := range sources {
		dir := s.Path
		if s.Subfolder != "" {
			resolved, err := place.ResolveSubfolder(s.Path, s.Subfolder)
			if err != nil {
				continue
			}
			dir = resolved
		}
		if !wire.ProjectKeyForm.MatchString(s.Project) || strings.ContainsFunc(dir, unicode.IsControl) ||
			slices.ContainsFunc(out, func(a attachedFolder) bool { return a.Project == s.Project }) {
			continue
		}
		out = append(out, attachedFolder{Project: s.Project, Path: dir, Label: place.HomeLabel(home, dir), Mode: cmp.Or(s.Mode, wire.ModeInPlace),
			Merge: s.Merge})
	}
	slices.SortFunc(out, func(a, b attachedFolder) int { return cmp.Compare(a.Project, b.Project) })
	return out
}
