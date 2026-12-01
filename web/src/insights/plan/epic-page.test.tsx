// @vitest-environment jsdom
// An epic's page (plan/epic-page.tsx): its priority is picked, its
// description and its milestones' are written in place with the @ menu a
// task's description has, the next milestone is
// marked, links and pages are put on it as resources, and it is talked
// about in comments among its history.

import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { clearStore, loadBootstrap } from "@/data/store";
import type { Comment, Epic, FeedEvent, Member, Milestone, Task, TaskLink, User, Workspace } from "@/types/core";
import { EpicPage } from "@/insights/plan/epic-page";
import { WithQuery } from "@/test/query";
import { TooltipProvider } from "@/ui/tooltip";

type Sent = { type: string; args: Record<string, unknown> };
let sent: Sent[] = [];
/** What the epic's reads answer: its rows as stored, and its history. */
let raw: { comments: Comment[]; links: TaskLink[] };
let history: FeedEvent[];

const EPIC: Epic = {
  id: "e1",
  project_id: "p1",
  name: "Launch",
  state: "active",
  priority: 0,
  rank: "a",
  created_by: "u1",
  created_at: 0,
  updated_at: 0,
  updated_seq: 1,
};

const milestone = (id: string, name: string, target_on: string | undefined, rank: string): Milestone => ({
  id,
  epic_id: "e1",
  name,
  target_on,
  rank,
  created_at: 0,
  updated_seq: 1,
});

const task = (id: string, milestone_id: string, status_id: string): Task =>
  ({
    id,
    key: `SVA-${id}`,
    project_id: "p1",
    title: `Task ${id}`,
    status_id,
    epic_id: "e1",
    milestone_id,
    rank: id,
    created_at: 0,
    updated_at: 0,
  }) as Task;

beforeAll(() => {
  // A picker keeps its highlight in view; jsdom scrolls nothing.
  Element.prototype.scrollIntoView = vi.fn();
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

beforeEach(() => {
  vi.useFakeTimers({ now: new Date(2026, 11, 1, 12), toFake: ["Date"] });
  sent = [];
  vi.spyOn(api, "post").mockImplementation((_path: string, body?: unknown) => {
    const changes = (body as { changes: Sent[] }).changes;
    sent.push(...changes.map(({ type, args }) => ({ type, args })));
    return Promise.resolve({ results: changes.map(() => ({})) });
  });
  raw = { comments: [], links: [] };
  history = [];
  vi.spyOn(api, "get").mockImplementation((path: string) => {
    if (path.endsWith("/epics/e1?raw=1")) return Promise.resolve({ epic: EPIC, ...raw, attachments: [] });
    if (path.includes("/epics/e1/activity")) return Promise.resolve({ events: history, more: false });
    // The chart is not looked at here.
    return new Promise(() => {});
  });
});

afterEach(async () => {
  vi.useRealTimers();
  await clearOutbox();
  vi.restoreAllMocks();
});

/** The page, once its comments and history have come. */
async function showLoaded() {
  show();
  await screen.findByText("Nothing has happened here yet.");
}

function show(milestones: Milestone[] = [], tasks: Task[] = []) {
  const me = { user_id: "u1", role: "owner", name: "Me", kind: "person", handle: "me" } as Member;
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    members: [me],
    projects: [{ id: "p1", key: "SVA", name: "Live", rank: "a" }],
    statuses: [
      { id: "s-todo", project_id: "p1", name: "Todo", category: "unstarted", rank: "a" },
      { id: "s-done", project_id: "p1", name: "Done", category: "done", rank: "b" },
    ],
    epics: [EPIC],
    milestones,
    tasks,
    docs: [{ id: "d1", project_id: "p1", title: "Launch spec", kind: "page", created_at: 0, updated_at: 0 }],
  });
  render(
    <MemoryRouter initialEntries={["/acme/p/SVA/epics/e1"]}>
      <TooltipProvider>
        <Routes>
          <Route path="/:ws/p/:key/epics/:id" element={<EpicPage />} />
        </Routes>
      </TooltipProvider>
    </MemoryRouter>,
    { wrapper: WithQuery },
  );
}

