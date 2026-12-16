// Every word the server can say of a run has words here: its states, why
// one did not start or failed, and why a queued one waits, as the server
// lists them (types/runs.gen.ts, generated from internal/core/runs.go). A
// state or a reason added on the server fails here until it has a sentence.

import { describe, expect, it } from "vitest";
import { isKey } from "@/lib/i18n";
import { reasonWords, waitsWords } from "@/insights/agents/run-words";
import type { Member } from "@/types/core";
import type { Run } from "@/types/runs";
import { runReasons, runStates, waitsReasons } from "@/types/runs.gen";

const agent = { user_id: "a1", handle: "claude", name: "Claude", kind: "agent", program: "claude" } as Member;
const about = { person: null, agent: "@claude", program: "Claude Code", project: "SVA" };

describe("the words for every run the server can send", () => {
  it.each(runStates)("has a word for the state %s", (state) => {
    expect(isKey(`agents.run.${state}`)).toBe(true);
  });

  it.each(runReasons)("says why for the reason %s", (reason) => {
    const run = { id: "r1", agent_id: "a1", state: "failed", reason, attempt: 1, program: "claude" } as Run;
    expect(reasonWords(run, agent)?.why).toBeTruthy();
  });

  it.each(["", ...waitsReasons] as const)("says why a queued run waits for %s", (reason) => {
    expect(waitsWords({ reason, computer: "Studio" }, about, 0)).toBeTruthy();
    expect(waitsWords({ reason, computer: "Studio" }, { ...about, person: "Bea" }, 0)).toBeTruthy();
  });
});
