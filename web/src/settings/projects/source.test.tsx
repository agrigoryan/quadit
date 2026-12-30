// @vitest-environment jsdom
// A project's Source (settings/projects/source.tsx), against mocked answers
// of the routes of the runners design v3.2, 4.1: set, then pending until the
// machine that runs the agents answers; its state as checked (checking,
// changed with a re-pin, an overlap); a change of policy saved at once, a
// change of place asked first when it abandons worktrees; refusals in words,
// with counts and never ids.

import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import { ProjectSource } from "@/settings/projects/source";
import type { SourceRead } from "@/settings/projects/source-data";
import type { Source } from "@/types/sources";
import { type FakeServer, fakeServer, refuse } from "@/test/fake-server";
import { WithQuery } from "@/test/query";
import type { Member, Project, User, Workspace } from "@/types/core";
import type { HostRequest } from "@/types/host-requests";
import { TooltipProvider } from "@/ui/tooltip";

const PATH = "/api/v1/w/acme/projects/SVA/source";
const project = { id: "p1", key: "SVA", name: "Samurai", rank: "a" } as Project;
const admin = { user_id: "u1", role: "admin", name: "Ann", kind: "person", handle: "ann" } as Member;
const member = { ...admin, role: "member" } as Member;
let server: FakeServer;

const ready: Source = {
  id: "s1",
  project_id: "p1",
  path: "/home/ann/game",
  mode: "worktree",
  base: "main",
  merge: "auto",
  push: "after_merge",
  rev: 3,
  state: "ready",
  checked_at: Date.now() - 60_000,
  checking: false,
};

const read = (over: Partial<SourceRead> = {}): SourceRead => ({
  source: ready,
  in_use: { runs: 0, operations: 0, quarantined: 0 },
  worktrees: [],
  ...over,
});

const request = (over: Partial<HostRequest> = {}): HostRequest => ({
  id: "q1",
  kind: "source_set",
  state: "open",
  asked_at: Date.now(),
  ...over,
});

