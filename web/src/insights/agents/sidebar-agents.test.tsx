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
import { agentMark, splitAgents, workingRuns } from "@/insights/agents/agent-marks";
import { needsOf } from "@/insights/agents/needs";
import { SidebarAgents } from "@/insights/agents/sidebar-agents";
import { readKept } from "@/lib/kept";
import type { Chat } from "@/types/chats";
import type { Decision, Member, Notification, Project, Task, User, Workspace } from "@/types/core";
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
  ({ id, created_by: from, asked_id: "u1", state: "open", kind: "question", thread_id: "th-t1", ...over }) as Decision;

const task = { id: "t1", key: "SVA-1", thread_id: "th-t1", project_id: "p1", title: "The boss" } as Task;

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
    tasks: [task],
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
    [a.querySelector(".truncate")?.textContent, a.querySelector('[role="img"]')?.getAttribute("aria-label")]
      .filter(Boolean)
      .join(": "),
  );

beforeEach(() => localStorage.clear());

describe("an agent's mark", () => {
  const facts = (
    decisions: Decision[],
    runs: Run[],
    tasks: Task[] = [task],
    inbox: Notification[] = [],
    done = false,
  ) => ({
    needs: needsOf(
      "u1",
      Object.fromEntries(decisions.map((d) => [d.thread_id, decisions.filter((o) => o.thread_id === d.thread_id)])),
      Object.fromEntries(tasks.map((row) => [row.id, row])),
      {},
      inbox,
      () => !done,
    ),
    working: workingRuns(runs),
  });

  it("needs me while a question of it waits open on me, above its work", () => {
    expect(agentMark(ada, facts([ask("d1", "a1")], [run("r1", "a1", "running")]))).toEqual({
      kind: "needs",
      things: 1,
    });
    expect(agentMark(ada, facts([ask("d1", "a1"), ask("d2", "a1")], []))).toEqual({ kind: "needs", things: 2 });
    // A task of it handed back counts too; one that waits on someone else does not.
    const back = (waiting_on_id: string) => ({ ...task, assignee_id: "a1", waiting_on_id }) as Task;
    expect(agentMark(ada, facts([], [], [back("u1")]))).toEqual({ kind: "needs", things: 1 });
    expect(agentMark(ada, facts([], [], [back("u2")]))).toBeNull();
    // With a question open on it, the question is the one thing.
    expect(agentMark(ada, facts([ask("d1", "a1")], [], [back("u1")]))).toEqual({ kind: "needs", things: 1 });
    // Asked of someone else, or on a task that is gone: nothing waits on me.
    expect(agentMark(ada, facts([ask("d1", "a1", { asked_id: "u2" })], []))).toBeNull();
    expect(agentMark(ada, facts([ask("d1", "a1")], [], []))).toBeNull();
  });

  it("needs me while its work was cut short and waits, on a task still open", () => {
    const cut = { ...run("r1", "a1", "failed"), thread_id: "th-t1", reason: "interrupted" } as Run;
    const told = {
      id: "n1",
      user_id: "u1",
      type: "interrupted",
      entity_id: "r1",
      actor_id: "a1",
      thread_id: "th-t1",
      created_at: 1,
    } as Notification;
    expect(agentMark(ada, facts([], [cut], [task], [told]))).toEqual({ kind: "needs", things: 1 });
    // Taken back as the agent works there again, or left by the reader; or the task was done otherwise.
    expect(agentMark(ada, facts([], [cut], [task], [{ ...told, archived_at: 2 }]))).toBeNull();
    expect(agentMark(ada, facts([], [cut], [task], [told], true))).toBeNull();
    expect(agentMark(ada, facts([], [cut], [], [told]))).toBeNull();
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
  it("lists the agents turned on by name, each with one mark that says what it is", () => {
    show({
      decisions: [ask("d1", "a1")],
      runs: [run("r1", "a1", "running"), run("r2", "a2", "running"), run("r3", "a2", "claimed")],
    });
    // Two at once: the number stands beside the mark.
    expect(rows()).toEqual([
      "Ada: Needs you",
      "Bob: Working on 2 at once",
      "Cid: No program chosen, so it cannot work",
    ]);
    expect(screen.getByRole("img", { name: "Working on 2 at once" })).toHaveTextContent("2");
    expect(screen.getByRole("img", { name: "Needs you" })).toHaveTextContent("");
  });

  it("says Working for one run", () => {
    show({ runs: [run("r1", "a2", "running")] });
    expect(rows()).toContain("Bob: Working");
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

  it("folded to icons, keeps only the way to the Agents page", () => {
    show({}, true);
    expect(rows()).toEqual([]);
    expect(within(document.body).getByRole("link", { name: "Agents" })).toHaveAttribute("href", "/acme/agents");
  });
});
