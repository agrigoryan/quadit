// Work that was cut short as Quadit stopped (docs/agents.md, "When Quadit
// stops"), over a real stop and start of the server, with the stand-in
// program as the agent (agents.ts): it goes on by itself in the same
// session; with that turned off it waits, is told where things wait for the
// reader, and goes on at Continue, on the agent's page and in the chat.

import { randomUUID } from "node:crypto";
import type { Page } from "@playwright/test";
import { type AgentsServer, expect, test } from "./agents";
import { chatOf, fromOwnPage, WORKSPACE } from "./run";
import { claude, type Step } from "./standin";

test.describe.configure({ timeout: 150_000 });
if (process.env.QUADIT_SHOTS) test.use({ deviceScaleFactor: 2 });

/** Works until the server stops it. */
const cutShort = (words: string): Step[] => [claude.init(), claude.text("m1", words), { until_signal: [] }];
const finishes = (words: string): Step[] => [claude.init(), claude.text("m1", words), ...claude.done(words)];

const continues = async (agents: AgentsServer, on: boolean) => {
  const set = await agents.owner.patch("/api/v1/admin/agents", {
    data: { continue_interrupted: on },
    headers: fromOwnPage(agents.url),
  });
  expect(set.ok(), await set.text()).toBe(true);
};
const part = (page: Page, name: string) => page.getByRole("region", { name, exact: true });
const shot = async (page: Page, name: string) => {
  if (process.env.QUADIT_SHOTS) await page.screenshot({ path: `${process.env.QUADIT_SHOTS}/${name}.png` });
};

for (const signal of ["SIGTERM", "SIGKILL"] as const)
  test(`goes on by itself, in the same session, after ${signal === "SIGTERM" ? "a quit" : "a crash"}`, async ({
    page,
    agents,
    project,
    handle,
  }) => {
    await agents.play(cutShort("Drawing the map."), finishes("The map is drawn."));
    const key = await project.newTask("Draw the map", `assignee=@${handle}`);
    await page.goto(`/${WORKSPACE.slug}/task/${key}`);
    await expect(page.getByText("Drawing the map.")).toBeVisible({ timeout: 30_000 });
    await agents.restart(signal);

    await expect(page.getByText("The map is drawn.").first()).toBeVisible({ timeout: 60_000 });
    await expect(page.getByText("Interrupted", { exact: true })).toBeVisible();
    await expect(page.getByRole("button", { name: "Continue" })).toHaveCount(0);
    await shot(page, `task-went-on-${signal}`);
    const [first, second] = (await agents.starts()).filter((s) => s.argv);
    expect(first?.argv).not.toContain("--resume");
    expect(second?.argv).toContain("--resume");
    expect(second?.stdin).toContain("cut short");
    await page.goto(`/${WORKSPACE.slug}/agents/${handle}`);
    await expect(part(page, "Recently finished")).toContainText("The map is drawn.");
    await expect(part(page, "Needs you")).toHaveCount(0);
  });

test.describe("with continuing turned off", () => {
  test.beforeEach(({ agents }) => continues(agents, false));
  test.afterEach(({ agents }) => continues(agents, true));

  test("a task waits, says so where things wait for the reader, and goes on at Continue", async ({
    page,
    agents,
    project,
    handle,
  }) => {
    const gate = randomUUID();
    await agents.play(cutShort("Drawing the map."), [
      claude.init(),
      claude.text("m1", "Going on."),
      agents.gate(gate),
      ...claude.done("The map is drawn."),
    ]);
    const key = await project.newTask("Draw the map", `assignee=@${handle}`);
    await page.goto(`/${WORKSPACE.slug}/task/${key}`);
    await expect(page.getByText("Drawing the map.")).toBeVisible({ timeout: 30_000 });
    await agents.restart();
    await expect(page.getByRole("button", { name: "Continue" })).toBeVisible({ timeout: 30_000 });
    await shot(page, "task-waits");

    await page.goto(`/${WORKSPACE.slug}/inbox`);
    await expect(page.getByText(`@${handle} was interrupted`).first()).toBeVisible();
    await shot(page, "inbox");

    await page.goto(`/${WORKSPACE.slug}/agents/${handle}`);
    const needs = part(page, "Needs you");
    await expect(needs).toContainText("was interrupted before it finished.");
    const mark = page.getByRole("link", { name: `Runs ${handle}` }).getByRole("img", { name: "Needs you" });
    await expect(mark).toBeVisible();
    await expect(needs.getByRole("button", { name: "Continue" })).toBeVisible();
    await shot(page, "agent-page");
    await needs.getByRole("button", { name: "Continue" }).click();

    await expect(needs).toHaveCount(0);
    await expect(part(page, "Working now")).toContainText("Going on.", { timeout: 30_000 });
    await expect(mark).toHaveCount(0);
    await agents.release(gate);
    await expect(part(page, "Recently finished")).toContainText("The map is drawn.", { timeout: 30_000 });
    expect((await agents.starts()).filter((s) => s.argv).at(-1)?.argv).toContain("--resume");
  });

  test("a chat shows its turn as interrupted, and goes on at Continue", async ({ page, agents, project, handle }) => {
    await agents.play(cutShort("Drawing the map."), finishes("The map is drawn."));
    const key = await chatOf(page, project.key);
    await agents.cli("do", "chat.set_agent", JSON.stringify({ id: key, agent: `@${handle}` }));
    await agents.cli("do", "message.create", JSON.stringify({ chat: key, body: "Draw the map" }));
    await page.goto(`/${WORKSPACE.slug}/chat/${key}`);
    const conversation = page.getByRole("log", { name: "Conversation" });
    await expect(conversation.getByText("Drawing the map.")).toBeVisible({ timeout: 30_000 });
    await agents.restart();
    const goOn = conversation.getByRole("button", { name: "Continue" });
    await expect(goOn).toBeVisible({ timeout: 30_000 });
    await expect(conversation.getByText(/^Interrupted/).first()).toBeVisible();
    const row = page.getByRole("link", { name: /^Agent chat/ }).and(page.locator(`[href*="/p/${project.key}/"]`));
    await expect(row.getByRole("img", { name: "Needs you" })).toBeVisible();
    await shot(page, "chat-waits");
    await goOn.click();
    await expect(conversation.getByText("The map is drawn.").first()).toBeVisible({ timeout: 30_000 });
    await expect(goOn).toHaveCount(0);
    await shot(page, "chat-went-on");
  });
});
