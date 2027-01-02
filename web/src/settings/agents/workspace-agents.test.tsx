// @vitest-environment jsdom
// The workspace's use of the install's agents on its Agents page
// (settings/agents/workspace-agents.tsx; workspace agents design, "Pages"):
// the admins' switch and runs at once within the ceiling, the folders to
// admins alone, and the sentence when the install's admin has not allowed it.

import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, beforeEach, describe, expect, it } from "vitest";
import { clearOutbox } from "@/data/mutate";
import { queryClient } from "@/data/query";
import { clearStore, getState, loadBootstrap } from "@/data/store";
import { WorkspaceAgentsSection, parallelWrong } from "@/settings/agents/workspace-agents";
import { type FakeServer, fakeServer, refuse } from "@/test/fake-server";
import type { Member, User, Workspace } from "@/types/core";
import type { WorkspaceAgents } from "@/types/workspace-agents";

const CHANGES = "/api/v1/w/acme/changes?events=1";
const admin = { user_id: "u1", role: "admin", name: "Ann", kind: "person", handle: "ann" } as Member;
const member = { ...admin, role: "member" } as Member;
const workspace = { id: "w", slug: "acme", name: "Acme" } as Workspace;
let server: FakeServer;

const row = (over: Partial<WorkspaceAgents> = {}): WorkspaceAgents => ({
  workspace_id: "w",
  enabled: true,
  parallel: null,
  allowed: true,
  ceiling: 4,
  limit: 4,
  ...over,
});

