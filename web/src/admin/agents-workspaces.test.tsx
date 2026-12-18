// @vitest-environment jsdom
// The install admin's grant of the agents to each workspace
// (admin/agents-workspaces.tsx), against mocked answers of the routes of the
// workspace agents design ("API"): allowed and the ceiling saved as they
// change, folders added and taken away, runs under way and the note on
// projects' folders outside the workspace's folders.

import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { WorkspacesSection } from "@/admin/agents-workspaces";
import { type FakeServer, fakeServer, refuse } from "@/test/fake-server";
import { WithQuery } from "@/test/query";
import type { WorkspaceGrant } from "@/types/workspace-agents";

const PATH = "/api/v1/admin/agents/workspaces";
let server: FakeServer;

const grant = (over: Partial<WorkspaceGrant> = {}): WorkspaceGrant => ({
  workspace: { id: "w1", slug: "acme", name: "Acme" },
  allowed: true,
  ceiling: null,
  roots: [],
  enabled: true,
  parallel: null,
  runs: 0,
  sources_outside_roots: 0,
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
});

afterEach(() => vi.unstubAllGlobals());

function open(list: WorkspaceGrant[]) {
  server.get(PATH, list);
  const sent: unknown[] = [];
  server.patch(`${PATH}/w1`, (body: unknown) => {
    sent.push(body);
    return { ...list[0], ...(body as Partial<WorkspaceGrant>) };
  });
  render(<WorkspacesSection />, { wrapper: WithQuery });
  return sent;
}

describe("workspaces", () => {
  it("lists each workspace with its runs under way and whether its admins turned agents off", async () => {
    open([grant({ runs: 2, enabled: false }), grant({ workspace: { id: "w2", slug: "b", name: "Beta" }, runs: 1 })]);
    const acme = await screen.findByRole("listitem", { name: "Acme (/acme)" });
    expect(within(acme).getByText("/acme")).toBeInTheDocument();
    expect(within(acme).getByText("2 runs under way")).toBeInTheDocument();
    expect(within(acme).getByText("Turned off by its admins")).toBeInTheDocument();
    const beta = screen.getByRole("listitem", { name: "Beta (/b)" });
    expect(within(beta).getByText("/b")).toBeInTheDocument();
    expect(within(beta).getByText("1 run under way")).toBeInTheDocument();
    expect(within(beta).queryByText("Turned off by its admins")).toBeNull();
  });

  it("distinguishes workspaces that share a display name by their slug", async () => {
    open([
      grant({ workspace: { id: "w1", slug: "eng-us", name: "Engineering" } }),
      grant({ workspace: { id: "w2", slug: "eng-eu", name: "Engineering" } }),
    ]);
    expect(await screen.findByRole("listitem", { name: "Engineering (/eng-us)" })).toBeInTheDocument();
    expect(screen.getByRole("listitem", { name: "Engineering (/eng-eu)" })).toBeInTheDocument();
  });

  it("says when there are none", async () => {
    open([]);
    expect(await screen.findByText("No workspaces yet.")).toBeInTheDocument();
  });

  it("saves allowed as it is flipped, and shows the answer", async () => {
    const sent = open([grant()]);
    const sw = await screen.findByRole("switch", { name: /^Acme may run agents/ });
    expect(sw).toBeChecked();
    fireEvent.click(sw);
    await waitFor(() => expect(sent).toEqual([{ allowed: false }]));
    await waitFor(() => expect(screen.getByRole("switch", { name: /^Acme may run agents/ })).not.toBeChecked());
  });

  it("saves the ceiling, empty as the install's own, and refuses less than 1 in the browser", async () => {
    const sent = open([grant({ ceiling: 3 })]);
    const field = await screen.findByLabelText("Most runs at once in Acme");
    expect(field).toHaveValue(3);
    fireEvent.change(field, { target: { value: "0" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("At least 1, or empty for the install's own limit")).toBeInTheDocument();
    expect(sent).toEqual([]);
    fireEvent.change(field, { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent).toEqual([{ ceiling: null }]));
  });

  it("adds a full path to the folders and takes one away, sending the whole list", async () => {
    const sent = open([grant({ roots: ["/srv/acme"] })]);
    const add = await screen.findByLabelText("Add a folder to Acme");
    fireEvent.change(add, { target: { value: "srv/b" } });
    fireEvent.click(screen.getByRole("button", { name: "Add" }));
    expect(await screen.findByText("A full path, starting at the top of the disk")).toBeInTheDocument();
    expect(sent).toEqual([]);
    fireEvent.change(add, { target: { value: " /srv/b " } });
    fireEvent.click(screen.getByRole("button", { name: "Add" }));
    await waitFor(() => expect(sent).toEqual([{ roots: ["/srv/acme", "/srv/b"] }]));
    await waitFor(() => expect(add).toHaveValue(""));
    const folders = screen.getByRole("list", { name: "Folders of Acme" });
    expect(within(folders).getByText("/srv/b")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Remove /srv/acme" }));
    await waitFor(() => expect(sent).toEqual([{ roots: ["/srv/acme", "/srv/b"] }, { roots: ["/srv/b"] }]));
  });

  it("says only an install admin sets its projects' folders when it has none, and notes folders outside", async () => {
    open([grant({ sources_outside_roots: 2 })]);
    expect(await screen.findByText("None: only an install admin can set its projects' folders.")).toBeInTheDocument();
    expect(
      screen.getByText("2 projects' folders lie outside these folders. They stay as they are."),
    ).toBeInTheDocument();
  });

  it("shows the server's refusal", async () => {
    open([grant()]);
    server.patch(`${PATH}/w1`, refuse(400, "a folder may not hold the data folder"));
    fireEvent.change(await screen.findByLabelText("Add a folder to Acme"), { target: { value: "/" } });
    fireEvent.click(screen.getByRole("button", { name: "Add" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("a folder may not hold the data folder");
  });
});
