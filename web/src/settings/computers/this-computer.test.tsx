// @vitest-environment jsdom
// Agents on this computer (settings/computers/this-computer.tsx), the card
// at the top of Settings → Computers: each state the desktop app tells,
// with its words and its buttons, over a stand-in bridge; nothing in a
// browser.

import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import { ComputersPage } from "@/settings/computers/computers";
import { fakeServer } from "@/test/fake-server";
import { WithQuery } from "@/test/query";
import type { Member, Project, User, Workspace } from "@/types/core";
import type { ComputerAnswer, ComputerDetail, ComputerRequest, ComputerStatus } from "@/types/desktop";
import { TooltipProvider } from "@/ui/tooltip";

const TOKEN = "qd_4f3e2d1c0b9a8f7e6d5c4b3a2f1e0d9c";

const studio = {
  id: "r1",
  owner_id: "u1",
  name: "Studio",
  parallel: 2,
  paused: false,
  created_at: 1,
  online: true,
  details: true,
  folders: [],
  accounts: [],
};

function detail(extra: Partial<ComputerDetail> = {}): ComputerDetail {
  return {
    version: "1.0.0",
    setup: {
      server: "http://localhost",
      workspace: { id: "w", slug: "acme", name: "Acme" },
      computer: { id: "r1", name: "Studio" },
    },
    serving: true,
    folders: [{ project_id: "p1", project: "SVA", path: "/Users/ann/game", label: "~/game", tied: true }],
    programs: [
      { program: "claude", found: true, version: "2.1", signed_in: true, sign_in: "subscription", probed_at: "x" },
      { program: "codex", found: true, version: "0.9", signed_in: false, sign_in: "unknown", probed_at: "x" },
    ],
    runs: [
      { run: "run1", task: "SVA-12", agent: "coder", state: "working", words: "working", since: "", folder: "~/game" },
    ],
    closed: [],
    ...extra,
  };
}

const here = (state: Extract<ComputerStatus, { for: "here" }>["state"], extra: Partial<ComputerStatus> = {}) =>
  ({ for: "here", state, detail: detail(), reason: "", log: [], ...extra }) as ComputerStatus;

/**
 * Shows Settings → Computers in a desktop app whose bridge answers status
 * with `status`, and every change as `answer` says (its status by
 * default). What the page asked the app is noted in `asked`.
 */
function show(
  status: ComputerStatus | null,
  {
    paused = false,
    readOnly = false,
    answer,
  }: { paused?: boolean; readOnly?: boolean; answer?: (r: ComputerRequest) => ComputerAnswer | undefined } = {},
) {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: {
      user_id: "u1",
      role: "member",
      name: "Me",
      kind: "person",
      handle: "me",
      ...(readOnly ? { scope: { read_only: true } } : {}),
    } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    projects: [
      { id: "p1", key: "SVA", name: "Game", rank: "a" },
      { id: "p2", key: "WEB", name: "Site", rank: "b" },
    ] as Project[],
  });
  const asked: ComputerRequest[] = [];
  if (status)
    vi.stubGlobal("quaditDesktop", {
      version: "1.0.0",
      notify: () => {},
      setBadge: () => {},
      computer: (request: ComputerRequest) => {
        asked.push(request);
        return Promise.resolve(answer?.(request) ?? { ok: true, status });
      },
    });
  const server = fakeServer();
  server.get("/api/v1/w/acme/runners", { runners: [{ ...studio, paused }] });
  render(
    <MemoryRouter>
      <TooltipProvider>
        <WithQuery>
          <ComputersPage />
        </WithQuery>
      </TooltipProvider>
    </MemoryRouter>,
  );
  return { server, asked, kinds: () => asked.map((r) => r.kind) };
}

/** The card, once the app's first answer is on it. */
const card = async () => {
  const title = await screen.findByRole("heading", { name: "Agents on this computer" });
  const box = title.parentElement as HTMLElement;
  await waitFor(() => expect(box.children.length).toBeGreaterThan(1));
  return within(box);
};

