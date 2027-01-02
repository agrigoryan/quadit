// @vitest-environment jsdom
// Improvements (improve/): the list and starting one; the approval with its
// limits and agent; the page while it runs, with its chart and tries; and
// what becomes of it once it ended.

import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";
import { afterEach, beforeEach, expect, it } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import { ImprovementPage } from "@/improve/improvement-page";
import { ImprovementsPage } from "@/improve/improvements-page";
import { amount, gainWords, middle } from "@/improve/numbers";
import { type FakeServer, fakeServer } from "@/test/fake-server";
import { WithQuery } from "@/test/query";
import type { Decision, Member, Status, Task, User, Workspace } from "@/types/core";
import type { Improvement, Measure, Try } from "@/types/improve";
import { TooltipProvider } from "@/ui/tooltip";

const CHANGES = "/api/v1/w/acme/changes?events=1";
const ann = { user_id: "u1", role: "admin", name: "Ann", kind: "person", handle: "ann" } as Member;
const ada = { user_id: "a1", role: "member", name: "Ada", kind: "agent", handle: "ada", program: "claude" } as Member;
const statuses = [
  { id: "s1", name: "In progress", category: "started", rank: "a", project_id: "p1" },
  { id: "s2", name: "Done", category: "done", rank: "b", project_id: "p1" },
  { id: "s3", name: "Canceled", category: "canceled", rank: "c", project_id: "p1" },
] as Status[];
const task = {
  id: "t1",
  thread_id: "th1",
  key: "SVA-1",
  project_id: "p1",
  status_id: "s1",
  assignee_id: "a1",
  title: "Make search faster",
} as Task;
const measure: Measure = {
  what: "Time to answer",
  unit: "ms",
  better: "lower",
  script: "run-it",
  always: ["All tests pass"],
};
const limits = { target: 800, tries: 30, minutes: 480 };
const running = {
  id: "i1",
  task_id: "t1",
  person_id: "u1",
  state: "running",
  measure,
  limits,
  start_values: [1000, 1010, 990],
  best_try_id: "y1",
  worked_ms: 3_600_000,
  created_at: 1,
} as Improvement;
const ended = { improvement_id: "i1", task_id: "t1", agent_id: "a1", created_at: 1, ended_at: 2 };
const tries = [
  { ...ended, id: "y1", n: 1, state: "kept", idea: "Add an index", lesson: "Reading took long", measured: [900] },
  { ...ended, id: "y2", n: 2, state: "undone", idea: "Cache it", measured: [890] },
  { ...ended, id: "y3", n: 3, state: "broken", idea: "Skip sorting", note: "3 tests failed" },
] as Try[];
const now = { id: "y4", improvement_id: "i1", task_id: "t1", n: 4, state: "changing", idea: "Sort less" } as Try;

let server: FakeServer;
beforeEach(() => {
  server = fakeServer();
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  window.matchMedia ??= (query: string) => ({ matches: false, media: query }) as MediaQueryList;
  HTMLElement.prototype.scrollIntoView = () => {};
});
afterEach(() => cleanup());

interface Held {
  improvements?: Improvement[];
  tries?: Try[];
  decisions?: Decision[];
  task?: Partial<Task>;
  project_sources?: object[];
}

function show(path: string, held: Held = {}) {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: ann,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Shop", rank: "a", settings: {} }],
    members: [ann, ada],
    statuses,
    tasks: [{ ...task, ...held.task }],
    improvements: held.improvements ?? [running],
    tries: held.tries ?? [...tries, now],
    decisions: held.decisions ?? [],
    project_sources: held.project_sources ?? [],
  } as Parameters<typeof loadBootstrap>[1]);
  return render(
    <WithQuery>
      <MemoryRouter initialEntries={[`/acme/p/SVA/improvements${path}`]}>
        <TooltipProvider>
          <Routes>
            <Route path="/:ws/p/:key/improvements" element={<ImprovementsPage />} />
            <Route path="/:ws/p/:key/improvements/:task" element={<ImprovementPage />} />
          </Routes>
        </TooltipProvider>
      </MemoryRouter>
    </WithQuery>,
  );
}

