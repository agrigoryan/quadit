// @vitest-environment jsdom
// Settings → Computers (settings/computers/computers.tsx): a member who may
// only read sees their computers and no way to change them; a pause or a
// removal the server refuses says why.

import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { type BootstrapData, clearStore, loadBootstrap } from "@/data/store";
import type { Member, User, Workspace } from "@/types/core";
import type { Computer, ComputerWorktree } from "@/types/runners";
import { ComputersPage } from "@/settings/computers/computers";
import { fakeServer, refuse } from "@/test/fake-server";
import { WithQuery } from "@/test/query";
import { TooltipProvider } from "@/ui/tooltip";

const laptop = {
  id: "r1",
  owner_id: "u1",
  name: "Laptop",
  parallel: 2,
  paused: false,
  created_at: 1,
  online: false,
  details: true,
  folders: [],
  accounts: [],
};

function show(me: Partial<Member>, computer: typeof laptop | Computer = laptop, more: Partial<BootstrapData> = {}) {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: { user_id: "u1", role: "member", name: "Me", kind: "person", handle: "me", ...me } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    ...more,
  });
  const server = fakeServer();
  server.get("/api/v1/w/acme/runners", { runners: [computer] });
  render(
    <MemoryRouter>
      <TooltipProvider>
        <WithQuery>
          <ComputersPage />
        </WithQuery>
      </TooltipProvider>
    </MemoryRouter>,
  );
  return server;
}

