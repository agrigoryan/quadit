// Where a handed-off task is, in a word: its agent's work while there is
// any, how that ended when not well, else what became of the task.

import { describe, expect, it } from "vitest";
import { standingOf } from "@/chats/task-standing";
import type { Review } from "@/types/reviews";
import type { Run, RunState } from "@/types/runs";

const run = (state: RunState) => ({ id: "r1", state, requested_at: 1 }) as Run;
const todo = { category: "unstarted", name: "Todo" } as const;

describe("where a handed-off task is", () => {
  it("is at work, or waits when something is known to keep it", () => {
    expect(standingOf({ run: run("requested"), tree: undefined }, todo, undefined)).toEqual({
      word: "Working",
      working: true,
    });
    expect(standingOf({ run: run("requested"), tree: undefined }, todo, { reason: "blocked" })).toEqual({
      word: "Waiting",
      working: false,
    });
  });

  it("is in review while another agent checks its change, and being fixed once that found something", () => {
    const reviewing = { ...run("running"), review_id: "v1" } as Run;
    expect(standingOf({ run: reviewing, tree: undefined }, { category: "done", name: "Done" }, undefined)).toEqual({
      word: "In review",
      working: true,
    });
    const review = { id: "v1", state: "needs_fix" } as Review;
    expect(standingOf({ run: run("running"), tree: undefined, review }, todo, undefined).word).toBe("Being fixed");
    expect(standingOf({ run: run("done"), tree: undefined, review }, todo, undefined).word).toBe("Todo");
  });

  it("says when its agent's last work did not end well, and else its status", () => {
    expect(standingOf({ run: run("failed"), tree: undefined }, todo, undefined).word).toBe("Failed");
    expect(standingOf({ run: run("stopped"), tree: undefined }, todo, undefined).word).toBe("Stopped");
    expect(standingOf({ run: run("not_started"), tree: undefined }, todo, undefined).word).toBe("Not started");
    expect(standingOf({ run: run("done"), tree: undefined }, todo, undefined).word).toBe("Todo");
    expect(
      standingOf({ run: run("failed"), tree: undefined }, { category: "done", name: "Done" }, undefined).word,
    ).toBe("Done");
  });
});
