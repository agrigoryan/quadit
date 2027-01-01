// @vitest-environment jsdom
// An agent's own page (insights/agents/agent-page.tsx): the questions it
// asks of the reader, answered there; what it works on, with Stop; what is
// queued and why; what it finished last; the way to its tasks in each
// project; turning it off for an admin, and its settings.

import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { clearStore, loadBootstrap, useStore } from "@/data/store";
import { lastFinished } from "@/insights/agents/run-sections";
import { AgentPage } from "@/insights/agents/agent-page";
import { WithQuery } from "@/test/query";
import type { Decision, Member, Message, Notification, Task, User, Workspace } from "@/types/core";
import type { Run } from "@/types/runs";
import { TooltipProvider } from "@/ui/tooltip";

beforeAll(() => {
  Element.prototype.scrollIntoView = vi.fn();
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

const mia = { user_id: "u1", role: "member", name: "Mia", kind: "person", handle: "mia" } as Member;
const boss = { ...mia, role: "admin" } as Member;
const ada = { user_id: "a1", role: "member", name: "Ada", kind: "agent", handle: "ada", program: "claude" } as Member;

const task = (n: number, status: string, over: Partial<Task> = {}): Task =>
  ({
    id: `t${n}`,
    thread_id: `th-t${n}`,
    key: `SVA-${n}`,
    number: n,
    title: `Task ${n}`,
    project_id: "p1",
    status_id: status,
    assignee_id: "a1",
    ...over,
  }) as Task;

const run = (id: string, thread: string, state: Run["state"], over: Partial<Run> = {}): Run =>
  ({
    id,
    agent_id: "a1",
    asked_by: "u1",
    thread_id: thread,
    state,
    requested_at: 1,
    ...(state === "requested" ? {} : { claimed_at: 1 }),
    ...over,
  }) as Run;

const question = (over: Partial<Decision> = {}): Decision =>
  ({
    id: "d1",
    thread_id: "th-t2",
    kind: "choice",
    state: "open",
    question: "Which boss?",
    created_by: "a1",
    asked_id: "u1",
    created_at: 1,
    options: [
      { id: "o1", decision_id: "d1", label: "The dragon", rank: "a" },
      { id: "o2", decision_id: "d1", label: "The giant", rank: "b" },
    ],
    ...over,
  }) as Decision;

/** The page's parts, by name, in order. */
const parts = () => screen.getAllByRole("region").map((part) => part.getAttribute("aria-label"));

/** Answers the reads the page makes, and keeps the changes it sends. */
function server(answers: Record<string, unknown> = {}) {
  const sent: { type: string; args: Record<string, unknown> }[] = [];
  vi.spyOn(api, "get").mockImplementation((path: string) => {
    const found = Object.entries(answers).find(([part]) => path.includes(part));
    return found ? Promise.resolve(found[1]) : new Promise(() => {});
  });
  vi.spyOn(api, "post").mockImplementation((_path: string, body?: unknown) => {
    const { changes } = body as { changes: { type: string; args: Record<string, unknown> }[] };
    sent.push(...changes.map(({ type, args }) => ({ type, args })));
    return Promise.resolve({ results: changes.map(() => ({})) });
  });
  return sent;
}

function show(
  me: Member = mia,
  over: {
    runs?: Run[];
    agent?: Member;
    decisions?: Decision[];
    messages?: Message[];
    notifications?: Notification[];
  } = {},
) {
  cleanup();
  clearStore();
  loadBootstrap("acme", {
    seq: 10,
    me,
    user: { id: me.user_id } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    projects: [
      { id: "p1", key: "SVA", name: "Samurai vs Aliens", rank: "a" },
      { id: "p2", key: "ARC", name: "Arcade", rank: "b" },
    ],
    statuses: [
      { id: "s1", project_id: "p1", name: "Todo", category: "unstarted", rank: "a" },
      { id: "s2", project_id: "p1", name: "Done", category: "done", rank: "b" },
    ],
    members: [me, over.agent ?? ada],
    tasks: [
      task(1, "s2"),
      task(2, "s1"),
      task(3, "s1", { assignee_id: "u1" }),
      task(4, "s1"),
      task(5, "s1", { project_id: "p2", key: "ARC-5" }),
    ],
    runs: over.runs ?? [],
    decisions: over.decisions ?? [],
    messages: over.messages ?? [],
    notifications: over.notifications ?? [],
  });
  render(
    <MemoryRouter initialEntries={["/acme/agents/ada"]}>
      <WithQuery>
        <TooltipProvider>
          <Routes>
            <Route path="/:ws/agents/:handle" element={<AgentPage />} />
          </Routes>
        </TooltipProvider>
      </WithQuery>
    </MemoryRouter>,
  );
}

afterEach(async () => {
  await clearOutbox();
  vi.restoreAllMocks();
  localStorage.clear();
});

describe("an agent's page", () => {
  it("puts the questions asked of the reader first, in full, and answers them there", async () => {
    const sent = server();
    show(mia, { decisions: [question(), question({ id: "d2", asked_id: "u9", question: "Not mine?" })] });
    expect(parts().slice(0, 2)).toEqual(["Needs you", "Working now"]);
    const needs = screen.getByRole("region", { name: "Needs you" });
    expect(within(needs).getByRole("link", { name: /SVA-2 *Task 2/ })).toHaveAttribute("href", "/acme/task/SVA-2");
    expect(within(needs).queryByText("Not mine?")).toBeNull();
    await userEvent.click(within(needs).getAllByRole("button", { name: /^This one$/ })[0] as HTMLElement);
    await waitFor(() => expect(sent).toContainEqual({ type: "decision.pick", args: { id: "d1", option: "o1" } }));
    expect(screen.queryByRole("region", { name: "Needs you" })).toBeNull();
  });

  it("asks back with a comment on the question, which stays", async () => {
    const sent = server();
    show(mia, { decisions: [question()] });
    await userEvent.click(screen.getByRole("button", { name: "Ask back" }));
    await userEvent.type(
      screen.getByRole("textbox", { name: "Ask @ada something first. The question stays open." }),
      "How big is it?",
    );
    await userEvent.click(screen.getByRole("button", { name: "Send comment" }));
    await waitFor(() => expect(sent.map((change) => change.type)).toEqual(["message.create"]));
    expect(sent[0]?.args).toMatchObject({ decision: "d1", body: "How big is it?" });
    expect(screen.getByRole("region", { name: "Needs you" })).toHaveTextContent("How big is it?");
  });

  it("keeps what is being written about an option when something is said on another", async () => {
    server();
    const said = (id: string, option: string, at: number) =>
      ({
        id,
        thread_id: "th-t2",
        decision_id: "d1",
        option_id: option,
        author_id: "a1",
        body: id,
        created_at: at,
      }) as Message;
    show(mia, { decisions: [question()], messages: [said("m1", "o1", 2)] });
    const box = screen.getByRole("textbox", { name: "Comment on The dragon…" });
    await userEvent.type(box, "Does it");
    act(() =>
      useStore.setState((s) => ({
        collections: { ...s.collections, messages: { ...s.collections.messages, m2: said("m2", "o2", 3) } },
      })),
    );
    expect(screen.getByRole("textbox", { name: "Comment on The dragon…" })).toHaveValue("Does it");
  });

  it("says that work may be stuck, to stop it or let it work on", async () => {
    const quiet = run("r1", "th-t2", "running", { claimed_at: 1, quiet_since: Date.now() - 25 * 60_000 });
    const told = {
      id: "n1",
      user_id: "u1",
      type: "quiet",
      entity_id: "r1",
      actor_id: "a1",
      thread_id: "th-t2",
      created_at: 2,
    } as Notification;
    const sent = server();
    show(mia, { runs: [quiet], notifications: [told] });
    const needs = screen.getByRole("region", { name: "Needs you" });
    expect(needs).toHaveTextContent(/SVA-2.*Nothing from @ada for 25\s?m/);
    await userEvent.click(within(needs).getByRole("button", { name: /^Stop/ }));
    await waitFor(() => expect(sent).toContainEqual({ type: "run.stop", args: { id: "r1" } }));
    await userEvent.click(within(needs).getByRole("button", { name: "Keep waiting" }));
    await waitFor(() =>
      expect(sent).toContainEqual({ type: "notification.read", args: { ids: ["n1"], archive: true } }),
    );
    expect(screen.queryByRole("region", { name: "Needs you" })).toBeNull();
  });

  describe("work cut short that waits", () => {
    const cut = run("r1", "th-t2", "failed", { reason: "interrupted", ended_at: 2 });
    const told = {
      id: "n1",
      user_id: "u1",
      type: "interrupted",
      entity_id: "r1",
      actor_id: "a1",
      thread_id: "th-t2",
      created_at: 2,
    } as Notification;
    const needs = () => screen.getByRole("region", { name: "Needs you" });

    it("is continued from the page, and told there alone", async () => {
      const sent = server({
        "/events": { events: [], more: null },
        "/tasks/t2": {
          task: task(2, "s1"),
          messages: [],
          attachments: [],
          runs: [run("r1", "th-t2", "failed", { reason: "interrupted", ended_at: 2 })],
          retryable: ["r1"],
        },
      });
      show(mia, { runs: [cut], notifications: [told] });
      expect(needs()).toHaveTextContent(/SVA-2.*@ada was interrupted before it finished\./);
      expect(screen.queryByRole("region", { name: "Recently finished" })).toBeNull();
      await userEvent.click(await within(needs()).findByRole("button", { name: "Continue" }));
      await waitFor(() => expect(sent).toContainEqual({ type: "run.retry", args: { id: "r1" } }));
    });

    it("is told apart from agents that went in circles, which go on the same way", async () => {
      const circling = run("r1", "th-t2", "not_started", { reason: "circles", ended_at: 2 });
      const sent = server({
        "/events": { events: [], more: null },
        "/tasks/t2": { task: task(2, "s1"), messages: [], attachments: [], runs: [circling], retryable: ["r1"] },
      });
      show(mia, { runs: [circling], notifications: [{ ...told, type: "circles" }] });
      expect(needs()).toHaveTextContent(/Agents kept starting each other over and over/);
      await userEvent.click(await within(needs()).findByRole("button", { name: "Continue" }));
      await waitFor(() => expect(sent).toContainEqual({ type: "run.retry", args: { id: "r1" } }));
    });

    it("offers no Continue the server did not say, and may be left", async () => {
      const sent = server();
      show(mia, { runs: [cut], notifications: [told] });
      expect(within(needs()).queryByRole("button", { name: "Continue" })).toBeNull();
      await userEvent.click(within(needs()).getByRole("button", { name: "Leave it" }));
      await waitFor(() =>
        expect(sent).toContainEqual({ type: "notification.read", args: { ids: ["n1"], archive: true } }),
      );
      expect(screen.queryByRole("region", { name: "Needs you" })).toBeNull();
      expect(screen.getByRole("region", { name: "Recently finished" })).toHaveTextContent("Interrupted");
    });
  });

  it("opens on what it works on when nothing needs the reader, each with its Stop", () => {
    server();
    show(mia, { runs: [run("r1", "th-t2", "running"), run("r2", "th-t4", "done", { ended_at: 2 })] });
    expect(parts()).toEqual(["Working now", "Recently finished", "All its tasks"]);
    const working = screen.getByRole("region", { name: "Working now" });
    expect(within(working).getByRole("link", { name: /SVA-2/ })).toBeTruthy();
    expect(within(working).getAllByRole("button", { name: /Stop/ })).toHaveLength(1);
  });

  it("says it works on nothing, and why what is queued waits", async () => {
    server({ "/agents": { agents: [], waits_for: { r1: { reason: "paused" } } } });
    show(mia, { runs: [run("r1", "th-t2", "requested")] });
    const next = await screen.findByRole("region", { name: "Up next" });
    expect(within(next).getByText("Agents are paused.")).toBeTruthy();
    expect(screen.getByRole("region", { name: "Working now" })).toHaveTextContent("Not working on anything right now.");
  });

  it("works on what was just asked for once nothing is known to keep it", async () => {
    server({ "/agents": { agents: [], waits_for: { r1: { reason: "" } } } });
    show(mia, { runs: [run("r1", "th-t2", "requested")] });
    const working = screen.getByRole("region", { name: "Working now" });
    expect(await within(working).findByRole("link", { name: /SVA-2/ })).toBeTruthy();
    expect(screen.queryByRole("region", { name: "Up next" })).toBeNull();
  });

  it("says in a line what came of each, and why one failed", () => {
    server();
    show(mia, {
      runs: [
        run("r1", "th-t2", "done", { ended_at: 2, summary: "\n**The boss** is drawn.\nMore." }),
        run("r2", "th-t4", "failed", { ended_at: 3, reason: "idle" }),
      ],
    });
    const finished = screen.getByRole("region", { name: "Recently finished" });
    const [failed, done] = within(finished).getAllByRole("listitem");
    expect(failed).toHaveTextContent(/SVA-4.*did nothing for too long/);
    expect(done).toHaveTextContent(/SVA-2.*The boss is drawn\./);
    expect(done).not.toHaveTextContent("More.");
  });

  it("links to its tasks in each project it has some in, with how many are open", () => {
    server();
    show();
    const tasks = screen.getByRole("region", { name: "All its tasks" });
    const links = within(tasks).getAllByRole("link");
    expect(links.map((a) => [a.getAttribute("href"), a.textContent])).toEqual([
      ["/acme/p/SVA/tasks?assignee=@ada", expect.stringContaining("2 open")],
      ["/acme/p/ARC/tasks?assignee=@ada", expect.stringContaining("open")],
    ]);
  });

  it("lets an admin turn it off, asking first, and on again; its settings are a link", async () => {
    const sent = server();
    show(boss);
    expect(screen.getByRole("link", { name: "Settings" })).toHaveAttribute("href", "/acme/settings/agents/ada");
    await userEvent.click(screen.getByRole("button", { name: "Suspend agent" }));
    await userEvent.click(await screen.findByRole("button", { name: "Suspend" }));
    await waitFor(() => expect(sent).toContainEqual({ type: "member.update", args: { id: "a1", suspended: true } }));
    show(boss, { agent: { ...ada, suspended_at: 5 } });
    await userEvent.click(screen.getByRole("button", { name: "Lift suspension" }));
    await waitFor(() => expect(sent).toContainEqual({ type: "member.update", args: { id: "a1", suspended: false } }));
  });

  it("offers turning it off to no one but an admin", () => {
    show(mia);
    expect(screen.queryByRole("button", { name: "Suspend agent" })).toBeNull();
  });

  it("is not found for a handle no agent has", () => {
    show(mia, { agent: { ...ada, handle: "bob" } });
    expect(screen.queryByRole("heading", { name: /^Ada/ })).toBeNull();
  });
});

describe("what it finished last", () => {
  it("is the last run of each task, five at most, none told elsewhere", () => {
    const ended = (id: string, thread: string, at: number, over: Partial<Run> = {}) =>
      run(id, thread, "done", { ended_at: at, ...over });
    const runs = [
      ended("old", "a", 1),
      ended("new", "a", 9),
      ended("asks", "b", 8),
      ended("busy", "c", 7),
      run("now", "c", "running"),
      ended("moot", "d", 6, { state: "not_started", reason: "no_longer_asked" }),
      ...["e", "f", "g", "h", "i"].map((thread, i) => ended(thread, thread, 5 - i)),
    ];
    expect(lastFinished(runs, new Set(["b"])).map((r) => r.id)).toEqual(["new", "e", "f", "g", "h"]);
    // One that went wrong on a thread that asks is told, with what to do.
    expect(lastFinished([run("bad", "b", "failed", { ended_at: 9 })], new Set(["b"])).map((r) => r.id)).toEqual([
      "bad",
    ]);
  });
});
