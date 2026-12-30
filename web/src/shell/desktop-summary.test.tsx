// @vitest-environment jsdom
// What the desktop app is told about the workspace a window shows
// (shell/desktop-summary.ts): the questions waiting on me with their
// options, the agents and what each is doing, the runs open now, the
// projects I may make a task in; and nothing once the shell goes.

import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AgentState } from "@/types/dashboard";
import { clearStore, loadBootstrap, mergeRows, patchRow } from "@/data/store";
import type { Member, Task, User, Workspace } from "@/types/core";
import type { Run } from "@/types/runs";
import type { QuaditDesktop } from "@/types/desktop";

// As GET /agents gives them: the handle with its "@".
const agentStates: Record<string, AgentState> = {
  a1: {
    handle: "@claude",
    name: "Claude",
    user_id: "a1",
    state: "working",
    task: "SVA-5",
    doing: "tuning",
    open_tasks: 1,
    waiting_on_it: 0,
  },
  a2: {
    handle: "@codex",
    name: "Codex",
    user_id: "a2",
    state: "idle",
    open_tasks: 0,
    waiting_on_it: 0,
  },
};
vi.mock("@/data/agent-states", () => ({ useAgentStates: () => ({ data: agentStates, waitsFor: {}, error: "" }) }));

const { useDesktopSummary, useSummary } = await import("@/shell/desktop-summary");

function load(role: Member["role"], scope?: Member["scope"]) {
  loadBootstrap("acme", {
    seq: 10,
    me: { user_id: "u1", role, scope, name: "Ann" } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    members: [
      { user_id: "u1", name: "Ann", handle: "ann", kind: "person" },
      { user_id: "a1", name: "Claude", handle: "claude", kind: "agent" },
      { user_id: "a2", name: "Codex", handle: "codex", kind: "agent" },
    ] as Member[],
    projects: [
      { id: "p1", key: "SVA", name: "Samurai", rank: "a" },
      { id: "p2", key: "OPS", name: "Operations", rank: "b" },
    ],
    tasks: [
      { id: "t1", thread_id: "th1", key: "SVA-5", title: "Jump feels floaty", project_id: "p1", status_id: "s1" },
    ],
    decisions: [
      {
        id: "d1",
        thread_id: "th1",
        kind: "choice",
        question: "Which jump?",
        state: "open",
        asked_id: "u1",
        created_at: 1,
        options: [
          { id: "o1", decision_id: "d1", label: "Higher", rank: "a" },
          {
            id: "o2",
            decision_id: "d1",
            label: "A label far longer than the forty characters a button has",
            rank: "b",
          },
        ],
      },
      {
        id: "d2",
        thread_id: "th1",
        kind: "choice",
        question: "Asked of Bea",
        state: "open",
        asked_id: "u2",
        created_at: 2,
      },
      {
        id: "d3",
        thread_id: "th1",
        kind: "approval",
        question: "Ship it?",
        state: "open",
        asked_id: "u1",
        created_at: 3,
      },
    ],
  });
}

afterEach(() => {
  cleanup();
  delete window.quaditDesktop;
  clearStore();
});

