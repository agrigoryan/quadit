// The server on this computer with an agent at work (runners design, 3.1
// "Quit from the desktop"): the app asks before it stops its server, from
// the server list's Stop and from quitting, and Cancel leaves the agent at
// work, the server running; Quit then stops both.
//
// The agent is the stand-in program built from internal/runner/fakeagent
// (desktop-ci builds bin/fakeagent beside bin/quadit), never a real one:
// the computer of the test's own (fakeComputer) has a login shell whose
// PATH begins with its bin folder, the PATH the app gives its server, and
// the stand-in is there as claude and codex. Not on Windows, whose PATH
// comes from the registry: its part of the suite is windows.spec.ts.

import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import type { Page } from "@playwright/test";
import { Desktop, expect, fakeComputer, test } from "./desktop";

test.skip(process.platform === "win32", "a login shell's PATH: not on Windows");

/** The quiet a server keeps after it takes the agents, nothing starting meanwhile (engine.HoldQuiet). */
const HOLD_QUIET_MS = 30_000;

/** The workspace the app's set-up makes on this computer. */
const WORKSPACE = "personal";

/**
 * The stand-in as claude and codex in `bin`: each sets what the stand-in
 * reads (the server gives its programs none of its own variables) and runs
 * the one built beside `quadit`. It plays one script at every start: it
 * says it started, says a word, and works until it is stopped. Gives the
 * file it records each start, and each stop it heard, in.
 */
function standInAgents(bin: string, quadit: string): string {
  const binary = join(dirname(quadit), "fakeagent");
  if (!existsSync(binary)) {
    throw new Error(
      `No stand-in agent program at ${binary}. Build it first: go build -o bin/fakeagent ./internal/runner/fakeagent/standin`,
    );
  }
  const dir = join(bin, "..", "standin");
  mkdirSync(dir, { recursive: true });
  const scripts = join(dir, "scripts.json");
  const record = join(dir, "record.jsonl");
  const say = (line: unknown) => ({ out: JSON.stringify(line) });
  writeFileSync(
    scripts,
    JSON.stringify([
      [
        say({
          type: "system",
          subtype: "init",
          cwd: "{folder}",
          session_id: "{session}",
          tools: ["Bash"],
          model: "claude-x",
        }),
        say({
          type: "assistant",
          message: { id: "m1", content: [{ type: "text", text: "Building the arena." }] },
          session_id: "{session}",
        }),
        { until_signal: ["{}"] },
      ],
    ]),
  );
  for (const program of ["claude", "codex"]) {
    const env = [`FAKEAGENT=${program}`, `FAKEAGENT_SCRIPTS='${scripts}'`, `FAKEAGENT_RECORD='${record}'`];
    writeFileSync(join(bin, program), `#!/bin/sh\n${env.join(" ")} exec '${binary}' "$@"\n`);
    chmodSync(join(bin, program), 0o755);
  }
  return record;
}

/** What the stand-in recorded: its starts (argv), its handler of a stop in place (ready), and the signals it caught. */
function recorded(record: string): { argv?: string[] | null; ready?: boolean; signal?: string }[] {
  if (!existsSync(record)) return [];
  return readFileSync(record, "utf8")
    .split("\n")
    .filter((line) => line.startsWith("{"))
    .map((line) => JSON.parse(line) as { argv?: string[] | null; ready?: boolean; signal?: string });
}

/** Whether a Quadit server answers at `origin`. */
async function answers(origin: string): Promise<boolean> {
  try {
    return (await fetch(`${origin}/readyz`)).ok;
  } catch {
    return false;
  }
}

/** A request of the owner's, from the server's own window (its session, its origin). */
async function api(
  page: Page,
  method: string,
  path: string,
  body?: unknown,
): Promise<{ status: number; body: unknown }> {
  return page.evaluate(
    async ([method, path, body]) => {
      const answer = await fetch(path, {
        method,
        headers: body === undefined ? {} : { "Content-Type": "application/json" },
        body: body === undefined ? undefined : JSON.stringify(body),
      });
      return { status: answer.status, body: await answer.json().catch(() => null) };
    },
    [method, path, body] as const,
  );
}

/** Makes a change as the owner (POST changes), failing the test when it is refused. */
async function change(page: Page, type: string, args: Record<string, unknown>) {
  const made = await api(page, "POST", `/api/v1/w/${WORKSPACE}/changes`, { id: randomUUID(), type, args });
  expect(made.status, JSON.stringify(made.body)).toBeLessThan(300);
}

