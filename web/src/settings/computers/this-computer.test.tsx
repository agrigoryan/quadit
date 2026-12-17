// @vitest-environment jsdom
// Agents on this computer (settings/computers/this-computer.tsx), the card
// at the top of Settings → Computers: each state the desktop app tells,
// with its words and its buttons, over a stand-in bridge; nothing in a
// browser.

import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { queryClient } from "@/data/query";
import { clearStore, loadBootstrap } from "@/data/store";
import { ComputersPage } from "@/settings/computers/computers";
import { fakeServer } from "@/test/fake-server";
import { WithQuery } from "@/test/query";
import type { Member, Project, User, Workspace } from "@/types/core";
import type { ComputerAnswer, ComputerRequest, ComputerStatus, ComputerView } from "@/types/desktop";
import type { ComputerFolder, ComputerWorktree } from "@/types/runners";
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

function view(extra: Partial<ComputerView> = {}): ComputerView {
  return {
    computer: { id: "r1", name: "Studio" },
    serving: true,
    folders: [{ project_id: "p1", project: "SVA", label: "~/game", tied: true }],
    programs: [
      { program: "claude", found: true, version: "2.1", signed_in: true, sign_in: "subscription", checked: true },
      { program: "codex", found: true, version: "0.9", signed_in: false, sign_in: "unknown", checked: true },
    ],
    runs: [{ task: "SVA-12", agent: "coder", state: "working" }],
    closed: [],
    ...extra,
  };
}

type Here = Extract<ComputerStatus, { for: "here" }>;
const here = (state: Here["state"], extra: Partial<Here> = {}): ComputerStatus => ({
  for: "here",
  state,
  view: view(),
  ...extra,
});

/**
 * Shows Settings → Computers in a desktop app whose bridge answers status
 * with `status`, and every change as `answer` says (its status by
 * default). What the page asked the app is noted in `asked`.
 */
function show(
  status: ComputerStatus | null,
  {
    paused = false,
    online = true,
    owner = "u1",
    admin = false,
    computers = true,
    readOnly = false,
    kept = false,
    folders = [],
    answer,
  }: {
    /** The computer's folders as the server has them (GET /runners). */
    folders?: ComputerFolder[];
    paused?: boolean;
    online?: boolean;
    owner?: string;
    admin?: boolean;
    /** Whether the workspace has a computer at all. */
    computers?: boolean;
    readOnly?: boolean;
    kept?: boolean;
    answer?: (r: ComputerRequest) => ComputerAnswer | Promise<ComputerAnswer> | undefined;
  } = {},
) {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: {
      user_id: "u1",
      role: admin ? "admin" : "member",
      name: "Me",
      kind: "person",
      handle: "me",
      ...(readOnly ? { scope: { read_only: true } } : {}),
    } as Member,
    members: [{ user_id: "u2", role: "member", name: "Lou", kind: "person", handle: "lou" }],
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    projects: [
      { id: "p1", key: "SVA", name: "Game", rank: "a" },
      { id: "p2", key: "WEB", name: "Site", rank: "b" },
    ] as Project[],
  });
  const asked: ComputerRequest[] = [];
  let seq = 0;
  if (status)
    vi.stubGlobal("quaditDesktop", {
      version: "1.0.0",
      notify: () => {},
      setBadge: () => {},
      computer: (request: ComputerRequest) => {
        asked.push(request);
        return Promise.resolve(answer?.(request) ?? { ok: true, status, kept, seq: ++seq });
      },
    });
  const server = fakeServer();
  server.get("/api/v1/w/acme/runners", {
    runners: computers ? [{ ...studio, paused, online, owner_id: owner, folders }] : [],
  });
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

