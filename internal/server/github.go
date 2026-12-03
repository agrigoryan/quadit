package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/github"
	"github.com/agrigoryan/quadit/internal/plainjson"
	"github.com/agrigoryan/quadit/internal/store"
)

// The GitHub integration links pull requests and their checks to tasks. A
// pull request belongs to a task when the task's key (SVA-12) is in its
// title, its description or its branch name. The server asks GitHub for
// news once a minute, so it works on a machine GitHub cannot reach; where
// GitHub can reach it, a webhook makes the same thing immediate.
//
// This file is when an integration syncs (the timer, the button, the
// webhook), one integration at a time, and what each sync is remembered
// as. One pass over the repository is package github.

// githubRoutes are the routes of GitHub integrations: GitHub's calls in, and syncing by hand.
func (s *Server) githubRoutes() []route {
	return []route{
		{"POST /hooks/github/{id}", s.publicHTTP(s.handleReceiveGitHubEvent), "Where GitHub sends events for an integration, signed with its secret.", "", "integrations"},
		{"POST /api/v1/w/{ws}/integrations/{id}/sync", s.workspaceMember(s.handleSyncIntegration), "Sync one integration now. Admins.", "", "admin"},
		{"GET /api/v1/w/{ws}/integrations/{id}/webhook", s.workspaceMember(s.handleShowIntegrationWebhook), "The address and secret to give the outside service so it can call in. Admins.", "", "admin"},
	}
}

// ghLocks holds a mutex for each integration, so one integration is
// synced by one pass at a time.
var ghLocks sync.Map

// How often integrations are looked at, and how often each one syncs.
const (
	githubTick  = 20 * time.Second
	githubEvery = time.Minute
	// githubPassLimit is how long one pass may run.
	githubPassLimit = 10 * time.Minute
	// githubHookBodyLimit is the largest webhook call from GitHub read.
	githubHookBodyLimit = 5 << 20
)

// errGitHubHeldElsewhere is a sync asked for while one runs, on this server
// or another.
var errGitHubHeldElsewhere = errors.New("a sync of this integration is under way; try again in a few minutes")

// runGitHub syncs each active GitHub integration once a minute until ctx ends.
func (s *Server) runGitHub(ctx context.Context) {
	tick := time.NewTicker(githubTick)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		var list []core.Integration
		if err := s.st.List(ctx, &list, store.Where(store.Eq("kind", "github"), store.Eq("active", true), store.Live)); err != nil {
			continue
		}
		for _, in := range list {
			if time.Now().UnixMilli()-in.LastSyncAt < githubEvery.Milliseconds() {
				continue
			}
			// Of the servers sharing the database, which each find the
			// integration due, the one that moves its last sync runs the
			// pass: two would comment twice on a pull request.
			claimed, err := store.Claim(ctx, s.st.In(in.WorkspaceID), "integrations", in.ID, "last_sync_at", in.LastSyncAt, time.Now().UnixMilli())
			if err != nil && ctx.Err() == nil {
				s.log.Error("github sync: the pass could not be claimed; tried again on the next round", "integration", in.ID, "err", err)
			}
			if !claimed {
				continue
			}
			err = recovered(func() error { _, err := s.syncGitHub(ctx, in); return err })
			if err != nil && !errors.Is(err, errGitHubHeldElsewhere) {
				s.log.Warn("github sync", "integration", in.ID, "err", err)
			}
		}
	}
}

// githubStateOf reads what an integration remembers. State that does not
// read is taken as nothing remembered: the next pass starts afresh.
func githubStateOf(raw json.RawMessage) github.State {
	var state github.State
	if len(raw) > 0 && json.Unmarshal(raw, &state) != nil {
		return github.State{}
	}
	return state
}

// integrationOf reads the integration a request names.
func integrationOf(x *c) (core.Integration, error) {
	var in core.Integration
	err := x.db.Get(x.ctx(), &in, store.Eq("id", x.r.PathValue("id")), store.Live)
	return in, err
}

// handleSyncIntegration syncs an integration now and says how many pull
// requests and issues it handled.
func (s *Server) handleSyncIntegration(x *c) error {
	if err := x.mayAdminister(); err != nil {
		return err
	}
	in, err := integrationOf(x)
	if err != nil {
		return err
	}
	n, err := s.syncGitHub(x.ctx(), in)
	if err != nil {
		return &engine.Error{Code: engine.CodeConflict, Message: err.Error()}
	}
	return x.ok(map[string]any{"pull_requests": n})
}

// handleShowIntegrationWebhook returns the address and secret to enter in the
// repository's webhook settings on GitHub.
func (s *Server) handleShowIntegrationWebhook(x *c) error {
	if err := x.admin(); err != nil {
		return err
	}
	in, err := integrationOf(x)
	if err != nil {
		return err
	}
	secret, err := s.openHookSecret(in.HookSecret)
	if err != nil {
		s.log.Warn("github: the hook secret cannot be opened with this install's secret; a new one is made", "integration", in.ID, "err", err)
	}
	if secret == "" {
		secret = auth.Random(24)
		sealed, err := s.sealer.Seal(secret)
		if err != nil {
			return err
		}
		// Only over the secret read: of two admins opening this at once,
		// one makes it, and the other is asked to look again.
		n, err := x.db.Update(x.ctx(), "integrations", map[string]any{"hook_secret": sealed}, store.Eq("id", in.ID), store.Eq("hook_secret", in.HookSecret))
		if err != nil {
			return err
		}
		if n == 0 {
			return &engine.Error{Code: engine.CodeConflict, Message: "the hook secret was just made elsewhere; open this again"}
		}
	}
	// The admin pastes it into GitHub, so it is shown to them: kept sealed,
	// it is opened only here and to check what GitHub sends.
	return x.ok(map[string]any{"url": s.cfg.BaseURL + "/hooks/github/" + in.ID, "secret": secret, "content_type": "application/json",
		"events": []string{"pull_request", "check_suite", "check_run", "status"}})
}

