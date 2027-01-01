// A transcript cut where something was said to the run (parts.ts): by when
// each item began, in the order they began, a subagent's with it.

import { describe, expect, it } from "vitest";
import { splitAt } from "@/detail/transcript/parts";
import type { TranscriptItem } from "@/types/transcript";

const item = (ordinal: number, started_at?: number, parent?: number): TranscriptItem => ({
  ordinal,
  rev: ordinal,
  kind: "tool",
  state: "ok",
  started_at,
  parent,
});
const split = (items: TranscriptItem[], times: number[]) => splitAt(items, times).map((p) => p.map((i) => i.ordinal));

describe("a transcript's parts", () => {
  it("is one part when nothing was said", () => {
    expect(split([item(1, 10), item(2, 20)], [])).toEqual([[1, 2]]);
  });

  it("puts what began after a message under it, and leaves a part empty where nothing did", () => {
    expect(split([item(1, 10), item(2, 20), item(3, 40)], [20, 30])).toEqual([[1], [2], [3]]);
    expect(split([item(1, 10), item(2, 40)], [20, 30])).toEqual([[1], [], [2]]);
  });

  it("keeps a subagent's items with it, and the order things began in over a time told late or not at all", () => {
    expect(split([item(1, 10), item(2, 30), item(3, 31, 1), item(4, 15), item(5)], [20])).toEqual([
      [1, 3],
      [2, 4, 5],
    ]);
  });
});
