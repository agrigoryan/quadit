// What the tests of the agents on this computer share (agents.spec.ts, and
// windows.spec.ts on Windows): the stand-in agent program, a folder for a
// project, a script for a run that is done, and the card's steps.
//
// The stand-in program is internal/runner/fakeagent as a program of its own
// (internal/runner/fakeagent/standin), built beside the server binary:
//
//   go build -o bin/fakeagent ./internal/runner/fakeagent/standin
//
// Copied as claude and codex, it is what the app's runner starts: no real
// agent program is ever run. Every command a test runs itself (a runner in
// a terminal, the status it reads) gets the same environment as the app
// under test (standInEnv): the stand-ins' PATH and one settings folder of
// the test's own; nothing resolves a program of the computer's own.

import { type ChildProcess, execFile, spawn } from "node:child_process";
import { copyFileSync, mkdirSync, writeFileSync } from "node:fs";
import { promisify } from "node:util";
import { join } from "node:path";
import { type Locator, type Page, test } from "@playwright/test";
import { type Desktop, expect } from "./desktop";
import { BINARY, bareEnv, type Run, WORKSPACE } from "./run";

const EXE = process.platform === "win32" ? ".exe" : "";

/** The stand-in program, built beside the server binary. */
export const STAND_IN = join(BINARY, "..", `fakeagent${EXE}`);

/**
 * The environment of a computer of the test's own (fakeComputer) that the
 * app and every command a test runs share: its home folder, one settings
 * folder (the user's config folder: HOME's on macOS, XDG_CONFIG_HOME on
 * Linux), and the PATH its login shell says, the stand-ins' folder first.
 */
export function standInEnv(computer: { root: string; home: string; bin: string }): Record<string, string> {
  return {
    HOME: computer.home,
    XDG_CONFIG_HOME: join(computer.root, "config"),
    PATH: [computer.bin, "/usr/bin", "/bin"].join(":"),
  };
}

/** Puts the stand-in program in `bin` as claude and codex. */
export function standInPrograms(bin: string) {
  mkdirSync(bin, { recursive: true });
  for (const name of ["claude", "codex"]) copyFileSync(STAND_IN, join(bin, `${name}${EXE}`));
}

/**
 * A folder for a project, made under the test's results folder: the
 * runner refuses one in the system's temporary folder, or the home folder.
 */
export function projectFolder(name: string): string {
  const folder = test.info().outputPath(name);
  mkdirSync(folder, { recursive: true });
  writeFileSync(join(folder, "README.md"), "# A project\n");
  return folder;
}

/**
 * Writes the stand-in's scripts to `file`: every start a run that looks
 * around and ends with `final`, as Claude Code and Codex print it
 * (internal/runner's steps(final)). Its start marks go beside the file.
 */
export function doneScripts(file: string, final: string) {
  const steps = [
    { for: "claude", out: `{"type":"system","subtype":"init","session_id":"{session}"}` },
    { for: "claude", out: `{"type":"assistant","message":{"content":[{"type":"text","text":"Looking at it."}]}}` },
    { for: "codex", out: `{"type":"thread.started","thread_id":"{thread}"}` },
    { for: "codex", out: `{"type":"turn.started"}` },
    {
      for: "codex",
      out: JSON.stringify({ type: "item.completed", item: { id: "item_1", type: "agent_message", text: final } }),
    },
    {
      for: "codex",
      out: `{"type":"turn.completed","usage":{"input_tokens":1200,"cached_input_tokens":0,"output_tokens":40}}`,
    },
    { for: "claude", out: JSON.stringify({ type: "result", subtype: "success", is_error: false, result: final }) },
  ];
  writeFileSync(file, JSON.stringify([steps]));
}

/** The card "Agents on this computer" on Settings, Computers. */
export function cardOf(page: Page): Locator {
  return page.getByRole("heading", { name: "Agents on this computer" }).locator("..");
}

/**
 * Opens Settings, Computers in the server's window `page` and sets this
 * computer up from the card, allowing it in the app's own question; gives
 * the card, once the agents are on.
 */
export async function setUpFromCard(desktop: Desktop, page: Page): Promise<Locator> {
  await page.goto(`${new URL(page.url()).origin}/${WORKSPACE.slug}/settings/computers`);
  const card = cardOf(page);
  await desktop.answerNextDialog(0); // Allow (Cancel is the question's default)
  await card.getByRole("button", { name: "Set up" }).click();
  // On once the runner serves and the server shows the computer online.
  await expect(card.getByText("On", { exact: true })).toBeVisible({ timeout: 45_000 });
  return card;
}

