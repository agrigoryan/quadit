// The first run, as a person meets it (desktop contract §10): one window
// from the first launch to the workspace. Welcome, a name, "Set up on this
// computer", and the workspace; or "Connect to a server instead", as far as
// it goes without a browser. Every state is saved as a picture in
// onboarding-screens/ (desktop.ts, SCREENS), in the order a person sees them.

import { mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Desktop, expect, fakeComputer, screen, slowToStart, test } from "./desktop";

test("the first run sets Quadit up on this computer in one window and lands on the workspace", async ({ run }) => {
  // Two starts of the app, each waiting for its server.
  test.slow();
  const data = mkdtempSync(join(tmpdir(), "quadit-desktop-app-"));
  const computer = fakeComputer();
  const env = { QUADIT_DESKTOP_QUADIT: slowToStart(run.binary, 3), HOME: computer.home, SHELL: computer.shell };
  let desktop = await Desktop.launch(data, run, [], { env, firstStart: true });
  let origin = "";
  try {
    const first = await desktop.firstRun();
    await expect(first.getByRole("heading", { level: 1, name: "Welcome to Quadit" })).toBeVisible();
    const name = first.getByLabel("Your name");
    // Offered: the name of the person's account on this computer.
    await expect(name).not.toHaveValue("");
    await expect(first.getByRole("button", { name: "Connect to a server instead" })).toBeVisible();
    // One window, the one the workspace will be in.
    await expect.poll(() => desktop.shownWindows()).toHaveLength(1);
    const [windowId] = await desktop.shownWindows();
    expect(desktop.app.windows().some((page) => page.url().endsWith("/setup.html"))).toBe(false);
    await screen(first, "01-welcome.png");

    await name.fill("Lou Local");
    await screen(first, "02-name.png");
    await first.getByRole("button", { name: "Set up on this computer" }).click();
    await expect(first.getByText("Starting Quadit…")).toBeVisible();
    await screen(first, "03-starting.png");

    // The first run goes once the server is set up, leaving the workspace the app made, signed in as the name given:
    // no form, no browser.
    await expect.poll(() => desktop.firstRunShown(), { timeout: 30_000 }).toBe(false);
    origin = await desktop.localOrigin();
    const page = await desktop.pageOf(origin);
    await expect(page).toHaveURL(new RegExp(`^${origin}/personal`), { timeout: 30_000 });
    const me = (await page.evaluate(async () => (await fetch("/api/v1/auth/me")).json())) as { user: { name: string } };
    expect(me.user.name).toBe("Lou Local");
    expect((await desktop.recorded()).opened).toEqual([]);
    // The server's page has the bridge and never the app pages' API.
    expect(await page.evaluate(() => ["quaditDesktop" in window, "quaditPages" in window])).toEqual([true, false]);
    await screen(page, "04-workspace.png");
    // Never another window: the one it began in.
    expect(await desktop.shownWindows()).toEqual([windowId]);
  } finally {
    await desktop.close();
  }

  // Started again: the workspace again, signed in, and the first run does not come back by itself.
  desktop = await Desktop.launch(data, run, [], { env });
  try {
    const page = await desktop.pageOf(origin);
    await expect(page).toHaveURL(new RegExp(`^${origin}/personal`), { timeout: 30_000 });
    expect(await page.evaluate(async () => (await fetch("/api/v1/auth/me")).status)).toBe(200);
    expect(desktop.firstRunShown()).toBe(false);
  } finally {
    await desktop.close();
  }
});

test("the first run connects to a server elsewhere, whose sign-in page its window becomes, offering the browser sign-in", async ({
  run,
}) => {
  const data = mkdtempSync(join(tmpdir(), "quadit-desktop-app-"));
  const desktop = await Desktop.launch(data, run, [], { env: { QUADIT_DESKTOP_QUADIT: run.binary }, firstStart: true });
  try {
    const first = await desktop.firstRun();
    await expect.poll(() => desktop.shownWindows()).toHaveLength(1);
    const [windowId] = await desktop.shownWindows();
    await first.getByRole("button", { name: "Connect to a server instead" }).click();
    await expect(first.getByRole("heading", { name: "Connect to a server" })).toBeVisible();
    await expect(first.getByRole("button", { name: "Set up on this computer instead" })).toBeVisible();
    // The server built from this tree, which speaks this app's window (inset): the first run's window fits it.
    await first.getByLabel("Address").fill(run.direct);
    await screen(first, "05-connect-to-a-server.png");
    await first.getByRole("button", { name: "Add server" }).click();

    const page = await desktop.pageOf(run.direct);
    await expect(page).toHaveURL(/\/login/);
    await expect.poll(() => desktop.firstRunShown()).toBe(false);
    expect(await desktop.shownWindows()).toEqual([windowId]);
    // Nothing was set up on this computer.
    expect(await desktop.app.evaluate(({ Menu }) => !!Menu.getApplicationMenu()?.getMenuItemById("set-up-here"))).toBe(
      true,
    );

    // The browser sign-in is offered over the sign-in page; the system browser takes it from there.
    const bar = await desktop.signInBar();
    await bar.getByRole("button", { name: "Sign in with your browser" }).click();
    await expect.poll(async () => (await desktop.recorded()).opened.length).toBe(1);
    const sent = new URL((await desktop.recorded()).opened[0] ?? "");
    expect(sent.origin + sent.pathname).toBe(`${run.direct}/desktop/connect`);
  } finally {
    await desktop.close();
  }
});

