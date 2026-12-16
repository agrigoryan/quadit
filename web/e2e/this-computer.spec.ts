// Agents on this computer, in a window of the desktop app: the card at the
// top of Settings → Computers sets this computer up (the page makes the
// computer on the server and hands the app its token), chooses a folder,
// and removes it. The app is stood in for by a bridge put on the page before
// it loads, which answers as the app would and keeps what it was asked.

import type { Page } from "@playwright/test";
import type { ComputerAnswer, ComputerDetail, ComputerRequest, ComputerStatus } from "../src/types/desktop";
import { expect, test } from "./quadit";
import { currentRun, fromOwnPage, WORKSPACE } from "./run";

/** What the stand-in app keeps: what it was asked, and the computer it is set up as (none at first). */
interface StandIn {
  asked: ComputerRequest[];
  detail: ComputerDetail | null;
}

declare global {
  interface Window {
    computerStandIn: StandIn;
  }
}

/** Puts the stand-in app's bridge on the page before it loads. */
async function inTheApp(page: Page) {
  await page.addInitScript(() => {
    const standIn: StandIn = { asked: [], detail: null };
    window.computerStandIn = standIn;
    const status = (): ComputerStatus =>
      standIn.detail
        ? { for: "here", state: "serving", detail: standIn.detail, reason: "", log: [] }
        : { for: "none", name: "Studio" };
    window.quaditDesktop = {
      version: "0.1.0",
      notify: () => {},
      setBadge: () => {},
      computer: (request: ComputerRequest): Promise<ComputerAnswer> => {
        standIn.asked.push(request);
        const detail = standIn.detail;
        switch (request.kind) {
          case "setUp":
            standIn.detail = {
              version: "0.1.0",
              setup: {
                server: location.origin,
                workspace: { id: "w", slug: request.workspace, name: request.workspaceName },
                computer: { id: request.computer, name: request.name },
              },
              serving: true,
              folders: [],
              programs: [
                {
                  program: "claude",
                  found: true,
                  version: "2.1",
                  signed_in: true,
                  sign_in: "subscription",
                  probed_at: "now",
                },
                { program: "codex", found: false, version: "", signed_in: false, sign_in: "unknown", probed_at: "now" },
              ],
              runs: [],
              closed: [],
            };
            break;
          case "pickFolder":
            if (detail)
              detail.folders.push({
                project_id: "",
                project: request.project,
                path: "/Users/ann/game",
                label: "~/game",
                tied: true,
              });
            break;
          case "forget":
            standIn.detail = null;
            break;
        }
        return Promise.resolve({ ok: true, status: status() });
      },
    };
  });
}

test("the card sets this computer up, ties a folder and removes it, and the token stays out of the page", async ({
  page,
  project,
}) => {
  await inTheApp(page);
  await page.goto(`/${WORKSPACE.slug}/settings/computers`);
  const card = page.getByRole("heading", { name: "Agents on this computer" }).locator("..");
  await expect(card.getByText(/Let your agents work on this computer/)).toBeVisible();
  await card.getByRole("button", { name: "Set up" }).click();
  await expect(card.getByText("On", { exact: true })).toBeVisible();
  await expect(card.getByText("Claude Code 2.1: signed in with a subscription")).toBeVisible();
  await expect(card.getByText("Codex: not found. Install it on this computer, then check again.")).toBeVisible();

  // The page made the computer on the server and handed the app its token, which it shows nowhere.
  const setUp = await page.evaluate(() => window.computerStandIn.asked.find((r) => r.kind === "setUp"));
  // Its workspace by slug and by name (another test may rename the workspace meanwhile).
  expect(setUp).toMatchObject({
    kind: "setUp",
    workspace: WORKSPACE.slug,
    workspaceName: expect.any(String),
    name: "Studio",
  });
  const token = setUp?.kind === "setUp" ? setUp.token : "";
  expect(token.length).toBeGreaterThan(20);
  await expect(page.getByText(token)).toHaveCount(0);
  const computer = setUp?.kind === "setUp" ? setUp.computer : "";
  const row = page.getByRole("region", { name: "Studio" }).filter({ hasText: "This computer" });
  await expect(row).toHaveCount(1);

  // A folder for the test's project, chosen in the app's dialog.
  const line = card.getByRole("listitem").filter({ hasText: project.key });
  await line.getByRole("button", { name: "Choose folder" }).click();
  await expect(line.getByText("~/game")).toBeVisible();
  expect(await page.evaluate(() => window.computerStandIn.asked.at(-1))).toEqual({
    kind: "pickFolder",
    workspace: WORKSPACE.slug,
    project: project.key,
  });

  await card.getByRole("button", { name: "Remove this computer" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Remove" }).click();
  await expect(card.getByRole("button", { name: "Set up" })).toBeVisible();

  // The real app's quadit removes it on the server; the stand-in does not, so the test does.
  const removed = await page.request.delete(`/api/v1/w/${WORKSPACE.slug}/runners/${computer}`, {
    headers: fromOwnPage(currentRun().url),
  });
  expect(removed.ok()).toBe(true);
});
