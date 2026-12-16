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
)

// runTokenTags are the groups of routes a run's token opens: an agent's
// work (changes, reads, the feed, files, pages, secrets it sends) and the
// MCP route, whose every call is a route of these again. Signing in, the
// account, tokens, computers, administration and the install stay closed.
var runTokenTags = []string{"describe", "docs", "files", "find", "follow", "mcp", "orient", "oversight", "secrets", "sync", "write"}

// runTokenRoutes are the patterns of the routes a run's token opens.
func runTokenRoutes(routes []route) map[string]bool {
	open := map[string]bool{}
	for _, rt := range routes {
		if slices.Contains(runTokenTags, rt.tag) {
			open[rt.pattern] = true
		}
	}
	return open
}

// holdToRun holds a request made with a run's token to its run: the run
// must be under way and the person it is for a current member; changes
// are held to that person (x.actor.Run) and so are reads (their projects
// bound the agent's).
func (x *c) holdToRun(ctx context.Context) error {
	if x.token == nil || x.token.Kind != core.TokenRun {
		return nil
	}
	_, asker, err := engine.RunReach(ctx, x.db, x.token.RunID, x.user.ID)
	if err != nil {
		return err
	}
	x.actor.Run = x.token.RunID
	if asker.Scope != nil {
		x.actor.ReadOnly = x.actor.ReadOnly || asker.Scope.ReadOnly
		x.limitTo(asker.Scope.Projects)
	}
	return nil
}
