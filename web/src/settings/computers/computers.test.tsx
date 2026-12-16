// @vitest-environment jsdom
// Settings → Computers (settings/computers/computers.tsx): a member who may
// only read sees their computers and no way to change them; a pause or a
// removal the server refuses says why.

import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import type { Member, User, Workspace } from "@/types/core";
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

function show(me: Partial<Member>) {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: { user_id: "u1", role: "member", name: "Me", kind: "person", handle: "me", ...me } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
  });
  const server = fakeServer();
  server.get("/api/v1/w/acme/runners", { runners: [laptop] });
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

  it("says why a removal was refused, and keeps the computer", async () => {
    const server = show({});
    server.del("/api/v1/w/acme/runners/r1", refuse(403, "a computer is changed by its owner or an admin"));
    fireEvent.click(await screen.findByRole("button", { name: "Remove" }));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Remove" }));
    expect(await screen.findByText("a computer is changed by its owner or an admin")).toBeTruthy();
    expect(screen.getByText("Laptop")).toBeTruthy();
  });
});
