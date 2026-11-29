// The Agents page in a browser: each card offers the one thing a page can do
// about its agent's state, says where it lives, and leads to its settings;
// the header adds an agent with Settings' dialog.

import { randomUUID } from "node:crypto";
import { expect, test } from "./quadit";
import { currentRun, fromOwnPage, quadit, WORKSPACE } from "./run";

test("in a browser, a card says whether its agent is connected, connects one through Settings, gives the words that have a connected one listen, and Add an agent makes one", async ({
  page,
  quadit: owner,
}) => {
  const tag = randomUUID().slice(0, 6);
  const quiet = { name: `Quiet ${tag}`, handle: `quiet-${tag}` };
  const talker = { name: `Talker ${tag}`, handle: `talker-${tag}` };
  await owner.cli("do", "agent.create", JSON.stringify(quiet));
  await owner.cli("do", "agent.create", JSON.stringify(talker));
  // The talker gives a connect code back from Claude Code, and listens to nothing.
  const made = await page.request.post(`/api/v1/w/${WORKSPACE.slug}/tokens`, {
    data: { user: `@${talker.handle}` },
    headers: fromOwnPage(currentRun().url),
  });
  const { token } = (await made.json()) as { token: string };
  const code = await page.request.post(`/api/v1/w/${WORKSPACE.slug}/connect-codes`, {
    data: { agent: `@${talker.handle}`, tool: "Claude Code" },
    headers: fromOwnPage(currentRun().url),
  });
  expect(code.status()).toBe(201);
  await quadit(currentRun(), token, ["connect", ((await code.json()) as { code: string }).code]);

  await page.goto(`/${WORKSPACE.slug}/agents`);
  const talking = page.getByRole("article", { name: talker.name });
  await expect(talking.getByText("Claude Code", { exact: true })).toBeVisible();
  await expect(talking.getByText("Connected", { exact: true })).toBeVisible();
  await expect(talking.getByText("Not listening. Say “listen to Quadit” to it in a chat.")).toBeVisible();
  await expect(talking.getByRole("button", { name: "Run by Quadit…" })).toHaveCount(0);

  // A browser connects an agent where a connect code is made: its page in Settings.
  await expect(page.getByRole("article", { name: quiet.name }).getByText("Not connected")).toBeVisible();
  await page.getByRole("article", { name: quiet.name }).getByRole("link", { name: "Connect" }).click();
  await expect(page).toHaveURL(`/${WORKSPACE.slug}/settings/agents/${quiet.handle}`);
  await expect(page.getByRole("button", { name: "Make a connect code" })).toBeVisible();

  await page.goto(`/${WORKSPACE.slug}/agents`);
  await page.getByRole("article", { name: talker.name }).getByRole("link", { name: talker.name }).click();
  await expect(page).toHaveURL(`/${WORKSPACE.slug}/settings/agents/${talker.handle}`);

  await page.goto(`/${WORKSPACE.slug}/agents`);
  await page.getByRole("button", { name: "Add an agent" }).click();
  await expect(page.getByRole("dialog", { name: "New agent" })).toBeVisible();
});

test("a card keeps its runs inside it however long their titles, and says what its agent last did in words", async ({
  page,
  project,
  quadit: owner,
}) => {
  const handle = `long-${randomUUID().slice(0, 6)}`;
  await owner.cli("do", "agent.create", JSON.stringify({ name: `Long ${handle}`, handle }));
  const made = await page.request.post(`/api/v1/w/${WORKSPACE.slug}/tokens`, {
    data: { user: `@${handle}` },
    headers: fromOwnPage(currentRun().url),
  });
  const { token } = (await made.json()) as { token: string };
  const title =
    `Check the new level graphics (castle) and add your comments, suggestions and anything else that looks off to you ${"once more ".repeat(12)}`.trim();
  const key = await project.newTask("Castle graphics", `assignee=@${handle}`);
  await quadit(currentRun(), token, ["do", "session.start", JSON.stringify({ task: key, title })]);
  await quadit(currentRun(), token, ["do", "comment.create", JSON.stringify({ task: key, body: "Looked." })]);

  await page.goto(`/${WORKSPACE.slug}/agents`);
  const card = page.getByRole("article", { name: `Long ${handle}` });
  const run = card.getByRole("listitem").filter({ has: page.getByRole("button", { name: `Show what ${title} did` }) });
  // On a wide window, and at the narrowest one with the sidebar beside the page.
  for (const width of [1280, 1024, 768]) {
    await page.setViewportSize({ width, height: 900 });
    await expect(
      page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Agents", exact: true }),
    ).toBeVisible();
    await expect(run).toBeVisible();
    const cardBox = await card.boundingBox();
    const right = (cardBox?.x ?? 0) + (cardBox?.width ?? 0);
    // Every part of the line, the task's key and the time among them, stays inside the card.
    for (const part of await run.locator("*").all()) {
      const box = await part.boundingBox();
      if (box) expect(box.x + box.width, `${width}px wide`).toBeLessThanOrEqual(right);
    }
    // And the title keeps some words: a card is never too narrow for its runs.
    const shown = await run.getByText(title, { exact: true }).boundingBox();
    expect(shown?.width ?? 0, `${width}px wide`).toBeGreaterThan(160);
  }
  // The title cut short is there whole on hover.
  await expect(run.getByRole("button", { name: `Show what ${title} did` })).toHaveAttribute("title", title);

  await expect(card.getByText(`commented on ${key}`)).toBeVisible();
  await expect(card.getByText("comment.create")).toHaveCount(0);
});
