// @vitest-environment jsdom
// The sidebar's Agents (insights/agents/sidebar-agents.tsx) and their marks
// (insights/agents/agent-marks.ts): one row per agent turned on, by name,
// each with one mark by priority (a question of it waits on me, it is at
// work and on how many runs, it cannot run), opening its own page; "+" a
// new chat with it in the project of my last chat with it; the suspended
// ones behind "Show all"; the heading leads to the Agents page and folds the
// list away, which is remembered.

import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router";
import { beforeEach, describe, expect, it } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import { agentFacts, agentMark, splitAgents } from "@/insights/agents/agent-marks";
import { SidebarAgents } from "@/insights/agents/sidebar-agents";
import { readKept } from "@/lib/kept";
import type { Chat } from "@/types/chats";
import type { Decision, Member, Project, User, Workspace } from "@/types/core";
import type { Run } from "@/types/runs";
import { TooltipProvider } from "@/ui/tooltip";

const me = { user_id: "u1", role: "member", name: "Me", kind: "person", handle: "me" } as Member;
const agent = (id: string, name: string, over: Partial<Member> = {}): Member =>
  ({
    user_id: id,
    role: "member",
    name,
    kind: "agent",
    handle: name.toLowerCase(),
    program: "claude",
    ...over,
  }) as Member;
const ada = agent("a1", "Ada");
const bob = agent("a2", "Bob");
const cid = agent("a3", "Cid", { program: undefined });
const dex = agent("a4", "Dex", { suspended_at: 5 });
const eve = agent("a5", "Eve", { removed_at: 5 });
const projects: Project[] = [
  { id: "p1", key: "SVA", name: "Savanna", rank: "a" } as Project,
  { id: "p2", key: "ARC", name: "Arcade", rank: "b" } as Project,
];

const run = (id: string, agentId: string, state: Run["state"]) =>
  ({ id, agent_id: agentId, thread_id: `th-${id}`, state, requested_at: 1 }) as Run;
const ask = (id: string, from: string, over: Partial<Decision> = {}) =>
  ({ id, created_by: from, asked_id: "u1", state: "open", kind: "question", thread_id: "th-x", ...over }) as Decision;

function Address() {
  return <output aria-label="address">{useLocation().pathname + useLocation().search}</output>;
}

function show(seed: { runs?: Run[]; decisions?: Decision[]; chats?: Chat[] } = {}, collapsed = false) {
  cleanup();
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    members: [me, ada, bob, cid, dex, eve],
    projects,
    ...seed,
  });
  render(
    <MemoryRouter initialEntries={["/acme/my-work"]}>
      <TooltipProvider>
        <SidebarAgents slug="acme" collapsed={collapsed} />
        <Address />
      </TooltipProvider>
    </MemoryRouter>,
  );
}

const address = () => screen.getByRole("status", { name: "address" }).textContent;
const rows = () =>
  Array.from(document.querySelectorAll('#sidebar-agents-list a[href^="/acme/agents/"]')).map((a) =>
    a.getAttribute("aria-label"),
  );

beforeEach(() => localStorage.clear());

describe("an agent's mark", () => {
  const facts = (decisions: Decision[], runs: Run[]) => agentFacts(decisions, runs, "u1");

  it("needs me while a question of it waits open on me, above its work", () => {
    expect(agentMark(ada, facts([ask("d1", "a1")], [run("r1", "a1", "running")]))).toEqual({ kind: "needs" });
    // Answered, or asked of someone else: nothing waits on me.
    expect(agentMark(ada, facts([ask("d1", "a1", { state: "answered" } as Partial<Decision>)], []))).toBeNull();
    expect(agentMark(ada, facts([ask("d1", "a1", { asked_id: "u2" })], []))).toBeNull();
  });

  it("is working while runs of it are claimed or running, with how many", () => {
    const runs = [run("r1", "a1", "running"), run("r2", "a1", "claimed"), run("r3", "a1", "requested")];
    expect(agentMark(ada, facts([], runs))).toEqual({ kind: "working", runs: 2 });
    expect(agentMark(ada, facts([], [run("r4", "a1", "done")]))).toBeNull();
  });

  it("cannot run with no program chosen; otherwise nothing", () => {
    expect(agentMark(cid, facts([], []))).toEqual({ kind: "cannot" });
    expect(agentMark(bob, facts([], []))).toBeNull();
  });

  it("puts agents turned on first, the suspended apart, and leaves out the removed and people", () => {
    const { on, off } = splitAgents([eve, dex, me, cid, bob, ada]);
    expect(on.map((a) => a.name)).toEqual(["Ada", "Bob", "Cid"]);
    expect(off.map((a) => a.name)).toEqual(["Dex"]);
  });
});

