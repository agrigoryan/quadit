// Takes the website's screenshots of the real app. It starts the binary
// `make build` made on a free port with a new, empty data directory (as
// web/e2e/global-setup.ts does), fills it with seed.sh, signs in as the
// demo workspace's owner, sets its agents to work (stage.ts) and photographs each screen the site shows, at
// device pixel ratio 2 in the dark theme: desktop 1440×900, phone 390×844
// (server.ts).
// The PNGs land in website/shots/raw/; optimize.sh turns them into the
// AVIF, WebP and PNG files the page uses.
//
//   make build
//   node website/shots/capture.ts                 # from the repository's root

import { mkdir } from "node:fs/promises";
import { join } from "node:path";
import type { Browser, Page } from "@playwright/test";
import { WS, chromium, here, signedIn, startAndSeed } from "./server.ts";
import { playTheGoal, playTheImprovement } from "./evening.ts";
import { type Stage, openStage, playTheDay } from "./stage.ts";

const OUT = join(here, "raw");

async function main() {
  await mkdir(OUT, { recursive: true });
  const server = await startAndSeed();
  const { url, stop } = server;
  const browser = await chromium.launch();
  try {
    const context = await signedIn(browser, url);
    const stage = await openStage(context.request, server);
    await playTheDay(stage);
    await desktopShots(browser, url);
    await phoneShots(browser, url);
    await eveningShots(browser, url, stage, server.dir);
    await context.close();
  } finally {
    await browser.close();
    await stop();
  }
  console.log(`screenshots in ${OUT}`);
}

async function shot(page: Page, name: string) {
  // Let fonts, pictures and the live connection settle.
  await page.evaluate(() => document.fonts.ready);
  // The app holds a live connection open, so the network is never idle: wait for the pictures instead.
  await page.waitForFunction(() => [...document.images].every((i) => i.complete));
  await page.waitForTimeout(500);
  await page.screenshot({ path: join(OUT, `${name}.png`) });
  console.log(`  ${name}.png`);
}

async function docId(page: Page, title: string) {
  const res = await page.request.get(`/api/v1/w/${WS}/docs?format=text`);
  const line = (await res.text()).split("\n").find((l) => l.includes(title)) ?? "";
  const id = /\(([0-9a-f-]{36})\)/.exec(line)?.[1];
  if (!id) throw new Error(`no page "${title}"`);
  return id;
}

async function desktopShots(browser: Browser, url: string) {
  const context = await signedIn(browser, url);
  const page = await context.newPage();

  await page.goto(`/${WS}/p/TDW/chat`);
  await page.getByText("The stutter is fixed and merged.").waitFor();
  await shot(page, "chat");

  await page.goto(`/${WS}/task/TDW-2`);
  const work = page.getByRole("article", { name: "@codex's work: Maya Okafor mentioned it" });
  await work.getByRole("button", { name: /^Ran 2 commands and edited a file/ }).click();
  await work.getByRole("button", { name: /TideChart\.swift/ }).click();
  await page.waitForTimeout(300);
  await shot(page, "work");

  await page.goto(`/${WS}/agents/antigravity`);
  await page.getByRole("region", { name: "Needs you" }).getByText("Which direction for the 2.0 icon?").waitFor();
  await shot(page, "agent");

  await page.goto(`/${WS}/p/TDW/board`);
  await page.getByText("Redraw the tide chart at 120 fps").first().waitFor();
  await shot(page, "board");

  await page.goto(`/${WS}/p/TDW/tasks`);
  await page.getByRole("link", { name: "Open TDW-2", exact: true }).waitFor();

  await page.keyboard.press("ControlOrMeta+k");
  const palette = page.getByRole("dialog", { name: "Command palette" });
  await palette.getByRole("combobox", { name: "Command palette" }).fill("chart");
  await page.waitForTimeout(300);
  await shot(page, "palette");
  await page.keyboard.press("Escape");

  await page.goto(`/${WS}/task/TDW-1`);
  const question = page.getByRole("main").getByRole("article", { name: "Which direction for the 2.0 icon?" });
  await question.waitFor();
  await question.scrollIntoViewIfNeeded();
  await page.waitForTimeout(300);
  await shot(page, "task-decision");

  await question.getByRole("button", { name: "Compare side by side" }).click();
  await page.waitForTimeout(600);
  await shot(page, "compare");
  await page.keyboard.press("Escape");

  const plan = await docId(page, "2.0 launch plan");
  await page.goto(`/${WS}/docs/${plan}`);
  const words = page.getByRole("textbox", { name: "Page text" }).locator('[data-style-type="comment"]').first();
  await words.waitFor();
  await words.click();
  await page.waitForTimeout(400);
  await shot(page, "doc-comment");

  const stations = await docId(page, "Tide stations");
  await page.goto(`/${WS}/docs/${stations}`);
  await page.getByText("Port Townsend").first().waitFor();
  await shot(page, "database");

  await page.goto(`/${WS}/agents`);
  await page.getByText("Codex").first().waitFor();
  await shot(page, "agents");

  await page.goto(`/${WS}/decisions`);
  await page.getByText("Which direction for the 2.0 icon?").first().waitFor();
  await shot(page, "decisions");

  await page.goto(`/${WS}/inbox`);
  await page.getByRole("main").getByText(/TDW-\d/).first().waitFor();
  await shot(page, "inbox"); // for the README only

  await context.close();
}

async function eveningShots(browser: Browser, url: string, stage: Stage, dir: string) {
  const context = await signedIn(browser, url);
  const page = await context.newPage();

  await playTheGoal(stage, page);
  await page.getByText("The press kit is ready.").waitFor();
  await shot(page, "goal");

  const key = await playTheImprovement(stage, dir);
  await page.goto(`/${WS}/p/TDW/improvements/${key}`);
  await page.getByText("Try 9: Load the moon phases after the first frame").waitFor();
  await shot(page, "improve");

  await context.close();
}

async function phoneShots(browser: Browser, url: string) {
  const context = await signedIn(browser, url, { phone: true });
  const page = await context.newPage();

  await page.goto(`/${WS}/task/TDW-1`);
  const question = page.getByRole("article", { name: "Which direction for the 2.0 icon?" });
  await question.waitFor();
  await question.evaluate((el) => el.scrollIntoView({ block: "start" }));
  // The options are a row to swipe through: bring the recommended one into view.
  await question.getByRole("article", { name: "Tide clock" }).evaluate((el) => el.scrollIntoView({ inline: "center", block: "nearest" }));
  await page.waitForTimeout(400);
  await shot(page, "phone-decision");

  await question.getByRole("button", { name: "Compare side by side" }).tap();
  // Swipe to the recommended option with its dot.
  await page.getByRole("button", { name: "Tide clock", exact: true }).tap();
  await page.waitForTimeout(800);
  await shot(page, "phone-compare");

  await context.close();
}

await main();
