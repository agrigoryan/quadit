// @vitest-environment jsdom
// The Agents page (insights/agents/agents-page.tsx): one way to add an agent,
// in its header and, with no agents yet, as the empty state's main action:
// an admin makes one with Settings' dialog.

import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearStore, loadBootstrap } from "@/data/store";
import { AgentsPage } from "@/insights/agents/agents-page";
import { WithQuery } from "@/test/query";
import type { Member, User, Workspace } from "@/types/core";
import { TooltipProvider } from "@/ui/tooltip";

const me = { user_id: "u1", role: "owner", name: "Me", kind: "person", handle: "me" } as Member;
const bot = { user_id: "a1", role: "member", name: "Claude Code", kind: "agent", handle: "claude" } as Member;
const add = "Add an agent";

function show(members: Member[], viewer: Member = me) {
  loadBootstrap("acme", {
    seq: 1,
    me: viewer,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    members,
  });
  render(
    <MemoryRouter>
      <WithQuery>
        <TooltipProvider>
          <AgentsPage />
        </TooltipProvider>
      </WithQuery>
    </MemoryRouter>,
  );
}

beforeAll(() => {
  // The dialog's fields measure themselves; jsdom has nothing to measure with.
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

/** What the server answers: no agents' runs. */
function answer() {
  vi.spyOn(api, "get").mockImplementation(() => Promise.resolve({ agents: [], runs: [] }));
}

beforeEach(() => {
  clearStore();
  answer();
});

afterEach(() => {
  vi.restoreAllMocks();
});

describe("Add an agent", () => {
  it("makes one with Settings' dialog, for an admin, from the empty state too", async () => {
    show([me]);
    expect(screen.getByText("No agents yet")).toBeTruthy();
    expect(screen.getAllByRole("button", { name: add })).toHaveLength(2);
    await userEvent.click(screen.getAllByRole("button", { name: add })[0]!);
    expect(await screen.findByRole("dialog", { name: "New agent" })).toBeTruthy();
  });

  it("is not there for a member, who may not make agents", () => {
    show([{ ...me, role: "member" }, bot], { ...me, role: "member" });
    expect(screen.queryByRole("button", { name: add })).toBeNull();
  });
});
