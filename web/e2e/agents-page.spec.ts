// The Agents page in a browser: each card leads to its agent's settings and
// keeps its runs inside it, its open run with Stop; the computers that start
// runs are there too; the header adds an agent with Settings' dialog.

import { randomUUID } from "node:crypto";
import { standInComputer } from "./computer";
import { expect, test } from "./quadit";
import { currentRun, fromOwnPage, OWNER, quadit, WORKSPACE } from "./run";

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

test("a card keeps its runs inside it, and says what its agent last did in words", async ({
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
  // Assigned: a run is asked for, and waits for a computer.
  const key = await project.newTask("Castle graphics", `assignee=@${handle}`);
  await quadit(currentRun(), token, ["do", "message.create", JSON.stringify({ task: key, body: "Looked." })]);

  await page.goto(`/${WORKSPACE.slug}/agents`);
  const card = page.getByRole("article", { name: `Long ${handle}` });
  const title = `${OWNER.name} assigned it`;
  const run = card.getByRole("listitem").filter({ has: page.getByRole("button", { name: `Show the run: ${title}` }) });
  // On a wide window, and at the narrowest one with the sidebar beside the page.
  for (const width of [1280, 1024, 768]) {
    await page.setViewportSize({ width, height: 900 });
    await expect(
      page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Agents", exact: true }),
    ).toBeVisible();
    await expect(run).toBeVisible();
    // Every part of the line, the task's key and the time among them, stays inside the card. Measured in one
    // go, card and line together: the cards change places when the agents' states come (working first), and a
    // card measured before that and its line after would be two layouts.
    const outside = await run.evaluate((line) => {
      const right = line.closest("article")?.getBoundingClientRect().right ?? 0;
      return [...line.querySelectorAll("*")]
        .filter((part) => part.getBoundingClientRect().right > right + 0.5)
        .map(
          (part) =>
            `${part.tagName} ${part.textContent?.slice(0, 40)}: ${part.getBoundingClientRect().right} > ${right}`,
        );
    });
    expect(outside, `${width}px wide`).toEqual([]);
    // And what started the run is there whole: a card is never too narrow for its runs.
    const shown = run.getByText(title, { exact: true });
    expect(await shown.evaluate((el) => el.scrollWidth <= el.clientWidth), `${width}px wide`).toBe(true);
  }
  await expect(run.getByText("Queued", { exact: true })).toBeVisible();
  await expect(run.getByRole("link", { name: key })).toBeVisible();

  await expect(card.getByText(`commented on ${key}`)).toBeVisible();
  await expect(card.getByText("message.create")).toHaveCount(0);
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
  await expect(page.getByText("Saved", { exact: true })).toBeVisible();
  await page.reload();
  await expect(page.getByLabel("Instructions")).toHaveValue("\t- Review **every** change.\n");
});

test("a card shows its agent's open run, on which computer, and Stop stops it", async ({
  page,
  project,
  quadit: owner,
}) => {
  const handle = `busy-${randomUUID().slice(0, 6)}`;
  await owner.cli("do", "agent.create", JSON.stringify({ name: `Busy ${handle}`, handle, program: "claude" }));
  const computer = `Attic ${randomUUID().slice(0, 4)}`;
  const attic = await standInComputer(page.request, computer, project.key);
  const key = await project.newTask("Boss music", `assignee=@${handle}`);
  const run = await attic.claim();
  await run.accept();

  await page.goto(`/${WORKSPACE.slug}/agents`);
  const card = page.getByRole("article", { name: `Busy ${handle}` });
  await expect(card.getByText("Working", { exact: true }).first()).toBeVisible();
  await expect(card.getByRole("link", { name: new RegExp(key) }).first()).toBeVisible();
  // The computer is among the reader's, online.
  const listed = page.getByRole("region", { name: "Computers" }).getByRole("listitem", { name: computer });
  await expect(listed.getByText("Online")).toBeVisible();
  await expect(listed.getByText("Claude Code signed in")).toBeVisible();

  // Stop, once on the card: the computer is asked to stop, and the run says it stopped.
  const stop = card.getByRole("button", { name: `Stop @${handle}'s run on ${key}` });
  await expect(stop).toHaveCount(1);
  await stop.click();
  await expect(card.getByRole("button", { name: "Stopping…" }).first()).toBeDisabled();
  await expect.poll(() => run.watch()).toMatchObject({ stop: true });
  await run.end("stopped");
  await expect(card.getByText("Stopped", { exact: true })).toBeVisible();
  await expect(card.getByRole("button", { name: /^Stop/ })).toHaveCount(0);
});