beforeAll(() => {
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

beforeEach(() => {
  server = fakeServer();
  queryClient.clear();
  server.get("/api/v1/w/acme/agents/host", { programs: [] });
});

afterEach(() => {
  cleanup();
  void clearOutbox();
});

function show(me: Member, rows: WorkspaceAgents[]) {
  clearStore();
  loadBootstrap("acme", { seq: 1, me, user: { id: "u1" } as User, workspace, members: [me], workspace_agents: rows });
  render(
    <QueryClientProvider client={queryClient}>
      <WorkspaceAgentsSection />
    </QueryClientProvider>,
  );
}

function accept() {
  const sent: unknown[] = [];
  server.post(CHANGES, (body: { changes: unknown[] }) => {
    sent.push(...body.changes);
    return { results: body.changes.map(() => ({})) };
  });
  return sent;
}

describe("the workspace's agents", () => {
  it("shows nothing for a server that sends no row", () => {
    show(admin, []);
    expect(screen.queryByText("Agents in this workspace")).toBeNull();
  });

  it("says plainly that the install's admin has not allowed agents here, and offers nothing to change", () => {
    show(admin, [row({ allowed: false, roots: [] })]);
    expect(screen.getByText(/^The install's admin has not allowed agents in this workspace\./)).toBeInTheDocument();
    expect(screen.queryByRole("switch")).toBeNull();
  });

  it("turns the workspace's agents off for an admin, shown at once", async () => {
    show(admin, [row({ roots: [] })]);
    const sent = accept();
    const sw = screen.getByRole("switch", { name: /^Run agents in this workspace/ });
    expect(sw).toBeChecked();
    fireEvent.click(sw);
    await waitFor(() =>
      expect(sent).toEqual([expect.objectContaining({ type: "workspace.agents.set", args: { enabled: false } })]),
    );
    expect(getState().collections.workspace_agents.w?.enabled).toBe(false);
  });

  it("sets the runs at once within the ceiling, empty as the ceiling", async () => {
    show(admin, [row({ parallel: 2, limit: 2, roots: [] })]);
    const sent = accept();
    const field = screen.getByLabelText("Agents at work at once");
    expect(field).toHaveValue(2);
    expect(
      screen.getByText(/^At most 4, the most the install's admin gives this workspace\. Empty: 4\. Now: 2\./),
    ).toBeInTheDocument();
    fireEvent.change(field, { target: { value: "5" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("At most 4, the most the install's admin gives this workspace")).toBeInTheDocument();
    expect(sent).toEqual([]);
    fireEvent.change(field, { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(sent).toEqual([expect.objectContaining({ type: "workspace.agents.set", args: { parallel: null } })]),
    );
  });

  it("shows the server's refusal of the runs at once", async () => {
    show(admin, [row({ ceiling: null, limit: 8, roots: [] })]);
    server.post(CHANGES, refuse(400, "more than the install runs at once"));
    expect(screen.getByText("Empty: as many as the install allows. Now: 8.")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Agents at work at once"), { target: { value: "20" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("more than the install runs at once");
  });

  it("shows an admin the folders projects may use, or that only an install admin sets one", () => {
    show(admin, [row({ roots: ["/srv/acme", "/srv/shared"] })]);
    expect(screen.getByRole("list", { name: "Folders projects may use" })).toHaveTextContent("/srv/acme/srv/shared");
    cleanup();
    show(admin, [row({ roots: [] })]);
    expect(screen.getByText("None: only an install admin can set a project's folder.")).toBeInTheDocument();
  });

  it("sets which provider goes on with the work of one at its usage limit, of those there are", async () => {
    const at = { checked_at: 1, found: true, models: [] };
    server.get("/api/v1/w/acme/agents/host", {
      where: "here",
      programs: [
        { program: "claude", ...at },
        { program: "codex", ...at },
        { program: "agy", ...at, found: false },
      ],
      logins: ["claude", "codex", "agy"].map((program) => ({ program, signed_in: true })),
    });
    show(admin, [row({ at_limit: { codex: "claude" }, roots: [] })]);
    const sent = accept();
    await waitFor(() => expect(screen.queryByLabelText("When Antigravity is at its usage limit")).toBeNull());
    expect(screen.getByLabelText("When Codex is at its usage limit")).toHaveValue("claude");
    const claude = screen.getByLabelText("When Claude Code is at its usage limit");
    expect(claude).toHaveDisplayValue("Wait until it resets");
    fireEvent.change(claude, { target: { value: "codex" } });
    await waitFor(() =>
      expect(sent).toEqual([
        expect.objectContaining({ type: "workspace.agents.set", args: { at_limit: { claude: "codex" } } }),
      ]),
    );
    expect(getState().collections.workspace_agents.w?.at_limit).toEqual({ codex: "claude", claude: "codex" });
    fireEvent.change(claude, { target: { value: "" } });
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(getState().collections.workspace_agents.w?.at_limit).toEqual({ codex: "claude" });
  });

  it("keeps a rule in sight while the provider it names is gone, to take it back", async () => {
    const program = (name: string, found: boolean) => ({ program: name, checked_at: 1, found, models: [] });
    server.get("/api/v1/w/acme/agents/host", {
      where: "here",
      programs: [program("claude", true), program("codex", false), program("agy", false)],
      logins: ["claude", "codex", "agy"].map((name) => ({ program: name, signed_in: name === "claude" })),
    });
    show(admin, [row({ at_limit: { claude: "codex" }, roots: [] })]);
    await waitFor(() => expect(screen.queryByLabelText("When Antigravity is at its usage limit")).toBeNull());
    expect(screen.getByLabelText("When Claude Code is at its usage limit")).toHaveValue("codex");
  });

  it("shows a member the switch it cannot flip and the runs at once in force, and no folders", () => {
    show(member, [row({ limit: 3 })]);
    expect(screen.getByRole("switch", { name: /^Run agents in this workspace/ })).toBeDisabled();
    expect(screen.getByText("Agents at work at once here: 3.")).toBeInTheDocument();
    expect(screen.queryByLabelText("Agents at work at once")).toBeNull();
    expect(screen.queryByText("Folders projects may use")).toBeNull();
  });

  it("shows a project-limited admin the read-only view, matching the server rule", () => {
    show({ ...admin, scope: { projects: ["p1"] } }, [row({ limit: 3 })]);
    expect(screen.getByRole("switch", { name: /^Run agents in this workspace/ })).toBeDisabled();
    expect(screen.getByText("Agents at work at once here: 3.")).toBeInTheDocument();
    expect(screen.queryByLabelText("Agents at work at once")).toBeNull();
    expect(screen.queryByText("Folders projects may use")).toBeNull();
  });
});

describe("parallelWrong", () => {
  it("takes empty, or 1 up to the ceiling", () => {
    expect(parallelWrong(undefined, 2)).toBe("");
    expect(parallelWrong(2, 2)).toBe("");
    expect(parallelWrong(9, null)).toBe("");
    expect(parallelWrong(0, null)).toBe("At least 1, or empty");
    expect(parallelWrong(3, 2)).toBe("At most 2, the most the install's admin gives this workspace");
  });
});