describe("the summary", () => {
  it("lists the questions waiting on me, newest first, each option a button", () => {
    load("member");
    const { result } = renderHook(() => useSummary());
    expect(result.current?.workspace).toEqual({ id: "w", slug: "acme", name: "Acme" });
    expect(result.current?.waiting).toEqual([
      { title: "Ship it?", detail: "SVA-5 Jump feels floaty", path: "/acme/task/SVA-5#decision-d3", actions: [] },
      {
        title: "Which jump?",
        detail: "SVA-5 Jump feels floaty",
        path: "/acme/task/SVA-5#decision-d1",
        actions: [
          { label: "Higher", request: "pick:d1:o1" },
          { label: "A label far longer than the forty charac", request: "pick:d1:o2" },
        ],
      },
    ]);
  });

  it("lists the agents with what each is doing", () => {
    load("member");
    const { result } = renderHook(() => useSummary());
    expect(result.current?.agents).toEqual([
      {
        id: "a1",
        handle: "claude",
        name: "Claude",
        state: "working",
        detail: "SVA-5 tuning",
        path: "/acme/task/SVA-5",
      },
      {
        id: "a2",
        handle: "codex",
        name: "Codex",
        state: "idle",
        detail: "Nothing assigned",
        path: "/acme/agents",
      },
    ]);
  });

  it("offers a newly created agent before the next activity read, and drops suspended agents immediately", () => {
    load("member");
    const { result } = renderHook(() => useSummary());
    act(() => {
      mergeRows("members", [{ user_id: "a3", name: "Claude Code", handle: "claude-code", kind: "agent" } as Member]);
      patchRow("members", "a1", { suspended_at: 1 });
    });
    expect(result.current?.agents.map(({ handle }) => handle)).toEqual(["claude-code", "codex"]);
  });

  it("lists the tasks that wait on me with who waits, each said once: a task with a question of mine is said by it", () => {
    load("member");
    act(() => {
      mergeRows("tasks", [
        {
          id: "t2",
          thread_id: "th2",
          key: "SVA-53",
          title: "Check the new level graphics",
          project_id: "p1",
          waiting_on_id: "u1",
          assignee_id: "a2",
        },
        { id: "t3", thread_id: "th3", key: "SVA-54", title: "Nobody's", project_id: "p1", waiting_on_id: "u1" },
        { id: "t4", thread_id: "th4", key: "SVA-55", title: "Waits on Bea", project_id: "p1", waiting_on_id: "u2" },
      ] as Task[]);
      patchRow("tasks", "t1", { waiting_on_id: "u1" });
    });
    const { result } = renderHook(() => useSummary());
    expect(result.current?.tasks?.items.map(({ key, who }) => [key, who]).sort()).toEqual([
      ["SVA-53", "@codex"],
      ["SVA-54", ""],
    ]);
    expect(result.current?.tasks?.more).toBe(0);
  });

  it("lists the runs open now, with Stop where I may change the task", () => {
    load("member");
    const now = Date.now();
    act(() =>
      mergeRows("runs", [
        {
          id: "r9",
          agent_id: "a1",
          thread_id: "th1",
          state: "running",
          requested_at: now - 200_000,
          accepted_at: now - 180_000,
          updated_seq: 1,
        },
      ] as Run[]),
    );
    const { result } = renderHook(() => useSummary());
    expect(result.current?.working).toEqual({
      items: [
        {
          agent: "@claude",
          key: "SVA-5",
          title: "Jump feels floaty",
          state: "Working",
          since: now - 180_000,
          path: "/acme/task/SVA-5",
          stop: { label: "Stop", request: "stop:r9" },
        },
      ],
      more: 0,
    });
    // Asked to stop already: no Stop.
    act(() => patchRow("runs", "r9", { stop_requested_at: now }));
    expect(result.current?.working?.items[0]).not.toHaveProperty("stop");
  });

  it("offers only the projects I may make a task in", () => {
    load("member", { projects: ["p2"] });
    const { result } = renderHook(() => useSummary());
    expect(result.current?.projects).toEqual([{ key: "OPS", name: "Operations" }]);
  });
});

describe("in the desktop app", () => {
  let publish: ReturnType<typeof vi.fn<NonNullable<QuaditDesktop["publish"]>>>;
  beforeEach(() => {
    publish = vi.fn();
    window.quaditDesktop = { version: "0.1.0", notify: vi.fn(), setBadge: vi.fn(), publish, onRequest: vi.fn() };
    load("member");
  });

  it("is told again only when the summary changes, and told nothing once the shell goes", () => {
    const { unmount } = renderHook(() => useDesktopSummary());
    expect(publish).toHaveBeenCalledTimes(1);
    act(() => patchRow("tasks", "t1", { priority: 1 }));
    expect(publish).toHaveBeenCalledTimes(1);
    act(() => patchRow("decisions", "d1", { state: "picked" }));
    expect(publish).toHaveBeenCalledTimes(2);
    expect(publish.mock.lastCall?.[0]?.waiting.map((w) => w.title)).toEqual(["Ship it?"]);
    unmount();
    expect(publish).toHaveBeenLastCalledWith(null);
  });
});
