// The provider, the model and the reasoning level work is done with, chosen
// with the one picker (insights/agents/model-picker.tsx) for a task as it is
// made and on its page, for a chat and for a schedule: the stand-in program
// is started with them. And another provider that goes on with a
// conversation: picked, or offered at a usage limit.

import { randomUUID } from "node:crypto";
import type { Page } from "@playwright/test";
import { type AgentsServer, expect, test } from "./agents";
import { chatOf, WORKSPACE } from "./run";
import { claude, claudeSays, type Step } from "./standin";

/** Picks a model and then its level in the open picker, as "Haiku", "High"; the level closes it. */
async function level(page: Page, model: string, level: string) {
  await page.getByRole("option", { name: new RegExp(`^${model}`) }).click();
  await page.getByRole("group", { name: "Reasoning level" }).getByRole("button", { name: level, exact: true }).click();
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
  await page.getByRole("button", { name: /^Agent's default/ }).click();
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
  await page.getByRole("button", { name: "Model: Opus" }).click();
  await level(page, "Opus", "Max");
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

/** A turn of Codex that ends with `reply`. */
const codexSays = (reply: string): Step[] => [
  {
    out: JSON.stringify({
      method: "item/completed",
      params: {
        threadId: "{session}",
        turnId: "turn-1",
        item: { id: "i1", type: "agentMessage", phase: "final_answer", text: reply },
      },
    }),
  },
  {
    out: JSON.stringify({
      method: "turn/completed",
      params: { threadId: "{session}", turn: { id: "turn-1", status: "completed" } },
    }),
  },
  { closed: true },
];

test("a chat goes on with another provider, at its usage limit and by choice, and back where it was", async ({
  page,
  agents,
  project,
  handle,
}) => {
  await agents.play(
    claudeSays("Looking.", "Claude's plan."),
    [
      claude.init(),
      {
        out: JSON.stringify({
          type: "rate_limit_event",
          rate_limit_info: {
            status: "rejected",
            resetsAt: Math.floor(Date.now() / 1000) + 3600,
            rateLimitType: "five_hour",
          },
          session_id: "{session}",
        }),
      },
      {
        out: JSON.stringify({
          type: "result",
          subtype: "success",
          is_error: true,
          result: "You've hit your limit",
          session_id: "{session}",
        }),
      },
      { exit: 1 },
    ],
    codexSays("Codex's gate."),
  );
  const key = await chatOf(page, project.key);
  await agents.cli("do", "chat.set_agent", JSON.stringify({ id: key, agent: `@${handle}` }));
  await page.goto(`/${WORKSPACE.slug}/p/${project.key}/chat`);
  const ask = async (what: string) => {
    await page.locator("[data-comment-box]").fill(what);
    await page.getByRole("button", { name: "Send" }).click();
  };
  await ask("Plan the boss");
  await expect(page.getByText("Claude's plan.")).toBeVisible({ timeout: 30_000 });
  await ask("And the gate?");
  await page.getByRole("button", { name: "Continue with Codex" }).click({ timeout: 30_000 });
  await expect(page.getByText("Codex's gate.")).toBeVisible({ timeout: 30_000 });
  await expect(page.getByText(`@${handle} works with Codex from here`)).toBeVisible();
  await expect(page.getByRole("button", { name: /^Model: GPT/ })).toBeVisible();
  const [first, , codex] = (await agents.starts()).filter((s) => s.argv);
  expect(codex?.stdin).toContain("Claude's plan."); // what was said before, told to the one that was not there
  expect(first?.argv).toContain("--session-id");
});
