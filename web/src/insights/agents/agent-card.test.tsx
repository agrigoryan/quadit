// @vitest-environment jsdom
// An agent's card on the Agents page (insights/agents/agent-card.tsx): what
// it last did, its open runs first with Stop and why a queued one waits,
// then the last few that ended, whether it is suspended, its name leading
// to its settings, and its menu, by what the viewer may do.

import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { clearStore, loadBootstrap } from "@/data/store";
import { AgentCard } from "@/insights/agents/agent-card";
import { NO_WORK } from "@/insights/agents/agent-data";
import { WithQuery } from "@/test/query";
import type { Member, Task, User, Workspace } from "@/types/core";
import type { Run, RunState, WaitsFor } from "@/types/runs";
import type { AgentState } from "@/types/dashboard";
import { TooltipProvider } from "@/ui/tooltip";

const ann = { user_id: "u1", handle: "ann", name: "Ann", kind: "person", role: "owner" } as Member;
const bea = { user_id: "u2", handle: "bea", name: "Bea", kind: "person", role: "member" } as Member;
const claude = { user_id: "a1", handle: "claude", name: "Claude", kind: "agent", role: "member" } as Member;
const task = {
  id: "t1",
  thread_id: "th-t1",
  key: "SVA-1",
  project_id: "p1",
  status_id: "s1",
  title: "Boss fight",
} as Task;
const other = {
  id: "t2",
  thread_id: "th-t2",
  key: "SVA-2",
  project_id: "p1",
  status_id: "s1",
  title: "Menu music",
} as Task;

/** The agent as the server reads it. */
const reading = (over: Partial<AgentState> = {}): AgentState => ({
  handle: "claude",
  name: "Claude",
  user_id: "a1",
  state: "idle",
  open_tasks: 0,
  waiting_on_it: 0,
  ...over,
});

function show(
  state: AgentState | undefined,
  more: { me?: Member; runs?: Run[]; waitsFor?: Record<string, WaitsFor>; agent?: Member } = {},
) {
  cleanup();
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: more.me ?? ann,
    user: { id: (more.me ?? ann).user_id } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Game", rank: "a" }],
    members: [ann, bea, claude],
    tasks: [task, other],
  });
  render(
    <MemoryRouter>
      <WithQuery>
        <TooltipProvider>
          <AgentCard
            member={more.agent ?? claude}
            state={state}
            work={NO_WORK}
            runs={more.runs ?? []}
            waitsFor={more.waitsFor ?? {}}
            resourceNames={{}}
            now={Date.UTC(2026, 10, 24, 12)}
          />
        </TooltipProvider>
      </WithQuery>
    </MemoryRouter>,
  );
}

const card = () => screen.getByRole("article", { name: "Claude" });

afterEach(async () => {
  await clearOutbox();
  vi.restoreAllMocks();
});

describe("what it last did", () => {
  it("is said in words, naming the task, never by the change's name", () => {
    show(reading({ last_seen: "2026-11-24 11:59", last_action: "message.create SVA-1" }));
    expect(within(card()).getByText("· commented on SVA-1")).toBeTruthy();
    expect(within(card()).queryByText(/message\.create/)).toBeNull();
    show(reading({ last_seen: "2026-11-24 11:59", last_action: "gizmo.frob SVA-1" }));
    expect(within(card()).queryByText(/gizmo/)).toBeNull();
  });
});

