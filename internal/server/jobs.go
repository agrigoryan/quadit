package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/plainjson"
	"github.com/agrigoryan/quadit/internal/store"
)

// Background jobs wait in the database until their time. Any server may
// claim one; a job that fails is tried again, five times at most.

// Timing of jobs.
const (
	jobTick      = 2 * time.Second
	jobClaim     = 5 * time.Minute    // how long a claimed job is held; if its server dies, another takes over
	jobKeep      = 7 * 24 * time.Hour // finished jobs are kept this long for the health panel
	jobBatch     = 20                 // how many due jobs are read at a time
	jobMaxTries  = 5
	jobErrorSize = 500 // how much of a job's error is kept
)

// lastErrorSize is how much of the error a backup, a sync or an
// integration's pass ended in is kept on its record.
const lastErrorSize = 400

// Recording what became of background work.
const (
	outcomeTries = 3                      // how many times the write is tried
	outcomePause = 200 * time.Millisecond // the wait before the second try; it doubles after
)

// enqueue adds a job, due at j.RunAt; the id and the time it was made are
// filled in when j has none. A job whose id the queue has already, or
// whose dedupe name a job still waiting has, is not added again, and that
// is not an error.
func (s *Server) enqueue(ctx context.Context, j core.Job) error {
	if j.ID == "" {
		j.ID = id.New()
	}
	j.CreatedAt = time.Now().UnixMilli()
	if err := s.st.Insert(ctx, j); err != nil && !errors.Is(err, store.ErrConflict) {
		return fmt.Errorf("queueing a %s job: %w", j.Kind, err)
	}
	return nil
}

// The jobs each loop of runJobs runs: telling people of their inbox items
// has a loop of its own, so a long job (a backup, files moved to the
// cloud) never holds a push or a mail behind it.
var (
	notifyJobs = store.Eq("kind", "notify")
	otherJobs  = store.Ne("kind", "notify")
)

// runJobs runs the due jobs of one kind (lane) until ctx ends, one at a
// time, the oldest first.
func (s *Server) runJobs(ctx context.Context, lane store.Cond) {
	worker := id.New()
	tick := time.NewTicker(jobTick)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		// A job another worker holds is left out here, not after the read:
		// a batch of held jobs would otherwise hide the rest of the queue.
		now := time.Now().UnixMilli()
		var due []core.Job
		if err := s.st.List(ctx, &due, store.Q{Where: []store.Cond{lane, store.Null("done_at"), store.Lte("run_at", now),
			store.Either(store.Null("claimed_until"), store.Lte("claimed_until", now))}, Order: "run_at", Limit: jobBatch}); err != nil {
			if ctx.Err() == nil {
				s.log.Error("jobs: the due jobs could not be read; this round is skipped", "err", err)
			}
			continue
		}
		for _, j := range due {
			s.runJob(ctx, worker, j)
		}
	}
}

