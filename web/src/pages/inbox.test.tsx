// @vitest-environment jsdom
// The inbox (pages/inbox.tsx) in its two tabs: Needs you, what was meant for
// me, first and shown at the start; Updates, what I hear of as a follower.
// Each tab has its unread count and its own Mark all read; an empty Needs
// you says so and leads to the updates that wait; the tab last shown is
// kept for the browser tab's session.

import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { WithQuery } from "@/test/query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { clearStore, loadBootstrap } from "@/data/store";
import { InboxPage } from "@/pages/inbox";
import type { Epic, Member, Notification, User, Workspace } from "@/types/core";
import type { Doc } from "@/types/docs";
import { TooltipProvider } from "@/ui/tooltip";

type Sent = { type: string; args: Record<string, unknown> };
let sent: Sent[] = [];

const me = { user_id: "u1", role: "member", name: "Me", kind: "person", handle: "me" } as Member;
const bea = { user_id: "u2", role: "member", name: "Bea", kind: "person", handle: "bea" } as Member;

const item = (id: string, over: Partial<Notification>): Notification => ({
  id,
  user_id: "u1",
  seq: Number(id.slice(1)),
  type: "comment",
  actor_id: "u2",
  created_at: 1,
  title: `SVA-${id.slice(1)} Task ${id}`,
  // On the thread of a task of its number (taskOf).
  thread_id: `th-${id}`,
  ...over,
});

/** The task an item of the default thread is on: SVA-<n>, held in the copy. */
const taskOf = (n: Notification) => ({
  id: `t-${n.id}`,
  thread_id: n.thread_id,
  project_id: "p1",
  number: Number(n.id.slice(1)),
  key: `SVA-${n.id.slice(1)}`,
  title: `Task ${n.id}`,
  status_id: "s1",
  priority: 0,
  rank: "a",
  created_by: "u2",
  created_at: 0,
  updated_at: 0,
  updated_seq: 0,
  activity_seq: 0,
});

function show(notifications: Notification[], docs: Doc[] = [], epics: Epic[] = []) {
  cleanup();
  clearStore();
  loadBootstrap("acme", {
    seq: 100,
    me,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    members: [me, bea],
    notifications,
    tasks: notifications.filter((n) => n.thread_id === `th-${n.id}`).map(taskOf),
    docs,
    projects: [{ id: "p1", key: "SVA", name: "Live", rank: "a" }],
    epics,
  });
  render(
    <MemoryRouter>
      <WithQuery>
        <TooltipProvider>
          <InboxPage />
        </TooltipProvider>
      </WithQuery>
    </MemoryRouter>,
  );
}

const tab = (name: RegExp) => screen.getByRole("tab", { name });
const rows = () =>
  within(screen.getByRole("tabpanel"))
    .queryAllByRole("link")
    .map((l) => l.getAttribute("aria-label"));

const mixed = [
  item("n1", { type: "mentioned", addressed: true }),
  item("n2", { type: "decision_asked", addressed: true, read_at: 5 }),
  item("n3", { type: "comment" }),
  item("n4", { type: "status" }),
  item("n5", { type: "result", read_at: 5 }),
];

beforeEach(() => {
  sent = [];
  vi.spyOn(api, "post").mockImplementation((_path: string, body?: unknown) => {
    const { changes } = body as { changes: Sent[] };
    sent.push(...changes.map(({ type, args }) => ({ type, args })));
    return Promise.resolve({ results: changes.map(() => ({})) });
  });
  sessionStorage.clear();
});

afterEach(async () => {
  await clearOutbox();
  vi.restoreAllMocks();
});