describe("ComputersPage", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("shows a member who may only read their computers, and no way to change them", async () => {
    show({ scope: { read_only: true } });
    expect(await screen.findByText("Laptop")).toBeTruthy();
    for (const name of ["Rename", "Pause", "Remove"]) expect(screen.queryByRole("button", { name })).toBeNull();
  });

  it("says why a pause was refused", async () => {
    const server = show({});
    server.patch("/api/v1/w/acme/runners/r1", refuse(403, "this credential is read-only"));
    fireEvent.click(await screen.findByRole("button", { name: "Pause" }));
    expect(await screen.findByText("this credential is read-only")).toBeTruthy();
  });

  it("says to an admin who does not own the computer that its owner is asked and pushes, the folder quoted for the shell", async () => {
    show(
      { role: "admin" },
      {
        ...laptop,
        owner_id: "u2",
        folders: [
          {
            project_id: "p3",
            project_key: "WEB",
            label: "~/Bea's Game",
            mode: "worktree",
            merge: "ask",
            push: "never",
          },
        ],
      },
    );
    expect(await screen.findByText("Merging: asks its owner first")).toBeTruthy();
    expect(screen.getByText("Pushing: never pushes; its owner does")).toBeTruthy();
    expect(screen.queryByText(/^(Merging|Pushing):.*\byou/)).toBeNull();
    expect(screen.getByText("quadit runner add WEB '~/Bea'\\''s Game' --merge auto")).toBeTruthy();
    expect(screen.getByText("quadit runner add WEB '~/Bea'\\''s Game' --push after_merge")).toBeTruthy();
  });

  it("shows each folder's mode and base, and under a worktree folder its worktrees in words", async () => {
    const now = Date.now();
    const tree = (over: Partial<ComputerWorktree>): ComputerWorktree => ({
      id: "w1",
      runner_id: "r1",
      project_id: "p1",
      task_id: "t1",
      task_key: "SVA-12",
      path: "~/.quadit/worktrees/SVA/SVA-12",
      branch: "quadit/SVA-12-boss-fight",
      base: "main",
      ahead: 3,
      behind: 0,
      dirty: 2,
      pushed: false,
      merged: false,
      bytes: 3 * 1024 * 1024,
      told_at: now - 60_000,
      created_at: 1,
      updated_seq: 1,
      ...over,
    });
    show(
      {},
      {
        ...laptop,
        folders: [
          {
            project_id: "p1",
            project_key: "SVA",
            label: "~/game",
            mode: "worktree",
            worktrees: [
              tree({}),
              tree({
                id: "w2",
                task_id: "t2",
                task_key: "SVA-9",
                branch: "quadit/SVA-9-menu",
                base: "release",
                ahead: 0,
                dirty: 0,
                merged: true,
                kept: "in_use",
                bytes: 512,
                told_at: now - 2 * 3_600_000,
              }),
            ],
          },
          { project_id: "p2", project_key: "OPS", label: "~/ops", mode: "in_place" },
          {
            project_id: "p3",
            project_key: "WEB",
            label: "~/web",
            mode: "worktree",
            base: "develop",
            merge: "ask",
            push: "never",
          },
        ],
      },
    );
    expect(
      await screen.findByText(
        "Each task in its own worktree, made from the default branch (origin's, or the checkout's own when there is no remote)",
      ),
    ).toBeTruthy();
    expect(screen.getByText("In the folder itself")).toBeTruthy();
    expect(screen.getByText("Each task in its own worktree, made from develop")).toBeTruthy();
    // A worktree folder's merging and pushing: the defaults where its computer has not said, and what it set.
    expect(screen.getAllByText("Merging: merges by itself")).toHaveLength(1);
    expect(
      screen.getAllByText("Pushing: after it merges, pushes to origin if only the tasks' work would go"),
    ).toHaveLength(1);
    expect(screen.getByText("Merging: asks you first")).toBeTruthy();
    expect(screen.getByText("Pushing: never pushes; you do")).toBeTruthy();
    // The one flag changed (the command keeps the rest), the folder one argument for the shell.
    expect(screen.getByText("quadit runner add WEB '~/web' --merge auto")).toBeTruthy();
    expect(screen.getByText("quadit runner add WEB '~/web' --push after_merge")).toBeTruthy();
    // The page changes neither: that is the computer's, or the desktop app's.
    expect(screen.queryByRole("button", { name: /Ask first|Never push/ })).toBeNull();
    const trees = screen.getByRole("list", { name: "Worktrees of SVA" });
    expect(within(trees).getByRole("link", { name: "SVA-12" })).toBeTruthy();
    // Each worktree says the base it was made from, which may not be the folder's.
    expect(within(trees).getByText("quadit/SVA-12-boss-fight from main")).toBeTruthy();
    expect(within(trees).getByText("3 commits · 2 files not committed · not pushed · 3.0 MB")).toBeTruthy();
    expect(within(trees).getByText("quadit/SVA-9-menu from release")).toBeTruthy();
    expect(within(trees).getByText("merged into release · 512 B · kept: in use · told 2h ago")).toBeTruthy();
    // Removing one is the desktop app's, on this computer.
    expect(within(trees).queryByRole("button")).toBeNull();
    // Sessions come to the computer's owner alone: none here, no line to run.
    expect(within(trees).queryByText(/--resume/)).toBeNull();
  });

  it("gives the computer's owner each agent's current session in a worktree, but not where a run works", async () => {
    const S1 = "0b9a77c2-1111-4222-8333-444455556666";
    const S2 = "1c0b88d3-1111-4222-8333-444455556666";
    const S3 = "2d1c99e4-1111-4222-8333-444455556666";
    const tree = {
      runner_id: "r1",
      project_id: "p1",
      base: "main",
      ahead: 1,
      behind: 0,
      dirty: 0,
      pushed: false,
      merged: false,
      told_at: Date.now(),
      created_at: 1,
      updated_seq: 1,
    };
    show(
      {},
      {
        ...laptop,
        folders: [
          {
            project_id: "p1",
            project_key: "SVA",
            label: "~/game",
            mode: "worktree",
            worktrees: [
              {
                ...tree,
                id: "w1",
                task_id: "t1",
                task_key: "SVA-12",
                path: "~/.quadit/worktrees/SVA/SVA-12",
                branch: "quadit/SVA-12-boss-fight",
                sessions: [
                  { agent_id: "a1", program: "claude", session: S1, generation: 1 },
                  { agent_id: "a1", program: "claude", session: S2, generation: 2 },
                ],
              },
              {
                ...tree,
                id: "w2",
                task_id: "t2",
                task_key: "SVA-13",
                path: "~/.quadit/worktrees/SVA/SVA-13",
                branch: "quadit/SVA-13-menu",
                sessions: [{ agent_id: "a1", program: "claude", session: S3, generation: 1 }],
              },
            ],
          },
        ],
      },
      {
        members: [{ user_id: "a1", handle: "ada", name: "Ada", kind: "agent", role: "member" }],
        // A run hangs on its task's thread.
        tasks: [{ id: "t2", key: "SVA-13", thread_id: "th2", project_id: "p1" }] as never,
        runs: [{ id: "x1", thread_id: "th2", runner_id: "r1", state: "running" }] as never,
      },
    );
    expect(await screen.findByText("To go on with @ada's session in a terminal")).toBeTruthy();
    expect(screen.getByText(`cd -- ~/'.quadit/worktrees/SVA/SVA-12' && claude --resume ${S2}`)).toBeTruthy();
    expect(screen.queryByText(new RegExp(S1))).toBeNull();
    // Its agent is using that session: no line to take it over.
    expect(screen.getByText(/^a run is working in it/)).toBeTruthy();
    expect(screen.queryByText(new RegExp(S3))).toBeNull();
  });

  it("says why a removal was refused, and keeps the computer", async () => {
    const server = show({});
    server.del("/api/v1/w/acme/runners/r1", refuse(403, "a computer is changed by its owner or an admin"));
    fireEvent.click(await screen.findByRole("button", { name: "Remove" }));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Remove" }));
    expect(await screen.findByText("a computer is changed by its owner or an admin")).toBeTruthy();
    expect(screen.getByText("Laptop")).toBeTruthy();
  });
});
