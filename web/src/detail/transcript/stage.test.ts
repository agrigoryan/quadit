import { describe, expect, it } from "vitest";
import { heardFrom } from "@/detail/transcript/stage";
import type { Run } from "@/types/runs";
import type { TranscriptItem } from "@/types/transcript";

const run = (state: Run["state"]) => ({ id: "r1", state }) as Run;
const item = (kind: string) => ({ ordinal: 1, rev: 1, kind, state: "ok" }) as TranscriptItem;

describe("whether an agent was heard from", () => {
  it("takes Quadit's own notices for nothing said", () => {
    expect(heardFrom(run("claimed"), { items: [item("notice")], caughtUp: true })).toBe(false);
    expect(heardFrom(run("claimed"), { items: [item("notice"), item("tool")], caughtUp: true })).toBe(true);
  });

  it("does not call a started one silent before its transcript is read", () => {
    expect(heardFrom(run("running"), { items: [], caughtUp: false })).toBe(true);
    expect(heardFrom(run("running"), { items: [], caughtUp: true })).toBe(false);
  });
});
