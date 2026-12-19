package server

// A run's own token: the agent's program works with it while its run is
// under way, on the routes an agent works on and no other, and every
// change it makes, and what it reads, is held to the person the run is
// for (engine.RunReach). Decided where every token is resolved: a route is
// closed to it unless its group is one of runTokenTags.

import (
	"context"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
)

// runTokenTags are the groups of routes a run's token opens: an agent's
// work (changes, reads, the feed, files, pages, secrets it sends) and the
// MCP route, whose every call is a route of these again. Signing in, the
// account, tokens, computers, administration and the install stay closed.
var runTokenTags = []string{"describe", "docs", "files", "find", "follow", "mcp", "orient", "oversight", "secrets", "sync", "write"}

// notARunsRoutes are the routes of those groups a run's token does not
// open: a picture (its renderer signs in with a credential of its own,
// which would outlive the run), the samples and a source's sync (an
// admin's), the secrets handed to a companion's token, and what a task
// not made yet would start on its person's computers (a person's), and
// the list of chats (a person's: an agent is in one chat at a time, and
// makes none), and the install's agents as a member reads them (a
// person's).
var notARunsRoutes = []string{
	"GET /api/v1/w/{ws}/render",
	"POST /api/v1/w/{ws}/samples",
	"DELETE /api/v1/w/{ws}/samples",
	"POST /api/v1/w/{ws}/sources/{id}/sync",
	"POST /api/v1/w/{ws}/secrets/env",
	"GET /api/v1/w/{ws}/projects/{key}/run-outlook",
	"GET /api/v1/w/{ws}/chats/run-outlook",
	"GET /api/v1/w/{ws}/chats",
	"GET /api/v1/w/{ws}/agents/host",
	"GET /api/v1/w/{ws}/agents/accounts",
}

// runTokenRoutes are the patterns of the routes a run's token opens.
func runTokenRoutes(routes []route) map[string]bool {
	open := map[string]bool{}
	for _, rt := range routes {
		if slices.Contains(runTokenTags, rt.tag) && !slices.Contains(notARunsRoutes, rt.pattern) {
			open[rt.pattern] = true
		}
	}
	return open
}

// holdToRun holds a request made with a run's token to its run: the run
// must be under way under the claim the token was made for, and the person
// it is for a current member (engine.RunReach). The request then reads and
// changes as engine.RunMember: never more than a member, within that
// person's reach.
func (x *c) holdToRun(ctx context.Context) error {
	if x.token == nil || x.token.Kind != core.TokenRun {
		return nil
	}
	// A run's calls are the holder's: its QUADIT_URL is the holder's own
	// (design note v3.2, 3.11). A server given no part in the agents (an
	// embedded one) leaves it to the fence (engine.RunReach).
	if x.s.cfg.Agents != nil && !x.s.cfg.Agents.Holding() {
		return &engine.Error{Code: engine.CodeAgentsElsewhere, Message: "this server does not run the agents: a run's calls go to the one that does"}
	}
	run, asker, err := engine.RunReach(ctx, x.db, x.token.RunID, x.user.ID, x.token.ID, x.s.now().UnixMilli())
	if err != nil {
		return err
	}
	x.actor.Run, x.actor.Token = x.token.RunID, x.token.ID
	as := engine.RunMember(x.member, asker)
	x.viewer = *x.s.viewerFor(x.ws, as)
	// Of chats, the run's own alone (engine.ChatReach).
	x.viewer.runThread = run.ThreadID
	var ch core.Chat
	if _, err := store.Find(ctx, x.db, &ch, store.Eq("thread_id", run.ThreadID)); err != nil {
		return err
	}
	x.viewer.runChat = string(ch.ID)
	x.limitTo(x.actor.Projects)
	x.actor.ReadOnly = x.actor.ReadOnly || as.Scope.ReadOnly
	x.readOnly = x.actor.ReadOnly
	return nil
}

// stillRun checks again, just before a request made with a run's token
// acts outside a write of the engine's (an upload kept, a request sent
// with a secret), that the token is still its run's (engine.RunReach): a
// request that stalled while its run ended or was claimed again does not
// act.
func (x *c) stillRun() error {
	if x.actor.Run == "" {
		return nil
	}
	_, _, err := engine.RunReach(x.ctx(), x.db, x.actor.Run, x.user.ID, x.actor.Token, x.s.now().UnixMilli())
	return err
}

// inRun makes a write the server makes outside the engine's (a cursor
// moved, an upload kept or made ready) with db: for a request made with a
// run's token, inside one write of the workspace that checks first that
// the token is still its run's (engine.RunReach), so that a request that
// stalled while its run ended or was claimed again writes nothing; for any
// other, with the request's own db. ctx is the write's: the request's, or
// one that outlives it.
func (x *c) inRun(ctx context.Context, write func(db store.DB) error) error {
	if x.actor.Run == "" {
		return write(x.db)
	}
	return x.s.st.Write(ctx, x.ws.ID, func(tx store.Tx) error {
		if _, _, err := engine.RunReach(ctx, tx, x.actor.Run, x.user.ID, x.actor.Token, x.s.now().UnixMilli()); err != nil {
			return err
		}
		return write(tx)
	})
}
