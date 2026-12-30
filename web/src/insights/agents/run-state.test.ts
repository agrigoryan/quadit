// Where a run is, as a person is told it: one state from the moment it is
// asked for until it ends, whatever is made ready meanwhile.

import { describe, expect, it } from "vitest";
import { shownState, silentMs, workedMs } from "@/insights/agents/run-state";
import type { Run } from "@/types/runs";

const run = (over: Partial<Run>) => ({ id: "r1", state: "requested", requested_at: 1000, ...over }) as Run;

describe("where a run is", () => {
  it("is at work from the moment it is asked for", () => {
    for (const state of ["requested", "claimed", "running"] as const)
      expect(shownState(run({ state }), undefined)).toBe("working");
    // One that starts next waits for nothing.
    expect(shownState(run({}), { reason: "" })).toBe("working");
  });

  it("waits only while it is not taken and something is known to keep it", () => {
    expect(shownState(run({}), { reason: "paused" })).toBe("waiting");
    expect(shownState(run({ state: "claimed" }), { reason: "paused" })).toBe("working");
  });

  it("was interrupted, not failed, when it was cut short", () => {
    expect(shownState(run({ state: "failed", reason: "interrupted" }), undefined)).toBe("interrupted");
    expect(shownState(run({ state: "failed", reason: "idle" }), undefined)).toBe("failed");
  });

  it("counts its work from when it was taken, so that the count never starts over", () => {
    const taken = { claimed_at: 2000, state: "claimed" } as const;
    expect(workedMs(run({}), 9000)).toBeNull();
    expect(workedMs(run(taken), 9000)).toBe(7000);
    expect(workedMs(run({ ...taken, state: "running", accepted_at: 8000 }), 9000)).toBe(7000);
    expect(workedMs(run({ ...taken, state: "done", accepted_at: 8000, ended_at: 8500 }), 9000)).toBe(6500);
  });

  it("is silent once nothing came of it for a minute, and never while it is known to wait", () => {
    expect(silentMs(run({ state: "claimed", claimed_at: 1000 }), undefined, false, 60_000)).toBeNull();
    expect(silentMs(run({ state: "claimed", claimed_at: 1000 }), undefined, false, 181_000)).toBe(180_000);
    expect(silentMs(run({}), undefined, false, 181_000)).toBe(180_000);
    expect(silentMs(run({ state: "claimed", claimed_at: 1000 }), undefined, true, 181_000)).toBeNull();
    expect(silentMs(run({}), { reason: "paused" }, false, 181_000)).toBeNull();
    // Started, and nothing said yet: as silent.
    expect(silentMs(run({ state: "running", claimed_at: 1000 }), undefined, false, 181_000)).toBe(180_000);
  });
});