/** How long setUpFromCard may take in all. */
export const SET_UP_MS = 45_000;

/**
 * Chooses `folder` for the project `key` in the card: how agents work in
 * it left as the page offers it (decided by the folder), then the app's
 * folder dialog.
 */
export async function chooseFolder(desktop: Desktop, card: Locator, key: string, folder: string) {
  await desktop.chooseNextFolder(folder);
  const line = card.getByRole("listitem").filter({ hasText: key });
  await line.getByRole("button", { name: `Choose folder for ${key}` }).click();
  const how = card.page().getByRole("dialog", { name: `A folder for ${key}` });
  await how.getByRole("button", { name: "Choose folder…" }).click();
  await expect(how).toBeHidden();
  await expect(line.getByRole("button", { name: `Change folder for ${key}` })).toBeVisible();
}

/** The owner's session, as the server's own API takes it from its pages. */
function asOwner(run: Run): Record<string, string> {
  return {
    cookie: `${run.session.name}=${run.session.value}`,
    "sec-fetch-site": "same-origin",
    origin: run.direct,
    "content-type": "application/json",
  };
}

/** Whether the server has the computer `id` online, as its owner sees it in Settings. */
export async function online(run: Run, id: string): Promise<boolean> {
  const answer = await fetch(`${run.direct}/api/v1/w/${WORKSPACE.slug}/runners`, { headers: asOwner(run) });
  const { runners } = (await answer.json()) as { runners: { id: string; online: boolean }[] };
  return runners.some((r) => r.id === id && r.online);
}

/** What a command a test runs gets of the system's own environment: on Windows, what any program needs. */
function systemEnv(): Record<string, string> {
  const { PATH: _path, ...rest } = bareEnv();
  return rest;
}

/**
 * This computer as `quadit runner status --json` says it, in a terminal
 * of the test's computer (`env`: standInEnv): the settings folder the
 * app's runner uses.
 */
export async function localStatus(
  run: Run,
  env: Record<string, string>,
): Promise<{ setup: { computer: { id: string } } | null; serving: boolean }> {
  const { stdout } = await promisify(execFile)(run.binary, ["runner", "status", "--json"], {
    env: { ...systemEnv(), ...env },
    timeout: 15_000,
  });
  return JSON.parse(stdout) as { setup: { computer: { id: string } } | null; serving: boolean };
}

/**
 * `quadit runner serve` started in a terminal of the test's computer
 * (`env`: standInEnv, and the stand-in's scripts): the same settings folder
 * and programs as the app's runner. Stopped by stopTerminal.
 */
export function terminalRunner(run: Run, env: Record<string, string>): ChildProcess {
  return spawn(run.binary, ["runner", "serve", "--stop-on-stdin-close"], {
    stdio: ["pipe", "ignore", "ignore"],
    env: { ...systemEnv(), ...env },
  });
}

/** How long a runner in a terminal has to stop once its input closes, before it is killed. */
const TERMINAL_STOP_MS = 20_000;

/** Stops a runner of a terminal: closes its input and waits for it to exit; killed if it has not within a while. */
export async function stopTerminal(terminal: ChildProcess) {
  if (terminal.exitCode !== null || terminal.signalCode !== null) return;
  const exited = new Promise<void>((done) => terminal.once("exit", () => done()));
  terminal.stdin?.end();
  const stopped = await Promise.race([
    exited.then(() => true),
    new Promise<boolean>((done) => setTimeout(() => done(false), TERMINAL_STOP_MS)),
  ]);
  if (stopped) return;
  terminal.kill("SIGKILL");
  await Promise.race([exited, new Promise((done) => setTimeout(done, 5_000))]);
  throw new Error(`the runner in a terminal did not stop within ${TERMINAL_STOP_MS / 1000} s of its input closing`);
}

/** Removes a computer on the server, as its owner does in Settings. */
export async function removeOnServer(run: Run, id: string) {
  const answer = await fetch(`${run.direct}/api/v1/w/${WORKSPACE.slug}/runners/${id}`, {
    method: "DELETE",
    headers: asOwner(run),
  });
  expect(answer.ok, await answer.text()).toBe(true);
}
