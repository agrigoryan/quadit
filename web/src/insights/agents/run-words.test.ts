// Every word the server can say of a run has words here: its states, why
// one did not start or failed, and why a queued one waits, as the server
// lists them (types/runs.gen.ts, generated from internal/core/runs.go). A
// state or a reason added on the server fails here until it has a sentence.

import { describe, expect, it } from "vitest";
import { isKey } from "@/lib/i18n";
import { reasonWords, runTitle, waitsWords } from "@/insights/agents/run-words";
import type { Member } from "@/types/core";
import { hostWaitsReasons, keptWaitsReasons, type Run } from "@/types/runs";
import { runReasons, runStates } from "@/types/runs.gen";

const agent = { user_id: "a1", handle: "claude", name: "Claude", kind: "agent", program: "claude" } as Member;
const about = { person: null, agent: "@claude", program: "Claude Code", project: "SVA" };

describe("the words for every run the server can send", () => {
  it.each(runStates)("has a word for the state %s", (state) => {
    expect(isKey(`agents.run.${state}`)).toBe(true);
  });

  it.each(runReasons)("says why for the reason %s, in whole sentences with a time or without", (reason) => {
    for (const resets_at of [undefined, Date.UTC(2026, 10, 24, 12)]) {
      const run = {
        id: "r1",
        agent_id: "a1",
        state: "failed",
        reason,
        attempt: 1,
        program: "claude",
        resets_at,
      } as Run;
      const words = reasonWords(run, agent);
      expect(words?.why).toBeTruthy();
      // Nothing left blank: no {name} unfilled, no word missing before a full stop.
      for (const text of [words?.why ?? "", words?.todo ?? ""]) {
        expect(text).not.toMatch(/[{}]|\s\.|\b(at|after)\s*\./);
      }
    }
  });

  it.each(["", ...keptWaitsReasons, ...hostWaitsReasons] as const)("says why a queued run waits for %s", (reason) => {
    expect(waitsWords({ reason }, about, 0)).toBeTruthy();
    expect(waitsWords({ reason }, { ...about, person: "Bea" }, 0)).toBeTruthy();
    // Nothing left blank, and no computer nor command to run: the server runs the agents itself.
    expect(waitsWords({ reason }, about, 0)).not.toMatch(/[{}]|quadit runner|computer/i);
    expect(waitsWords({ reason }, { ...about, project: "" }, 0)).not.toMatch(/[{}]|^'s/);
  });

  it("says a folder not ready by its state and the server's words, and how busy Quadit is", () => {
    expect(
      waitsWords({ reason: "source_not_ready", source: { state: "missing", words: "Looked at /srv/game." } }, about, 0),
    ).toBe("SVA's folder is not ready: nothing is at its path. Looked at /srv/game.");
    expect(waitsWords({ reason: "source_not_ready", source: { state: "newer_state" } }, about, 0)).toBe(
      "SVA's folder is not ready: it is not ready.",
    );
    expect(waitsWords({ reason: "busy", busy: { running: 4, parallel: 4 } }, about, 0)).toBe(
      "Quadit is running 4 agents, as many as it takes at once (4).",
    );
  });

  it("says a blocker's worktree not known on disk, or lost", () => {
    expect(waitsWords({ reason: "blocked", task: "SVA-11", cause: "work_unknown" }, about, 0)).toMatch(
      /not known what is on disk of its worktree/,
    );
    expect(waitsWords({ reason: "blocked", task: "SVA-11", cause: "work_lost" }, about, 0)).toMatch(/accepts the loss/);
  });

  it("says a retry was asked again, by whom, whatever caused the run it asks again", () => {
    const ann = { user_id: "u1", name: "Ann" } as Member;
    const retry = { id: "r2", cause_type: "assigned", retry_of: "r1", by_agent: false } as Run;
    expect(runTitle(retry, ann)).toBe("Ann asked again");
    expect(runTitle({ ...retry, retry_of: undefined }, ann)).toBe("Ann assigned it");
  });
});
