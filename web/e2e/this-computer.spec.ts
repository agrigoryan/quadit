// Agents on this computer, in a window of the desktop app: the card at the
// top of Settings → Computers sets this computer up (the page makes the
// computer on the server and hands the app its token), chooses a folder,
// and removes it. The app is stood in for by a bridge put on the page before
// it loads, which answers as the app would and keeps what it was asked.

import type { Page } from "@playwright/test";
import type { ComputerAnswer, ComputerRequest, ComputerStatus, ComputerView } from "../src/types/desktop";
import { expect, test } from "./quadit";
import { currentRun, fromOwnPage, WORKSPACE } from "./run";

/** What the stand-in app keeps: what it was asked, and the computer it is set up as (none at first). */
interface StandIn {
  asked: ComputerRequest[];
  view: ComputerView | null;
  /** The number of the stand-in's last answer, as the app numbers its reads. */
  seq: number;
}

declare global {
  interface Window {
    computerStandIn: StandIn;
  }
}

/** Puts the stand-in app's bridge on the page before it loads. */
async function inTheApp(page: Page) {
  await page.addInitScript(() => {
    const standIn: StandIn = { asked: [], view: null, seq: 0 };
    window.computerStandIn = standIn;
    const status = (): ComputerStatus =>
      standIn.view ? { for: "here", state: "serving", view: standIn.view } : { for: "none", name: "Studio" };
    window.quaditDesktop = {
      version: "0.1.0",
      notify: () => {},
      setBadge: () => {},
      computer: (request: ComputerRequest): Promise<ComputerAnswer> => {
        standIn.asked.push(request);
        const view = standIn.view;
        switch (request.kind) {
          case "setUp":
            standIn.view = {
              computer: { id: request.computer, name: request.name },
              serving: true,
              folders: [],
              programs: [
                {
                  program: "claude",
                  found: true,
                  version: "2.1",
                  signed_in: true,
                  sign_in: "subscription",
                  checked: true,
                },
                { program: "codex", found: false, version: "", signed_in: false, sign_in: "unknown", checked: true },
              ],
              runs: [],
              closed: [],
            };
            break;
          case "pickFolder":
            view?.folders.push({ project_id: "", project: request.project, label: "~/game", tied: true });
            break;
          case "forget":
            standIn.view = null;
            break;
        }
        return Promise.resolve({ ok: true, status: status(), kept: false, seq: ++standIn.seq });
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
  // Serving as the stand-in says, but no runner of its own reaches the server: never shown online, so not On.
  await expect(card.getByText("Connecting…", { exact: true })).toBeVisible();
  await expect(card.getByText("Claude Code 2.1: signed in with a subscription")).toBeVisible();
  await expect(card.getByText("Codex: not found. Install it on this computer, then check again.")).toBeVisible();

  // The page made the computer on the server and handed the app its token, which it shows nowhere.
  const setUp = await page.evaluate(() => window.computerStandIn.asked.find((r) => r.kind === "setUp"));
  // Its workspace by slug, which the app's own question names.
  expect(setUp).toMatchObject({ kind: "setUp", slug: WORKSPACE.slug, name: "Studio" });
  const token = setUp?.kind === "setUp" ? setUp.token : "";
  expect(token.length).toBeGreaterThan(20);
  await expect(page.getByText(token)).toHaveCount(0);
  const computer = setUp?.kind === "setUp" ? setUp.computer : "";
  const row = page.getByRole("region", { name: "Studio" }).filter({ hasText: "This computer" });
  await expect(row).toHaveCount(1);

  // A folder for the test's project: each task in its own worktree, from main; then chosen in the app's dialog.
  const line = card.getByRole("listitem").filter({ hasText: project.key });
  await line.getByRole("button", { name: `Choose folder for ${project.key}` }).click();
  const choose = page.getByRole("dialog", { name: `A folder for ${project.key}` });
  await choose.getByRole("radio", { name: "Each task in its own worktree" }).click();
  await choose.getByLabel("Base branch").fill("main");
  await choose.getByRole("button", { name: "Choose folder…" }).click();
  await expect(choose).toBeHidden();
  await expect(line.getByText("~/game")).toBeVisible();
  expect(await page.evaluate(() => window.computerStandIn.asked.at(-1))).toMatchObject({
    kind: "pickFolder",
    project: project.key,
    mode: "worktree",
    base: "main",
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
