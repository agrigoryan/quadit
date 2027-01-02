// Every word the server can say of a run has words here: its states, why
// one did not start or failed, and why a queued one waits, as the server
// lists them (types/runs.gen.ts, generated from internal/core/runs.go). A
// state or a reason added on the server fails here until it has a sentence.

import { describe, expect, it } from "vitest";
import { isKey } from "@/lib/i18n";
import { shownState } from "@/insights/agents/run-state";
import { reasonWords, runTitle, waitsWords } from "@/insights/agents/run-words";
import type { Member } from "@/types/core";
import type { Run } from "@/types/runs";
import { waitsReasons } from "@/types/runs.gen";
import { runReasons, runStates } from "@/types/runs.gen";

const agent = { user_id: "a1", handle: "claude", name: "Claude", kind: "agent", program: "claude" } as Member;
const about = { person: null, agent: "@claude", program: "Claude Code", project: "SVA" };

describe("the words for every run the server can send", () => {
  it.each(runStates)("has a word for the state %s", (state) => {
    expect(isKey(`run.state.${shownState({ state } as Run, undefined)}`)).toBe(true);
  });

  // "Interrupted" is said whole by its state's word.
  it.each(runReasons.filter((reason) => reason !== "interrupted"))(
    "says why for the reason %s, in whole sentences with a time or without",
    (reason) => {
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
    },
  );

  it("says that an agent's own key was refused, not that a program is to be signed in", () => {
    const run = { id: "r1", agent_id: "a1", state: "failed", reason: "not_signed_in", program: "claude" } as Run;
    expect(reasonWords(run, { ...agent, account_id: "k1" })?.why).toMatch(/API key/);
  });

  it.each(["", ...waitsReasons] as const)("says why a queued run waits for %s", (reason) => {
    expect(waitsWords({ reason }, about, 0)).toBeTruthy();
    expect(waitsWords({ reason }, { ...about, person: "Bea" }, 0)).toBeTruthy();
    // Nothing left blank, and no computer nor command to run: the server runs the agents itself.
    expect(waitsWords({ reason }, about, 0)).not.toMatch(/[{}]|quadit runner|computer/i);
    expect(waitsWords({ reason }, { ...about, project: "" }, 0)).not.toMatch(/[{}]|^'s/);
  });

  it("says a folder not ready and where its admin sees why, and how busy Quadit is", () => {
    expect(waitsWords({ reason: "source_not_ready" }, about, 0)).toBe(
      "SVA's folder is not ready. A project admin sees why, and checks it again, in the project's settings.",
    );
    expect(waitsWords({ reason: "busy", busy: { running: 4, parallel: 4 } }, about, 0)).toBe(
      "Quadit is running 4 agents, as many as it takes at once (4).",
    );
  });

  it("says the workspace's own reasons: not allowed, turned off, its own runs at once taken", () => {
    expect(waitsWords({ reason: "workspace_not_allowed" }, about, 0)).toBe(
      "The install's admin has not allowed agents in this workspace, so nothing starts here.",
    );
    expect(waitsWords({ reason: "workspace_off" }, about, 0)).toBe(
      "Agents are turned off in this workspace. Its admins turn them on in the workspace's settings, under Agents.",
    );
    expect(waitsWords({ reason: "workspace_busy" }, about, 0)).toBe(
      "This workspace is running as many agents as it may at once.",
    );
    expect(waitsWords({ reason: "workspace_busy", busy: { running: 2, parallel: 2 } }, about, 0)).toBe(
      "This workspace is running 2 agents, as many as it may at once (2).",
    );
  });

  it("says a blocker's work not known to be merged", () => {
    expect(waitsWords({ reason: "blocked", task: "SVA-11", cause: "not_known" }, about, 0)).toMatch(
      /whether its work is merged is not known yet/,
    );
  });

  it("says a retry was asked again, by whom, whatever caused the run it asks again", () => {
    const ann = { user_id: "u1", name: "Ann" } as Member;
    const retry = { id: "r2", cause_type: "assigned", retry_of: "r1", by_agent: false } as Run;
    expect(runTitle(retry, ann)).toBe("Ann asked again");
    expect(runTitle({ ...retry, retry_of: undefined }, ann)).toBe("Ann assigned it");
  });
});
