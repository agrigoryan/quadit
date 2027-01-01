// @vitest-environment jsdom
// A project in the sidebar (shell/sidebar.tsx): its name leads to its
// chat; a chevron folds its pages away, and the sidebar remembers that; the
// row is marked while one of its pages is open, its settings too (they have
// no row of their own); a menu has its settings and its link.
// Folded to icons, its mark leads to its chat too.

import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import { readKept } from "@/lib/kept";
import { useUi } from "@/lib/ui-state";
import { Sidebar } from "@/shell/sidebar";
import { fakeChat } from "@/test/fake-chat";
import { WithQuery } from "@/test/query";
import type { Decision, Member, Notification, Project, User, Workspace } from "@/types/core";
import type { Run } from "@/types/runs";
import { TooltipProvider } from "@/ui/tooltip";

const me = { user_id: "u1", role: "member", name: "Me", kind: "person", handle: "me" } as Member;
const project = { id: "p1", key: "SVA", name: "Savanna", rank: "a" } as Project;

function Address() {
  return <output aria-label="address">{useLocation().pathname}</output>;
}

function show(at: string | { pathname: string; state: unknown }, who: Member = me) {
  cleanup();
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: who,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    members: [who],
    projects: [project],
  });
  render(
    <MemoryRouter initialEntries={[at]}>
      <WithQuery>
        <TooltipProvider>
          <Sidebar />
          <Address />
        </TooltipProvider>
      </WithQuery>
    </MemoryRouter>,
  );
}

const nav = () => screen.getByRole("navigation", { name: "Main" });
const projectLink = () => within(nav()).getByRole("link", { name: "Savanna" });
const address = () => screen.getByRole("status", { name: "address" }).textContent;
const pages = () => within(nav()).queryByRole("list", { name: "Savanna" });
const menuButton = () => within(nav()).getByRole("button", { name: "Actions for Savanna" });

beforeEach(() => {
  localStorage.clear();
  useUi.setState({ sidebarCollapsed: false, foldedProjects: {} });
});

afterEach(() => vi.restoreAllMocks());

describe("a project in the sidebar", () => {
  it("leads to the project's chat by its name", async () => {
    show("/acme/my-work");
    await userEvent.click(projectLink());
    expect(address()).toBe("/acme/p/SVA/chat");
  });

  it("folds its pages away and shows them again, and keeps which it folded", async () => {
    show("/acme/my-work");
    expect(within(pages() ?? nav()).getByRole("link", { name: "Tasks" })).toBeTruthy();

    await userEvent.click(within(nav()).getByRole("button", { name: "Hide the pages of Savanna" }));
    expect(pages()).toBeNull();
    expect(readKept("quadit.sidebar.folded", {})).toEqual({ p1: true });

    const unfold = within(nav()).getByRole("button", { name: "Show the pages of Savanna" });
    expect(unfold.getAttribute("aria-expanded")).toBe("false");
    await userEvent.click(unfold);
    expect(pages()).not.toBeNull();
    expect(readKept("quadit.sidebar.folded", null)).toEqual({});
  });

  it("marks the project current on any of its pages, and the page itself under it", () => {
    show("/acme/p/SVA");
    expect(projectLink().getAttribute("aria-current")).toBe("true");
    expect(within(nav()).getByRole("link", { name: "Overview" }).getAttribute("aria-current")).toBe("page");
    show("/acme/p/SVA/chat");
    expect(
      within(within(nav()).getByRole("list", { name: "Savanna" }))
        .getByRole("link", { name: "Agent chat" })
        .getAttribute("aria-current"),
    ).toBe("page");
    expect(within(nav()).getByRole("link", { name: "Overview" }).getAttribute("aria-current")).toBeNull();
    // The list and the board are one row.
    for (const layout of ["tasks", "board"]) {
      show(`/acme/p/SVA/${layout}`);
      expect(projectLink().getAttribute("aria-current")).toBe("true");
      expect(within(nav()).getByRole("link", { name: "Tasks" }).getAttribute("aria-current")).toBe("page");
    }
    show("/acme/p/SVA/timeline");
    expect(within(nav()).getByRole("link", { name: "Tasks" }).getAttribute("aria-current")).toBeNull();
    expect(within(nav()).getByRole("link", { name: "Timeline" }).getAttribute("aria-current")).toBe("page");
    show("/acme/inbox");
    expect(projectLink().getAttribute("aria-current")).toBeNull();
  });

  it("stays marked while a task is open in a panel over the project's page", () => {
    show({ pathname: "/acme/task/SVA-1", state: { background: { pathname: "/acme/p/SVA" } } });
    expect(projectLink().getAttribute("aria-current")).toBe("true");
  });

  it("has no row for the project's settings, and marks the project while they are open", () => {
    show("/acme/p/SVA/settings/statuses", { ...me, role: "admin" });
    expect(within(pages() ?? nav()).queryByRole("link", { name: "Settings" })).toBeNull();
    expect(projectLink().getAttribute("aria-current")).toBe("page");
  });

  it("offers the project's link and, to someone who may change it, its settings in a menu", async () => {
    show("/acme/my-work", { ...me, role: "admin" });
    await userEvent.click(menuButton());
    const copied = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText: copied }, configurable: true });
    await userEvent.click(screen.getByRole("menuitem", { name: "Copy link" }));
    expect(copied).toHaveBeenCalledWith(`${window.location.origin}/acme/p/SVA`);

    await userEvent.click(menuButton());
    await userEvent.click(screen.getByRole("menuitem", { name: "Project settings" }));
    expect(address()).toBe("/acme/p/SVA/settings");
  });

  it("leaves the project's settings out of the menu of someone who may not change it", async () => {
    show("/acme/my-work");
    await userEvent.click(menuButton());
    expect(screen.getByRole("menuitem", { name: "Copy link" })).toBeTruthy();
    expect(screen.queryByRole("menuitem", { name: "Project settings" })).toBeNull();
  });

  it("opens its menu from the keyboard", async () => {
    show("/acme/my-work");
    menuButton().focus();
    await userEvent.keyboard("{Enter}");
    expect(await screen.findByRole("menuitem", { name: "Copy link" })).toBeTruthy();
  });

  it("folded to icons, leads by its mark to its chat, marked on any of its pages", async () => {
    useUi.setState({ sidebarCollapsed: true });
    show("/acme/p/SVA/tasks");
    const mark = within(nav()).getByRole("link", { name: "Savanna" });
    expect(mark.getAttribute("aria-current")).toBe("page");
    await userEvent.click(mark);
    expect(address()).toBe("/acme/p/SVA/chat");
  });
});