describe("a milestone's description", () => {
  it("is written in place from the milestone's heading and sent", async () => {
    show([milestone("m1", "Beta", "2026-12-10", "a")]);
    fireEvent.click(screen.getByRole("button", { name: "Add a description to Beta" }));
    fireEvent.change(screen.getByRole("textbox", { name: "Description of Beta" }), {
      target: { value: "Ready for the first ten users" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toEqual({
      type: "milestone.update",
      args: { id: "m1", description: "Ready for the first ten users" },
    });
    expect(screen.getByText("Ready for the first ten users")).toBeInTheDocument();
  });

  it("is shown under its heading, and Escape leaves it as it was", () => {
    show([{ ...milestone("m1", "Beta", "2026-12-10", "a"), description: "First ten users" }]);
    const group = screen.getByRole("region", { name: "Beta" });
    fireEvent.click(within(group).getByRole("button", { name: "Edit the description of Beta" }));
    const box = screen.getByRole("textbox", { name: "Description of Beta" });
    fireEvent.change(box, { target: { value: "Something else" } });
    fireEvent.keyDown(box, { key: "Escape" });
    expect(within(group).getByText("First ten users")).toBeInTheDocument();
    expect(sent).toHaveLength(0);
  });
});

describe("an epic's and a milestone's description", () => {
  it("offers the people, the tasks and the pages after @, and Cmd+Enter saves what is picked", async () => {
    show([], [task("7", "", "s-todo")]);
    await userEvent.click(screen.getByRole("button", { name: "Add a description…" }));
    const box = screen.getByRole("textbox", { name: "Description" });
    await userEvent.type(box, "@");
    expect(screen.getByRole("option", { name: /Me/ })).toBeInTheDocument();
    expect(screen.getByRole("option", { name: /Task 7/ })).toBeInTheDocument();
    expect(screen.getByRole("option", { name: /Launch spec/ })).toBeInTheDocument();
    await userEvent.type(box, "laun{Enter}first");
    expect(box).toHaveValue("[Launch spec](doc:d1) first");
    fireEvent.keyDown(box, { key: "Enter", metaKey: true, ctrlKey: true });
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toEqual({ type: "epic.update", args: { id: "e1", description: "[Launch spec](doc:d1) first" } });
  });

  it("offers the pages after [[ in a milestone's, and Escape closes the list before the box", async () => {
    show([milestone("m1", "Beta", "2026-12-10", "a")]);
    await userEvent.click(screen.getByRole("button", { name: "Add a description to Beta" }));
    const box = screen.getByRole("textbox", { name: "Description of Beta" });
    await userEvent.type(box, "See [[[[spec");
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual(["Launch specLive"]);
    fireEvent.keyDown(box, { key: "Escape" });
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(box).toBeInTheDocument();
    fireEvent.keyDown(box, { key: "Escape" });
    expect(screen.queryByRole("textbox", { name: "Description of Beta" })).toBeNull();
    expect(sent).toHaveLength(0);
  });
});

describe("the next milestone", () => {
  it("is the first by date, from today on, whose tasks are not all done", () => {
    show(
      [
        milestone("m0", "Alpha", "2026-11-20", "a"),
        milestone("m1", "Beta", "2026-12-05", "b"),
        milestone("m2", "Gamma", "2026-12-12", "c"),
        milestone("m3", "Launch day", "2026-12-20", "d"),
      ],
      [task("1", "m0", "s-todo"), task("2", "m1", "s-done"), task("3", "m2", "s-todo")],
    );
    expect(within(screen.getByRole("region", { name: "Gamma" })).getByText("Next")).toBeInTheDocument();
    for (const name of ["Alpha", "Beta", "Launch day"])
      expect(within(screen.getByRole("region", { name })).queryByText("Next")).toBeNull();
  });
});

describe("the epic's priority", () => {
  it("is picked beside its state and sent", async () => {
    show();
    fireEvent.click(screen.getByRole("button", { name: "Priority" }));
    fireEvent.click(screen.getByRole("option", { name: "High" }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toEqual({ type: "epic.update", args: { id: "e1", priority: 2 } });
  });
});

describe("the epic's resources", () => {
  it("take a web address with a title of its own", async () => {
    await showLoaded();
    fireEvent.click(screen.getByRole("button", { name: "Add link" }));
    fireEvent.change(screen.getByRole("textbox", { name: "Address" }), { target: { value: "example.com/spec" } });
    fireEvent.change(screen.getByRole("textbox", { name: "Name" }), { target: { value: "The spec" } });
    fireEvent.click(screen.getByRole("button", { name: "Add" }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]?.type).toBe("link.set");
    expect(sent[0]?.args).toMatchObject({
      epic: "e1",
      kind: "url",
      url: "https://example.com/spec",
      title: "The spec",
    });
    expect(screen.getByRole("link", { name: "The spec" })).toHaveAttribute("href", "https://example.com/spec");
  });

  it("take a page, and show the ones it has, each with a way to take it off", async () => {
    raw.links = [
      { id: "l1", task_id: "", epic_id: "e1", kind: "doc", ref: "d1" } as TaskLink,
      { id: "l2", task_id: "", epic_id: "e1", kind: "url", url: "https://figma.com/x", title: "Designs" } as TaskLink,
    ];
    show();
    const resources = await screen.findByRole("region", { name: "Resources" });
    await waitFor(() => expect(within(resources).getByRole("link", { name: "Launch spec" })).toBeInTheDocument());
    expect(within(resources).getByRole("link", { name: "Designs" })).toBeInTheDocument();
    fireEvent.click(within(resources).getByRole("button", { name: "Remove the link Designs" }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toEqual({ type: "link.remove", args: { id: "l2" } });
  });
});

describe("the epic's activity", () => {
  const comment = (over: Partial<Comment>): Comment => ({
    id: "c1",
    epic_id: "e1",
    subject_type: "epic",
    subject_id: "e1",
    kind: "comment",
    author_id: "u1",
    body: "Can we ship the beta before the holidays?",
    created_at: 2,
    created_seq: 20,
    updated_seq: 20,
    ...over,
  });
  const event = (seq: number, type: string, data: FeedEvent["data"], entity_id = "e1"): FeedEvent => ({
    seq,
    at: seq * 3_600_000,
    actor_id: "u1",
    change_id: `ch${seq}`,
    type,
    entity_type: type.split(".")[0] ?? "",
    entity_id,
    scope_type: "epic",
    scope_id: "e1",
    data,
  });

  it("says what changed in words, with the comments in their place", async () => {
    raw.comments = [comment({})];
    history = [
      event(30, "milestone.created", { row: { name: "Beta", target_on: "2026-12-10" } }, "m1"),
      event(10, "epic.updated", { changes: { state: { from: "planned", to: "active" } } }),
    ];
    show();
    const activity = screen.getByRole("region", { name: "Activity" });
    await waitFor(() => expect(within(activity).getByText(/set the state to Active/)).toBeInTheDocument());
    const lines = within(activity)
      .getAllByRole("listitem")
      .map((li) => li.textContent ?? "");
    expect(lines[0]).toMatch(/set the state to Active/);
    expect(lines[1]).toMatch(/Can we ship the beta/);
    expect(lines[2]).toMatch(/added the milestone Beta, on Dec 10/);
  });

  it("says its comments could not be read, with a way to try again, rather than show the changes alone", async () => {
    history = [event(10, "epic.created", {})];
    const get = vi.mocked(api.get);
    const served = get.getMockImplementation();
    let fail = true;
    get.mockImplementation((path: string, signal?: AbortSignal) =>
      fail && path.endsWith("?raw=1")
        ? Promise.reject(new Error("The server is down"))
        : (served?.(path, signal) ?? new Promise(() => {})),
    );
    show();
    const activity = screen.getByRole("region", { name: "Activity" });
    const retry = await within(activity).findByRole("button", { name: "Try again" });
    expect(within(activity).queryByText(/created this epic/)).toBeNull();
    fail = false;
    fireEvent.click(retry);
    expect(await within(activity).findByText(/created this epic/)).toBeInTheDocument();
  });

  it("takes a comment on the epic and shows it at once", async () => {
    await showLoaded();
    const box = screen.getByRole("textbox", { name: "Leave a comment…" });
    fireEvent.focus(box);
    fireEvent.change(box, { target: { value: "Design review is on Thursday" } });
    fireEvent.click(screen.getByRole("button", { name: "Comment" }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]?.type).toBe("comment.create");
    expect(sent[0]?.args).toMatchObject({ epic: "e1", body: "Design review is on Thursday" });
    expect(sent[0]?.args).not.toHaveProperty("task");
    expect(await screen.findByText("Design review is on Thursday")).toBeInTheDocument();
  });

  it("takes a reply in the comment's thread", async () => {
    raw.comments = [comment({})];
    show();
    const thread = await screen.findByRole("article");
    fireEvent.click(within(thread).getByRole("button", { name: "Reply" }));
    fireEvent.change(within(thread).getByRole("textbox", { name: "Reply…" }), {
      target: { value: "Yes, on the 18th" },
    });
    fireEvent.click(within(thread).getAllByRole("button", { name: "Reply" }).at(-1) as HTMLElement);
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]?.args).toMatchObject({ epic: "e1", parent: "c1", body: "Yes, on the 18th" });
  });
});
