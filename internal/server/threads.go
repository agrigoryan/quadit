package server

import (
	"context"
	"errors"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// threadOwner is what GET /threads/{id} answers: the thread's kind and its
// owner's row, under the key of that kind.
type threadOwner struct {
	Kind string     `json:"kind"`
	Task *core.Task `json:"task,omitempty"`
	Chat *core.Chat `json:"chat,omitempty"`
	Doc  *core.Doc  `json:"doc,omitempty"`
	Epic *core.Epic `json:"epic,omitempty"`
}

// handleShowThread answers whose a thread is: a page that holds a row's
// thread_id and not its owner reads it here. The owner's own read decides:
// where it would be 404, so is this.
func (s *Server) handleShowThread(x *c) error {
	ctx := x.ctx()
	ref := x.r.PathValue("id")
	var th core.Thread
	if !id.Valid(ref) {
		return errNotFound("thread " + ref)
	}
	there, err := store.Find(ctx, x.db, &th, store.Eq("id", ref))
	if err != nil {
		return err
	}
	if !there {
		return errNotFound("thread " + ref)
	}
	out, err := x.ownerOf(ctx, th)
	var refused *engine.Error
	if errors.As(err, &refused) && refused.Code == engine.CodeNotFound {
		// The owner's own refusal would name it: this one names the thread.
		return errNotFound("thread " + ref)
	}
	if err != nil {
		return err
	}
	return x.ok(out)
}

// ownerOf is a thread's owner as the caller's read of it gives it.
func (x *c) ownerOf(ctx context.Context, th core.Thread) (threadOwner, error) {
	out := threadOwner{Kind: th.Kind}
	var err error
	switch th.Kind {
	case core.ThreadTask:
		var t core.Task
		if err := x.db.Get(ctx, &t, store.Eq("thread_id", th.ID)); err != nil {
			return out, err
		}
		if t, err = x.taskByRef(ctx, t.ID); err != nil {
			return out, err
		}
		out.Task = &t
	case core.ThreadChat:
		var ch core.Chat
		if err := x.db.Get(ctx, &ch, store.Eq("thread_id", th.ID)); err != nil {
			return out, err
		}
		if ch, err = x.chatByRef(ctx, x.actor.Run, string(ch.ID)); err != nil {
			return out, err
		}
		out.Chat = &ch
	case core.ThreadDoc:
		var d core.Doc
		if err := x.db.Get(ctx, &d, store.Eq("thread_id", th.ID)); err != nil {
			return out, err
		}
		if d, err = x.docByID(ctx, d.ID); err != nil {
			return out, err
		}
		out.Doc = &d
	case core.ThreadEpic:
		var e core.Epic
		if err := x.db.Get(ctx, &e, store.Eq("thread_id", th.ID)); err != nil {
			return out, err
		}
		if e, err = x.epicByRef(ctx, e.ID, ""); err != nil {
			return out, err
		}
		out.Epic = &e
	default:
		return out, errNotFound("thread")
	}
	return out, nil
}
