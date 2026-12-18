// The `test` of the specs that drive agents' runs: the server runs the
// agents itself, so these run against a server of their own, one a worker,
// whose PATH has the stand-in program first as claude and codex
// (standin.ts). Its set-up makes the owner and the workspace, turns the
// agents on (they are off on a new install) and waits out the quiet a
// server keeps after taking the agents (30 s). Each test gets, beside the
// owner's signed-in page:
//
//   agents    the server: the CLI as the owner, the scripts the stand-in
//             plays from now on, and what it was started with
//   project   a new project whose source is a git repository of its own,
//             set through its route and checked ready
//   handle    a new agent that runs Claude Code

import { execFile } from "node:child_process";
import { randomUUID } from "node:crypto";
import { mkdir, mkdtemp, realpath, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { promisify } from "node:util";
import { type APIRequestContext, expect, request, test as base } from "@playwright/test";
import { fromOwnPage, OWNER, quadit, WORKSPACE } from "./run";
import { type Server, startServer } from "./server";
import { play, type Step, standInPath, starts } from "./standin";

export { expect } from "@playwright/test";

const exec = promisify(execFile);
const API = `/api/v1/w/${WORKSPACE.slug}`;

/** The quiet a server keeps after it takes the agents: nothing starts meanwhile (engine.HoldQuiet). */
const HOLD_QUIET_MS = 30_000;

export interface AgentsServer {
  url: string;
  /** Its temporary directory: the stand-in's scripts and record are in it. */
  dir: string;
  /** The owner's requests, signed in. */
  owner: APIRequestContext;
  /** Runs `quadit ARGS…` as the owner. */
  cli(...args: string[]): Promise<string>;
  /** What the stand-in plays from its next start on: one script a start, the last one again past the end. */
  play(...scripts: Step[][]): Promise<void>;
  /** What each start of the stand-in was given. */
  starts(): ReturnType<typeof starts>;
  /** A step that waits until the test lets it go on (release, by the same name, new to the worker). */
  gate(name: string): Step;
  release(name: string): Promise<void>;
}

export interface SourcedProject {
  key: string;
  /** The repository its source is: a git repository on main with one commit. */
  repo: string;
  newTask(title: string, ...fields: string[]): Promise<string>;
}

/** How the project's source is worked: its mode, and for a worktree source its merge and push. */
export interface SourceOptions {
  mode: "worktree" | "in_place";
  merge?: "auto" | "ask";
  push?: "after_merge" | "never";
}

export const test = base.extend<
  { project: SourcedProject; handle: string; source: SourceOptions },
  { agents: AgentsServer }
>({
  agents: [
    async ({}, use, workerInfo) => {
      const server = await startAgentsServer();
      try {
        await use(server.agents);
      } finally {
        await server.agents.owner.dispose();
        await server.server.stop(join(workerInfo.project.outputDir, `agents-server-${workerInfo.workerIndex}`));
        await rm(server.agents.dir, { recursive: true, force: true });
      }
    },
    { scope: "worker", timeout: 90_000 },
  ],
  baseURL: async ({ agents }, use) => use(agents.url),
  storageState: async ({ agents }, use) => use(await agents.owner.storageState()),

  source: [{ mode: "worktree", merge: "ask", push: "never" }, { option: true }],

  project: async ({ agents, source }, use) => {
    const key = `A${Array.from(randomUUID().replaceAll("-", "").slice(0, 5), (c) => String.fromCharCode(65 + (parseInt(c, 16) % 26))).join("")}`;
    await agents.cli("do", "project.create", JSON.stringify({ key, name: `Project ${key}` }));
    const repo = join(agents.dir, "repos", key);
    await newRepository(repo);
    const set = await agents.owner.put(`${API}/projects/${key}/source`, {
      data: { expect: null, path: repo, ...source },
      headers: fromOwnPage(agents.url),
    });
    expect(set.ok(), await set.text()).toBe(true);
    await expect
      .poll(
        async () => {
          const read = await agents.owner.get(`${API}/projects/${key}/source`);
          return ((await read.json()) as { source?: { state: string; checking: boolean } | null }).source;
        },
        { timeout: 30_000 },
      )
      .toMatchObject({ state: "ready", checking: false });
    const newTask = async (title: string, ...fields: string[]) =>
      (JSON.parse(await agents.cli("--json", "new", key, title, ...fields)) as { key: string }).key;
    await use({ key, repo, newTask });
  },

  handle: async ({ agents }, use) => {
    const handle = `runs-${randomUUID().slice(0, 6)}`;
    await agents.cli("do", "agent.create", JSON.stringify({ name: `Runs ${handle}`, handle, program: "claude" }));
    await use(handle);
  },
});

/** A git repository at `dir` on main, with one commit and who commits in it. */
async function newRepository(dir: string) {
  await mkdir(dir, { recursive: true });
  const git = (...args: string[]) => exec("git", args, { cwd: dir });
  await git("init", "-q", "-b", "main");
  await git("config", "user.name", "E2E");
  await git("config", "user.email", "e2e@example.com");
  await writeFile(join(dir, "README.md"), "# game\n");
  await git("add", ".");
  await git("commit", "-q", "-m", "init");
}

/** A server with the stand-in on its PATH, set up, its agents on and its quiet over. */
async function startAgentsServer(): Promise<{ server: Server; agents: AgentsServer }> {
  // With no link in its way (macOS's /var is one): a source's folder must be as the system names it.
  const standIn = await realpath(await mkdtemp(join(tmpdir(), "quadit-e2e-standin-")));
  const server = await startServer("127.0.0.1", { pathFirst: await standInPath(standIn) });
  const owner = await request.newContext({ baseURL: server.url });
  const headers = fromOwnPage(server.url);
  const setUp = await owner.post("/api/v1/auth/setup", {
    data: { name: OWNER.name, email: OWNER.email, password: OWNER.password, workspace_name: WORKSPACE.name },
    headers,
  });
  expect(setUp.ok(), await setUp.text()).toBe(true);
  // A workspace with nothing in it but what the tests make.
  expect((await owner.delete(`${API}/samples`, { headers })).ok()).toBe(true);
  const made = await owner.post(`${API}/tokens`, { data: { name: "e2e" }, headers });
  expect(made.ok(), await made.text()).toBe(true);
  const { token } = (await made.json()) as { token: string };
  const on = await owner.patch("/api/v1/admin/agents", { data: { enabled: true }, headers });
  expect(on.ok(), await on.text()).toBe(true);
  const { hold } = (await on.json()) as { hold: { bound_at: number | null } };
  const quietEnds = (hold.bound_at ?? Date.now()) + HOLD_QUIET_MS + 500;
  if (quietEnds > Date.now()) await new Promise((done) => setTimeout(done, quietEnds - Date.now()));
  const run = { url: server.url, dir: server.dir };
  return {
    server,
    agents: {
      url: server.url,
      dir: standIn,
      owner,
      cli: (...args) => quadit(run, token, args),
      play: (...scripts) => play(standIn, scripts),
      starts: () => starts(standIn),
      gate: (name) => ({ wait_for: join(standIn, "gates", name) }),
      release: async (name) => {
        await mkdir(join(standIn, "gates"), { recursive: true });
        await writeFile(join(standIn, "gates", name), "");
      },
    },
  };
}
