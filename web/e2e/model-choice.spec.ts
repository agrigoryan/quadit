// The model and the reasoning level work is done with, chosen with the one
// picker (ui/model-picker.tsx) for a task as it is made and on its page,
// for a chat and for a schedule: the stand-in program is started with them.

import { randomUUID } from "node:crypto";
import type { Page } from "@playwright/test";
import { type AgentsServer, expect, test } from "./agents";
import { chatOf, WORKSPACE } from "./run";
import { claudeSays } from "./standin";

/** Picks a model's level in the open list by the keyboard, as "Haiku", "High". */
async function level(page: Page, model: string, level: string) {
  await page.getByRole("menuitem", { name: new RegExp(`^${model}`) }).press("ArrowRight");
  await page.getByRole("menuitemradio", { name: level, exact: true }).press("Enter");
}

/** What the program's starts since play were given, as "haiku high". */
async function worked(agents: AgentsServer): Promise<string[]> {
  const given = (argv: string[], flag: string) => (argv.includes(flag) ? argv[argv.indexOf(flag) + 1] : "-");
  return (await agents.starts())
    .filter((s) => s.argv)
    .map(({ argv }) => `${given(argv ?? [], "--model")} ${given(argv ?? [], "--effort")}`);
}

test("a task is made with a model and a level of its own, which its page shows and changes", async ({
  page,
  agents,
  project,
  handle,
}) => {
  await agents.play(claudeSays("On it.", "The gate is drawn."));
  await page.goto(`/${WORKSPACE.slug}/p/${project.key}/tasks`);
  await page.getByRole("button", { name: "New task" }).first().click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("textbox", { name: "Title" }).fill("Draw the gate");
  await expect(dialog.getByRole("button", { name: /^Model: / })).toHaveCount(0); // nobody to work on it yet
  await dialog.getByRole("button", { name: "Assignee" }).click();
  await page.getByRole("option", { name: new RegExp(handle) }).click();
  await dialog.getByRole("button", { name: "Model: Opus" }).click();
  await level(page, "Haiku", "High");
  await expect(dialog.getByRole("button", { name: "Model: Haiku High" })).toBeVisible();
  await dialog.getByRole("button", { name: "Create task" }).click();
  await expect.poll(() => worked(agents), { timeout: 30_000 }).toEqual(["haiku high"]);

  await page.goto(`/${WORKSPACE.slug}/task/${project.key}-1`);
  await expect(page.getByText("Chosen by")).toBeVisible();
  await page.getByRole("button", { name: "Model: Haiku High" }).click();
  await page.getByRole("menuitem", { name: /^Agent's default/ }).click();
  await expect(page.getByRole("button", { name: "Model: Opus" })).toBeVisible();
  await expect(page.getByText("Chosen by")).toHaveCount(0);
});

test("a chat's replies and a schedule's have a model and a level of their own", async ({
  page,
  agents,
  project,
  handle,
}) => {
  await agents.play(claudeSays("Looking.", "All is well."));
  const key = await chatOf(page, project.key);
  await agents.cli("do", "chat.set_agent", JSON.stringify({ id: key, agent: `@${handle}` }));
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(`/${WORKSPACE.slug}/p/${project.key}/chat`);
  // On a phone the levels take the list's place.
  await page.getByRole("button", { name: "Model: Opus" }).click();
  await page.getByRole("menuitem", { name: /^Opus/ }).click();
  await page.getByRole("menuitemradio", { name: "Max", exact: true }).click();
  await expect(page.getByRole("button", { name: "Model: Opus Max" })).toBeVisible();
  await page.locator("[data-comment-box]").fill("How is it going?");
  await page.getByRole("button", { name: "Send" }).click();
  await expect.poll(() => worked(agents), { timeout: 30_000 }).toEqual(["opus max"]);
  await expect(page.getByText("All is well.")).toBeVisible({ timeout: 30_000 });

  // Another agent, chosen beside it, starts as it is set; the first one again does too.
  const other = `other-${randomUUID().slice(0, 6)}`;
  await agents.cli(
    "do",
    "agent.create",
    JSON.stringify({ name: `Next ${other}`, handle: other, program: "claude", effort: "low" }),
  );
  const answers = (who: string) => page.getByRole("button", { name: `Agent that answers here: @${who}` });
  await answers(handle).click();
  await page.getByRole("option", { name: new RegExp(`^Next ${other}`) }).click();
  await expect(answers(other)).toBeVisible();
  await expect(page.getByRole("button", { name: "Model: Opus Low" })).toBeVisible();
  await agents.cli("do", "chat.set_agent", JSON.stringify({ id: key, agent: `@${handle}` }));
  await expect(page.getByRole("button", { name: "Model: Opus", exact: true })).toBeVisible();
  await agents.cli("do", "chat.set_model", JSON.stringify({ id: key, model: "opus", effort: "max" }));
  await expect(page.getByRole("button", { name: "Model: Opus Max" })).toBeVisible();

  await page.setViewportSize({ width: 1280, height: 800 });
  await page.getByRole("button", { name: "Show the side panel" }).click();
  await page.getByRole("button", { name: "New schedule" }).click();
  const form = page.getByRole("dialog", { name: "New schedule" });
  await form.getByRole("textbox", { name: "Message" }).fill("Check the open pull requests");
  await expect(form.getByLabel("Model")).toHaveAccessibleName("Model: Opus Max"); // as the chat
  await form.getByLabel("Model").click();
  await level(page, "Haiku", "Low");
  await form.getByRole("button", { name: "Create" }).click();
  const list = page.getByRole("region", { name: "Schedules" });
  await expect(list.getByText(/Haiku Low/)).toBeVisible();
  await list.getByRole("button", { name: "Schedule actions" }).click();
  await page.getByRole("menuitem", { name: "Run now" }).click();
  await expect.poll(() => worked(agents), { timeout: 30_000 }).toEqual(["opus max", "haiku low"]);
});
