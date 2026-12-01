// @vitest-environment jsdom
// A project's own page (insights/project/project-home-page.tsx): its name,
// what it is for and its lead, then its epics, its current cycle, what
// changed, what waits on me, who works there and its pages, each kept to
// this project. A new project's panels each say where to start.

import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Link, MemoryRouter, Route, Routes } from "react-router";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { clearStore, loadBootstrap, useStore } from "@/data/store";
import { serverDay } from "@/lib/time";
import { ProjectHomePage } from "@/insights/project/project-home-page";
import { type FakeServer, fakeServer } from "@/test/fake-server";
import { WithQuery } from "@/test/query";
import type { Cycle, Member, Project, Status, Task, User, Workspace } from "@/types/core";
import type { AgentState, Dashboard } from "@/types/dashboard";
import type { Doc } from "@/types/docs";
import { TooltipProvider } from "@/ui/tooltip";

const DASHBOARD = "/api/v1/w/acme/dashboard?project=SVA";
const me = { user_id: "u1", role: "admin", name: "Ana", kind: "person", handle: "ana" } as Member;
const lena = { user_id: "u2", role: "member", name: "Lena", kind: "person", handle: "lena" } as Member;
const coder = { user_id: "a1", role: "member", name: "Coder", kind: "agent", handle: "coder" } as Member;
const savanna = { id: "p1", key: "SVA", name: "Savanna", rank: "a", lead_id: "u2" } as Project;
const statuses = [
  { id: "s1", project_id: "p1", name: "Todo", category: "unstarted", rank: "a" },
  { id: "s2", project_id: "p1", name: "Done", category: "done", rank: "b" },
] as Status[];
const task = (over: Partial<Task>) =>
  ({ project_id: "p1", status_id: "s1", priority: 0, rank: "a", created_at: 1, updated_at: 1, ...over }) as Task;
const nothing: Dashboard = {
  waiting_on_me: [],
  asked_of_me: [],
  epics: [],
  flow: { by_status: [], weekly: [], waiting: [] },
  agents: [],
  recent_decisions: [],
  preferences: [],
};
const working: AgentState = {
  handle: "coder",
  name: "Coder",
  user_id: "a1",
  state: "working",
  task: "SVA-2",
  listening: true,
  listeners: [],
  listening_projects: ["p1"],
  listening_outside_projects: false,
  open_tasks: 1,
  waiting_on_it: 0,
};

let server: FakeServer;

beforeAll(() => {
  Element.prototype.scrollIntoView = () => {};
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

afterEach(() => vi.unstubAllGlobals());

interface Rows {
  tasks?: Task[];
  cycles?: Cycle[];
  docs?: Doc[];
  /** More projects than the one shown. */
  projects?: Project[];
  /** More members than Ana, Lena and Coder. */
  members?: Member[];
}

function show(project: Project, { projects = [], members = [], ...rows }: Rows, answer: Dashboard) {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    members: [me, lena, coder, ...members],
    projects: [project, ...projects],
    statuses,
    ...rows,
  });
  useStore.setState({ stream: "live", restLoaded: true });
  server = fakeServer();
  server.get(DASHBOARD, answer);
  server.get("/api/v1/w/acme/agents/connection", { agents: [] });
  render(
    <MemoryRouter initialEntries={[`/acme/p/${project.key}`]}>
      <WithQuery>
        <TooltipProvider>
          <Link to="/acme/p/BRG">To Bridge</Link>
          <Routes>
            <Route path="/:ws/p/:key" element={<ProjectHomePage />} />
          </Routes>
        </TooltipProvider>
      </WithQuery>
    </MemoryRouter>,
  );
}

const panel = (name: string) => screen.getByRole("region", { name });

it("shows the project's work, the people and agents in it, and its pages", async () => {
  const today = serverDay();
  show(
    { ...savanna, description: "The **grasslands** game.", settings: { cycles: true } },
    {
      tasks: [
        task({
          id: "t1",
          number: 1,
          key: "SVA-1",
          title: "Draw the lions",
          assignee_id: "u2",
          waiting_on_id: "u1",
          updated_at: 5,
        }),
        task({
          id: "t2",
          number: 2,
          key: "SVA-2",
          title: "Fix the watering hole",
          assignee_id: "a1",
          cycle_id: "c1",
          updated_at: 9,
        }),
      ],
      cycles: [{ id: "c1", project_id: "p1", number: 3, starts_on: today, ends_on: today } as Cycle],
      docs: [
        {
          id: "d1",
          kind: "page",
          title: "Design notes",
          project_id: "p1",
          rank: "a",
          created_by: "u1",
          created_at: 1,
          updated_at: 1,
        },
      ],
    },
    {
      ...nothing,
      epics: [{ id: "e1", name: "Herds", project: "SVA", state: "active", total: 4, done: 1, started: 1 }],
      agents: [working],
    },
  );

  expect(screen.getByRole("heading", { level: 1, name: "Savanna" })).toBeTruthy();
  expect(screen.getByText("grasslands").tagName).toBe("STRONG");
  expect(screen.getByRole("button", { name: "Lead" }).textContent).toContain("Lena");

  expect(
    within(await screen.findByRole("region", { name: "Epics" })).getByRole("link", { name: "Herds" }),
  ).toBeTruthy();
  expect(within(panel("Current cycle")).getByRole("link", { name: "Cycle 3" })).toBeTruthy();
  const changed = within(panel("Recently changed")).getAllByRole("link");
  expect(changed.map((link) => link.textContent)).toEqual(["All tasks", "Fix the watering hole", "Draw the lions"]);
  expect(within(panel("Waiting on me")).getByRole("link", { name: "Draw the lions" })).toBeTruthy();
  const people = within(panel("People and agents"));
  expect(people.getAllByRole("listitem").map((row) => row.textContent)).toEqual([
    expect.stringMatching(/^.*Lena.*Lead.*1 open task$/),
    expect.stringMatching(/Ana.*1 open task$/),
    expect.stringMatching(/Coder.*Working/),
  ]);
  expect(within(panel("Docs")).getByRole("link", { name: "Design notes" }).getAttribute("href")).toBe(
    "/acme/p/SVA/docs/d1",
  );
});