describe("a chat's row", () => {
  function withChats(seed: { runs?: Run[]; decisions?: Decision[]; notifications?: Notification[]; at?: string }) {
    cleanup();
    clearStore();
    loadBootstrap("acme", {
      seq: 1,
      me,
      user: { id: "u1" } as User,
      workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
      members: [me],
      projects: [project, { id: "p2", key: "OPS", name: "Ops", rank: "b" }],
      chats: [
        fakeChat(),
        fakeChat({ id: "c2", thread_id: "th-c2", key: "C-2", project_id: "p2" }),
        fakeChat({
          id: "c3",
          thread_id: "th-c3",
          key: "C-3",
          project_id: undefined,
          person_id: "u1",
        }),
      ],
      runs: seed.runs ?? [],
      decisions: seed.decisions ?? [],
      notifications: seed.notifications ?? [],
    });
    render(
      <MemoryRouter initialEntries={[seed.at ?? "/acme/my-work"]}>
        <WithQuery>
          <TooltipProvider>
            <Sidebar />
          </TooltipProvider>
        </WithQuery>
      </MemoryRouter>,
    );
  }
  const chatOf = (name: string) =>
    within(within(nav()).getByRole("list", { name })).getByRole("link", { name: /^Agent chat/ });
  const own = () => within(nav()).getAllByRole("link", { name: /^Agent chat/ })[0]!;
  const run = (thread: string, state: Run["state"]) =>
    ({ id: `r-${thread}`, thread_id: thread, agent_id: "a1", state, requested_at: 1 }) as Run;

  it("comes first among the project's pages and opens its chat; the workspace's is by the inbox", () => {
    withChats({});
    const links = within(within(nav()).getByRole("list", { name: "Savanna" })).getAllByRole("link");
    expect(links.map((l) => l.textContent)).toEqual([
      "Agent chat",
      "Overview",
      "Tasks",
      "Timeline",
      "Epics",
      "Improvements",
      "Docs",
    ]);
    expect(chatOf("Savanna").getAttribute("href")).toBe("/acme/p/SVA/chat");
    expect(within(chatOf("Savanna")).queryByRole("img")).toBeNull();
    expect(own().getAttribute("href")).toBe("/acme/chat");
  });

  it("dots a chat with something unread, but not the one open", () => {
    const item = { id: "n1", user_id: "u1", thread_id: "th-c1", type: "comment", title: "", seq: 1 } as Notification;
    withChats({ notifications: [item] });
    expect(within(chatOf("Savanna")).getByRole("img", { name: "New since you looked" })).toBeTruthy();
    withChats({ notifications: [item], at: "/acme/p/SVA/chat" });
    expect(within(chatOf("Savanna")).queryByRole("img")).toBeNull();
  });

  it("dots that it needs the reader, above being at work", () => {
    withChats({
      runs: [run("th-c1", "running"), run("th-c2", "requested"), run("th-c3", "running")],
      decisions: [{ id: "d1", thread_id: "th-c1", state: "open", asked_id: "u1" } as Decision],
    });
    expect(within(chatOf("Savanna")).getByRole("img", { name: "Needs you" })).toBeTruthy();
    expect(within(chatOf("Ops")).getByRole("img", { name: "Working" })).toBeTruthy();
    expect(within(own()).getByRole("img", { name: "Working" })).toBeTruthy();
  });
});