beforeEach(() => {
  server = fakeServer();
  server.get("/api/v1/w/acme/list/secrets", { secrets: [] });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function show(answer: SourceRead, me: Member = admin) {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me,
    user: { id: me.user_id } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    projects: [project],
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

/** Every body sent to the source's routes with `method`. */
function sent(method: "PUT" | "POST" | "DELETE", path: string, answer: unknown) {
  const bodies: unknown[] = [];
  const record = (body: unknown) => {
    bodies.push(body);
    return answer;
  };
  if (method === "PUT") server.put(path, record);
  else if (method === "POST") server.post(path, record);
  else server.del(path, record);
  return bodies;
}

describe("setting the folder", () => {
  it("checks the path and the base in the browser, then asks, and says it waits for the machine", async () => {
    show(read({ source: null }));
    const bodies = sent("PUT", PATH, { request: request() });
    expect(
      await screen.findByText("Set the folder of this project's code to let its agents start."),
    ).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Folder"), { target: { value: "code/game" } });
    fireEvent.change(screen.getByLabelText("Base branch"), { target: { value: "main..x" } });
    fireEvent.click(screen.getByRole("button", { name: "Set its folder" }));
    expect(await screen.findByText(/^A full path:/)).toBeInTheDocument();
    expect(screen.getByText("Not a branch name git takes")).toBeInTheDocument();
    expect(bodies).toEqual([]);

    fireEvent.change(screen.getByLabelText("Folder"), { target: { value: " /home/ann/game " } });
    fireEvent.change(screen.getByLabelText("Base branch"), { target: { value: "main" } });
    fireEvent.change(screen.getByLabelText("Merging finished work"), { target: { value: "ask" } });
    server.get(PATH, read({ source: null, request: request() }));
    fireEvent.click(screen.getByRole("button", { name: "Set its folder" }));
    await waitFor(() =>
      expect(bodies).toEqual([
        { expect: null, path: "/home/ann/game", mode: "worktree", base: "main", merge: "ask", push: "after_merge" },
      ]),
    );
    expect(
      await screen.findByText(/^Changing the folder: waiting for the machine that runs the agents\./),
    ).toBeInTheDocument();
  });

  it("chooses the folder with the desktop app's own dialog where the app offers it", async () => {
    const chooseFolder = vi.fn((_start?: string) => Promise.resolve<string | null>("/Users/ann/game"));
    vi.stubGlobal("quaditDesktop", { version: "1", notify() {}, setBadge() {}, chooseFolder });
    show(read({ source: null }));
    fireEvent.click(await screen.findByRole("button", { name: "Choose the folder on this computer" }));
    await waitFor(() => expect(screen.getByLabelText("Folder")).toHaveValue("/Users/ann/game"));
    expect(chooseFolder).toHaveBeenCalledWith(undefined);
  });

  it("types the folder where the app offers no dialog (a browser, a remote server)", async () => {
    show(read({ source: null }));
    expect(await screen.findByLabelText("Folder")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Choose the folder on this computer" })).toBeNull();
  });

  it("follows the request by its id to its answer", async () => {
    const answered = request({
      state: "refused",
      reason: "in_use",
      answered_at: Date.now(),
      answer: { runs: 1, operations: 0, quarantined: 0 },
    });
    // Open at the first read of it, answered at the next.
    let reads = 0;
    server.get("/api/v1/host-requests/q1", () => ({ request: reads++ === 0 ? request() : answered }));
    show(read({ source: null, request: request() }));
    expect(
      await screen.findByText(/^Changing the folder: waiting for the machine that runs the agents/),
    ).toBeInTheDocument();
    expect(
      await screen.findByText("The folder was not changed. In use: 1 agent. Try again once they end.", undefined, {
        timeout: 3000,
      }),
    ).toBeInTheDocument();
  });

  it("sends no base, merge or push for a folder agents work in itself", async () => {
    show(read({ source: null }));
    const bodies = sent("PUT", PATH, { request: request() });
    fireEvent.change(await screen.findByLabelText("Folder"), { target: { value: "C:\\code\\game" } });
    fireEvent.change(screen.getByLabelText("How agents work in it"), { target: { value: "in_place" } });
    expect(screen.queryByLabelText("Base branch")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Set its folder" }));
    await waitFor(() => expect(bodies).toEqual([{ expect: null, path: "C:\\code\\game", mode: "in_place" }]));
  });

  it("tells a reader none is set, with nothing to change", async () => {
    show(read({ source: null }), member);
    expect(await screen.findByText("No folder is set, so this project's agents do not start.")).toBeInTheDocument();
    expect(screen.queryByLabelText("Folder")).toBeNull();
  });
});

describe("the folder as checked", () => {
  it("says where it is, how agents work in it and what becomes of their work, and that it is ready", async () => {
    show(read());
    expect(await screen.findByText("/home/ann/game")).toBeInTheDocument();
    expect(
      screen.getByText(
        /^Each task's agent works in its own copy of the folder, on a branch made from main, apart from the others\. In the agent chat, the agent works in \/home\/ann\/game itself\. Into main, the agent in the agent chat merges what it handed off without asking, and a task you assign directly merges when its agent finishes; then main is pushed to origin/,
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("Ready")).toBeInTheDocument();
  });

  it("checks again against the source as seen, and says it is checking while the machine owes the answer", async () => {
    show(read());
    const bodies = sent("POST", `${PATH}/check`, { source: { ...ready, checking: true } });
    server.get(PATH, read({ source: { ...ready, checking: true } }));
    fireEvent.click(await screen.findByRole("button", { name: "Check again" }));
    await waitFor(() => expect(bodies).toEqual([{ expect: { id: "s1", rev: 3 } }]));
    expect(await screen.findByRole("button", { name: "Checking…" })).toBeDisabled();
    expect(screen.getByText("Checking")).toBeInTheDocument();
  });

  it("offers to take a changed folder as it is now, asked first", async () => {
    show(read({ source: { ...ready, state: "changed" } }));
    const bodies = sent("POST", `${PATH}/repin`, { request: request({ kind: "source_repin" }) });
    expect(await screen.findByText(/^Another folder or repository is at this path now/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Take it as it is now" }));
    const dialog = screen.getByRole("dialog", { name: "Take /home/ann/game as it is now?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Take it as it is now" }));
    await waitFor(() => expect(bodies).toEqual([{ expect: { id: "s1", rev: 3 }, abandon: [] }]));
  });

  it("says an overlap in the words made for this reader", async () => {
    show(read({ source: { ...ready, state: "conflict", conflict_words: "overlaps project ZED's source" } }));
    expect(
      await screen.findByText(
        "It overlaps another source: overlaps project ZED's source. Agents wait until one of them moves.",
      ),
    ).toBeInTheDocument();
  });

  it("says what is in use as counts", async () => {
    show(read({ in_use: { runs: 2, operations: 1, quarantined: 0 } }));
    expect(await screen.findByText(/^In use now: 2 agents and 1 merge or removal\./)).toBeInTheDocument();
  });
});

describe("changing it", () => {
  it("saves a change of policy at once, against the source as seen", async () => {
    show(read());
    const bodies = sent("PUT", PATH, { source: { ...ready, rev: 4, merge: "ask" } });
    server.get(PATH, read({ source: { ...ready, rev: 4, merge: "ask" } }));
    fireEvent.click(await screen.findByRole("button", { name: "Change" }));
    fireEvent.change(screen.getByLabelText("Merging finished work"), { target: { value: "ask" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(bodies).toEqual([
        {
          expect: { id: "s1", rev: 3 },
          path: "/home/ann/game",
          mode: "worktree",
          base: "main",
          merge: "ask",
          push: "after_merge",
        },
      ]),
    );
    expect(
      await screen.findByText(
        /the agent in the agent chat asks you first, and a task you assign directly waits for your Merge;/,
      ),
    ).toBeInTheDocument();
  });

  it("asks first when a change of place abandons live worktrees, and says what is in use when refused", async () => {
    const tree = {
      id: "w1",
      task_key: "SVA-12",
      disk: "made" as const,
      generation: 1,
      foreign: false,
      branch: "quadit/SVA-12-3f2a",
      base: "main",
      updated_seq: 3,
    };
    show(read({ worktrees: [tree] }));
    const bodies = sent(
      "PUT",
      PATH,
      refuse(409, "in use", "in_use", { counts: { runs: 1, operations: 0, quarantined: 1 } }),
    );
    fireEvent.click(await screen.findByRole("button", { name: "Change" }));
    fireEvent.change(screen.getByLabelText("Folder"), { target: { value: "/srv/game" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    const dialog = screen.getByRole("dialog", { name: "Leave 1 open branch behind?" });
    expect(within(dialog).getByText("SVA-12: quadit/SVA-12-3f2a from main")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Change all the same" }));
    await waitFor(() => expect(bodies).toEqual([expect.objectContaining({ path: "/srv/game", abandon: ["w1"] })]));
    expect(await within(dialog).findByText("In use: 1 agent and 1 held. Try again once they end.")).toBeInTheDocument();
  });

  it("lists a live worktree of a task the reader cannot see without its key", async () => {
    const tree = {
      id: "w2",
      disk: "made" as const,
      generation: 1,
      foreign: false,
      branch: "quadit/HID-4-9c1d",
      base: "main",
      updated_seq: 3,
    };
    show(read({ worktrees: [tree] }));
    expect(await screen.findByText("A task you cannot see: quadit/HID-4-9c1d from main")).toBeInTheDocument();
  });

  it("says the folder changed meanwhile and reads it again", async () => {
    show(read());
    sent("PUT", PATH, refuse(409, "changed", "source_changed"));
    fireEvent.click(await screen.findByRole("button", { name: "Change" }));
    fireEvent.change(screen.getByLabelText("Base branch"), { target: { value: "develop" } });
    const before = server.count(PATH);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/^The folder was changed meanwhile\./)).toBeInTheDocument();
    await waitFor(() => expect(server.count(PATH)).toBeGreaterThan(before + 1));
  });

  it("says why the machine refused a change, with counts", async () => {
    show(
      read({
        request: request({ state: "refused", reason: "in_use", answer: { runs: 2, operations: 0, quarantined: 0 } }),
      }),
    );
    expect(
      await screen.findByText("The folder was not changed. In use: 2 agents. Try again once they end."),
    ).toBeInTheDocument();
  });

  it("removes it, asked first", async () => {
    show(read());
    const bodies = sent("DELETE", PATH, { request: request({ kind: "source_clear" }) });
    fireEvent.click(await screen.findByRole("button", { name: "Remove" }));
    const dialog = screen.getByRole("dialog", { name: "Remove Samurai's folder?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(bodies).toEqual([{ expect: { id: "s1", rev: 3 }, abandon: [] }]));
  });

  it("configures a server-managed git repository source with secret and subfolder", async () => {
    clearStore();
    loadBootstrap("acme", {
      seq: 1,
      me: admin,
      user: { id: admin.user_id } as User,
      workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
      projects: [project],
    });
    server.get("/api/v1/w/acme/list/secrets", {
      secrets: [
        {
          id: "sec-1",
          name: "GH_TOKEN",
          hosts: ["github.com"],
          agents: [],
          env: false,
          created_by: "u1",
          created_at: 1,
          updated_at: 1,
        },
      ],
    });
    server.get(PATH, read({ source: null }));
    const bodies = sent("PUT", PATH, { request: request() });
    render(
      <MemoryRouter>
        <TooltipProvider>
          <ProjectSource project={project} />
        </TooltipProvider>
      </MemoryRouter>,
      { wrapper: WithQuery },
    );
    fireEvent.change(await screen.findByLabelText("Source type"), { target: { value: "git" } });
    fireEvent.change(screen.getByLabelText("Repository URL"), {
      target: { value: "https://github.com/acme/repo.git" },
    });
    await screen.findByRole("option", { name: "GH_TOKEN" });
    fireEvent.change(screen.getByLabelText("Authentication secret"), { target: { value: "sec-1" } });
    fireEvent.change(screen.getByLabelText("Subfolder"), { target: { value: "apps/web" } });
    fireEvent.change(screen.getByLabelText("Base branch"), { target: { value: "main" } });
    fireEvent.click(screen.getByRole("button", { name: "Clone repository" }));
    await waitFor(() =>
      expect(bodies).toEqual([
        {
          expect: null,
          kind: "git",
          url: "https://github.com/acme/repo.git",
          secret_id: "sec-1",
          subfolder: "apps/web",
          mode: "worktree",
          base: "main",
          merge: "auto",
          push: "after_merge",
        },
      ]),
    );
  });

  it("renders a git source card and unpushed_work refusal words", async () => {
    const gitSrc: Source = {
      ...ready,
      kind: "git",
      url: "https://github.com/acme/repo.git",
      subfolder: "apps/web",
      path: "/data/agents/clones/s1",
    };
    show(read({ source: gitSrc }));
    expect(await screen.findByText("https://github.com/acme/repo.git")).toBeInTheDocument();
    expect(screen.getByText("apps/web")).toBeInTheDocument();
    server.del(PATH, refuse(409, "unpushed", "unpushed_work"));
    fireEvent.click(screen.getByRole("button", { name: "Remove" }));
    const dialog = screen.getByRole("dialog", { name: "Remove Samurai's folder?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove" }));
    expect(
      await within(dialog).findByText(
        "This git source has unpushed merged commits in its server-managed clone. Push or resolve them before replacing or removing it.",
      ),
    ).toBeInTheDocument();
  });
});