// runJob claims one due job, runs it while it keeps the claim, and records
// how it went: done, given up, or to be tried again later. Only the worker
// that holds the claim at the end records it: one whose claim was taken
// over leaves the outcome to the worker that took it.
func (s *Server) runJob(ctx context.Context, worker string, j core.Job) {
	// Claimed only if it is due and no claim holds it now: since it was
	// read, its holder may have renewed a claim that had run out, or put
	// it off to be tried again later.
	now := time.Now()
	tries := j.Attempts + 1 // this one counted
	n, err := s.st.Update(ctx, "jobs", map[string]any{"claimed_by": worker, "claimed_until": now.Add(jobClaim).UnixMilli(), "attempts": tries},
		store.Eq("id", j.ID), store.Eq("attempts", j.Attempts), store.Null("done_at"), store.Lte("run_at", now.UnixMilli()),
		store.Either(store.Null("claimed_until"), store.Lte("claimed_until", now.UnixMilli())))
	if err != nil || n != 1 {
		return // another worker claimed it first, or the claim did not take: it is tried again
	}
	// Run as it is now, not as it was read: a try before may have changed
	// its payload (what a notify job has told already).
	if err := s.st.Get(ctx, &j, store.Eq("id", j.ID)); err != nil {
		s.log.Warn("job: claimed but could not be read again; tried again once its claim runs out", "kind", j.Kind, "job", j.ID, "err", err)
		return
	}
	run, ok := jobKinds[j.Kind]
	var runErr error
	if !ok {
		runErr = fmt.Errorf("unknown job kind %q", j.Kind)
	} else {
		runErr = s.whileClaimed(ctx, worker, j.ID, jobClaim, func(ctx context.Context) error {
			return recovered(func() error { return run(s, ctx, j) })
		})
	}
	set := map[string]any{"claimed_until": 0}
	switch {
	case runErr == nil:
		set["done_at"], set["error"] = time.Now().UnixMilli(), ""
	case tries >= jobMaxTries || !ok:
		set["done_at"], set["error"] = time.Now().UnixMilli(), oneLine(runErr.Error(), jobErrorSize)
		s.log.Error("job gave up", "kind", j.Kind, "err", runErr)
	default:
		set["run_at"], set["error"] = time.Now().Add(backoff(tries)).UnixMilli(), oneLine(runErr.Error(), jobErrorSize)
	}
	// A job that ran is recorded even when the server is stopping; one not
	// recorded runs again when its claim runs out.
	s.recordOutcome(context.WithoutCancel(ctx), "job", func(ctx context.Context) error {
		n, err := s.st.Update(ctx, "jobs", set, store.Eq("id", j.ID), store.Eq("claimed_by", worker))
		if err == nil && n == 0 {
			s.log.Warn("job: another worker took it over while it ran; its outcome is that worker's to record", "kind", j.Kind, "job", j.ID)
		}
		return err
	}, "kind", j.Kind, "job", j.ID)
}

// whileClaimed runs work while it renews worker's claim on the job, a
// third of the way into each claim, so a job that takes longer than a
// claim lasts is not taken over and run again by another worker. When the
// claim is lost all the same (renewals failed until it ran out, and
// another worker took the job), work's context is canceled.
func (s *Server) whileClaimed(ctx context.Context, worker, jobID string, claim time.Duration, work func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var renewing sync.WaitGroup
	renewing.Go(func() {
		tick := time.NewTicker(claim / 3)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			n, err := s.st.Update(ctx, "jobs", map[string]any{"claimed_until": time.Now().Add(claim).UnixMilli()},
				store.Eq("id", jobID), store.Eq("claimed_by", worker), store.Null("done_at"))
			switch {
			case err != nil && ctx.Err() == nil:
				s.log.Warn("job: its claim could not be renewed; tried again shortly", "job", jobID, "err", err)
			case err == nil && n == 0:
				s.log.Warn("job: another worker took it over; this run stops", "job", jobID)
				cancel()
				return
			}
		}
	})
	err := work(ctx)
	cancel()
	renewing.Wait()
	return err
}

// recordOutcome makes write, the store write that records what became of a
// job or a webhook delivery, trying again a few times when it fails. Work
// whose outcome is not recorded is done again later (a second mail, a
// second webhook call), so a write that still fails is logged as an error
// that says so. It reports whether the outcome was recorded.
func (s *Server) recordOutcome(ctx context.Context, what string, write func(context.Context) error, logArgs ...any) bool {
	pause := outcomePause
	var err error
	for try := range outcomeTries {
		if try > 0 {
			time.Sleep(pause)
			pause *= 2
		}
		if err = write(ctx); err == nil {
			return true
		}
	}
	s.log.Error(what+": what happened could not be recorded, so it may be done again", append(logArgs, "err", err)...)
	return false
}

// notifyPrefs are a person's choices about being told outside the app.
type notifyPrefs struct {
	Push  *bool  `json:"push"`  // default on, for browsers that subscribed
	Email string `json:"email"` // all, important (default), none
}

var importantNotes = map[string]bool{core.NoteAsked: true, core.NoteMentioned: true, core.NoteAssigned: true, core.NotePicked: true,
	core.NoteUnclear: true, core.NoteWaitingOn: true, core.NoteResult: true}

// notifyPayload is a notify job's payload: the inbox item, and the
// browsers (push subscription ids) a try before this one pushed it to.
type notifyPayload struct {
	ID       string   `json:"id"`
	PushedTo []string `json:"pushed_to,omitempty"`
}

