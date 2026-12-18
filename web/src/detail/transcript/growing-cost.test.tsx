// @vitest-environment jsdom
// What the agent's words cost while they are said (detail/transcript/
// growing.ts, entries.tsx): a text of 20 KiB rewritten as the computer's
// tick does is read again only in its block being written, not whole, and
// the run's block is all that draws again: what holds it (the task's
// timeline) does not. Measured for the report; the bounds catch a
// regression.

import { act, cleanup, render, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearOutbox } from "@/data/mutate";
import { clearStore, loadBootstrap } from "@/data/store";
import { fakeTranscripts, page } from "@/test/fake-transcript";
import { WithQuery } from "@/test/query";
import type { Member, Task, User, Workspace } from "@/types/core";
import type { Run } from "@/types/runs";
import type { TranscriptItem } from "@/types/transcript";
import { RunBlock } from "@/detail/transcript/run-block";
import { showTranscript } from "@/detail/transcript/shows";
import { TooltipProvider } from "@/ui/tooltip";

/** The length of every text react-markdown was asked to read, in order. */
const parsed: number[] = [];
vi.mock("react-markdown", async (real) => {
  const actual = await real<typeof import("react-markdown")>();
  const Counted = (props: Parameters<typeof actual.default>[0]) => {
    parsed.push(String(props.children ?? "").length);
    return actual.default(props);
  };
  return { ...actual, default: Counted };
});

const now = Date.UTC(2026, 11, 17, 12, 0);
const ada = { user_id: "a1", handle: "ada", name: "Ada", kind: "agent", role: "member", program: "claude" } as Member;
const ann = { user_id: "u1", handle: "ann", name: "Ann", kind: "person", role: "owner" } as Member;
const task = {
  id: "t1",
  thread_id: "th1",
  key: "SVA-12",
  project_id: "p1",
  status_id: "s1",
  title: "Boss fight",
} as Task;
const run = {
  id: "r1",
  session_id: "c1",
  agent_id: "a1",
  thread_id: "th1",
  project_id: "p1",
  state: "running",
  reason: "",
  cause_type: "assigned",
  by_agent: false,
  asked_by: "u1",
  generation: 1,
  attempt: 1,
  changes: 0,
  requested_at: now - 60_000,
  claimed_at: now - 50_000,
  accepted_at: now - 40_000,
  program: "claude",
  updated_seq: 1,
} as Run;

let server: ReturnType<typeof fakeTranscripts>;

beforeEach(() => {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: ann,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Game", rank: "a" }],
    members: [ann, ada],
    tasks: [task],
    runs: [run],
  });
  showTranscript("all");
  server = fakeTranscripts();
  parsed.length = 0;
});

afterEach(async () => {
  cleanup();
  await clearOutbox();
  vi.unstubAllGlobals();
});

/** Stands for the timeline that holds the block: counts how often it draws. */
let around = 0;
function Around({ children }: { children: React.ReactNode }) {
  around++;
  return children;
}

/** A paragraph of about 400 bytes, numbered. */
const paragraph = (n: number) =>
  `Paragraph ${n}: I looked at **boss.go** and the tests, and ${"the jump timing needs work ".repeat(13)}`;

describe("a long text as it is said", () => {
  it("reads again only its block being written, and draws again only its run's block", async () => {
    render(
      <MemoryRouter>
        <WithQuery>
          <TooltipProvider>
            <Around>
              <RunBlock run={run} newSession={false} now={now} on={{ task }} readOnly={false} files={{}} history={{}} />
            </Around>
          </TooltipProvider>
        </WithQuery>
      </MemoryRouter>,
    );
    await waitFor(() => expect(server.streams).toHaveLength(1));
    const drawnAround = around;

    // 50 paragraphs of about 400 bytes, said a paragraph and a half at a time: 20 KiB by its end.
    const whole = Array.from({ length: 50 }, (_, i) => paragraph(i + 1)).join("\n\n");
    expect(whole.length).toBeGreaterThan(20_000);
    const step = 600;
    let worst = 0;
    let most = 0;
    const started = performance.now();
    for (let at = step, rev = 1; at < whole.length + step; at += step, rev++) {
      const body = whole.slice(0, at);
      const item: TranscriptItem = { ordinal: 1, rev, kind: "text", state: "running", body };
      parsed.length = 0;
      const before = performance.now();
      act(() => server.streams[0]?.send("items", page([item], { ended: false })));
      // Drawn at the next frame: waited for until its last words show.
      const paragraphs = body.split("Paragraph ").length - 1;
      const length = body.replaceAll("*", "").replaceAll("\n", "").length;
      await waitFor(() => {
        const md = document.querySelector(".md");
        expect(md?.querySelectorAll("p")).toHaveLength(paragraphs);
        expect(md?.textContent?.length).toBeGreaterThanOrEqual(length - paragraphs - 40);
      });
      worst = Math.max(worst, performance.now() - before);
      // Never the whole text again: the block being written and, at most, the one it finished.
      const read = parsed.reduce((sum, n) => sum + n, 0);
      most = Math.max(most, read);
      expect(read).toBeLessThan(2 * step + 1000);
    }
    const took = performance.now() - started;
    // oxlint-disable-next-line no-console -- the measure is this test's output
    console.info(
      `20 KiB said in ${Math.ceil(whole.length / step)} rewrites: ${took.toFixed(0)} ms in all (jsdom), the slowest ${worst.toFixed(0)} ms; at most ${most} bytes read again by one rewrite`,
    );
    // The timeline around the block never drew again.
    expect(around).toBe(drawnAround);
  });
});
