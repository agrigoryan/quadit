// @vitest-environment jsdom
// The Agents page (insights/agents/agents-page.tsx): one way to add an agent,
// in its header and, with no agents yet, as the empty state's main action:
// an admin makes one with Settings' dialog; the computers that start runs,
// and, with agents but no computer, what to do next, first.

import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearStore, loadBootstrap } from "@/data/store";
import { AgentsPage } from "@/insights/agents/agents-page";
import { WithQuery } from "@/test/query";
import type { Member, User, Workspace } from "@/types/core";
import type { Computer } from "@/types/runners";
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

/** What the server answers: no computer unless given. */
function answer(computers: Partial<Computer>[] = []) {
  vi.spyOn(api, "get").mockImplementation((path: string) =>
    Promise.resolve(path.endsWith("/runners") ? { runners: computers } : { agents: [], runs: [] }),
  );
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

describe("the computers", () => {
  it("says what to do next while agents have no computer to run on, first", async () => {
    show([me, bot]);
    expect(
      await screen.findByText(/^No computer in this workspace runs agents yet\. On yours, run quadit runner add/),
    ).toBeTruthy();
    // First: before the agents' cards.
    const panel = screen.getByRole("region", { name: "Computers" });
    const card = screen.getByRole("article", { name: "Claude Code" });
    expect(panel.compareDocumentPosition(card) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.getByRole("link", { name: "Computers in Settings" })).toHaveAttribute(
      "href",
      "/acme/settings/computers",
    );
  });

  it("tells one who may only read that there is none, without advice they cannot follow", async () => {
    const reader = { ...me, role: "member", scope: { read_only: true } } as Member;
    show([reader, bot], reader);
    expect(await screen.findByText(/^No computer in this workspace runs agents yet\.$/)).toBeTruthy();
    expect(screen.queryByText(/quadit runner/)).toBeNull();
  });

  it("shows each one: online or when last seen, paused, its programs signed in or not, and whose", async () => {
    answer([
      {
        id: "r1",
        owner_id: "u1",
        name: "Studio",
        online: true,
        paused: true,
        details: true,
        programs: [{ program: "claude", signed_in: true, checked_at: 1 }],
        folders: [],
        accounts: [],
      },
      {
        id: "r2",
        owner_id: "u2",
        name: "Den",
        online: false,
        paused: false,
        seen_at: Date.now() - 3_600_000,
        details: true,
        programs: [{ program: "codex", signed_in: false, checked_at: 1 }],
        folders: [],
        accounts: [],
      },
    ]);
    show([me, { ...me, user_id: "u2", name: "Bea", handle: "bea", role: "member" }, bot]);
    const studio = await screen.findByRole("listitem", { name: "Studio" });
    expect(studio.textContent).toContain("Online");
    expect(studio.textContent).toContain("Paused");
    expect(studio.textContent).toContain("Claude Code signed in");
    expect(studio.textContent).not.toContain("Me");
    const den = screen.getByRole("listitem", { name: "Den" });
    expect(den.textContent).toContain("Bea");
    expect(den.textContent).toMatch(/Offline, last seen/);
    expect(den.textContent).toContain("Codex not signed in");
  });

  it("shows another's computer without its programs when the server keeps them back", async () => {
    answer([{ id: "r3", owner_id: "u2", name: "Attic", online: true, paused: false, details: false }]);
    show([me, { ...me, user_id: "u2", name: "Bea", handle: "bea", role: "member" }, bot]);
    const attic = await screen.findByRole("listitem", { name: "Attic" });
    expect(attic.textContent).toContain("Bea");
    expect(attic.textContent).toContain("Online");
    expect(attic.textContent).not.toMatch(/signed in|None found/);
  });
});
