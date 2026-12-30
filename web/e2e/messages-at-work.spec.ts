// What a person writes to an agent while it works, driven by a server whose
// agents run the stand-in program (agents.ts): the message says how far it
// got, waiting and then received, in the same run; Stop and send stops the
// run and starts the next with the message, in the same session.

import { randomUUID } from "node:crypto";
import type { Page } from "@playwright/test";
import { type AgentsServer, expect, test } from "./agents";
import { chatOf, OWNER, WORKSPACE } from "./run";
import { claude, claudeSays, claudeWorks } from "./standin";

test.describe.configure({ timeout: 120_000 });

/** The project's chat, open on the page, its agent at work on a first message and having said `words`. */
async function chatAtWork(page: Page, agents: AgentsServer, project: string, handle: string, words: string) {
  const key = await chatOf(page, project);
  await agents.cli("do", "chat.set_agent", JSON.stringify({ id: key, agent: `@${handle}` }));
  await agents.cli("do", "message.create", JSON.stringify({ chat: key, body: "Plan it." }));
  await page.goto(`/${WORKSPACE.slug}/chat/${key}`);
  const conversation = page.getByRole("log", { name: "Conversation" });
  await expect(conversation.getByText(words)).toBeVisible({ timeout: 30_000 });
  return { key, conversation };
}

/** What each run of these tests was started with, and what each heard as it worked. */
async function played(agents: AgentsServer, from: number) {
  const all = (await agents.starts()).slice(from);
  return { runs: all.filter((s) => s.argv), heard: all.flatMap((s) => (s.heard ? [s.heard] : [])) };
}

test("a message to a chat's agent at work waits, then is received in the same run", async ({
  page,
  agents,
  project,
  handle,
}) => {
  const before = (await agents.starts()).length;
  const gate = randomUUID();
  await agents.play([
    claude.init(),
    claude.text("m1", "Planning the arena."),
    agents.gate(gate),
    { hear: true },
    claude.text("m2", "Round it is."),
    ...claude.done("The arena is round."),
  ]);
  const { conversation } = await chatAtWork(page, agents, project.key, handle, "Planning the arena.");

  const box = page.getByRole("textbox", { name: "New message" });
  await box.fill("Make it round.");
  await box.press("Enter");
  await expect(conversation.getByText("Make it round.")).toBeVisible();
  await expect(conversation.getByText(`Waiting for @${handle}`)).toBeVisible();

  await agents.release(gate);
  await expect(conversation.getByText(`Received by @${handle}`).last()).toBeVisible({ timeout: 30_000 });
  await expect(conversation.getByText(`Waiting for @${handle}`)).toHaveCount(0);
  await expect(conversation.getByText("The arena is round.")).toBeVisible({ timeout: 30_000 });

  // The answer follows what it answers.
  const said = (await conversation.innerText()).replace(/\s+/g, " ");
  expect(said).toMatch(/Plan it\..*Make it round\..*The arena is round\./);

  // It heard it as it worked: no other run was started for it.
  const { runs, heard } = await played(agents, before);
  expect(runs).toHaveLength(1);
  expect(heard).toHaveLength(1);
  expect(heard[0]).toContain("Make it round.");
});

test("Stop and send stops a chat's run and starts the next with the message, in the same session", async ({
  page,
  agents,
  project,
  handle,
}) => {
  const before = (await agents.starts()).length;
  await agents.play(claudeWorks("Planning the arena."), claudeSays("Starting over.", "A square one, then."));
  const { conversation } = await chatAtWork(page, agents, project.key, handle, "Planning the arena.");

  // Offered only once there is something to send.
  const stopAndSend = page.getByRole("button", { name: "Stop and send" });
  await expect(stopAndSend).toHaveCount(0);
  await page.getByRole("textbox", { name: "New message" }).fill("No: make it square.");
  await stopAndSend.click();

  await expect(conversation.getByText(`Stopped by ${OWNER.name}.`)).toBeVisible({ timeout: 30_000 });
  await expect(conversation.getByText("A square one, then.")).toBeVisible({ timeout: 30_000 });
  await expect(stopAndSend).toHaveCount(0);

  const { runs, heard } = await played(agents, before);
  expect(runs).toHaveLength(2);
  expect(heard).toHaveLength(0);
  expect(runs[1]?.stdin).toContain("No: make it square.");
  expect(runs[1]?.argv?.some((arg) => arg.startsWith("--resume"))).toBe(true);
});

test("Stop and send does the same from a task's comment box", async ({ page, agents, project, handle }) => {
  const before = (await agents.starts()).length;
  await agents.play(claudeWorks("Drawing the boss."), claudeSays("Starting over.", "Crimson now."));
  const key = await project.newTask("Draw the boss", `assignee=@${handle}`);
  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  const first = page.getByRole("article", { name: `Run of @${handle}: ${OWNER.name} assigned it` });
  await expect(first.getByText("Drawing the boss.")).toBeVisible({ timeout: 30_000 });

  await page.getByRole("textbox", { name: "New comment" }).fill("Make it crimson.");
  await page.getByRole("button", { name: "Stop and send" }).click();
  await expect(first.getByText(`Stopped by ${OWNER.name}.`)).toBeVisible({ timeout: 30_000 });
  await expect(page.getByText("Crimson now.")).toBeVisible({ timeout: 30_000 });

  const { runs } = await played(agents, before);
  expect(runs).toHaveLength(2);
  expect(runs[1]?.stdin).toContain("Make it crimson.");
});