// handleReceiveGitHubEvent takes a signed call from GitHub and syncs at once.
func (s *Server) handleReceiveGitHubEvent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in core.Integration
	there, err := store.Find(ctx, s.st, &in, store.Eq("id", r.PathValue("id")), store.Eq("kind", "github"), store.Live)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !there {
		http.Error(w, "unknown integration", http.StatusNotFound)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, githubHookBodyLimit))
	if err != nil {
		http.Error(w, "the body could not be read: "+err.Error(), http.StatusBadRequest)
		return
	}
	secret, err := s.openHookSecret(in.HookSecret)
	if err != nil {
		s.log.Warn("github: the hook secret cannot be opened with this install's secret, so no call is taken until it is shown again", "integration", in.ID, "err", err)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	if secret == "" || !hmac.Equal([]byte(r.Header.Get("X-Hub-Signature-256")), []byte("sha256="+hex.EncodeToString(mac.Sum(nil)))) {
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return
	}
	if !in.Active {
		w.WriteHeader(http.StatusAccepted) // paused: taken, not acted on
		return
	}
	s.detach(ctx, func(ctx context.Context) {
		if _, err := s.syncGitHub(ctx, in); err != nil && !errors.Is(err, errGitHubHeldElsewhere) {
			s.log.Warn("github sync", "integration", in.ID, "err", err)
		}
	})
	w.WriteHeader(http.StatusAccepted)
}

// syncGitHub reads what changed on GitHub and updates the tasks' links.
func (s *Server) syncGitHub(ctx context.Context, in core.Integration) (int, error) {
	// A pass under way on this server answers as one on another does.
	mu, _ := ghLocks.LoadOrStore(in.ID, &sync.Mutex{})
	if !mu.(*sync.Mutex).TryLock() {
		return 0, errGitHubHeldElsewhere
	}
	defer mu.(*sync.Mutex).Unlock()
	db := s.st.In(in.WorkspaceID)
	// One pass at a time of the servers sharing the database, whoever asks
	// for it: two would comment twice on a pull request. It stops by the
	// end of its hold, so one that ran long is not taken for stopped.
	until := time.Now().Add(githubPassLimit).UnixMilli()
	held, err := store.Hold(ctx, db, "integrations", in.ID, "sync_until", until)
	if err != nil {
		return 0, err
	}
	if !held {
		return 0, errGitHubHeldElsewhere
	}
	defer func() {
		if err := store.Release(context.WithoutCancel(ctx), db, "integrations", in.ID, "sync_until", until); err != nil {
			s.log.Error("github sync: the pass's hold is left to run out", "integration", in.ID, "err", err)
		}
	}()
	ctx, cancel := context.WithDeadline(ctx, time.UnixMilli(until))
	defer cancel()
	if err := db.Get(ctx, &in, store.Eq("id", in.ID)); err != nil { // the freshest state
		return 0, err
	}
	state := githubStateOf(in.State)
	if state.Heads == nil {
		state.Heads, state.Commented, state.PendingChecks = map[string]string{}, map[string]bool{}, map[string]bool{}
	}
	if state.PendingChecks == nil {
		state.PendingChecks = map[string]bool{}
	}
	n := 0
	var cfg github.Config
	if len(in.Config) > 0 {
		err = json.Unmarshal(in.Config, &cfg)
	}
	if err != nil {
		err = fmt.Errorf("the integration's settings do not read: %w", err)
	} else {
		n, err = s.github.Pass(ctx, db, in, cfg, &state)
	}
	// The outcome is written, and the hold let go, only while the hold is
	// this pass's: one that ran past it, and whose integration another
	// pass has taken since, leaves that pass's outcome as it is.
	set := map[string]any{"last_sync_at": time.Now().UnixMilli(), "last_error": "", "sync_until": 0}
	if err != nil {
		set["last_error"] = oneLine(err.Error(), lastErrorSize)
	}
	raw := plainjson.Marshal(state)
	set["state"] = json.RawMessage(raw)
	// Not remembered, what was done is done again on the next pass (a
	// second comment on a pull request), so the write is retried, and a
	// failure is told.
	overtaken := false
	recorded := s.recordOutcome(context.WithoutCancel(ctx), "github sync", func(ctx context.Context) error {
		n, err := db.Update(ctx, "integrations", set, store.Eq("id", in.ID), store.Eq("sync_until", until))
		overtaken = err == nil && n == 0
		return err
	}, "integration", in.ID)
	switch {
	case overtaken:
		err = errors.New("the pass ran past its time and another took the integration over; what it did is not remembered, and is done again")
	case !recorded && err == nil:
		err = errors.New("what was synced could not be remembered; it is done again on the next pass")
	}
	return n, err
}
