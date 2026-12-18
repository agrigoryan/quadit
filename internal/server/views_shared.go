// Helpers the reads share: request flags, list filters, files with their
// addresses and decisions in their named form.

package server

import (
	"cmp"
	"context"
	"net/url"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
)

// truthyParam reports whether a flag parameter is given and on (see truthy).
func truthyParam(v url.Values, name string) bool {
	return v.Has(name) && truthy(v.Get(name))
}

// keep returns, in a new list, the items ok says yes to.
func keep[T any](list []T, ok func(T) bool) []T {
	out := make([]T, 0, len(list))
	for _, v := range list {
		if ok(v) {
			out = append(out, v)
		}
	}
	return out
}

// lines is items as text, one line each, or the line empty when there are none.
func lines[T any](items []T, line func(T) string, empty string) string {
	if len(items) == 0 {
		return empty + "\n"
	}
	var b strings.Builder
	for _, it := range items {
		b.WriteString(line(it) + "\n")
	}
	return b.String()
}

// fileURL is where a file is served, and its reduced copy when it has one.
func (who *viewer) fileURL(f core.File) (fileAddress, preview string) {
	fileAddress = who.baseURL + "/f/" + f.ID + "/" + url.PathEscape(f.Name)
	if f.PreviewKey != "" {
		preview = who.baseURL + "/f/" + f.ID + "/preview"
	}
	return fileAddress, preview
}

// attachments loads the attachments the conditions select (those of a task,
// of a page) with their files: as views by what each is attached to, and as
// rows, each with its file.
func (who *viewer) attachments(ctx context.Context, conds ...store.Cond) (map[string][]attachmentView, []core.Attachment, error) {
	var atts []core.Attachment
	if err := who.db.List(ctx, &atts, store.Q{Where: append(conds, store.Live), Order: "rank"}); err != nil {
		return nil, nil, err
	}
	ids := make([]string, len(atts))
	for i, a := range atts {
		ids[i] = a.FileID
	}
	var files []core.File
	if len(ids) > 0 {
		if err := who.db.List(ctx, &files, store.Where(store.In("id", ids))); err != nil {
			return nil, nil, err
		}
	}
	byID := map[string]core.File{}
	for _, f := range files {
		f.URL, f.PreviewURL = who.fileURL(f)
		byID[f.ID] = f
	}
	out := map[string][]attachmentView{}
	for i, a := range atts {
		f := byID[a.FileID]
		atts[i].File = &f
		on := cmp.Or(a.OptionID, a.DecisionID, a.MessageID, string(a.ThreadID))
		out[on] = append(out[on], attachmentView{ID: a.ID, Name: f.Name, Type: f.ContentType, Size: f.Size, URL: f.URL,
			Preview: f.PreviewURL, Role: a.Role, Caption: a.Caption})
	}
	return out, atts, nil
}

// decisionViews names decisions, numbering them within their task.
func (who *viewer) decisionViews(ctx context.Context, decisions []core.Decision) ([]decisionView, error) {
	return who.decisionViewsOf(ctx, decisions, false)
}

// decisionViewsWithFiles is decisionViews with the files on each question
// and on each option, and with how many comments each option has.
func (who *viewer) decisionViewsWithFiles(ctx context.Context, decisions []core.Decision) ([]decisionView, error) {
	return who.decisionViewsOf(ctx, decisions, true)
}

// decisionViewsOf names decisions, numbering each within its task and each
// option within its decision; withFiles adds the files and comment counts.
func (who *viewer) decisionViewsOf(ctx context.Context, decisions []core.Decision, withFiles bool) ([]decisionView, error) {
	if len(decisions) == 0 {
		return nil, nil
	}
	names, err := who.names(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(decisions))
	var threads []core.ThreadID
	for i, decision := range decisions {
		ids[i] = decision.ID
		threads = append(threads, decision.ThreadID)
	}
	var options []core.Option
	if err := who.db.List(ctx, &options, store.Q{Where: []store.Cond{store.In("decision_id", ids), store.Live}, Order: "rank"}); err != nil {
		return nil, err
	}

	// The files on the questions and the options (by decision or option id),
	// and the comments on each option.
	files := map[string][]attachmentView{}
	comments := map[string]int{}
	if withFiles {
		if files, _, err = who.attachments(ctx, store.In("decision_id", ids)); err != nil {
			return nil, err
		}
		counts, err := who.db.Tally(ctx, "messages", []string{"option_id"}, store.In("decision_id", ids), store.NotNull("option_id"), store.Live)
		if err != nil {
			return nil, err
		}
		for _, count := range counts {
			comments[count.Keys[0]] = count.Count
		}
	}

	if err := engine.FillMerges(ctx, who.db, decisions); err != nil {
		return nil, err
	}
	// The task or chat of each, by its thread: named even in the trash.
	works, err := engine.WorksOf(ctx, who.db, threads)
	if err != nil {
		return nil, err
	}

	ordinal := map[core.ThreadID]int{}
	out := make([]decisionView, len(decisions))
	for i, d := range decisions {
		ordinal[d.ThreadID]++
		w := works[d.ThreadID]
		v := decisionView{N: ordinal[d.ThreadID], ID: d.ID, ThreadID: d.ThreadID, DeletedAt: d.DeletedAt, Kind: d.Kind, Question: d.Question, Details: d.Details, Action: d.Action,
			State: d.State, By: names.handle(d.CreatedBy), Asked: names.handle(d.AskedID), Recommendation: d.Recommendation, Outcome: d.Outcome,
			Merge: d.Merge, Note: d.OutcomeNote, DecidedBy: names.handle(d.DecidedBy), DecidedAt: formatTime(d.DecidedAt), UnclearNote: d.UnclearNote, AskedAt: formatTime(d.CreatedAt),
			Attachments: files[d.ID]}
		if w.IsChat() {
			v.Chat = w.Key
		} else {
			v.Task, v.TaskID = w.Key, w.ID
		}
		n := 0
		for _, o := range options {
			if o.DecisionID != d.ID {
				continue
			}
			n++
			v.Options = append(v.Options, optionView{N: n, ID: o.ID, Label: o.Label, Description: o.Description, Attachments: files[o.ID], Comments: comments[o.ID]})
			if o.ID == d.RecommendedOptionID {
				v.Recommended = n
			}
			if o.ID == d.PickedOptionID {
				v.Picked, v.PickedLabel = n, o.Label
			}
		}
		out[i] = v
	}
	return out, nil
}

// onLive keeps of atts, the files of a thread, those on the owner itself
// and those on a message of comments, the thread's live ones.
func onLive(atts []core.Attachment, comments []core.Message) []core.Attachment {
	live := map[string]bool{}
	for _, cm := range comments {
		live[cm.ID] = true
	}
	out := []core.Attachment{}
	for _, a := range atts {
		if a.MessageID == "" || live[a.MessageID] {
			out = append(out, a)
		}
	}
	return out
}
