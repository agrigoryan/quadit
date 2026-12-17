// @vitest-environment jsdom
// A new task from a prompt (tasks/prompt-task.tsx): the title is the first
// line cut at a word to 80 characters; the box says, before the task
// exists, what making it for the agent would do (the project's run
// outlook); sending makes the task for the agent with the whole text as its
// first message, and opens it.

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useEffect } from "react";
import { MemoryRouter, useLocation } from "react-router";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { clearStore, loadBootstrap } from "@/data/store";
import { fakeServer } from "@/test/fake-server";
import { WithQuery } from "@/test/query";
import type { Member, Project, User, Workspace } from "@/types/core";
import { PromptTaskBox, titleFromPrompt } from "@/tasks/prompt-task";
import { TooltipProvider } from "@/ui/tooltip";

const ann = { user_id: "u1", handle: "ann", name: "Ann", kind: "person", role: "member" } as Member;
const ada = { user_id: "a1", handle: "ada", name: "Ada", kind: "agent", role: "member", program: "claude" } as Member;
const bo = { user_id: "a2", handle: "bo", name: "Bo", kind: "agent", role: "member", program: "codex" } as Member;
const project = { id: "p1", key: "SVA", name: "Game", rank: "a" } as Project;

beforeAll(() => {
  Element.prototype.scrollIntoView = vi.fn();
  // The agent picker's list measures itself; jsdom cannot.
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

beforeEach(() => {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: ann,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    projects: [project],
    statuses: [{ id: "s1", project_id: "p1", name: "Todo", category: "unstarted", is_default: true, rank: "a" }],
    members: [ann, ada, bo],
  });
});

afterEach(async () => {
  await clearOutbox();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

let at = "";
function Where() {
  const { pathname } = useLocation();
  useEffect(() => {
    at = pathname;
  }, [pathname]);
  return null;
}

function show() {
  render(
    <MemoryRouter initialEntries={["/acme/p/SVA/tasks"]}>
      <WithQuery>
        <TooltipProvider>
          <PromptTaskBox project={project} />
          <Where />
        </TooltipProvider>
      </WithQuery>
    </MemoryRouter>,
  );
}

describe("a title from a prompt", () => {
  it("is the first line with words, cut at a word to 80 characters", () => {
    expect(titleFromPrompt("\n  Fix the login page  \nIt breaks on Safari.")).toBe("Fix the login page");
    const long =
      "Make the boss fight harder by giving the alien a second phase with a shield that drops at half health";
    const title = titleFromPrompt(long);
    expect(title).toBe("Make the boss fight harder by giving the alien a second phase with a shield that");
    expect(title.length).toBeLessThanOrEqual(80);
    expect(titleFromPrompt("x".repeat(100))).toBe("x".repeat(80));
    expect(titleFromPrompt("a".repeat(79) + " bcd")).toBe("a".repeat(79));
  });
});

describe("the prompt box", () => {
  it("says what making the task for the agent would do, and asks again for another agent", async () => {
    const server = fakeServer();
    server.get("/api/v1/w/acme/projects/SVA/run-outlook?agent=@ada", { outlook: "starts", computer: "Studio" });
    server.get("/api/v1/w/acme/projects/SVA/run-outlook?agent=@bo", { outlook: "no_program" });
    show();
    expect(screen.getByRole("textbox", { name: "New task for @ada" })).toBeInTheDocument();
    expect(await screen.findByText("@ada can start on Studio when you send this.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /For @ada/ }));
    fireEvent.click(await screen.findByRole("option", { name: /Bo/ }));
    expect(await screen.findByText("@bo has no program chosen, so this starts nothing.")).toBeInTheDocument();
  });

  it("makes the task for the agent with the whole text as its first message, and opens it", async () => {
    fakeServer().get(/run-outlook/, { outlook: "starts", computer: "Studio" });
    const post = vi.spyOn(api, "post").mockResolvedValue({ results: [{ key: "SVA-7" }] });
    show();
    const text = "Fix the login page\n\nIt breaks on **Safari** when the password has a space.";
    fireEvent.change(screen.getByRole("textbox", { name: "New task for @ada" }), { target: { value: text } });
    fireEvent.click(screen.getByRole("button", { name: "Create task" }));
    await waitFor(() => expect(at).toBe("/acme/task/SVA-7"));
    const sent = post.mock.calls.map(([, body]) => (body as { changes: unknown[] }).changes[0]);
    expect(sent).toMatchObject([
      { type: "task.create", args: { project: "p1", title: "Fix the login page", assignee: "a1", message: text } },
    ]);
    expect(screen.getByRole("textbox", { name: "New task for @ada" })).toHaveValue("");
  });

  it("is not there with no agent to make a task for", () => {
    clearStore();
    loadBootstrap("acme", {
      seq: 1,
      me: ann,
      user: { id: "u1" } as User,
      workspace: { id: "w", slug: "acme" } as Workspace,
      projects: [project],
      members: [ann],
    });
    show();
    expect(screen.queryByRole("textbox")).toBeNull();
  });
});
