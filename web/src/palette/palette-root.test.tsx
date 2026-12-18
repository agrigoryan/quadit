// @vitest-environment jsdom
// The palette's first page (palette/palette-root.tsx), what the search
// found: a question found opens its task at the question, wherever it sits
// in the task's timeline.

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { Command } from "cmdk";
import { MemoryRouter } from "react-router";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import { RootPage } from "@/palette/palette-root";
import { WithQuery } from "@/test/query";
import type { Member, Task, User, Workspace } from "@/types/core";
import type { SearchHit } from "@/types/feed";
import type { Chat } from "@/types/chats";

const task = { id: "t1", key: "SVA-1", project_id: "p1", status_id: "s1", title: "Boss", rank: "a" } as Task;

beforeAll(() => {
  if (!("scrollIntoView" in Element.prototype)) Object.assign(Element.prototype, { scrollIntoView() {} });
  window.matchMedia ??= (query: string) => ({ matches: false, media: query }) as MediaQueryList;
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
});

beforeEach(() => {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: { user_id: "u1", handle: "ann", name: "Ann", kind: "person", role: "owner" } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Game", rank: "a" }],
    members: [
      { user_id: "u1", handle: "ann", name: "Ann", kind: "person", role: "owner" } as Member,
      { user_id: "a1", handle: "ada", name: "Ada", kind: "agent", role: "member", program: "claude" } as Member,
    ],
    tasks: [task],
    chats: [
      {
        id: "c1",
        thread_id: "th-c1",
        key: "C-1",
        title: "Plan the arena",
        project_id: "p1",
        agent_id: "a1",
        activity_seq: 2,
      } as Chat,
      {
        id: "c2",
        thread_id: "th-c2",
        key: "C-2",
        title: "Boss fight notes",
        project_id: "p1",
        agent_id: "a1",
        activity_seq: 1,
      } as Chat,
    ],
  });
});

afterEach(() => vi.restoreAllMocks());

describe("RootPage", () => {
  it("opens the task of a question found, at the question", async () => {
    const openTask = vi.fn();
    const hit: SearchHit = {
      kind: "decision",
      entity_id: "d1",
      scope_type: "task",
      scope_id: "t1",
      title: "SVA-1 Blue or green?",
      snippet: "blue",
      task: "SVA-1",
      url: "/acme/task/SVA-1",
    };
    render(
      <MemoryRouter>
        <WithQuery>
          <Command>
            <Command.List>
              <RootPage
                query="blue"
                hits={[hit]}
                searching={false}
                slug="acme"
                task={undefined}
                project={undefined}
                run={(action) => action()}
                go={vi.fn()}
                openTask={openTask}
                openPage={vi.fn()}
              />
            </Command.List>
          </Command>
        </WithQuery>
      </MemoryRouter>,
    );
    // The task's page, open by the time the palette is gone, holds the question.
    const page = document.createElement("div");
    page.setAttribute("data-task-page", "");
    const question = document.createElement("div");
    question.id = "decision-d1";
    page.append(question);
    document.body.append(page);
    const scrolled = vi.spyOn(question, "scrollIntoView");

    fireEvent.click(screen.getByText(/Blue or green\?/));
    expect(openTask).toHaveBeenCalledWith("SVA-1");
    await waitFor(() => expect(scrolled).toHaveBeenCalled());
    page.remove();
  });

  it("finds chats by title and key, and offers a new chat with an agent", () => {
    const go = vi.fn();
    const page = (query: string) => (
      <MemoryRouter>
        <WithQuery>
          <Command shouldFilter={false}>
            <Command.List>
              <RootPage
                query={query}
                hits={[]}
                searching={false}
                slug="acme"
                task={undefined}
                project={undefined}
                run={(action) => action()}
                go={go}
                openTask={vi.fn()}
                openPage={vi.fn()}
              />
            </Command.List>
          </Command>
        </WithQuery>
      </MemoryRouter>
    );
    const { rerender } = render(page("arena"));
    fireEvent.click(screen.getByText("Plan the arena"));
    expect(go).toHaveBeenCalledWith("/acme/chat/C-1");
    rerender(page("c-2"));
    expect(screen.getByText("Boss fight notes")).toBeTruthy();
    expect(screen.queryByText("Plan the arena")).toBeNull();
    rerender(page("chat"));
    expect(screen.getByText("New chat with Ada")).toBeTruthy();
  });
});
