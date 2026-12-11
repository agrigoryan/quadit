// Find on the page (Edit → Find…; src/main/find-bar.ts): the app's own bar,
// laid over the server window in front, counts the matches in the page under
// it of what is typed in it, and Escape takes it away, from the bar and from
// the page.

import { type Desktop, expect, test } from "./desktop";

/**
 * Has the window of the server at `origin` shown and in front. macOS gives
 * focus only to the app in front, which an app started by a test is not:
 * the system's answer is stood in for, as bridge.spec.ts does.
 */
async function inFront(desktop: Desktop, origin: string) {
  await desktop.app.evaluate(({ BrowserWindow }, wanted) => {
    const win = BrowserWindow.getAllWindows().find((w) => w.webContents.getURL().startsWith(wanted));
    win?.show();
    BrowserWindow.getFocusedWindow = () => win ?? null;
  }, origin);
}

/** Whether the find bar shows over the window of the server at `origin`: hidden, its view stays, out of sight. */
function findBarShown(desktop: Desktop, origin: string): Promise<boolean> {
  return desktop.app.evaluate(({ BrowserWindow, WebContentsView }, wanted) => {
    const win = BrowserWindow.getAllWindows().find((w) => w.webContents.getURL().startsWith(wanted));
    return !!win?.contentView.children.some(
      (view) =>
        view instanceof WebContentsView && view.webContents.getURL().endsWith("/find-bar.html") && view.getVisible(),
    );
  }, origin);
}

/** Presses Escape in the server's page through Electron's input path, as the window gives it to the page (keys.spec.ts). */
async function escapeInPage(desktop: Desktop, origin: string) {
  await desktop.app.evaluate(({ BrowserWindow }, wanted) => {
    const page = BrowserWindow.getAllWindows().find((w) => w.webContents.getURL().startsWith(wanted))?.webContents;
    page?.sendInputEvent({ type: "keyDown", keyCode: "Escape" });
    page?.sendInputEvent({ type: "keyUp", keyCode: "Escape" });
  }, origin);
}

test("Find opens a bar over the page that counts the matches of what is typed, and Escape takes it away", async ({
  desktop,
  run,
}) => {
  await desktop.addServer(run.server);
  // The page's heading, "My work", is on the page at least once.
  await desktop.signedIn(run.server);
  await inFront(desktop, run.server);

  await desktop.chooseMenuItem("find");
  const bar = await desktop.appPage("find-bar.html");
  await expect.poll(() => findBarShown(desktop, run.server)).toBe(true);
  const field = bar.getByRole("textbox", { name: "Find on the page" });
  const count = bar.getByRole("status");

  await field.fill("My work");
  await expect(count).toHaveText(/^[1-9]\d* of [1-9]\d*$/);
  await field.fill("qzxv nowhere on the page");
  await expect(count).toHaveText("No results");
  await field.fill("");
  await expect(count).toHaveText("");

  // Escape in the bar.
  await field.fill("My work");
  await expect(count).toHaveText(/ of /);
  await field.press("Escape");
  await expect.poll(() => findBarShown(desktop, run.server)).toBe(false);

  // Opened again, it has its text and finds it again (the count from before wiped, so the one read is new);
  // Escape in the page takes it away too.
  await count.evaluate((element) => (element.textContent = ""));
  await desktop.chooseMenuItem("find");
  await expect.poll(() => findBarShown(desktop, run.server)).toBe(true);
  await expect(field).toHaveValue("My work");
  await expect(count).toHaveText(/^[1-9]\d* of [1-9]\d*$/);
  await escapeInPage(desktop, run.server);
  await expect.poll(() => findBarShown(desktop, run.server)).toBe(false);
});
