// The app on Windows, end to end (the Windows contract): set up on this
// computer, it runs quadit.exe as its server. Runs on Windows only
// (desktop-ci's e2e-windows job), on a home folder of the test's own
// (USERPROFILE, and APPDATA and LOCALAPPDATA in it).

import { existsSync, mkdirSync, mkdtempSync, realpathSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Desktop, expect, screen, test } from "./desktop";
import type { Run } from "./run";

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
