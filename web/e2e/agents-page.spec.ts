// The Agents page in a browser: each card leads to its agent's settings and
// keeps its runs inside it; the header adds an agent with Settings' dialog.

import { randomUUID } from "node:crypto";
import { expect, test } from "./quadit";
import { currentRun, fromOwnPage, quadit, WORKSPACE } from "./run";

test("a card's name leads to its agent's settings, and Add an agent makes one", async ({ page, quadit: owner }) => {
  const tag = randomUUID().slice(0, 6);
  const agent = { name: `Quiet ${tag}`, handle: `quiet-${tag}`, program: "claude" };
  await owner.cli("do", "agent.create", JSON.stringify(agent));

  await page.goto(`/${WORKSPACE.slug}/agents`);
  await page.getByRole("article", { name: agent.name }).getByRole("link", { name: agent.name }).click();
  await expect(page).toHaveURL(`/${WORKSPACE.slug}/settings/agents/${agent.handle}`);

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
  await owner.cli("do", "agent.create", JSON.stringify({ name: `Long ${handle}`, handle, program: "claude" }));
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

test("New agent asks which program it runs as, and its settings show it", async ({ page }) => {
  const tag = randomUUID().slice(0, 6);
  await page.goto(`/${WORKSPACE.slug}/settings/agents`);
  await page.getByRole("button", { name: "New agent" }).click();
  const dialog = page.getByRole("dialog", { name: "New agent" });
  await dialog.getByLabel("Name").fill(`Reviewer ${tag}`);
  await dialog.getByLabel("Handle").fill(`reviewer-${tag}`);
  // No program is chosen for it: Create says so and makes nothing.
  await dialog.getByRole("button", { name: "Create agent" }).click();
  await expect(dialog.getByText("Choose the program a computer starts for this agent")).toBeVisible();
  await dialog.getByLabel("Program").selectOption("Codex");
  await dialog.getByLabel("Model").fill("gpt-5.5");
  await dialog.getByLabel("Effort").selectOption("High");
  await dialog.getByLabel("Instructions").fill("Review **every** change.");
  await dialog.getByRole("button", { name: "Create agent" }).click();

  await expect(page).toHaveURL(`/${WORKSPACE.slug}/settings/agents/reviewer-${tag}`);
  await expect(page.getByLabel("Program")).toHaveValue("codex");
  await expect(page.getByLabel("Model")).toHaveValue("gpt-5.5");
  await expect(page.getByLabel("Effort")).toHaveValue("high");
  await expect(page.getByLabel("Instructions")).toHaveValue("Review **every** change.");

  // Instructions are kept as typed, and read again from the agent's settings.
  await page.getByLabel("Instructions").fill("\t- Review **every** change.\n");
  await page.getByRole("button", { name: "Save changes" }).click();
  await expect(page.getByText("Saved")).toBeVisible();
  await page.reload();
  await expect(page.getByLabel("Instructions")).toHaveValue("\t- Review **every** change.\n");
});