describe("the sidebar's Agents", () => {
  it("lists the agents turned on by name, each with one mark, said in its name", () => {
    show({
      decisions: [ask("d1", "a1")],
      runs: [run("r1", "a1", "running"), run("r2", "a2", "running"), run("r3", "a2", "claimed")],
    });
    expect(rows()).toEqual(["Ada, Needs you", "Bob, 2 runs", "Cid, No program"]);
    expect(screen.getByRole("link", { name: "Ada, Needs you" })).toHaveTextContent(/Needs you$/);
  });

  it("says Working for one run", () => {
    show({ runs: [run("r1", "a2", "running")] });
    expect(rows()).toContain("Bob, Working");
  });

  it("opens an agent's own page from its row, and the Agents page from its heading", async () => {
    show();
    await userEvent.click(screen.getByRole("link", { name: "Ada" }));
    expect(address()).toBe("/acme/agents/ada");
    await userEvent.click(screen.getByRole("link", { name: "Agents" }));
    expect(address()).toBe("/acme/agents");
  });

  it("shows the suspended behind Show all, and hides them again", async () => {
    show();
    expect(rows()).not.toContain("Dex");
    await userEvent.click(screen.getByRole("button", { name: "Show all (1 suspended)" }));
    expect(rows()).toContain("Dex");
    // A suspended agent cannot be written to: no "+" for it.
    expect(screen.queryByRole("link", { name: "New chat with Dex" })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Show those turned on" }));
    expect(rows()).not.toContain("Dex");
  });

  it("folds the list away and keeps it so", async () => {
    show();
    const fold = screen.getByRole("button", { name: "Hide the agents" });
    expect(fold).toHaveAttribute("aria-expanded", "true");
    await userEvent.click(fold);
    expect(rows()).toEqual([]);
    expect(readKept("quadit.sidebar.agents.folded", false)).toBe(true);
    show();
    expect(rows()).toEqual([]);
    const unfold = screen.getByRole("button", { name: "Show the agents" });
    expect(unfold).toHaveAttribute("aria-expanded", "false");
    await userEvent.click(unfold);
    expect(rows()).toContain("Ada");
  });

  it("starts a new chat with the agent in the project of my last chat with it, else New chat's own", async () => {
    const chat = (id: string, project: string, agentId: string, activity: number) =>
      ({ id, key: id, project_id: project, agent_id: agentId, created_by: "u1", activity_seq: activity }) as Chat;
    show({ chats: [chat("C-1", "p1", "a1", 3), chat("C-2", "p2", "a1", 7), chat("C-3", "p1", "a2", 9)] });
    await userEvent.click(screen.getByRole("link", { name: "New chat with Ada" }));
    expect(address()).toBe("/acme/chats/new?agent=ada&project=ARC");
    show();
    await userEvent.click(screen.getByRole("link", { name: "New chat with Ada" }));
    expect(address()).toBe("/acme/chats/new?agent=ada");
  });

  it("folded to icons, keeps only the way to the Agents page", () => {
    show({}, true);
    expect(rows()).toEqual([]);
    expect(within(document.body).getByRole("link", { name: "Agents" })).toHaveAttribute("href", "/acme/agents");
  });
});