// jobNotify tells a person about an inbox item by push and mail, unless
// they have already read it. An item or a person that is gone, a member
// removed or suspended, or one who may not see the item any more is nothing
// to tell; a read that fails is an error, and the job is tried again. The
// browsers a push reached are written down in the job, so a mail tried
// again pushes only to those it did not. A server stopped between sending
// and writing it down sends it again on the next try: each is sent at
// least once.
func (s *Server) jobNotify(ctx context.Context, j core.Job) error {
	var p notifyPayload
	if err := json.Unmarshal(j.Payload, &p); err != nil {
		return fmt.Errorf("the job's payload: %w", err)
	}
	db := s.st.In(j.WorkspaceID)
	var n core.Notification
	if there, err := store.Find(ctx, db, &n, store.Eq("id", p.ID)); err != nil || !there || n.ReadAt != 0 {
		return err
	}
	var u core.User
	if there, err := store.Find(ctx, s.st, &u, store.Eq("id", n.UserID), store.Live); err != nil || !there {
		return err
	}
	if u.Kind != core.KindPerson || u.DisabledAt != 0 {
		return nil // agents are woken through the feed and webhooks
	}
	var prefs notifyPrefs
	if len(u.Notify) > 0 {
		_ = json.Unmarshal(u.Notify, &prefs) // choices that do not read are the defaults
	}
	var ws core.Workspace
	var actor core.Member
	if err := s.st.Get(ctx, &ws, store.Eq("id", j.WorkspaceID)); err != nil {
		return err
	}
	if tell, err := s.stillToTell(ctx, ws, n); err != nil || !tell {
		return err
	}
	// An actor who is no longer a member is named by nobody.
	if _, err := store.Find(ctx, db, &actor, store.Eq("user_id", n.ActorID)); err != nil {
		return err
	}
	link := s.cfg.BaseURL + "/" + ws.Slug + "/inbox"
	var th core.Thread
	var page core.Doc
	if n.ThreadID != "" {
		if _, err := store.Find(ctx, db, &th, store.Eq("id", n.ThreadID)); err != nil {
			return err
		}
	}
	switch th.Kind {
	case core.ThreadTask:
		link = s.cfg.BaseURL + "/" + ws.Slug + "/task/" + strings.SplitN(n.Title, " ", 2)[0]
	case core.ThreadDoc:
		if _, err := store.Find(ctx, db, &page, store.Eq("thread_id", th.ID)); err != nil {
			return err
		}
		link = s.cfg.BaseURL + "/" + ws.Slug + "/docs/" + page.ID
	}
	title := core.NoteHeadline(n.Type, actor.Name, n.Title)

	// Tell by push and by mail, as the person chose.
	if prefs.Push == nil || *prefs.Push {
		sent, err := s.pushTo(ctx, u.ID, pushMessage{Title: title, Body: n.Snippet, URL: strings.TrimPrefix(link, s.cfg.BaseURL), Tag: string(n.ThreadID)}, p.PushedTo)
		if err != nil {
			s.log.Warn("push", "err", err)
		}
		if len(sent) > 0 {
			p.PushedTo = append(p.PushedTo, sent...)
			if _, err := s.st.Update(ctx, "jobs", map[string]any{"payload": plainjson.Marshal(p)}, store.Eq("id", j.ID)); err != nil {
				s.log.Warn("push: that it went could not be written down; a mail tried again pushes it again", "err", err)
			}
		}
	}
	wantMail := prefs.Email == "all" || ((prefs.Email == "" || prefs.Email == "important") && importantNotes[n.Type])
	if wantMail && u.Email != "" && s.mailReady(ctx) {
		body := title
		if n.Snippet != "" {
			body += "\n\n" + n.Snippet
		}
		body += "\n\n" + link
		return s.sendMail(ctx, u.Email, title, body)
	}
	return nil
}

// stillToTell reports whether an inbox item is still its person's to be
// told of outside the app: since it was made, they may have been removed
// from the workspace or suspended, or kept from the project it is of.
func (s *Server) stillToTell(ctx context.Context, ws core.Workspace, n core.Notification) (bool, error) {
	var member core.Member
	there, err := store.Find(ctx, s.st.In(ws.ID), &member, store.Eq("user_id", n.UserID), store.Null("removed_at"), store.Null("suspended_at"))
	if err != nil || !there {
		return false, err
	}
	return len(visibleNotifications(ctx, s.viewerFor(ws, member), []core.Notification{n})) == 1, nil
}