/** The changes sent. */
function changes(result: object = {}) {
  const sent: unknown[] = [];
  server.post(CHANGES, (body: { changes: unknown[] }) => {
    sent.push(...body.changes);
    return { results: body.changes.map(() => result) };
  });
  return sent;
}

it("says how far a number went, in the words its unit asks for", () => {
  expect(middle([3, 1, 2])).toBe(2);
  expect(amount(1840, "ms")).toBe("1,840 ms");
  expect(gainWords(measure, 1000, 500)).toBe("50% lower");
  expect(gainWords({ ...measure, unit: "%", better: "higher" }, 71, 82)).toBe("11 points higher");
  expect(gainWords(measure, 1000, 1100)).toBe("");
  expect(gainWords(measure, 688, 0.1)).toBe("99.9% lower");
});

it("lists each improvement with what it gained and what is going on, and leads to its page", () => {
  show("");
  const row = screen.getByRole("link", { name: /Make search faster/ });
  expect(row).toHaveTextContent("10% lower");
  expect(row).toHaveTextContent("Working");
  expect(row.getAttribute("href")).toBe("/acme/p/SVA/improvements/SVA-1");
});

it("starts one from what should get better, and goes to its page", async () => {
  const sent = changes({ key: "SVA-1" });
  show("", { improvements: [], tries: [] });
  fireEvent.click(screen.getByRole("button", { name: "Improve something" }));
  const dialog = within(await screen.findByRole("dialog"));
  fireEvent.change(dialog.getByRole("textbox"), { target: { value: "Faster search" } });
  fireEvent.click(dialog.getByRole("button", { name: "Continue" }));
  await waitFor(() =>
    expect(sent).toMatchObject([
      { type: "improve.start", args: { project: "p1", what: "Faster search", details: "", agent: "a1" } },
    ]),
  );
});

const ask = {
  id: "d1",
  thread_id: "th1",
  kind: "approval",
  question: "Start improving “Make search faster”?",
  state: "open",
  action: "improve.approve",
  action_args: {},
  asked_id: "u1",
  created_by: "a1",
  created_at: 1,
  updated_at: 1,
  updated_seq: 1,
  rank: "a",
} as Decision;
const proposed = {
  ...running,
  state: "asked",
  measure: undefined,
  best_try_id: undefined,
  asked: { measure, limits, why: "You said overnight.", decision_id: "d1" },
} as Improvement;

it("puts the measure to its person on its page, and starts with the limits they set", async () => {
  const sent = changes();
  show("/SVA-1", { improvements: [proposed], tries: [], decisions: [ask] });
  expect(screen.getByText("You said overnight.", { exact: false })).toBeInTheDocument();
  expect(screen.getByText("All tests pass")).toBeInTheDocument();
  const hours = screen.getByRole("textbox", { name: /^For at most/ });
  expect(hours).toHaveValue("8");
  fireEvent.change(hours, { target: { value: "0" } });
  expect(screen.getByRole("button", { name: "Start" })).toBeDisabled();
  fireEvent.change(hours, { target: { value: "1,5" } });
  fireEvent.click(screen.getByRole("button", { name: "Start" }));
  await waitFor(() =>
    expect(sent).toMatchObject([
      { type: "improve.approve", args: { id: "i1", limits: { endless: false, target: 800, tries: 30, minutes: 90 } } },
    ]),
  );
});

it("gives a short time in minutes", () => {
  const short = { ...proposed, asked: { ...proposed.asked, limits: { tries: 30, minutes: 15 } } } as Improvement;
  show("/SVA-1", { improvements: [short], tries: [], decisions: [ask] });
  expect(screen.getByRole("textbox", { name: /minutes/ })).toHaveValue("15");
});

it("starts one that only a person stops", async () => {
  const sent = changes();
  show("/SVA-1", { improvements: [proposed], tries: [], decisions: [ask] });
  fireEvent.click(screen.getByRole("radio", { name: "Run until I stop it" }));
  fireEvent.click(screen.getByRole("button", { name: "Start" }));
  await waitFor(() => expect(sent).toMatchObject([{ type: "improve.approve", args: { limits: { endless: true } } }]));
});