describe("Agents on this computer", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("is not shown in a browser", async () => {
    show(null);
    expect(await screen.findByText("Studio")).toBeTruthy();
    expect(screen.queryByText("Agents on this computer")).toBeNull();
  });

  it("not set up: says what it does, and Set up makes the computer and hands the app its token", async () => {
    let made = false;
    const { server, asked } = show(
      { for: "none", name: "Studio" },
      {
        answer: (r) => {
          if (r.kind !== "setUp") return undefined;
          made = true;
          return { ok: true, status: here("serving") };
        },
      },
    );
    server.post("/api/v1/w/acme/runners", { runner: { ...studio, id: "r9" }, token: TOKEN });
    const it = await card();
    expect(
      it.getByText(
        "Let your agents work on this computer, with Claude Code or Codex, in folders you choose. They run as you, while Quadit is open.",
      ),
    ).toBeTruthy();
    fireEvent.click(it.getByRole("button", { name: "Set up" }));
    await waitFor(() => expect(made).toBe(true));
    expect(asked.find((r) => r.kind === "setUp")).toEqual({
      kind: "setUp",
      workspace: "w",
      slug: "acme",
      workspaceName: "Acme",
      computer: "r9",
      name: "Studio",
      token: TOKEN,
    });
    expect(server.requests).toContain("POST /api/v1/w/acme/runners");
    expect(await it.findByText("On")).toBeTruthy();
  });

  it("removes the computer it made when the app does not take it, and says why", async () => {
    const { server } = show(
      { for: "none", name: "Studio" },
      { answer: (r) => (r.kind === "setUp" ? { ok: false, message: "Not allowed on this computer." } : undefined) },
    );
    server.post("/api/v1/w/acme/runners", { runner: { ...studio, id: "r9" }, token: TOKEN });
    server.del("/api/v1/w/acme/runners/r9", {});
    fireEvent.click((await card()).getByRole("button", { name: "Set up" }));
    expect(await screen.findByText("Not allowed on this computer.")).toBeTruthy();
    expect(server.requests).toContain("DELETE /api/v1/w/acme/runners/r9");
  });

  it("serving: the programs, each folder, what runs now, Pause and Turn off; the list marks this computer", async () => {
    const { server, asked, kinds } = show(here("serving"));
    server.patch("/api/v1/w/acme/runners/r1", {});
    const it = await card();
    expect(await it.findByText("On")).toBeTruthy();
    expect(it.getByText("Agents you give work start here, as Studio.")).toBeTruthy();
    expect(it.getByText("Claude Code 2.1: signed in with a subscription")).toBeTruthy();
    expect(
      it.getByText("Codex 0.9: not signed in. In a terminal, run codex login and sign in, then check again."),
    ).toBeTruthy();
    expect(it.getByText("~/game")).toBeTruthy();
    expect(it.getByText("SVA-12 · @coder · working")).toBeTruthy();
    // The project with no folder yet.
    fireEvent.click(it.getByRole("button", { name: "Choose folder" }));
    await waitFor(() => expect(asked.at(-1)).toEqual({ kind: "pickFolder", workspace: "w", project: "WEB" }));
    fireEvent.click(it.getByRole("button", { name: "Pause" }));
    await waitFor(() => expect(server.requests).toContain("PATCH /api/v1/w/acme/runners/r1"));
    fireEvent.click(it.getByRole("button", { name: "Turn off" }));
    await waitFor(() => expect(kinds()).toContain("turnOff"));
    expect(within(screen.getByRole("region", { name: "Studio" })).getByText("This computer")).toBeTruthy();
  });

  it("looks at the programs when it opens, and again on Check again", async () => {
    const { asked } = show(here("serving"));
    const it = await card();
    await waitFor(() => expect(asked.filter((r) => r.kind === "status" && r.probe)).toHaveLength(1));
    fireEvent.click(it.getByRole("button", { name: "Check again" }));
    await waitFor(() => expect(asked.filter((r) => r.kind === "status" && r.probe)).toHaveLength(2));
  });

  it("says signed in without claiming how when it cannot be told, and billed by use only for an API key", async () => {
    const programs: ComputerDetail["programs"] = [
      { program: "claude", found: true, version: "2.1", signed_in: true, sign_in: "unknown", probed_at: "x" },
      { program: "codex", found: true, version: "", signed_in: true, sign_in: "api_key", probed_at: "x" },
    ];
    show(here("serving", { detail: detail({ programs }) }));
    const it = await card();
    expect(await it.findByText("Claude Code 2.1: signed in")).toBeTruthy();
    expect(it.getByText("Codex: signed in with an API key, billed by use")).toBeTruthy();
  });

  it("says how to fix a program not found", async () => {
    const programs: ComputerDetail["programs"] = [
      { program: "claude", found: false, version: "", signed_in: false, sign_in: "unknown", probed_at: "x" },
    ];
    show(here("serving", { detail: detail({ programs }) }));
    expect(
      await (await card()).findByText("Claude Code: not found. Install it on this computer, then check again."),
    ).toBeTruthy();
  });

  it("paused: says so, and Resume", async () => {
    const { server } = show(here("serving"), { paused: true });
    server.patch("/api/v1/w/acme/runners/r1", {});
    const it = await card();
    expect(await it.findByText("Paused: agents take no new work here until you resume.")).toBeTruthy();
    fireEvent.click(it.getByRole("button", { name: "Resume" }));
    await waitFor(() => expect(server.requests).toContain("PATCH /api/v1/w/acme/runners/r1"));
  });

  it("off: Turn on", async () => {
    const { kinds } = show(here("off"));
    const it = await card();
    expect(await it.findByText("Off: agents take no work on this computer until you turn it on.")).toBeTruthy();
    fireEvent.click(it.getByRole("button", { name: "Turn on" }));
    await waitFor(() => expect(kinds()).toContain("turnOn"));
  });

  it("served from a terminal: says so, and changes nothing", async () => {
    show(here("elsewhere"));
    const it = await card();
    expect(await it.findByText("Served from a terminal")).toBeTruthy();
    expect(
      it.getByText(
        "quadit runner serve runs in a terminal on this computer, and serves it. Stop it there and Quadit takes over.",
      ),
    ).toBeTruthy();
    for (const name of ["Turn off", "Turn on", "Pause", "Choose folder", "Change", "Remove this computer"])
      expect(it.queryByRole("button", { name })).toBeNull();
  });

  it("removed on the server: Set up again", async () => {
    show(here("removed"));
    const it = await card();
    expect(
      await it.findByText("This computer was removed from the workspace. Set it up again to run agents here."),
    ).toBeTruthy();
    expect(it.getByRole("button", { name: "Set up again" })).toBeTruthy();
  });

  it("failed: why, the log's tail, Try again and Show log", async () => {
    const { kinds } = show(
      here("failed", { reason: "It stopped unexpectedly (exit code 1).", log: ["cannot reach the server"] }),
    );
    const it = await card();
    expect(await it.findByText("Agents on this computer stopped. It stopped unexpectedly (exit code 1).")).toBeTruthy();
    expect(it.getByText("cannot reach the server")).toBeTruthy();
    fireEvent.click(it.getByRole("button", { name: "Show log" }));
    fireEvent.click(it.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(kinds()).toEqual(expect.arrayContaining(["showLog", "turnOn"])));
  });

  it("set up for another workspace or server: says which workspace only when it is this server's, and Move it here", async () => {
    show({ for: "workspace", workspace: "Games", name: "Studio" });
    let it = await card();
    expect(
      await it.findByText("This computer runs agents for Games. Move it here to run this workspace's agents instead."),
    ).toBeTruthy();
    expect(it.getByRole("button", { name: "Move it here" })).toBeTruthy();
    vi.unstubAllGlobals();
    document.body.innerHTML = "";
    show({ for: "server", name: "Studio" });
    it = await card();
    expect(
      await it.findByText(
        "This computer runs agents for another server. Move it here to run this workspace's agents instead.",
      ),
    ).toBeTruthy();
  });

  it("Remove this computer, refused, offers removing it from this computer only", async () => {
    const { asked } = show(here("serving"), {
      answer: (r) =>
        r.kind === "forget" && !r.local
          ? { ok: false, message: "the server cannot be reached; nothing was removed" }
          : undefined,
    });
    fireEvent.click((await card()).getByRole("button", { name: "Remove this computer" }));
    const dialog = within(await screen.findByRole("dialog"));
    fireEvent.click(dialog.getByRole("button", { name: "Remove" }));
    expect(await dialog.findByText("the server cannot be reached; nothing was removed")).toBeTruthy();
    fireEvent.click(dialog.getByRole("button", { name: "Remove from this computer only" }));
    await waitFor(() => expect(asked.at(-1)).toEqual({ kind: "forget", workspace: "w", local: true }));
  });

  it("a member who may only read sees it, and no way to change it", async () => {
    show(here("serving"), { readOnly: true });
    const it = await card();
    expect(await it.findByText("On")).toBeTruthy();
    for (const name of ["Pause", "Turn off", "Change", "Choose folder", "Remove this computer"])
      expect(it.queryByRole("button", { name })).toBeNull();
  });
});
