// @vitest-environment jsdom
// Deleting the workspace (settings/workspace/delete-workspace.tsx) while its
// agents are at work (runners design v3.2, 3.5): refused with what is at
// work as counts, never ids, and the runs offered to be stopped.

import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { clearOutbox } from "@/data/mutate";
import { clearStore, loadBootstrap } from "@/data/store";
import { DeleteWorkspaceDialog } from "@/settings/workspace/delete-workspace";
import { type FakeServer, fakeServer, refuse } from "@/test/fake-server";
import { WithQuery } from "@/test/query";
import type { Member, User, Workspace } from "@/types/core";
import type { Run } from "@/types/runs";
import { TooltipProvider } from "@/ui/tooltip";

const CHANGES = "/api/v1/w/acme/changes?events=1";
const owner = { user_id: "u1", role: "owner", name: "Ann", kind: "person", handle: "ann" } as Member;
const workspace = { id: "w", slug: "acme", name: "Acme" } as Workspace;
let server: FakeServer;

const run = (id: string, state: Run["state"]) =>
  ({ id, thread_id: `th-${id}`, agent_id: "a1", state, requested_at: 1 }) as Run;

beforeEach(() => {
  server = fakeServer();
});

afterEach(() => {
  cleanup();
  void clearOutbox();
});

function show(runs: Run[]) {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: owner,
    user: { id: "u1" } as User,
    workspace,
    members: [owner],
    runs,
  });
  render(
    <MemoryRouter>
      <TooltipProvider>
        <DeleteWorkspaceDialog workspace={workspace} onClose={() => {}} />
      </TooltipProvider>
    </MemoryRouter>,
    { wrapper: WithQuery },
  );
}

describe("deleting a workspace whose agents are at work", () => {
  it("says what is at work as counts, and stops the runs on request", async () => {
    show([run("r1", "running"), run("r2", "claimed"), run("r3", "done")]);
    server.post(CHANGES, refuse(409, "in use", "in_use", { counts: { runs: 2, operations: 1, quarantined: 0 } }));
    fireEvent.change(screen.getByLabelText(/^Type the workspace's address/), { target: { value: "acme" } });
    fireEvent.click(screen.getByRole("button", { name: "Delete workspace" }));
    expect(
      await screen.findByText(
        "Not deleted: agents are at work in it (2 agents and 1 merge or removal). Stop them, then delete it once they end.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByText(/^A merge or removal that started cannot be stopped/)).toBeInTheDocument();
    const sent: unknown[] = [];
    server.post(CHANGES, (body: { changes: unknown[] }) => {
      sent.push(...body.changes);
      return { results: body.changes.map(() => ({})) };
    });
    fireEvent.click(screen.getByRole("button", { name: "Stop all 2 at work" }));
    expect(await screen.findByText("Stopping 2 agents. Delete it once they end.")).toBeInTheDocument();
    await waitFor(() =>
      expect(sent).toEqual([
        expect.objectContaining({ type: "run.stop", args: { id: "r1" } }),
        expect.objectContaining({ type: "run.stop", args: { id: "r2" } }),
      ]),
    );
  });
});