test("with an agent at work in the server on this computer, Stop in the server list and quitting ask first, and Cancel leaves it at work", async ({
  run,
}) => {
  // The server's quiet after it takes the agents, then a run to start.
  test.slow();
  const computer = fakeComputer();
  const record = standInAgents(computer.bin, run.binary);
  const data = mkdtempSync(join(tmpdir(), "quadit-desktop-app-"));
  const desktop = await Desktop.launch(data, run, [], {
    env: { QUADIT_DESKTOP_QUADIT: run.binary, HOME: computer.home, SHELL: computer.shell },
  });
  let origin = "";
  try {
    // Set up on this computer, from the server list.
    const list = await desktop.serverList();
    await list.getByRole("button", { name: "Set up on this computer…" }).click();
    const first = await desktop.firstRun();
    await first.getByLabel("Your name").fill("Lou Local");
    await first.getByRole("button", { name: "Set up on this computer" }).click();
    await expect.poll(() => desktop.firstRunShown(), { timeout: 30_000 }).toBe(false);
    origin = await desktop.localOrigin();
    const page = await desktop.pageOf(origin);
    await expect(page).toHaveURL(new RegExp(`^${origin}/${WORKSPACE}`), { timeout: 30_000 });

    // The agents on (they are off on a new install), a project whose folder is a git repository, an agent of it.
    const on = await api(page, "PATCH", "/api/v1/admin/agents", { enabled: true });
    expect(on.status, JSON.stringify(on.body)).toBe(200);
    const boundAt = (on.body as { hold?: { bound_at?: number | null } }).hold?.bound_at ?? Date.now();
    const repo = join(computer.root, "game");
    mkdirSync(repo);
    const git = (...args: string[]) => execFileSync("git", args, { cwd: repo });
    git("init", "-q", "-b", "main");
    git("config", "user.name", "Lou Local");
    git("config", "user.email", "lou@example.com");
    writeFileSync(join(repo, "README.md"), "# game\n");
    git("add", ".");
    git("commit", "-q", "-m", "init");
    await change(page, "project.create", { key: "GAME", name: "Game" });
    const set = await api(page, "PUT", `/api/v1/w/${WORKSPACE}/projects/GAME/source`, {
      expect: null,
      path: repo,
      mode: "in_place",
    });
    expect(set.status, JSON.stringify(set.body)).toBeLessThan(300);
    await expect
      .poll(
        async () =>
          (
            (await api(page, "GET", `/api/v1/w/${WORKSPACE}/projects/GAME/source`)).body as {
              source?: { state?: string };
            }
          )?.source?.state,
        { timeout: 30_000 },
      )
      .toBe("ready");
    await change(page, "agent.create", { name: "Builder", handle: "builder", program: "claude" });

    // Past the server's quiet, a task for the agent: its run starts, and the program works until it is stopped.
    const quietEnds = boundAt + HOLD_QUIET_MS + 500;
    if (quietEnds > Date.now()) await new Promise((done) => setTimeout(done, quietEnds - Date.now()));
    await change(page, "task.create", { project: "GAME", title: "Build the arena", assignee: "@builder" });
    await expect.poll(() => recorded(record).some((line) => line.ready), { timeout: 60_000 }).toBe(true);

    // Stop in the server list: the app asks, and Cancel (a dialog's answer by default here) leaves it all running.
    await desktop.chooseMenuItem("servers");
    await list.getByRole("button", { name: "Stop the server on this computer" }).click();
    await expect
      .poll(async () => (await desktop.recorded()).dialogs)
      .toContainEqual(expect.stringMatching(/^Stop the server and 1 agent run\? /));
    // Quitting: the app asks again, and Cancel keeps it open.
    await desktop.app.evaluate(({ app }) => app.quit());
    await expect
      .poll(async () => (await desktop.recorded()).dialogs)
      .toContainEqual(expect.stringMatching(/^Quit and stop 1 agent run\? 1 agent run is under way/));
    expect(await answers(origin)).toBe(true);
    await expect(list.getByRole("button", { name: "Stop the server on this computer" })).toBeEnabled();
    // The program was never told to stop, and started once.
    expect(recorded(record).filter((line) => line.signal)).toEqual([]);
    expect(recorded(record).filter((line) => line.argv)).toHaveLength(1);
  } finally {
    // Quit, answered Quit: the server stops, and its agent with it.
    await desktop.close({ allowQuit: true });
  }
  expect(origin).not.toBe("");
  await expect.poll(() => answers(origin), { timeout: 15_000 }).toBe(false);
});
