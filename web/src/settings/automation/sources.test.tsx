// @vitest-environment jsdom
// Settings → Repository sources (settings/automation/sources.tsx): an
// install admin adds and edits sources; a workspace admin who is not one
// sees them, syncs and removes them, and is told who sets them up.

import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { beforeEach, describe, expect, it } from "vitest";
import { useSession } from "@/auth/session";
import { clearStore, loadBootstrap } from "@/data/store";
import type { Member, User, Workspace } from "@/types/core";
import { SourcesPage } from "@/settings/automation/sources";
import { fakeServer } from "@/test/fake-server";
import { WithQuery } from "@/test/query";
import { TooltipProvider } from "@/ui/tooltip";

const show = () =>
  render(
    <MemoryRouter>
      <TooltipProvider>
        <WithQuery>
          <SourcesPage />
        </WithQuery>
      </TooltipProvider>
    </MemoryRouter>,
  );

describe("SourcesPage", () => {
  beforeEach(() => {
    clearStore();
    loadBootstrap("acme", {
      seq: 1,
      me: { user_id: "u1", role: "admin", name: "Me", kind: "person", handle: "me" } as Member,
      user: { id: "u1" } as User,
      workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    });
    fakeServer().get("/api/v1/w/acme/sources", {
      sources: [
        {
          id: "s1",
          root_doc_id: "d1",
          repo: "https://github.com/acme/docs.git",
          authority: "repo",
          write_mode: "commit",
          created_by: "u0",
          set_by: "u0",
          created_at: 1,
          updated_seq: 1,
        },
      ],
    });
  });

  it("lets an install admin add and edit sources", async () => {
    useSession.setState({ user: { id: "u1", name: "Me", is_admin: true } as User });
    show();
    expect(await screen.findByText("https://github.com/acme/docs.git")).toBeTruthy();
    expect(screen.getByRole("button", { name: /Add repository/ })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Edit" })).toBeTruthy();
    expect(screen.queryByText(/set up by an install admin/)).toBeNull();
  });

  it("shows a workspace admin the sources to sync and remove, and who sets them up", async () => {
    useSession.setState({ user: { id: "u1", name: "Me", is_admin: false } as User });
    show();
    expect(await screen.findByText("https://github.com/acme/docs.git")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /Add repository/ })).toBeNull();
    expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
    expect(screen.getByRole("button", { name: /Sync now/ })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Delete" })).toBeTruthy();
    expect(screen.getByText(/Repository syncing is set up by an install admin/)).toBeTruthy();
  });
});
