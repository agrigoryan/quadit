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
// agent program is ever run.

import { execFile } from "node:child_process";
import { copyFileSync, mkdirSync, writeFileSync } from "node:fs";
import { promisify } from "node:util";
import { join } from "node:path";
import { type Locator, type Page, test } from "@playwright/test";
import { type Desktop, expect } from "./desktop";
import { BINARY, bareEnv, type Run, WORKSPACE } from "./run";

const EXE = process.platform === "win32" ? ".exe" : "";

/** The stand-in program, built beside the server binary. */
export const STAND_IN = join(BINARY, "..", `fakeagent${EXE}`);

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
  await desktop.answerNextDialog(0); // Allow
  await card.getByRole("button", { name: "Set up" }).click();
  await expect(card.getByText("On", { exact: true })).toBeVisible({ timeout: 30_000 });
  return card;
}

/** Chooses `folder` for the project `key` in the card, through the app's folder dialog. */
export async function chooseFolder(desktop: Desktop, card: Locator, key: string, folder: string) {
  await desktop.chooseNextFolder(folder);
  const line = card.getByRole("listitem").filter({ hasText: key });
  await line.getByRole("button", { name: "Choose folder" }).click();
  await expect(line.getByRole("button", { name: "Change" })).toBeVisible();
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

/**
 * This computer as `quadit runner status --json` says it, in a terminal
 * of the test's computer (`env`: its home folder): the settings folder the
 * app's runner uses.
 */
export async function localStatus(
  run: Run,
  env: Record<string, string>,
): Promise<{ setup: { computer: { id: string } } | null; serving: boolean }> {
  const { stdout } = await promisify(execFile)(run.binary, ["runner", "status", "--json"], {
    env: { ...bareEnv(), ...env },
  });
  return JSON.parse(stdout) as { setup: { computer: { id: string } } | null; serving: boolean };
}

/** Removes a computer on the server, as its owner does in Settings. */
export async function removeOnServer(run: Run, id: string) {
  const answer = await fetch(`${run.direct}/api/v1/w/${WORKSPACE.slug}/runners/${id}`, {
    method: "DELETE",
    headers: asOwner(run),
  });
  expect(answer.ok, await answer.text()).toBe(true);
}
