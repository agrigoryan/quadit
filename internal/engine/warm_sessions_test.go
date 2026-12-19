package engine_test

import (
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

func TestPhase5EWarmSessionsSettingAndGrant(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sw.take()
		sw.k.pass(engine.HoldQuiet + time.Second)
		ctx := sw.ctx()
		sw.ok("open hold", sw.h.Open(ctx))

		// Default is false.
		adm, err := sw.e.ReadAgents(ctx, "host-1", true, true)
		sw.ok("ReadAgents default", err)
		if adm.WarmSessions {
			t.Fatal("expected WarmSessions default false")
		}

		// Enable warm sessions.
		sw.ok("enable warm_sessions", sw.e.SetAgents(ctx, sw.owner.ID, engine.AgentsChange{
			Enabled:      new(true),
			WarmSessions: new(true),
		}))
		adm, err = sw.e.ReadAgents(ctx, "host-1", true, true)
		sw.ok("ReadAgents enabled", err)
		if !adm.WarmSessions {
			t.Fatal("expected WarmSessions true after SetAgents")
		}

		// Granted host-mode run receives WarmSession = true.
		bot := sw.agent("warmbot")
		_ = sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Warm task", "assignee": bot})
		g, _, err := sw.r.Grant(sw.fence(), id.New())
		sw.ok("grant warm run", err)
		if g == nil || !g.WarmSession {
			t.Fatalf("expected WarmSession=true on host-mode grant, got %+v", g)
		}

		// Disable warm sessions.
		sw.ok("disable warm_sessions", sw.e.SetAgents(ctx, sw.owner.ID, engine.AgentsChange{
			WarmSessions: new(false),
		}))
		adm, err = sw.e.ReadAgents(ctx, "host-1", true, true)
		sw.ok("ReadAgents disabled", err)
		if adm.WarmSessions {
			t.Fatal("expected WarmSessions false after disabling")
		}
		_ = core.IsolationHost
	})
}
