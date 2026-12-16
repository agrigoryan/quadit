// Agents on this computer, end to end: the card on Settings, Computers sets
// this computer up with the app's own quadit (the real one `make build`
// made, as QUADIT_DESKTOP_QUADIT), a folder is chosen in the app's folder
// dialog (stood in for), and a task given to an agent is worked by the
// stand-in program (agents.ts) and done. The panel says the agents are on;
// Turn off stops them. A runner started in a terminal serves the computer
// while the app starts (exit 3) and the app takes over once it stops; the
// computer removed on the server (exit 4) is set up again from the card.
// On a computer of the test's own: its home folder, its login shell's
// PATH (the stand-in alone), and the runner's settings in that home.

import { type ChildProcess, spawn } from "node:child_process";
import { mkdtempSync } from "node:fs";
import { hostname, tmpdir } from "node:os";
import { join } from "node:path";
import type { Page } from "@playwright/test";
import {
  cardOf,
  chooseFolder,
  doneScripts,
  localStatus,
  online,
  projectFolder,
  removeOnServer,
  setUpFromCard,
  standInPrograms,
} from "./agents";
import { Desktop, expect, fakeComputer, test } from "./desktop";
import { AGENT, bareEnv, newTask, quadit, type Run } from "./run";

test.skip(process.platform === "win32", "Windows has its own case, in windows.spec.ts");

/** The name a computer set up here gets: its host name, as the app gives it. */
const NAME = hostname().replace(/\.local$/, "");

/** A computer of the test's own with the stand-in programs on its login shell's PATH, and the app's environment on it. */
function agentsComputer(run: Run, final: string) {
  const computer = fakeComputer();
  standInPrograms(computer.bin);
  const scripts = join(computer.root, "scripts.json");
  doneScripts(scripts, final);
  const env = {
    QUADIT_DESKTOP_QUADIT: run.binary,
    HOME: computer.home,
    SHELL: computer.shell,
    FAKEAGENT_SCRIPTS: scripts,
  };
  return { ...computer, env };
}

/** The agents' line in the panel. */
async function panelLine(desktop: Desktop): Promise<string> {
  await desktop.chooseMenuItem("panel");
  const panel = await desktop.appPage("panel.html");
  const line = panel.locator(".agents-here");
  await expect(line).toBeVisible();
  return (await line.textContent()) ?? "";
}

/** Gives the task `key` to the agent, and waits until it is done: the agent's reply on it is `final`. */
async function worked(run: Run, key: string, final: string) {
  await quadit(run, ["do", "task.update", JSON.stringify({ id: key, assignee: `@${AGENT.handle}` })]);
  await expect
    .poll(async () => (await quadit(run, ["--json", "show", key])).includes(final), {
      message: `the agent's reply on ${key}`,
      timeout: 60_000,
    })
    .toBe(true);
}

/** `quadit runner serve` started in a terminal of the test's computer: the same settings folder as the app's runner. */
function terminalRunner(run: Run, home: string): ChildProcess {
  return spawn(run.binary, ["runner", "serve", "--stop-on-stdin-close"], {
    stdio: ["pipe", "ignore", "ignore"],
    env: { ...bareEnv(), HOME: home },
  });
}

/** The id of the computer set up on the test's computer. */
async function computerId(run: Run, home: string): Promise<string> {
  const { setup } = await localStatus(run, { HOME: home });
  expect(setup).not.toBeNull();
  return setup?.computer.id ?? "";
}

/** The server's window, signed in, showing Settings, Computers. */
async function signedIn(desktop: Desktop, run: Run): Promise<Page> {
  await desktop.addServer(run.server);
  return desktop.signedIn(run.server);
}

