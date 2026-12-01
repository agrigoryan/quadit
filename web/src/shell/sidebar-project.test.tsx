// @vitest-environment jsdom
// A project in the sidebar (shell/sidebar.tsx): its name leads to its own
// page; a chevron folds its pages away, and the sidebar remembers that; the
// row is marked while one of its pages is open; its settings are among its
// pages for those who may change it; a menu has its settings and its link.
// Folded to icons, its mark leads to its own page too.

import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import { readKept } from "@/lib/kept";
import { useUi } from "@/lib/ui-state";
import { Sidebar } from "@/shell/sidebar";
import { WithQuery } from "@/test/query";
import type { Member, Project, User, Workspace } from "@/types/core";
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
  it("leads to the project's own page by its name", async () => {
    show("/acme/my-work");
    await userEvent.click(projectLink());
    expect(address()).toBe("/acme/p/SVA");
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

  it("is the current page on its own page, and marks the project current on another of its pages", () => {
    show("/acme/p/SVA");
    expect(projectLink().getAttribute("aria-current")).toBe("page");
    show("/acme/p/SVA/board");
    expect(projectLink().getAttribute("aria-current")).toBe("true");
    expect(within(nav()).getByRole("link", { name: "Board" }).getAttribute("aria-current")).toBe("page");
    show("/acme/inbox");
    expect(projectLink().getAttribute("aria-current")).toBeNull();
  });

  it("stays marked while a task is open in a panel over the project's page", () => {
    show({ pathname: "/acme/task/SVA-1", state: { background: { pathname: "/acme/p/SVA" } } });
    expect(projectLink().getAttribute("aria-current")).toBe("page");
  });

  it("lists the project's settings among its pages only for someone who may change the project", () => {
    show("/acme/my-work", { ...me, role: "admin" });
    expect(
      within(pages() ?? nav())
        .getByRole("link", { name: "Settings" })
        .getAttribute("href"),
    ).toBe("/acme/p/SVA/settings");
    show("/acme/my-work");
    expect(within(pages() ?? nav()).queryByRole("link", { name: "Settings" })).toBeNull();
    show("/acme/my-work", { ...me, role: "admin", scope: { read_only: true } });
    expect(within(pages() ?? nav()).queryByRole("link", { name: "Settings" })).toBeNull();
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

  it("folded to icons, leads by its mark to its own page, marked on any of its pages", async () => {
    useUi.setState({ sidebarCollapsed: true });
    show("/acme/p/SVA/tasks");
    const mark = within(nav()).getByRole("link", { name: "Savanna" });
    expect(mark.getAttribute("aria-current")).toBe("page");
    await userEvent.click(mark);
    expect(address()).toBe("/acme/p/SVA");
  });
});