test("a server elsewhere that knows nothing of a window without a title bar takes the first run's place in a window of its own, never beside it", async ({
  run,
}) => {
  const data = mkdtempSync(join(tmpdir(), "quadit-desktop-app-"));
  const desktop = await Desktop.launch(data, run, [], { env: { QUADIT_DESKTOP_QUADIT: run.binary }, firstStart: true });
  try {
    const first = await desktop.firstRun();
    await expect.poll(() => desktop.shownWindows()).toHaveLength(1);
    // A final count alone misses a second window briefly shown beside Welcome.
    const counts = await desktop.app.evaluateHandle(({ app, BaseWindow }) => {
      const shown: number[] = [];
      const record = () => shown.push(BaseWindow.getAllWindows().filter((w) => w.isVisible()).length);
      app.on("browser-window-created", (_event, win) => {
        record();
        win.on("show", record);
      });
      return shown;
    });
    const before = await desktop.app.evaluate(({ BaseWindow }) => {
      const win = BaseWindow.getAllWindows().find((w) => w.isVisible());
      if (!win) throw new Error("Welcome has no visible window");
      const { x, y } = win.getBounds();
      win.setBounds({ x: x + 16, y: y + 16, width: 900, height: 640 });
      return win.getBounds();
    });
    await first.getByRole("button", { name: "Connect to a server instead" }).click();
    // The hand-off stand-in answers its version without inset, as a server from before it does.
    await first.getByLabel("Address").fill(run.fake);
    await first.getByRole("button", { name: "Add server" }).click();
    const page = await desktop.pageOf(run.fake);
    await expect(page).toHaveURL(/\/login/);
    await expect.poll(() => desktop.firstRunShown()).toBe(false);
    // One window on screen, where the first run's was; on macOS it has its title bar.
    const shown = await desktop.app.evaluate(({ BaseWindow }) =>
      BaseWindow.getAllWindows()
        .filter((w) => w.isVisible())
        .map((w) => ({ bounds: w.getBounds(), content: w.getContentBounds() })),
    );
    expect(shown).toHaveLength(1);
    const during = await counts.jsonValue();
    if (process.platform === "darwin") expect(during).toEqual([1, 1]);
    expect(Math.max(1, ...during)).toBe(1);
    expect(shown[0]?.bounds).toEqual(before);
    if (process.platform === "darwin") expect(shown[0]?.content.height).toBeLessThan(shown[0]?.bounds.height ?? 0);
  } finally {
    await desktop.close();
  }
});

test("the minimum-size first-run window keeps Welcome and both setup choices reachable", async ({ run }) => {
  const data = mkdtempSync(join(tmpdir(), "quadit-desktop-app-"));
  const desktop = await Desktop.launch(data, run, [], { env: { QUADIT_DESKTOP_QUADIT: run.binary }, firstStart: true });
  try {
    const first = await desktop.firstRun();
    const setup = first.getByRole("button", { name: "Set up on this computer", exact: true });
    await expect(setup).toBeVisible();
    const contentHeight = await desktop.app.evaluate(({ BrowserWindow }) => {
      const win = BrowserWindow.getAllWindows().find((w) => w.isVisible());
      if (!win) throw new Error("Welcome has no visible window");
      win.setSize(480, 400);
      return win.getContentBounds().height;
    });
    await expect.poll(() => first.evaluate(() => innerHeight)).toBe(contentHeight);
    const logo = first.locator(".mark");
    await logo.scrollIntoViewIfNeeded();
    await expect(logo).toBeInViewport({ ratio: 1 });
    const strip = await first.locator(".window-strip").boundingBox();
    expect((await logo.boundingBox())?.y).toBeGreaterThanOrEqual(strip?.height ?? 0);
    await setup.scrollIntoViewIfNeeded();
    await expect(setup).toBeInViewport({ ratio: 1 });
    await first.getByRole("button", { name: "Connect to a server instead" }).click();
    await expect(first.getByLabel("Address")).toBeFocused();
    await first.getByRole("button", { name: "Set up on this computer instead" }).click();
    await expect(first.getByLabel("Your name")).toBeFocused();
  } finally {
    await desktop.close();
  }
});