test("set up from the card, a folder chosen and a task worked; the panel says on, and Turn off stops it", async ({
  run,
}) => {
  test.setTimeout(180_000);
  const final = "Read the readme and found nothing to change.";
  const computer = agentsComputer(run, final);
  const { project, key } = await newTask(run, "Look over the readme");
  const desktop = await Desktop.launch(mkdtempSync(join(tmpdir(), "quadit-desktop-app-")), run, [], {
    env: computer.env,
  });
  try {
    const page = await signedIn(desktop, run);
    const card = await setUpFromCard(desktop, page);
    const asked = (await desktop.recorded()).dialogs;
    // The app's own words, with the server's origin and the workspace's slug on lines of their own.
    expect(
      asked.some((d) =>
        d.startsWith(
          `Let this server run agents on this computer? Server:\n${new URL(run.server).origin}\n\nWorkspace:\n`,
        ),
      ),
      asked.join("\n"),
    ).toBe(true);
    // The stand-in, found on the login shell's PATH and signed in.
    await expect(card.getByText(/^Claude Code 2\.1\.331.*: signed in/)).toBeVisible({ timeout: 30_000 });
    await chooseFolder(desktop, card, project, projectFolder("game"));
    await expect(page.getByRole("region", { name: NAME }).filter({ hasText: "This computer" })).toBeVisible();

    await worked(run, key, final);
    expect(await panelLine(desktop)).toContain("On · E2E");

    await card.getByRole("button", { name: "Turn off" }).click();
    await expect(card.getByText("Off", { exact: true })).toBeVisible({ timeout: 60_000 });
    const id = await computerId(run, computer.home);
    await expect.poll(() => localStatus(run, { HOME: computer.home }).then((s) => s.serving)).toBe(false);
    await expect.poll(() => online(run, id), { timeout: 60_000 }).toBe(false);
    expect(await panelLine(desktop)).toContain("Off · E2E");
  } finally {
    await desktop.close();
  }
});

test("a runner in a terminal serves the computer while the app starts (exit 3), and the app takes over once it stops", async ({
  run,
}) => {
  test.setTimeout(240_000);
  const computer = agentsComputer(run, "Done.");
  const data = mkdtempSync(join(tmpdir(), "quadit-desktop-app-"));
  let desktop = await Desktop.launch(data, run, [], { env: computer.env });
  try {
    await setUpFromCard(desktop, await signedIn(desktop, run));
  } finally {
    await desktop.close();
  }
  // The app's runner stops once the app has quit; then a terminal's serves the computer.
  await expect.poll(() => localStatus(run, { HOME: computer.home }).then((s) => s.serving)).toBe(false);
  const terminal = terminalRunner(run, computer.home);
  try {
    await expect.poll(() => localStatus(run, { HOME: computer.home }).then((s) => s.serving)).toBe(true);
    expect(terminal.exitCode).toBeNull();
    desktop = await Desktop.launch(data, run, [], { env: computer.env });
    const page = await desktop.signedIn(run.server);
    await page.goto(`${run.server}/e2e/settings/computers`);
    const card = cardOf(page);
    await expect(card.getByText("Served from a terminal")).toBeVisible({ timeout: 30_000 });
    expect(await panelLine(desktop)).toContain("Served from a terminal");

    terminal.stdin?.end();
    // Looked at again every minute.
    await expect(card.getByText("On", { exact: true })).toBeVisible({ timeout: 90_000 });
  } finally {
    terminal.stdin?.end();
    await desktop.close();
  }
});

test("the computer removed on the server (exit 4) needs attention, and Set up again serves it again", async ({
  run,
}) => {
  test.setTimeout(180_000);
  const computer = agentsComputer(run, "Done.");
  const desktop = await Desktop.launch(mkdtempSync(join(tmpdir(), "quadit-desktop-app-")), run, [], {
    env: computer.env,
  });
  try {
    const page = await signedIn(desktop, run);
    const card = await setUpFromCard(desktop, page);
    await removeOnServer(run, await computerId(run, computer.home));

    await expect(card.getByText("Removed", { exact: true })).toBeVisible({ timeout: 60_000 });
    expect(await panelLine(desktop)).toContain("Needs attention");
    // Allowed before: no question this time.
    await card.getByRole("button", { name: "Set up again" }).click();
    await expect(card.getByText("On", { exact: true })).toBeVisible({ timeout: 30_000 });
  } finally {
    await desktop.close();
  }
});