describe("its runs", () => {
  const run = (id: string, taskId: string, requested: number, state: RunState = "running"): Run => ({
    id,
    session_id: `c-${taskId}`,
    agent_id: "a1",
    thread_id: `th-${taskId}`,
    project_id: "p1",
    state,
    reason: "",
    cause_type: "assigned",
    by_agent: false,
    asked_by: "u1",
    generation: 1,
    attempt: 1,
    changes: 0,
    requested_at: requested,
    updated_seq: 1,
  });

  it("offers Stop on the run in hand, once", () => {
    show(reading({ state: "working", task: "SVA-1" }), { runs: [run("s1", "t1", 1)] });
    expect(within(card()).getAllByRole("button", { name: "Stop @claude's run on SVA-1" })).toHaveLength(1);
  });

  it("offers Stop on each open run: the one in hand above, any other on its own row", () => {
    // Newest first, as the server gives them: the card has SVA-2's in hand, and SVA-1's is still open.
    show(reading({ state: "working" }), { runs: [run("s2", "t2", 2), run("s1", "t1", 1)] });
    expect(within(card()).getAllByRole("button", { name: "Stop @claude's run on SVA-2" })).toHaveLength(1);
    expect(within(card()).getAllByRole("button", { name: "Stop @claude's run on SVA-1" })).toHaveLength(1);
  });

  it("says why a queued run waits, as the server said, for whom it is", () => {
    show(reading({ state: "has_work" }), {
      runs: [run("q1", "t1", 1, "requested")],
      waitsFor: { q1: { reason: "busy" } },
    });
    expect(within(card()).getByText("Quadit is running as many agents as it takes at once.")).toBeTruthy();
    expect(within(card()).getByText(/Ann assigned it/)).toBeTruthy();
  });

  it("says why a queued run waits on its workspace's own limit", () => {
    show(reading({ state: "has_work" }), {
      runs: [run("q1", "t1", 1, "requested")],
      waitsFor: { q1: { reason: "workspace_busy" } },
    });
    expect(within(card()).getByText("This workspace is running as many agents as it may at once.")).toBeTruthy();
  });

  it("shows every open run, then the last few that ended", () => {
    const ended = [1, 2, 3, 4, 5].map((n) => ({ ...run(`e${n}`, "t2", 10 - n, "done"), ended_at: 20 - n }));
    show(reading(), { runs: [...ended, run("q1", "t1", 1, "requested")] });
    const rows = within(card()).getAllByRole("button", { name: /^Show the run/ });
    expect(rows).toHaveLength(4);
    expect(rows[0]?.textContent).toContain("Queued");
    expect(within(card()).getByRole("button", { name: "2 more" })).toBeTruthy();
  });
});

describe("a suspended agent", () => {
  it("says so, and that nothing starts it", () => {
    show(reading(), { agent: { ...claude, suspended_at: 1 } });
    expect(within(card()).getByText("Suspended")).toBeTruthy();
    expect(within(card()).getByText("Suspended: nothing starts it.")).toBeTruthy();
  });

  it("keeps Stop on its open run, once, and says nothing of when it last acted, which the server does not read", () => {
    const open = {
      id: "s1",
      session_id: "c1",
      agent_id: "a1",
      thread_id: "th-t1",
      project_id: "p1",
      state: "running",
      reason: "",
      cause_type: "assigned",
      by_agent: false,
      asked_by: "u1",
      generation: 1,
      attempt: 1,
      changes: 0,
      requested_at: 1,
      updated_seq: 1,
    } as Run;
    show(undefined, { agent: { ...claude, suspended_at: 1 }, runs: [open] });
    expect(within(card()).getAllByRole("button", { name: "Stop @claude's run on SVA-1" })).toHaveLength(1);
    expect(within(card()).queryByText(/acted/i)).toBeNull(); // "Has not acted yet" would be untrue
  });
});

describe("its name", () => {
  it("opens the agent's settings", () => {
    show(reading());
    expect(within(card()).getByRole("link", { name: "Claude" }).getAttribute("href")).toBe(
      "/acme/settings/agents/claude",
    );
  });
});

describe("the card's menu", () => {
  const items = () => {
    // Radix opens a menu on a pointer press jsdom does not make; a key opens it as well.
    fireEvent.keyDown(within(card()).getByRole("button", { name: "More for Claude" }), { key: "ArrowDown" });
    return within(screen.getByRole("menu"))
      .getAllByRole("menuitem")
      .map((m) => m.textContent);
  };

  it("offers an admin the settings and removing it, and a member the settings alone", () => {
    show(reading());
    expect(items()).toEqual(["Settings", "Remove agent"]);
    show(reading(), { me: bea });
    expect(items()).toEqual(["Settings"]);
  });

  it("removes the agent after asking, as Settings does", async () => {
    const post = vi.spyOn(api, "post").mockResolvedValue({ results: [{}] });
    show(reading());
    items();
    fireEvent.click(screen.getByRole("menuitem", { name: "Remove agent" }));
    fireEvent.click(await screen.findByRole("button", { name: "Remove" }));
    await waitFor(() => expect(post).toHaveBeenCalled());
    const body = post.mock.calls[0]?.[1] as { changes: { type: string; args: unknown }[] };
    expect(body.changes.map(({ type, args }) => ({ type, args }))).toEqual([
      { type: "member.remove", args: { id: "a1" } },
    ]);
  });
});
