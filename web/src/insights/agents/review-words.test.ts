// How a change stands with its review, in one line: what happens now, and
// the reason where it is still to come or is left out.

import { describe, expect, it } from "vitest";
import { mergeAnywayWords, standingWords } from "@/insights/agents/review-words";
import type { Review, ReviewStanding } from "@/types/reviews";

const names = {
  me: "u1",
  name: (id: string | undefined) => (id === "a2" ? "Codex" : id === "u2" ? "Bea" : "someone"),
};
const standing = (over: Partial<ReviewStanding>): ReviewStanding => ({
  applies: true,
  needed: true,
  why: "asked",
  small: 20,
  ...over,
});
const last = (state: Review["state"]) => ({ id: "v1", state, reviewer_id: "a2" }) as Review;
const none = { applies: false, needed: false } as const;

describe("how a change stands with its review", () => {
  it.each([
    [standing({ by: "u1" }), "Before merging · You asked for it"],
    [standing({ by: "u2" }), "Before merging · Bea asked for it"],
    [standing({ why: "every" }), "Before merging · Every change here is reviewed"],
    [standing({ why: "large", needed: false }), "Before merging · Only small changes skip it here"],
    [standing({ why: "small", needed: false, lines: 6 }), "Not reviewed · Small change, 6 lines"],
    [standing({ ...none, by: "u1" }), "Not reviewed · You said to just merge it"],
    [standing({ ...none, why: "none" }), "Not reviewed · "],
    [standing({ last: last("asked") }), "In review · Codex is checking the change"],
    [standing({ last: last("needs_fix") }), "Needs a fix · Codex found something"],
    [standing({ last: last("failed") }), "Not finished · The change isn't merged until it is"],
    [standing({ last: last("passed"), passed: true }), "Passed · Codex reviewed it"],
    [standing({ last: last("asked"), unreviewed: true }), "Not reviewed · Merged without it"],
  ])("%#", (s, words) => {
    const { word, why } = standingWords(s, names);
    expect(`${word} · ${why}`).toBe(words);
  });

  it("says what a merge now would leave out", () => {
    expect(mergeAnywayWords(standing({ last: last("asked") }), names.name)).toContain("Codex hasn't finished");
    expect(mergeAnywayWords(standing({ last: last("needs_fix") }), names.name)).toContain(
      "Codex found something to fix",
    );
    expect(mergeAnywayWords(standing({}), names.name)).toContain("that hasn't happened yet");
  });
});