it("shows how far one that runs is, the try under way and the others, the latest first", () => {
  show("/SVA-1");
  expect(screen.getByText("900 ms", { selector: "p" })).toBeInTheDocument();
  expect(screen.getByText("Try 4: Sort less")).toBeInTheDocument();
  const list = within(screen.getByRole("region", { name: "Tries" }));
  const rows = list.getAllByRole("button");
  expect(rows.map((row) => row.textContent)).toEqual([
    expect.stringContaining("Skip sorting"),
    expect.stringContaining("Cache it"),
    expect.stringContaining("Add an index"),
  ]);
  fireEvent.click(rows[0] as HTMLElement);
  expect(list.getByText("3 tests failed")).toBeInTheDocument();
});

it("steps through the tries on the chart with the arrow keys, and opens one with Enter", () => {
  show("/SVA-1");
  const chart = screen.getByRole("group", { name: /Time to answer/ });
  fireEvent.focus(chart);
  fireEvent.keyDown(chart, { key: "ArrowLeft" });
  fireEvent.keyDown(chart, { key: "Enter" });
  const list = within(screen.getByRole("region", { name: "Tries" }));
  expect(list.getByRole("button", { expanded: true })).toHaveTextContent("Cache it");
});

it("reads the tries of one whose tries the copy does not hold, each against what the best measured beside it", async () => {
  const old = { ...ended, id: "y1", n: 1, state: "undone", measured: [500], best_measured: [1500] } as Try;
  server.get("/api/v1/w/acme/improvements/SVA-1", { tries: [old] });
  show("/SVA-1", { tries: [] });
  expect(await screen.findByText("−1,000")).toBeInTheDocument();
});

it("says the best version where the copy holds only the later tries", () => {
  const later = [{ ...ended, id: "y9", n: 900, state: "undone", measured: [700], best_measured: [600] }] as Try[];
  show("", { tries: later });
  expect(screen.getByRole("link", { name: /Make search faster/ })).toHaveTextContent("40% lower");
});

it("stops one after asking, keeping what it gained", async () => {
  const sent = changes();
  show("/SVA-1");
  fireEvent.click(screen.getByRole("button", { name: "Stop" }));
  const dialog = within(await screen.findByRole("dialog"));
  fireEvent.click(dialog.getByRole("button", { name: "Stop" }));
  await waitFor(() => expect(sent).toMatchObject([{ type: "improve.stop", args: { id: "i1" } }]));
});

it("asks what becomes of one a person stopped, and merges it by finishing its task", async () => {
  const sent = changes();
  const stopped = {
    ...running,
    state: "ended",
    ended_for: "person",
    start_again: [1000],
    end_values: [880],
  } as Improvement;
  show("/SVA-1", { improvements: [stopped], tries });
  expect(screen.getByText("12% lower")).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Merge" }));
  await waitFor(() => expect(sent).toMatchObject([{ type: "task.update", args: { id: "t1", status: "s2" } }]));
});

it("says to look first at a gain that was gone at the end", () => {
  const gone = {
    ...running,
    state: "ended",
    ended_for: "tries",
    start_again: [1000],
    end_values: [1010],
  } as Improvement;
  show("/SVA-1", { improvements: [gone], tries });
  expect(screen.getByText(/no better once more at the end/)).toBeInTheDocument();
});

it("merges one itself where the project's work merges only when somebody says so", async () => {
  changes();
  const merged: unknown[] = [];
  server.post("/api/v1/w/acme/tasks/SVA-1/merge", (body: unknown) => {
    merged.push(body);
    return { operation: {} };
  });
  const ended = {
    ...running,
    state: "ended",
    ended_for: "person",
    start_again: [1000],
    end_values: [880],
  } as Improvement;
  show("/SVA-1", {
    improvements: [ended],
    tries,
    project_sources: [{ id: "so1", project_id: "p1", mode: "worktree", merge: "ask" }],
  });
  fireEvent.click(screen.getByRole("button", { name: "Merge" }));
  await waitFor(() => expect(merged).toMatchObject([{ intent: "merge" }]));
});
