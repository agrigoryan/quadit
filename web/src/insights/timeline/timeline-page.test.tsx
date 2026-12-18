// @vitest-environment jsdom
// The timeline (timeline/timeline-page.tsx): an epic's bar and its
// milestones' diamonds change their dates from the keys, the next milestone
// is marked, and a bar takes its epic's colour.

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { clearStore, loadBootstrap } from "@/data/store";
import type { Epic, Member, Milestone, User, Workspace } from "@/types/core";
import { TimelinePage } from "@/insights/timeline/timeline-page";
import { TooltipProvider } from "@/ui/tooltip";

type Sent = { type: string; args: Record<string, unknown> };
let sent: Sent[] = [];

const EPIC: Epic = {
  id: "e1",
  thread_id: "th-e1",
  project_id: "p1",
  name: "Launch",
  state: "active",
  priority: 0,
  rank: "a",
  start_on: "2026-12-01",
  target_on: "2026-12-20",
  created_by: "u1",
  created_at: 0,
  updated_at: 0,
  updated_seq: 1,
};

const milestone = (id: string, name: string, target_on: string, rank: string): Milestone => ({
  id,
  epic_id: "e1",
  name,
  target_on,
  rank,
  created_at: 0,
  updated_seq: 1,
});

beforeAll(() => {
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
});

afterEach(async () => {
  vi.useRealTimers();
  await clearOutbox();
  vi.restoreAllMocks();
});

function show(epic: Epic, milestones: Milestone[]) {
  const me = { user_id: "u1", role: "owner", name: "Me", kind: "person", handle: "me" } as Member;
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    members: [me],
    projects: [{ id: "p1", key: "SVA", name: "Live", rank: "a" }],
    epics: [epic],
    milestones,
  });
  render(
    <MemoryRouter initialEntries={["/acme/p/SVA/timeline"]}>
      <TooltipProvider>
        <Routes>
          <Route path="/:ws/p/:key/timeline" element={<TimelinePage />} />
        </Routes>
      </TooltipProvider>
    </MemoryRouter>,
  );
}

/** Presses a key on a slider and lets it go, as a person moving it a step does. */
function press(slider: HTMLElement, key: string, times = 1) {
  for (let i = 0; i < times; i++) fireEvent.keyDown(slider, { key });
  fireEvent.keyUp(slider, { key });
}

describe("a milestone's diamond", () => {
  it("moves a day per arrow key and sends its new date once let go", async () => {
    show(EPIC, [milestone("m1", "Beta", "2026-12-10", "a")]);
    const diamond = screen.getByRole("slider", { name: /^Next milestone: Beta/ });
    press(diamond, "ArrowRight", 3);
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toEqual({ type: "milestone.update", args: { id: "m1", target_on: "2026-12-13" } });
  });

  it("goes back as it was with Escape", () => {
    show(EPIC, [milestone("m1", "Beta", "2026-12-10", "a")]);
    const diamond = screen.getByRole("slider", { name: /Beta/ });
    fireEvent.keyDown(diamond, { key: "PageDown" });
    expect(diamond).toHaveAttribute("aria-valuetext", "Dec 17");
    fireEvent.keyDown(diamond, { key: "Escape" });
    fireEvent.blur(diamond);
    expect(sent).toHaveLength(0);
  });

  it("marks only the next milestone as next", () => {
    show(EPIC, [milestone("m0", "Alpha", "2026-11-25", "a"), milestone("m1", "Beta", "2026-12-10", "b")]);
    expect(screen.getByRole("slider", { name: /^Milestone: Alpha/ })).toBeInTheDocument();
    expect(screen.getByRole("slider", { name: /^Next milestone: Beta/ })).toBeInTheDocument();
  });
});

describe("an epic's bar", () => {
  it("still moves both dates with the arrow keys", async () => {
    show(EPIC, []);
    press(screen.getByRole("slider", { name: "Launch, epic, Active" }), "ArrowLeft", 2);
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toEqual({
      type: "epic.update",
      args: { id: "e1", start_on: "2026-11-29", target_on: "2026-12-18" },
    });
  });

  it("takes the epic's colour", () => {
    show({ ...EPIC, color: "#ec4899" }, []);
    const bar = screen.getByRole("slider", { name: "Launch, epic, Active" });
    // Nothing is done yet, so the bar is all its lighter shade of the colour.
    expect(bar.getAttribute("style")).toContain("#ec4899");
  });
});
