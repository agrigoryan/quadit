package runner

import (
	"cmp"
	"fmt"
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
	Goals   bool   // larger work there starts with a goal
}

// prompt is the attempt's prompt: the grant's facts, and of a chat what was
// said, all of it on a fresh session and what is new on one resumed; masked whole, as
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
		ItemsLeft: g.ItemsLeft, Continues: g.ContinuesRun != "", Lost: resume == "" && (lostHere || g.Session.Lost), Interrupted: g.Interrupted, Turned: g.Session.Turned,
		Again: g.Attempt > 1}
	if t := c.place.tree; t != nil {
		f.Worktree = &promptWorktree{Branch: t.branch, Base: t.base, Siblings: g.Siblings}
	}
	if g.Chat.Key != "" {
		pc := &promptChat{Project: g.Chat.ProjectKey, Anywhere: c.place.chat, Main: c.place.inMain, Work: g.Work, WorkMore: g.WorkMore}
		if c.place.main != nil {
			pc.Base, pc.Merge, pc.Goals = c.place.main.Base, c.place.main.Merge, c.place.main.Goals
		}
		if pc.Anywhere {
			pc.Folders = attachedFolders(c.place.attached, c.home)
		}
		told := g.History
		if resume != "" {
			told = g.Since
		}
		var err error
		if pc.History, err = c.history(told); err != nil {
			return "", fmt.Errorf("reading what was said in the chat: %w", err)
		}
		pc.HistoryMore = told.Older
		f.Chat = pc
		return buildChatPrompt(f, nonce())
	}
	if g.Review != nil {
		return buildReviewPrompt(f, *g.Review, g.Improve)
	}
	if g.Improve != nil {
		return buildImprovePrompt(f, *g.Improve, nonce())
	}
	return buildPrompt(f, nonce())
}

// history reads a part of the chat's messages to its end, page by page:
// the grant bounds how many, and the prompt, which has the least room,
// leaves out the oldest of them (historyText). A page that cannot be read
// fails the run: once the program takes the prompt, its session counts as
// told all of it.
func (c *claim) history(of seam.GrantHistory) ([]wire.Item, error) {
	var items []wire.Item
	for cursor := of.Cursor; cursor != ""; {
		page, err := c.r.eng.History(c.ref, cursor, seam.MaxHistoryPage)
		if c.r.fenced(err) || err != nil {
			return nil, err
		}
		items = append(items, page.Items...)
		cursor = page.Next
	}
	return items, nil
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
			Merge: s.Merge, Goals: s.Goals})
	}
	slices.SortFunc(out, func(a, b attachedFolder) int { return cmp.Compare(a.Project, b.Project) })
	return out
}