it("gives a new project one line of direction in each panel", async () => {
  show(savanna, {}, nothing);
  expect(within(await screen.findByRole("region", { name: "Epics" })).getByText(/No epics yet/)).toBeTruthy();
  expect(within(panel("Current cycle")).getByText("This project does not plan its work in cycles.")).toBeTruthy();
  expect(within(panel("Recently changed")).getByText(/Press C to make the first one/)).toBeTruthy();
  expect(within(panel("Waiting on me")).getByText("Nothing is waiting on you.")).toBeTruthy();
  expect(within(panel("Docs")).getByText(/No pages yet/)).toBeTruthy();
});

it("says what the project is for, edited in place by an admin", async () => {
  show(savanna, {}, nothing);
  server.post("/api/v1/w/acme/changes?events=1", (body: { changes: unknown[] }) => ({
    results: body.changes.map(() => ({})),
  }));
  await userEvent.click(screen.getByRole("button", { name: "Say what this project is for…" }));
  await userEvent.type(screen.getByRole("textbox", { name: "What this project is for" }), "Lions and zebras");
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  expect(screen.getByText("Lions and zebras")).toBeTruthy();
});

it("offers the people, the tasks and the pages after @ in its description, as a task's does", async () => {
  show(savanna, {}, nothing);
  await userEvent.click(screen.getByRole("button", { name: "Say what this project is for…" }));
  const box = screen.getByRole("textbox", { name: "What this project is for" });
  await userEvent.type(box, "Led by @len");
  await userEvent.keyboard("{Enter}");
  expect(box).toHaveProperty("value", "Led by @lena ");
});

it("drops a description begun in one project when another project's page opens", async () => {
  const bridge = { id: "p2", key: "BRG", name: "Bridge", rank: "b", description: "Tools for the bridge." } as Project;
  show(savanna, { projects: [bridge] }, nothing);
  await userEvent.click(screen.getByRole("button", { name: "Say what this project is for…" }));
  await userEvent.type(screen.getByRole("textbox", { name: "What this project is for" }), "Lions and zebras");
  await userEvent.click(screen.getByRole("link", { name: "To Bridge" }));
  expect(await screen.findByRole("heading", { level: 1, name: "Bridge" })).toBeTruthy();
  expect(screen.queryByRole("textbox", { name: "What this project is for" })).toBeNull();
  expect(screen.getByText("Tools for the bridge.")).toBeTruthy();
});

it("warns of an agent with work here that nothing listening hears here, though it listens elsewhere", async () => {
  const queued: AgentState = {
    ...working,
    state: "has_work",
    task: undefined,
    listening_projects: ["p2"],
    open_tasks: 1,
    waiting_on_it: 1,
  };
  show(
    savanna,
    { tasks: [task({ id: "t1", number: 1, key: "SVA-1", title: "Lions", waiting_on_id: "a1" })] },
    {
      ...nothing,
      agents: [queued],
    },
  );
  await screen.findByRole("region", { name: "Epics" });
  const row = within(panel("People and agents"))
    .getAllByRole("listitem")
    .find((item) => item.textContent?.includes("Coder"));
  expect(row?.textContent).toContain("Work is waiting, nothing is listening");
});

it("leaves out an agent kept to another project, however it listens", async () => {
  const scout = {
    user_id: "a2",
    role: "member",
    name: "Scout",
    kind: "agent",
    handle: "scout",
    scope: { projects: ["p2"] },
  } as Member;
  const listening: AgentState = { ...working, state: "idle", task: undefined, open_tasks: 0 };
  show(
    savanna,
    { members: [scout] },
    {
      ...nothing,
      // A listener of everything puts both on this project's list of listeners.
      agents: [listening, { ...listening, handle: "scout", name: "Scout", user_id: "a2" }],
    },
  );
  await screen.findByRole("region", { name: "Epics" });
  const people = within(panel("People and agents"));
  expect(people.getByText("Coder")).toBeTruthy();
  expect(people.queryByText("Scout")).toBeNull();
});

it("offers as lead only members who are active and may read the project, and still names a lead who is not", async () => {
  const away = { user_id: "u3", role: "member", name: "Sam", kind: "person", handle: "sam", suspended_at: 5 } as Member;
  const other = {
    user_id: "u4",
    role: "member",
    name: "Kai",
    kind: "person",
    handle: "kai",
    scope: { projects: ["p2"] },
  } as Member;
  show({ ...savanna, lead_id: "u3" }, { members: [away, other] }, nothing);
  const lead = screen.getByRole("button", { name: "Lead" });
  expect(lead.textContent).toContain("Sam");
  await userEvent.click(lead);
  const names = screen.getAllByRole("option").map((option) => option.textContent);
  expect(names).toEqual(expect.arrayContaining([expect.stringContaining("Lena"), expect.stringContaining("Coder")]));
  expect(names.some((name) => name?.includes("Kai"))).toBe(false);
  expect(names.filter((name) => name?.includes("Sam"))).toHaveLength(1);
});
