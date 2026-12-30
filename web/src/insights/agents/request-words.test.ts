// A request to the machine that runs the agents in words (request-words.ts):
// every reason the server's holder refuses with has words of its own.

import { describe, expect, it } from "vitest";
import { refusalWords } from "@/insights/agents/request-words";
import type { HostRequestReason } from "@/types/host-requests";

const refused = (reason: HostRequestReason, answer?: object) =>
  refusalWords({ state: "refused", reason, answer: answer ?? null });

describe("refusalWords", () => {
  it.each([
    "interrupted",
    "source_changed",
    "not_found",
    "still_held",
    "not_allowed",
    "path_taken",
    "changed_since",
    "busy",
    "bad_args",
    "unreadable",
  ] as const)("says why a request was refused for %s", (reason) => {
    expect(refused(reason)).not.toBe("Refused.");
  });

  it("says a folder another project has", () => {
    expect(refused("path_taken")).toBe(
      "Another project's folder is already there. Choose a folder no other project uses.",
    );
  });

  it("says what is in use as counts, and nothing for a request not refused", () => {
    expect(refused("in_use", { runs: 2, operations: 1 })).toMatch(/^In use: 2 agents and 1 /);
    expect(refusalWords({ state: "done", reason: "", answer: null })).toBe("");
  });
});
