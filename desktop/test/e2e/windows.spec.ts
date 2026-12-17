// The app on Windows, end to end (the Windows contract): set up on this
// computer, it runs quadit.exe as its server; and the agents on this
// computer, set up from the card, work a task with the stand-in program
// (agents.ts). Runs on Windows only (desktop-ci's e2e-windows job), on a
// home folder of the test's own (USERPROFILE, and APPDATA and LOCALAPPDATA
// in it). Windows has no login shell: the app gives its programs the PATH
// of the registry, where desktop-ci puts the stand-in's folder first
// (QUADIT_DESKTOP_STANDIN_ON_PATH says it did).

import { execFile } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { promisify } from "node:util";
import { chooseFolder, doneScripts, projectFolder, STAND_IN, setUpFromCard } from "./agents";
import { Desktop, expect, screen, test } from "./desktop";
import { AGENT, newTask, quadit, type Run } from "./run";

test.skip(process.platform !== "win32", "the app on Windows");

/** The app's environment on a home folder of the test's own, running the run's quadit as its server. */
function windowsEnv(run: Run): Record<string, string> {
  const home = join(realpathSync(mkdtempSync(join(tmpdir(), "quadit-desktop-windows-"))), "home");
  const appData = join(home, "AppData", "Roaming");
  const localAppData = join(home, "AppData", "Local");
  mkdirSync(appData, { recursive: true });
  mkdirSync(localAppData, { recursive: true });
  return {
    USERPROFILE: home,
    HOME: home,
    APPDATA: appData,
    LOCALAPPDATA: localAppData,
    QUADIT_DESKTOP_QUADIT: run.binary,
  };
}

/**
 * The program `name` resolves to on the PATH a program started now gets
 * (the machine's, then the person's, as the app reads it:
 * windows-environment.ts), or "" for none.
 */
async function resolvesTo(name: string): Promise<string> {
  const script =
    "$env:Path = (@([Environment]::GetEnvironmentVariable('Path', 'Machine'), [Environment]::GetEnvironmentVariable('Path', 'User')) | Where-Object { $_ }) -join ';'; " +
    `$found = Get-Command '${name}' -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1; ` +
    "if ($found) { $found.Source }";
  const { stdout } = await promisify(execFile)(
    "powershell.exe",
    ["-NoProfile", "-NonInteractive", "-Command", script],
    {
      timeout: 30_000,
    },
  );
  return stdout.trim();
}

/** Whether a Quadit server answers at `origin`. */
async function answers(origin: string): Promise<boolean> {
  try {
    return (await fetch(`${origin}/readyz`)).ok;
  } catch {
    return false;
  }
}

test("set up on this computer, the app runs quadit.exe as its server, signs its window in, and quitting stops it", async ({
  run,
}) => {
  const data = mkdtempSync(join(tmpdir(), "quadit-desktop-app-"));
  let origin = "";
  const desktop = await Desktop.launch(data, run, [], { env: windowsEnv(run), firstStart: true });
  try {
    const first = await desktop.firstRun();
    await first.getByLabel("Your name").fill("Lou Local");
    await first.getByRole("button", { name: "Set up on this computer" }).click();
    // Its first start on a fresh data folder, which Windows may scan first, can take a while.
    await expect.poll(() => desktop.firstRunShown(), { timeout: 90_000 }).toBe(false);
    origin = await desktop.localOrigin();
    const page = await desktop.pageOf(origin);
    await expect(page).toHaveURL(new RegExp(`^${origin}/personal`), { timeout: 30_000 });
    expect(await answers(origin)).toBe(true);
    expect(existsSync(join(data, "server", "quadit.sqlite"))).toBe(true);
    expect(await page.evaluate(async () => (await fetch("/api/v1/auth/me")).status)).toBe(200);
    await screen(page, "windows-01-workspace.png");
  } finally {
    await desktop.close();
  }
  // Quitting closed the server's input: it stops on its own, a moment later.
  expect(origin).not.toBe("");
  await expect.poll(() => answers(origin), { timeout: 15_000 }).toBe(false);
});

test("the agents on this computer, set up from the card, work a task with the stand-in program", async ({ run }) => {
  test.skip(
    process.env.QUADIT_DESKTOP_STANDIN_ON_PATH !== "1",
    "the stand-in programs on the registry's PATH: desktop-ci puts them there",
  );
  test.setTimeout(180_000);
  // What the app's runner will start, before anything: the stand-in, never a program of the computer's own.
  const stand = readFileSync(STAND_IN);
  for (const name of ["claude.exe", "codex.exe"]) {
    const found = await resolvesTo(name);
    expect(found, `${name} on the PATH a program started now gets`).not.toBe("");
    expect(readFileSync(found).equals(stand), `${found} is the stand-in`).toBe(true);
  }
  const final = "Read the readme and found nothing to change.";
  const env = windowsEnv(run);
  const scripts = join(env.USERPROFILE ?? "", "scripts.json");
  doneScripts(scripts, final);
  const { project, key } = await newTask(run, "Look over the readme");
  const desktop = await Desktop.launch(mkdtempSync(join(tmpdir(), "quadit-desktop-app-")), run, [], {
    env: { ...env, FAKEAGENT_SCRIPTS: scripts },
  });
  try {
    await desktop.addServer(run.server);
    const card = await setUpFromCard(desktop, await desktop.signedIn(run.server));
    // The stand-in, as the app found it.
    await expect(card.getByText(/^Claude Code 2\.1\.331.*: signed in/)).toBeVisible({ timeout: 30_000 });
    await chooseFolder(desktop, card, project, projectFolder("game"));
    await quadit(run, ["do", "task.update", JSON.stringify({ id: key, assignee: `@${AGENT.handle}` })]);
    await expect
      .poll(async () => (await quadit(run, ["--json", "show", key])).includes(final), { timeout: 90_000 })
      .toBe(true);
    await screen(await desktop.pageOf(run.server), "windows-02-agents-on-this-computer.png");
  } finally {
    await desktop.close({ allowQuit: true });
  }
});