beforeAll(() => {
  // jsdom has no layout: nothing is ever resized (the folder dialog's choices are a radio group).
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

describe("Agents on this computer", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("is not shown in a browser", async () => {
    show(null);
    expect(await screen.findByText("Studio")).toBeTruthy();
    expect(screen.queryByText("Agents on this computer")).toBeNull();
  });

  it("an empty list, inside the app, tells no command to run: this computer is set up above", async () => {
    show({ for: "none", name: "Studio" }, { computers: false });
    expect(
      await screen.findByText("No computer in this workspace runs agents yet. Set this one up above."),
    ).toBeTruthy();
    expect(screen.queryByText(/quadit runner/)).toBeNull();
  });

  it("not set up: says what it does, and Set up makes the computer and hands the app its token", async () => {
    let made = false;
    const { server, asked } = show(
      { for: "none", name: "Studio" },
      {
        answer: (r) => {
          if (r.kind !== "setUp") return undefined;
          made = true;
          return { ok: true, status: here("serving"), kept: false, seq: 1000 };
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
      { answer: (r) => (r.kind === "setUp" ? { ok: false, failure: "refused" } : undefined) },
    );
    server.post("/api/v1/w/acme/runners", { runner: { ...studio, id: "r9" }, token: TOKEN });
    server.del("/api/v1/w/acme/runners/r9", {});
    fireEvent.click((await card()).getByRole("button", { name: "Set up" }));
    expect(await screen.findByText("Not allowed on this computer.")).toBeTruthy();
    expect(server.requests).toContain("DELETE /api/v1/w/acme/runners/r9");
  });

  it("keeps the token out of everything the page keeps: no mutation holds it", async () => {
    const { server } = show(
      { for: "none", name: "Studio" },
      {
        answer: (r) => (r.kind === "setUp" ? { ok: true, status: here("serving"), kept: false, seq: 1000 } : undefined),
      },
    );
    server.post("/api/v1/w/acme/runners", { runner: { ...studio, id: "r9" }, token: TOKEN });
    fireEvent.click((await card()).getByRole("button", { name: "Set up" }));
    expect(await screen.findByText("On")).toBeTruthy();
    const kept = JSON.stringify(
      queryClient
        .getMutationCache()
        .getAll()
        .map((m) => m.state),
    );
    expect(kept).not.toContain(TOKEN);
  });

  it("after a failure that does not say whether it was set up, keeps the computer the app set up", async () => {
    let now: ComputerStatus = { for: "none", name: "Studio" };
    const { server } = show(
      { for: "none", name: "Studio" },
      {
        answer: (r) =>
          r.kind === "setUp"
            ? { ok: false, failure: "failed" }
            : r.kind === "status" && !r.probe
              ? { ok: true, status: now, kept: false, seq: 1 }
              : undefined,
      },
    );
    server.post("/api/v1/w/acme/runners", { runner: { ...studio, id: "r9" }, token: TOKEN });
    server.del("/api/v1/w/acme/runners/r9", {});
    const it = await card();
    const setUp = await it.findByRole("button", { name: "Set up" });
    now = here("serving", { view: view({ computer: { id: "r9", name: "Studio" } }) });
    fireEvent.click(setUp);
    expect(await screen.findByText("That did not work. The log on this computer says more.")).toBeTruthy();
    expect(server.requests).not.toContain("DELETE /api/v1/w/acme/runners/r9");
  });

  it("after such a failure, removes the computer when the app says it is not set up as it", async () => {
    const { server } = show(
      { for: "none", name: "Studio" },
      { answer: (r) => (r.kind === "setUp" ? { ok: false, failure: "failed" } : undefined) },
    );
    server.post("/api/v1/w/acme/runners", { runner: { ...studio, id: "r9" }, token: TOKEN });
    server.del("/api/v1/w/acme/runners/r9", {});
    fireEvent.click(await (await card()).findByRole("button", { name: "Set up" }));
    await waitFor(() => expect(server.requests).toContain("DELETE /api/v1/w/acme/runners/r9"));
  });

  it("the old setup removed and the new one failed: says so, and Set up again", async () => {
    let current: ComputerStatus = { for: "workspace", workspace: "Games", name: "Studio" };
    let seq = 0;
    const { server } = show(current, {
      answer: (r) => {
        if (r.kind === "status") return { ok: true, status: current, kept: false, seq: ++seq };
        if (r.kind !== "setUp") return undefined;
        current = { for: "none", name: "Studio" };
        return { ok: false, failure: "old_removed" };
      },
    });
    server.post("/api/v1/w/acme/runners", { runner: { ...studio, id: "r9" }, token: TOKEN });
    server.del("/api/v1/w/acme/runners/r9", {});
    const it = await card();
    fireEvent.click(await it.findByRole("button", { name: "Move it here" }));
    expect(
      await it.findByText(
        "The setup this computer had was removed, but setting it up for this workspace failed. Set it up again.",
      ),
    ).toBeTruthy();
    expect(await it.findByRole("button", { name: "Set up again" })).toBeTruthy();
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
    // The project with no folder yet: how agents work in it asked first, then the app's folder dialog.
    fireEvent.click(it.getByRole("button", { name: "Choose folder for WEB" }));
    const dialog = await screen.findByRole("dialog", { name: "A folder for WEB" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Choose folder…" }));
    await waitFor(() => expect(asked.at(-1)).toEqual({ kind: "pickFolder", workspace: "w", project: "WEB" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    fireEvent.click(it.getByRole("button", { name: "Pause" }));
    await waitFor(() => expect(server.requests).toContain("PATCH /api/v1/w/acme/runners/r1"));
    fireEvent.click(it.getByRole("button", { name: "Turn off" }));
    await waitFor(() => expect(kinds()).toContain("turnOff"));
    expect(within(screen.getByRole("region", { name: "Studio" })).getByText("This computer")).toBeTruthy();
  });

  it("each folder's buttons name their project, the state is read out as it changes, and the cursor lands on the card after removal", async () => {
    show(here("serving"), {
      answer: (r) =>
        r.kind === "forget" ? { ok: true, status: { for: "none", name: "Studio" }, kept: false, seq: 1000 } : undefined,
    });
    const it = await card();
    expect(await it.findByRole("button", { name: "Change folder for SVA" })).toBeTruthy();
    expect(it.getByRole("button", { name: "Remove folder for SVA" })).toBeTruthy();
    expect(it.getByRole("button", { name: "Choose folder for WEB" })).toBeTruthy();
    expect(within(it.getByRole("status")).getByText("On")).toBeTruthy();
    fireEvent.click(it.getByRole("button", { name: "Remove this computer" }));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() =>
      expect(document.activeElement).toBe(screen.getByRole("heading", { name: "Agents on this computer" })),
    );
  });

  it("looks at the programs when it opens, and again on Check again", async () => {
    const { asked } = show(here("serving"));
    const it = await card();
    await waitFor(() => expect(asked.filter((r) => r.kind === "status" && r.probe)).toHaveLength(1));
    fireEvent.click(it.getByRole("button", { name: "Check again" }));
    await waitFor(() => expect(asked.filter((r) => r.kind === "status" && r.probe)).toHaveLength(2));
  });

  it("says signed in without claiming how when it cannot be told, and billed by use only for an API key", async () => {
    const programs: ComputerView["programs"] = [
      { program: "claude", found: true, version: "2.1", signed_in: true, sign_in: "unknown", checked: true },
      { program: "codex", found: true, version: "", signed_in: true, sign_in: "api_key", checked: true },
    ];
    show(here("serving", { view: view({ programs }) }));
    const it = await card();
    expect(await it.findByText("Claude Code 2.1: signed in")).toBeTruthy();
    expect(it.getByText("Codex: signed in with an API key, billed by use")).toBeTruthy();
  });

  it("says how to fix a program not found", async () => {
    const programs: ComputerView["programs"] = [
      { program: "claude", found: false, version: "", signed_in: false, sign_in: "unknown", checked: true },
    ];
    show(here("serving", { view: view({ programs }) }));
    expect(
      await (await card()).findByText("Claude Code: not found. Install it on this computer, then check again."),
    ).toBeTruthy();
  });

  it("On only once the server shows the computer online; until then Connecting…", async () => {
    const { server } = show(here("serving"), { online: false });
    const it = await card();
    expect(await it.findByText("Connecting…")).toBeTruthy();
    expect(it.getByText("Started here; waiting for the server to show this computer online.")).toBeTruthy();
    expect(it.queryByText("On")).toBeNull();
    expect(it.getByRole("button", { name: "Turn off" })).toBeTruthy();
    // Asked again every few seconds meanwhile: On once the server shows it online.
    server.get("/api/v1/w/acme/runners", { runners: [{ ...studio, online: true, owner_id: "u1" }] });
    expect(await it.findByText("On", undefined, { timeout: 5_000 })).toBeTruthy();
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

  it("off while a terminal serves it: says so, and Turn on to take over once it stops; nothing else changes", async () => {
    const { kinds } = show(here("terminal"));
    const it = await card();
    expect(await it.findByText("Served from a terminal")).toBeTruthy();
    expect(
      it.getByText(/agents are off in Quadit\. Turn them on, and Quadit takes over once that runner stops/),
    ).toBeTruthy();
    for (const name of ["Turn off", "Pause", /^Choose folder/, /^Change folder/, "Remove this computer"])
      expect(it.queryByRole("button", { name })).toBeNull();
    fireEvent.click(it.getByRole("button", { name: "Turn on" }));
    await waitFor(() => expect(kinds()).toContain("turnOn"));
  });

  it("on, while a terminal serves it: waiting, tried again about once a minute; Turn off", async () => {
    show(here("waiting"));
    const it = await card();
    expect(await it.findByText("Waiting for the terminal")).toBeTruthy();
    expect(it.getByText(/Quadit tries again about once a minute, and takes over once that runner stops/)).toBeTruthy();
    expect(it.getByRole("button", { name: "Turn off" })).toBeTruthy();
    for (const name of ["Turn on", /^Choose folder/, "Remove this computer"])
      expect(it.queryByRole("button", { name })).toBeNull();
  });

  it("removed on the server: Set up again", async () => {
    show(here("removed"));
    const it = await card();
    expect(
      await it.findByText(
        "The server no longer accepts this computer: it was removed from the workspace, or set up again elsewhere. Set it up again to run agents here.",
      ),
    ).toBeTruthy();
    expect(it.getByRole("button", { name: "Set up again" })).toBeTruthy();
  });

  it("failed: why, in fixed words, Try again and Show log", async () => {
    const { kinds } = show(here("failed", { trouble: "stopped" }));
    const it = await card();
    expect(await it.findByText("Agents on this computer stopped on their own, again and again.")).toBeTruthy();
    fireEvent.click(it.getByRole("button", { name: "Show log" }));
    fireEvent.click(it.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(kinds()).toEqual(expect.arrayContaining(["showLog", "turnOn"])));
  });

  it("did not stop: says programs may still run and what Try again does; Try again and Show log", async () => {
    const { kinds } = show(here("not_stopped"));
    const it = await card();
    expect(await it.findByText("Did not stop")).toBeTruthy();
    expect(it.getByText(/programs they started may still be running\. Try again starts them anew/)).toBeTruthy();
    fireEvent.click(it.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(kinds()).toContain("turnOn"));
    expect(it.getByRole("button", { name: "Show log" })).toBeTruthy();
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
      answer: (r) => (r.kind === "forget" && !r.local ? { ok: false, failure: "unreachable" } : undefined),
    });
    fireEvent.click((await card()).getByRole("button", { name: "Remove this computer" }));
    const dialog = within(await screen.findByRole("dialog"));
    fireEvent.click(dialog.getByRole("button", { name: "Remove" }));
    expect(await dialog.findByText("The server could not be reached. Nothing was removed.")).toBeTruthy();
    fireEvent.click(dialog.getByRole("button", { name: "Remove from this computer only" }));
    await waitFor(() => expect(asked.at(-1)).toEqual({ kind: "forget", workspace: "w", local: true }));
  });

  it("what it said last, kept: says it could not check, and offers no change", async () => {
    show(here("serving"), { kept: true });
    const it = await card();
    expect(
      await it.findByText(
        "Could not check this computer just now. This is what it said last; nothing can be changed until it answers.",
      ),
    ).toBeTruthy();
    for (const name of ["Pause", "Turn off", /^Change folder/, /^Choose folder/, "Remove this computer"])
      expect(it.queryByRole("button", { name })).toBeNull();
  });

  it("a folder refused by the quadit command: its sentence; anything else: fixed words, no text of the command", async () => {
    let failure: ComputerAnswer = { ok: false, failure: "folder", words: "the folder must not be your home folder" };
    show(here("serving"), { answer: (r) => (r.kind === "pickFolder" ? failure : undefined) });
    const it = await card();
    fireEvent.click(await it.findByRole("button", { name: "Choose folder for WEB" }));
    const dialog = await screen.findByRole("dialog", { name: "A folder for WEB" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Choose folder…" }));
    expect(
      await within(dialog).findByText("That folder cannot be used: the folder must not be your home folder"),
    ).toBeTruthy();
    failure = { ok: false, failure: "failed" };
    fireEvent.click(within(dialog).getByRole("button", { name: "Choose folder…" }));
    expect(await within(dialog).findByText("That did not work. The log on this computer says more.")).toBeTruthy();
  });

  it("chooses a folder in the mode and from the base asked; in place, no base; a base git would not take, refused here", async () => {
    const { asked } = show(here("serving"));
    const it = await card();
    fireEvent.click(await it.findByRole("button", { name: "Choose folder for WEB" }));
    let dialog = await screen.findByRole("dialog", { name: "A folder for WEB" });
    expect(within(dialog).getByText("Agents work on WEB's tasks in the folder you choose next.")).toBeTruthy();
    expect(
      within(dialog).getByText(
        "In a git repository with a commit, each task gets its own worktree; anywhere else, agents work in the folder itself.",
      ),
    ).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("radio", { name: "Each task in its own worktree" }));
    expect(
      within(dialog).getByText(
        "Each task gets its own worktree and branch, side by side. A chat's agent then merges finished work into the base in this folder and pushes it to origin; you can change that here after. It needs a git repository with a commit.",
      ),
    ).toBeTruthy();
    expect(
      within(dialog).getByText(
        "Each task's worktree is made from it. Leave it empty for the default branch (origin's, or the checkout's own when there is no remote).",
      ),
    ).toBeTruthy();
    fireEvent.change(within(dialog).getByLabelText("Base branch"), { target: { value: "-x" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Choose folder…" }));
    expect(await within(dialog).findByText("Not a branch name git takes.")).toBeTruthy();
    fireEvent.change(within(dialog).getByLabelText("Base branch"), { target: { value: "release/2.0" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Choose folder…" }));
    await waitFor(() =>
      expect(asked.at(-1)).toEqual({
        kind: "pickFolder",
        workspace: "w",
        project: "WEB",
        mode: "worktree",
        base: "release/2.0",
      }),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    fireEvent.click(it.getByRole("button", { name: "Choose folder for WEB" }));
    dialog = await screen.findByRole("dialog", { name: "A folder for WEB" });
    fireEvent.click(within(dialog).getByRole("radio", { name: "In the folder itself" }));
    expect(within(dialog).getByText("Agents work in the folder itself, one run at a time.")).toBeTruthy();
    expect(within(dialog).queryByLabelText("Base branch")).toBeNull();
    fireEvent.click(within(dialog).getByRole("button", { name: "Choose folder…" }));
    await waitFor(() =>
      expect(asked.at(-1)).toEqual({ kind: "pickFolder", workspace: "w", project: "WEB", mode: "in_place" }),
    );
  });

  const worktreeFolder = (trees: Partial<ComputerWorktree>[] = []): ComputerFolder => ({
    project_id: "p1",
    project_key: "SVA",
    label: "~/game",
    mode: "worktree",
    base: "main",
    worktrees: trees.map((over, i) => ({
      id: `w${i}`,
      runner_id: "r1",
      project_id: "p1",
      task_id: `t${i}`,
      task_key: "SVA-12",
      path: "~/.quadit/worktrees/SVA/SVA-12",
      branch: "quadit/SVA-12-boss-fight",
      base: "main",
      ahead: 1,
      behind: 0,
      dirty: 0,
      pushed: false,
      merged: false,
      told_at: Date.now(),
      created_at: 1,
      updated_seq: 1,
      ...over,
    })),
  });

  it("says how agents work in each folder, and changes its mode after saying sessions start afresh", async () => {
    const { asked } = show(here("serving"), { folders: [worktreeFolder()] });
    const it = await card();
    expect(await it.findByText(/Each task in its own worktree, made from main/)).toBeTruthy();
    fireEvent.click(it.getByRole("button", { name: "Change how agents work in SVA's folder" }));
    const dialog = await screen.findByRole("dialog", { name: "In the folder itself?" });
    expect(
      within(dialog).getByText(
        "SVA's folder is tied again: In the folder itself. A session does not resume across modes, so each task's next run starts a new session.",
      ),
    ).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Change mode" }));
    await waitFor(() =>
      expect(asked.at(-1)).toEqual({ kind: "setMode", workspace: "w", project_id: "p1", mode: "in_place" }),
    );
  });

  it("says how a chat's agent merges and pushes in a worktree folder, and changes each through the app", async () => {
    const { asked } = show(here("serving"), { folders: [worktreeFolder()] });
    const it = await card();
    expect(await it.findByText("Merging: merges by itself")).toBeTruthy();
    expect(
      it.getByText("Pushing: after it merges, pushes to origin if only the tasks' work would go"),
    ).toBeTruthy();
    expect(it.getByText("quadit runner add SVA '~/game' --merge ask")).toBeTruthy();
    // No page confirm: the app asks its own question before it changes anything.
    fireEvent.click(it.getByRole("button", { name: "Ask first in SVA's folder" }));
    await waitFor(() =>
      expect(asked.at(-1)).toEqual({
        kind: "setMerging",
        workspace: "w",
        project_id: "p1",
        merge: "ask",
        push: "after_merge",
      }),
    );
    fireEvent.click(it.getByRole("button", { name: "Never push in SVA's folder" }));
    await waitFor(() => expect(asked.at(-1)).toMatchObject({ kind: "setMerging", merge: "auto", push: "never" }));
  });

  it("says a folder moved since it was chosen is chosen again, not changed", async () => {
    show(here("serving"), {
      folders: [worktreeFolder()],
      answer: (r) => (r.kind === "setMode" ? { ok: false, failure: "moved" } : undefined),
    });
    const it = await card();
    fireEvent.click(await it.findByRole("button", { name: "Change how agents work in SVA's folder" }));
    const dialog = await screen.findByRole("dialog", { name: "In the folder itself?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Change mode" }));
    expect(await within(dialog).findByText("That folder is no longer the one it was. Choose it again.")).toBeTruthy();
  });

  it("removes a worktree by its task's id, hides it at once, and says what the command did", async () => {
    const { asked } = show(here("serving"), {
      folders: [worktreeFolder([{}])],
      answer: (r) =>
        r.kind === "removeWorktree"
          ? {
              ok: true,
              status: here("serving"),
              kept: false,
              seq: 1000,
              said: "removed the worktree of SVA-12; its branch quadit/SVA-12-boss-fight stays",
            }
          : undefined,
    });
    const it = await card();
    const trees = await it.findByRole("list", { name: "Worktrees of SVA" });
    fireEvent.click(within(trees).getByRole("button", { name: "Remove the worktree of SVA-12" }));
    expect(
      await it.findByText("removed the worktree of SVA-12; its branch quadit/SVA-12-boss-fight stays"),
    ).toBeTruthy();
    expect(it.queryByRole("list", { name: "Worktrees of SVA" })).toBeNull();
    expect(asked.filter((r) => r.kind === "removeWorktree")).toEqual([
      { kind: "removeWorktree", workspace: "w", task_id: "t0" },
    ]);
  });

  it("removes a worktree that holds work found nowhere else only after saying what is lost, then the app asks", async () => {
    const holds = "the worktree of SVA-12 is 2 files not committed.";
    let discarded = false;
    const { asked } = show(here("serving"), {
      folders: [worktreeFolder([{}])],
      answer: (r) => {
        if (r.kind !== "removeWorktree") return undefined;
        if (r.discard) discarded = true;
        return r.discard ? undefined : { ok: false, failure: "worktree_holds", words: holds };
      },
    });
    const it = await card();
    const trees = await it.findByRole("list", { name: "Worktrees of SVA" });
    expect(within(trees).getByText("quadit/SVA-12-boss-fight from main")).toBeTruthy();
    fireEvent.click(within(trees).getByRole("button", { name: "Remove the worktree of SVA-12" }));
    const dialog = await screen.findByRole("dialog", { name: "Remove the worktree of SVA-12 all the same?" });
    expect(dialog).toHaveAccessibleDescription(
      `It holds work found nowhere else, and removing it loses it: ${holds} The app asks you once more before it removes it.`,
    );
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove all the same" }));
    await waitFor(() => expect(discarded).toBe(true));
    expect(asked.filter((r) => r.kind === "removeWorktree")).toEqual([
      { kind: "removeWorktree", workspace: "w", task_id: "t0" },
      { kind: "removeWorktree", workspace: "w", task_id: "t0", discard: true },
    ]);
  });

  it("keeps the worktree when the person says no in the app's own question", async () => {
    show(here("serving"), {
      folders: [worktreeFolder([{}])],
      answer: (r) =>
        r.kind === "removeWorktree"
          ? r.discard
            ? { ok: false, failure: "refused" }
            : { ok: false, failure: "worktree_holds", words: "1 file" }
          : undefined,
    });
    const it = await card();
    fireEvent.click(await it.findByRole("button", { name: "Remove the worktree of SVA-12" }));
    const dialog = await screen.findByRole("dialog", { name: "Remove the worktree of SVA-12 all the same?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove all the same" }));
    expect(await within(dialog).findByText("Not allowed on this computer.")).toBeTruthy();
    // Behind the dialog, the worktree is still listed.
    expect(it.getByRole("list", { name: "Worktrees of SVA", hidden: true })).toBeTruthy();
  });

  it("says so in the dialog when even the removal all the same keeps it", async () => {
    show(here("serving"), {
      folders: [worktreeFolder([{}])],
      answer: (r) =>
        r.kind === "removeWorktree" ? { ok: false, failure: "worktree_holds", words: "1 file" } : undefined,
    });
    const it = await card();
    fireEvent.click(await it.findByRole("button", { name: "Remove the worktree of SVA-12" }));
    const dialog = await screen.findByRole("dialog", { name: "Remove the worktree of SVA-12 all the same?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove all the same" }));
    expect(await within(dialog).findByText("The worktree holds work found nowhere else: 1 file")).toBeTruthy();
  });

  it("says why a worktree was not removed, in the command's own words", async () => {
    show(here("serving"), {
      folders: [worktreeFolder([{}])],
      answer: (r) =>
        r.kind === "removeWorktree"
          ? { ok: false, failure: "worktree", words: "a run works in the worktree of SVA-12 now: nothing was removed" }
          : undefined,
    });
    const it = await card();
    fireEvent.click(await it.findByRole("button", { name: "Remove the worktree of SVA-12" }));
    expect(
      await it.findByText(
        "The worktree was not removed: a run works in the worktree of SVA-12 now: nothing was removed",
      ),
    ).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("drops an answer older than the one it shows: a slow probe begun before a change", async () => {
    const { kinds } = show(here("serving"), {
      answer: (r) => {
        // The probe as the card opens: answered late, from a read the app began before the change.
        if (r.kind === "status" && r.probe)
          return new Promise((done) =>
            setTimeout(() => done({ ok: true, status: here("serving"), kept: false, seq: 0 }), 300),
          );
        if (r.kind === "status") return { ok: true, status: here("serving"), kept: false, seq: 1 };
        return r.kind === "turnOff" ? { ok: true, status: here("off"), kept: false, seq: 500 } : undefined;
      },
    });
    const it = await card();
    fireEvent.click(await it.findByRole("button", { name: "Turn off" }));
    await waitFor(() => expect(kinds()).toContain("turnOff"));
    expect(await it.findByText("Off")).toBeTruthy();
    await new Promise((done) => setTimeout(done, 400));
    expect(it.getByText("Off")).toBeTruthy();
  });

  it("Remove this computer refused while a terminal serves it, or with runs open: says which, and offers no removal here only", async () => {
    let failure: ComputerAnswer = { ok: false, failure: "serving" };
    show(here("serving"), { answer: (r) => (r.kind === "forget" ? failure : undefined) });
    fireEvent.click(await (await card()).findByRole("button", { name: "Remove this computer" }));
    const dialog = within(await screen.findByRole("dialog"));
    fireEvent.click(dialog.getByRole("button", { name: "Remove" }));
    expect(
      await dialog.findByText("A runner started in a terminal serves this computer. Stop it there, then try again."),
    ).toBeTruthy();
    failure = { ok: false, failure: "open_runs" };
    fireEvent.click(dialog.getByRole("button", { name: "Remove" }));
    expect(
      await dialog.findByText("Agents still have runs open on this computer. Let them end, then try again."),
    ).toBeTruthy();
    expect(dialog.queryByRole("button", { name: "Remove from this computer only" })).toBeNull();
  });

  it("one change at a time across the card: while Set up again runs, nothing else can start", async () => {
    let finish: (answer: ComputerAnswer) => void = () => {};
    const { server } = show(here("removed"), {
      answer: (r) => (r.kind === "setUp" ? new Promise<ComputerAnswer>((done) => (finish = done)) : undefined),
    });
    server.post("/api/v1/w/acme/runners", { runner: { ...studio, id: "r9" }, token: TOKEN });
    const it = await card();
    fireEvent.click(await it.findByRole("button", { name: "Set up again" }));
    await waitFor(() =>
      expect(it.getByRole<HTMLButtonElement>("button", { name: "Remove this computer" }).disabled).toBe(true),
    );
    expect(it.getByRole<HTMLButtonElement>("button", { name: "Set up again" }).disabled).toBe(true);
    finish({ ok: true, status: here("serving"), kept: false, seq: 1000 });
  });

  it("a change's failure outlives the card's branch changing under it (a poll, a move)", async () => {
    let current: ComputerStatus = { for: "workspace", workspace: "Games", name: "Studio" };
    let seq = 0;
    const { server } = show(current, {
      answer: (r) => {
        if (r.kind === "status") return { ok: true, status: current, kept: false, seq: ++seq };
        if (r.kind !== "setUp") return undefined;
        // Meanwhile set up for this workspace (in another window): the card's branch changes.
        current = here("serving");
        return { ok: false, failure: "serving" };
      },
    });
    server.post("/api/v1/w/acme/runners", { runner: { ...studio, id: "r9" }, token: TOKEN });
    server.del("/api/v1/w/acme/runners/r9", {});
    const it = await card();
    fireEvent.click(await it.findByRole("button", { name: "Move it here" }));
    expect(await it.findByText("On")).toBeTruthy();
    expect(
      it.getByText("A runner started in a terminal serves this computer. Stop it there, then try again."),
    ).toBeTruthy();
  });

  it("the removal's dialog stays while it removes: neither Cancel nor Escape closes it", async () => {
    let finish: (answer: ComputerAnswer) => void = () => {};
    show(here("serving"), {
      answer: (r) => (r.kind === "forget" ? new Promise<ComputerAnswer>((done) => (finish = done)) : undefined),
    });
    fireEvent.click(await (await card()).findByRole("button", { name: "Remove this computer" }));
    const box = await screen.findByRole("dialog");
    const dialog = within(box);
    fireEvent.click(dialog.getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(dialog.getByRole<HTMLButtonElement>("button", { name: "Cancel" }).disabled).toBe(true));
    fireEvent.keyDown(box, { key: "Escape" });
    expect(screen.getByRole("dialog")).toBeTruthy();
    finish({ ok: true, status: { for: "none", name: "Studio" }, kept: false, seq: 1000 });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("a member who may only read sees it, and only turns the agents on this computer off and on", async () => {
    show(here("serving"), { readOnly: true });
    const it = await card();
    expect(await it.findByText("On")).toBeTruthy();
    expect(it.getByRole("button", { name: "Turn off" })).toBeTruthy();
    for (const name of ["Pause", /^Change folder/, /^Choose folder/, "Remove this computer"])
      expect(it.queryByRole("button", { name })).toBeNull();
  });

  it("set up by someone else: says by whom; an admin pauses and resumes it, anyone turns it off and on; only its owner changes the rest", async () => {
    show(here("serving"), { owner: "u2" });
    let it = await card();
    expect(await it.findByText("Set up by Lou.")).toBeTruthy();
    expect(it.getByRole("button", { name: "Turn off" })).toBeTruthy();
    for (const name of ["Pause", /^Change folder/, /^Choose folder/, "Remove this computer"])
      expect(it.queryByRole("button", { name })).toBeNull();
    vi.unstubAllGlobals();
    document.body.innerHTML = "";
    show(here("serving"), { owner: "u2", admin: true });
    it = await card();
    expect(await it.findByRole("button", { name: "Pause" })).toBeTruthy();
    expect(it.getByRole("button", { name: "Turn off" })).toBeTruthy();
    for (const name of [/^Change folder/, /^Choose folder/, "Remove this computer"])
      expect(it.queryByRole("button", { name })).toBeNull();
  });
});
