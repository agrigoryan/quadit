// @vitest-environment jsdom
// Another provider for the work of one at its usage limit
// (insights/agents/go-on-with.tsx), beside the run that waits.

import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { clearOutbox } from "@/data/mutate";
import { clearStore, getState, loadBootstrap } from "@/data/store";
import { GoOnWith } from "@/insights/agents/go-on-with";
import { type FakeServer, fakeServer } from "@/test/fake-server";
import type { Member, User, Workspace } from "@/types/core";
import type { Run, WaitsFor } from "@/types/runs";

const admin = { user_id: "u1", role: "admin", name: "Ann", kind: "person", handle: "ann" } as Member;
const held: WaitsFor = { reason: "account_held", program: "claude", until: 1, goes_on_with: ["codex", "agy"] };
let server: FakeServer;
let sent: unknown[];

beforeEach(() => {
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  sent = [];
  server = fakeServer();
  server.post("/api/v1/w/acme/changes?events=1", (body: { changes: unknown[] }) => {
    sent.push(...body.changes);
    return { results: body.changes.map(() => ({})) };
  });
});
afterEach(() => {
  cleanup();
  void clearOutbox();
});

function show(thread: string, waits = held, me = admin) {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    members: [me],
    projects: [{ id: "p1", key: "SVA", name: "Savanna" }],
    tasks: [
      {
        id: "t1",
        key: "SVA-1",
        project_id: "p1",
        thread_id: "th1",
        model: "big",
        effort: "high",
        program: "claude",
      },
    ],
    chats: [{ id: "c1", key: "C-1", project_id: "p1", thread_id: "th2", agent_id: "a1" }],
    workspace_agents: [{ workspace_id: "w", enabled: true, allowed: true, parallel: null, ceiling: null, limit: 4 }],
  });
  render(<GoOnWith run={{ id: "r1", thread_id: thread, project_id: "p1" } as Run} waits={waits} />);
}
const button = (provider: string) => screen.getByRole("button", { name: `Continue with ${provider}` });

describe("GoOnWith", () => {
  it("chooses the other provider for the task, its level going along, its model not", async () => {
    show("th1");
    expect(button("Antigravity")).toBeVisible();
    fireEvent.click(button("Codex"));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({
      type: "task.update",
      args: { id: "t1", program: "codex", model: null, effort: "high" },
    });
  });

  it("chooses it for the chat", async () => {
    show("th2");
    fireEvent.click(button("Codex"));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({ type: "chat.set_model", args: { id: "c1", program: "codex" } });
  });

  it("ticked, sets it for every time, and chooses nothing for the task alone", async () => {
    show("th1");
    fireEvent.click(screen.getByRole("checkbox", { name: "Every time Claude Code is at its limit" }));
    fireEvent.click(button("Codex"));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({ type: "workspace.agents.set", args: { at_limit: { claude: "codex" } } });
    expect(getState().collections.tasks.t1?.program).toBe("claude");
  });

  it("offers every time to who may set it alone, and nothing where nothing could go on", () => {
    show("th1", held, { ...admin, role: "member" });
    expect(button("Codex")).toBeVisible();
    expect(screen.queryByRole("checkbox")).toBeNull();
    cleanup();
    show("th1", { ...held, goes_on_with: undefined });
    expect(screen.queryByRole("button")).toBeNull();
  });
});
