// A run's plan as the runner writes it (detail/transcript/plan.ts): entries
// marked to do, in progress and done, in order; a line that is no entry
// kept as it is; the count from the title; the entry in progress.

import { describe, expect, it } from "vitest";
import type { TranscriptItem } from "@/types/transcript";
import { doingNow, planCount, planLines, planOf } from "@/detail/transcript/plan";

const plan = (body: string, over: Partial<TranscriptItem> = {}): TranscriptItem => ({
  ordinal: 4,
  rev: 1,
  kind: "plan",
  state: "running",
  title: "1 of 3 done",
  body,
  ...over,
});

describe("a plan's body", () => {
  it("reads each entry with its mark, in order, and a line that is none as it is", () => {
    expect(planLines("[x] Read the code\n[~] Fix the boss\n[ ] Run the tests\n… and 2 more")).toEqual([
      { mark: "done", text: "Read the code" },
      { mark: "doing", text: "Fix the boss" },
      { mark: "pending", text: "Run the tests" },
      { mark: null, text: "… and 2 more" },
    ]);
  });

  it("takes no mark it does not know, nor one without its space, and keeps the words as they are", () => {
    expect(planLines("[X] Shout\n[?] Ask\n[x]Tight\n- [ ] A list\n")).toEqual([
      { mark: null, text: "[X] Shout" },
      { mark: null, text: "[?] Ask" },
      { mark: null, text: "[x]Tight" },
      { mark: null, text: "- [ ] A list" },
    ]);
    // Markdown and HTML are words like any other.
    expect(planLines("[ ] **Bold** <b>not</b>")).toEqual([{ mark: "pending", text: "**Bold** <b>not</b>" }]);
    expect(planLines("[ ] \n\n")).toEqual([{ mark: "pending", text: "" }]);
    expect(planLines(undefined)).toEqual([]);
  });

  it("reads lines ended the Windows way the same", () => {
    expect(planLines("[x] Read\r\n[~] Fix\r\n")).toEqual([
      { mark: "done", text: "Read" },
      { mark: "doing", text: "Fix" },
    ]);
  });

  it("counts from the title, and nothing from a title that tells none", () => {
    expect(planCount("2 of 3 done")).toEqual({ done: 2, total: 3 });
    expect(planCount("Plan")).toBeNull();
    // More done than there are: not believed.
    expect(planCount("4 of 3 done")).toBeNull();
    expect(planCount("3 of 3 done")).toEqual({ done: 3, total: 3 });
    expect(planCount(undefined)).toBeNull();
  });

  it("names the first entry in progress", () => {
    expect(doingNow(plan("[x] A\n[~] B\n[~] C"))).toBe("B");
    expect(doingNow(plan("[x] A\n[ ] B"))).toBe("");
    expect(doingNow(undefined)).toBe("");
  });

  it("is the run's own plan, not a subagent's item", () => {
    const own = plan("[ ] A");
    expect(planOf([{ ...own, ordinal: 2, parent: 1 }, own])).toBe(own);
    expect(planOf([])).toBeUndefined();
  });
});
