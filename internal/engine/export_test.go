package engine

import (
	"context"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// ExpireAndReap is the clock's pass (ExpireRuns), then what the holder
// does of the claims it gave up and of those whose runs ended: their
// groups gone, each is reaped (Reaped), as the runner reaps them after its
// scan.
func (e *Engine) ExpireAndReap(ctx context.Context) error {
	expired := e.ExpireRuns(ctx)
	var given, ended []core.Run
	if err := e.st.In("").List(ctx, &given, store.Where(store.Eq("claim_end", core.ClaimGiveUp), store.Null("reaped_at"))); err != nil {
		return err
	}
	if err := e.st.In("").List(ctx, &ended, store.Where(store.In("state", core.EndedRunStates), store.NotNull("claim_id"), store.Null("reaped_at"))); err != nil {
		return err
	}
	given = append(given, ended...)
	for _, run := range given {
		err := e.runWrite(ctx, run.WorkspaceID, "run.reaped", func(c *cx) error {
			var run2 core.Run
			if err := c.tx.Get(c.ctx, &run2, store.Eq("id", run.ID)); err != nil || run2.ReapedAt != 0 {
				return err
			}
			if err := c.as(run2.AgentID); err != nil {
				return err
			}
			return c.settle(&run2, true)
		})
		if err != nil {
			return err
		}
	}
	return expired
}
