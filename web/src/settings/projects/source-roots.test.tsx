// @vitest-environment jsdom
// A project's Source under the folders rule of the workspace agents design
// ("A project's folder"): a workspace admin who is not an install admin is
// told which folders may be used, or that only an install admin sets one;
// `outside_roots` refused in words; an install admin sees a folder outside
// the workspace's folders flagged, and is held to none of it.

import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useSession } from "@/auth/session";
import { clearStore, loadBootstrap } from "@/data/store";
import { ProjectSource } from "@/settings/projects/source";
import type { SourceRead } from "@/settings/projects/source-data";
import { type FakeServer, fakeServer, refuse } from "@/test/fake-server";
import { WithQuery } from "@/test/query";
import type { Member, Project, User, Workspace } from "@/types/core";
import type { Source } from "@/types/sources";
import type { WorkspaceAgents } from "@/types/workspace-agents";
import { TooltipProvider } from "@/ui/tooltip";
import { refusalWords } from "@/insights/agents/request-words";

const PATH = "/api/v1/w/acme/projects/SVA/source";
const project = { id: "p1", key: "SVA", name: "Samurai", rank: "a" } as Project;
const admin = { user_id: "u1", role: "admin", name: "Ann", kind: "person", handle: "ann" } as Member;
let server: FakeServer;

const ready: Source = {
  id: "s1",
  project_id: "p1",
  path: "/srv/acme/game",
  mode: "worktree",
  base: "main",
  merge: "auto",
  push: "after_merge",
  rev: 3,
  state: "ready",
  checked_at: Date.now() - 60_000,
  checking: false,
};

const read = (source: Source | null): SourceRead => ({
  source,
  in_use: { runs: 0, operations: 0, quarantined: 0 },
  worktrees: [],
});

const grant = (roots: string[]): WorkspaceAgents => ({
  workspace_id: "w",
  enabled: true,
  parallel: null,
  allowed: true,
  ceiling: null,
  limit: 2,
  roots,
});

beforeEach(() => {
  server = fakeServer();
  server.get("/api/v1/w/acme/list/secrets", { secrets: [] });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  useSession.setState({ user: null });
});

function show(answer: SourceRead, roots: string[] | null, installAdmin = false) {
  clearStore();
  useSession.setState({ user: { id: "u1", name: "Ann", is_admin: installAdmin } as User });
  loadBootstrap("acme", {
    seq: 1,
    me: admin,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    projects: [project],
    workspace_agents: roots === null ? [] : [grant(roots)],
  });
  server.get(PATH, answer);
  render(
    <MemoryRouter>
      <TooltipProvider>
        <ProjectSource project={project} />
      </TooltipProvider>
    </MemoryRouter>,
    { wrapper: WithQuery },
  );
}

describe("the folders a workspace admin may use", () => {
  it("says which folders may be used, and the outside_roots refusal in words", async () => {
    show(read(null), ["/srv/acme", "/srv/shared"]);
    expect(
      await screen.findByText("Inside one of the folders this workspace may use: /srv/acme, /srv/shared."),
    ).toBeInTheDocument();
    server.put(PATH, refuse(403, "outside /srv/acme, /srv/shared", "outside_roots"));
    fireEvent.change(screen.getByLabelText("Folder"), { target: { value: "/home/ann/game" } });
    fireEvent.click(screen.getByRole("button", { name: "Set its folder" }));
    expect(
      await screen.findByText("That folder is not inside the folders this workspace may use: /srv/acme, /srv/shared."),
    ).toBeInTheDocument();
  });

  it("offers no first folder when the workspace was given none: only an install admin sets it", async () => {
    show(read(null), []);
    expect(await screen.findByText("Only an install admin can set this project's folder.")).toBeInTheDocument();
    expect(screen.queryByLabelText("Folder")).toBeNull();
    expect(screen.queryByRole("button", { name: "Set its folder" })).toBeNull();
  });

  it("keeps the folder and the mode when the workspace was given none, and saves the policy", async () => {
    show(read(ready), []);
    const bodies: unknown[] = [];
    server.put(PATH, (body: unknown) => {
      bodies.push(body);
      return { source: { ...ready, merge: "ask", rev: 4 } };
    });
    fireEvent.click(await screen.findByRole("button", { name: "Change" }));
    expect(screen.getByLabelText("Folder")).toHaveAttribute("readonly");
    expect(screen.getByLabelText("How agents work in it")).toBeDisabled();
    expect(screen.getByText("Only an install admin can set this project's folder.")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Merging finished work"), { target: { value: "ask" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(bodies).toEqual([expect.objectContaining({ path: "/srv/acme/game", mode: "worktree", merge: "ask" })]),
    );
  });

  it("holds an install admin to none of it, and flags a folder outside the workspace's folders", async () => {
    show(read({ ...ready, outside_roots: true }), [], true);
    expect(await screen.findByText("Outside the folders this workspace was given")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Change" }));
    expect(screen.getByLabelText("Folder")).not.toHaveAttribute("readonly");
    expect(screen.queryByText("Only an install admin can set this project's folder.")).toBeNull();
  });

  it("says nothing new against a server before the workspace agents", async () => {
    show(read(null), null);
    expect(
      await screen.findByText("Set the folder of this project's code to let its agents start."),
    ).toBeInTheDocument();
    expect(screen.queryByText(/folders this workspace may use/)).toBeNull();
  });
});

describe("the machine's refusal", () => {
  it("says a folder that leads outside, as the machine found it, in words", () => {
    expect(refusalWords({ state: "refused", reason: "outside_roots" })).toBe(
      "The folder, as the machine found it, leads outside the folders this workspace may use. Choose one inside them.",
    );
  });
});

describe("whose merge commits are", () => {
  it("says the repository's identity, or Quadit's when git has none, for a worktree source", async () => {
    show(read({ ...ready, merge_identity: "quadit" }), null);
    expect(
      await screen.findByText(/^Merge commits are made as Quadit <quadit@localhost>: git has no name and email set/),
    ).toBeInTheDocument();
    cleanup();
    show(read({ ...ready, merge_identity: "repository" }), null);
    expect(await screen.findByText("Merge commits are made as the repository's own git identity.")).toBeInTheDocument();
  });

  it("says nothing when not read, nor for a folder worked in place", async () => {
    show(read({ ...ready, merge_identity: "" }), null);
    expect(await screen.findByText("Ready")).toBeInTheDocument();
    expect(screen.queryByText(/^Merge commits are made as/)).toBeNull();
    cleanup();
    show(read({ ...ready, mode: "in_place", merge_identity: "quadit" }), null);
    expect(await screen.findByText("Ready")).toBeInTheDocument();
    expect(screen.queryByText(/^Merge commits are made as/)).toBeNull();
  });
});