describe("the inbox's two tabs", () => {
  it("opens on Needs you, with what was meant for me, and each tab's unread count", () => {
    show(mixed);
    expect(screen.getByRole("tablist", { name: "Inbox" })).toBeTruthy();
    expect(tab(/^Needs you/).getAttribute("aria-selected")).toBe("true");
    expect(tab(/^Needs you/).textContent).toBe("Needs you1");
    expect(tab(/^Updates/).textContent).toBe("Updates2");
    expect(rows()).toEqual([expect.stringMatching(/^@bea asked you/), expect.stringMatching(/^@bea mentioned you/)]);
    expect(screen.getByText("1 unread")).toBeTruthy();
  });

  it("shows the updates I follow in Updates", () => {
    show(mixed);
    fireEvent.mouseDown(tab(/^Updates/));
    fireEvent.click(tab(/^Updates/));
    expect(tab(/^Updates/).getAttribute("aria-selected")).toBe("true");
    expect(rows()).toEqual([
      expect.stringMatching(/^@bea posted a result/),
      expect.stringMatching(/^@bea changed the status/),
      expect.stringMatching(/^@bea commented/),
    ]);
    expect(screen.getByText("2 unread")).toBeTruthy();
  });

  it("marks read only what the tab shows", async () => {
    show(mixed);
    fireEvent.click(screen.getByRole("button", { name: "Mark all read" }));
    await waitFor(() =>
      expect(sent).toEqual([{ type: "notification.read", args: { all: true, addressed: true, up_to: 2 } }]),
    );
    expect(tab(/^Updates/).textContent).toBe("Updates2");
  });

  it("says nothing needs me, and leads to the unread updates", () => {
    show([item("n3", {}), item("n4", { type: "status" })]);
    expect(screen.getByText("Nothing needs you.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Show 2 unread updates" }));
    expect(tab(/^Updates/).getAttribute("aria-selected")).toBe("true");
    expect(rows()).toHaveLength(2);
  });

  it("says a question of mine was closed as no longer needed, with the closer's note alone", () => {
    show([item("n7", { type: "not_needed", addressed: true, snippet: "no longer needed: We cut the double jump." })]);
    expect(rows()).toEqual([expect.stringMatching(/^@bea marked your question no longer needed\./)]);
    expect(screen.getAllByText("We cut the double jump.").length).toBeGreaterThan(0);
  });

  it("quotes a page the item names by the page's title, and a link by its words", () => {
    const review = "01a21abf-0000-7000-8000-000000000001";
    const snippet = `See [the notes](doc:${review}), doc:${review}, [[Plan]] and [their site](https://example.com).`;
    show(
      [item("n8", { type: "mentioned", addressed: true, snippet })],
      [{ id: review, title: "Meta rework review", kind: "page", rank: "a" } as Doc],
    );
    expect(
      screen.getAllByText("See Meta rework review, Meta rework review, Plan and their site.").length,
    ).toBeGreaterThan(0);
  });

  it("quotes a link's words once unescaped, and a page the reader may not see by the words written", () => {
    const secret = "01a21abf-0000-7000-8000-000000000002";
    const gone = "01a21abf-0000-7000-8000-000000000003";
    const snippet = `See [Review \\[draft\\] \\| v2](doc:${gone}) and [the plan](doc:${secret}).`;
    show(
      [item("n9", { type: "mentioned", addressed: true, snippet })],
      [{ id: secret, title: "Bea's salaries", kind: "page", rank: "a", owner_id: "u2" } as Doc],
    );
    expect(screen.getAllByText("See Review [draft] | v2 and the plan.").length).toBeGreaterThan(0);
  });

  it("opens again on the tab last shown, for this session", () => {
    show([item("n3", {})]);
    fireEvent.click(screen.getByRole("button", { name: "Show 1 unread update" }));
    show(mixed);
    expect(tab(/^Updates/).getAttribute("aria-selected")).toBe("true");
  });
});

describe("an item about an epic", () => {
  const launch = {
    id: "e1",
    thread_id: "th-e1",
    project_id: "p1",
    name: "Launch",
    state: "active",
    priority: 0,
    rank: "a",
  } as Epic;

  it("says the epic changed, and opens the epic's page", () => {
    show(
      [
        item("n1", {
          type: "epic_changed",
          thread_id: "th-e1",
          entity_type: "epic",
          entity_id: "e1",
          title: "Launch",
          snippet: "State: planned → active",
        }),
      ],
      [],
      [launch],
    );
    fireEvent.mouseDown(tab(/^Updates/));
    fireEvent.click(tab(/^Updates/));
    const link = within(screen.getByRole("tabpanel")).getByRole("link", { name: /^@bea changed the epic/ });
    expect(link.getAttribute("href")).toBe("/acme/p/SVA/epics/e1");
    expect(link.textContent).toContain("State: planned → active");
  });

  it("opens the epic's page for a comment on it", () => {
    show(
      [item("n1", { type: "mentioned", addressed: true, thread_id: "th-e1", title: "SVA-9 rollout" })],
      [],
      [launch],
    );
    const link = within(screen.getByRole("tabpanel")).getByRole("link", { name: /^@bea mentioned you/ });
    expect(link.getAttribute("href")).toBe("/acme/p/SVA/epics/e1");
    // The epic's name is said whole, not read as a task's key and a title.
    expect(within(link).getByText("SVA-9 rollout")).toBeInTheDocument();
  });
});
