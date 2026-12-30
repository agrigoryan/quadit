// A chat's schedules, against the real server, with an agent that is a
// stand-in program: one is added at the side of a project's chat, posts its
// message there when it is run, which the agent answers, and is paused.

import { claudeSays } from "./standin";
import { expect, test } from "./agents";
import { chatOf, WORKSPACE } from "./run";

test("a schedule added beside a project's chat asks its agent, and can be paused", async ({
  page,
  agents,
  project,
  handle,
}) => {
  await agents.play(claudeSays("Looking.", "Two pull requests wait for you."));
  const key = await chatOf(page, project.key);
  await agents.cli("do", "chat.set_agent", JSON.stringify({ id: key, agent: `@${handle}` }));
  await page.goto(`/${WORKSPACE.slug}/p/${project.key}/chat`);

  await page.getByRole("button", { name: "Show the side panel" }).click(); // closed at first on a window this wide
  await page.getByRole("button", { name: "New schedule" }).click();
  const form = page.getByRole("dialog", { name: "New schedule" });
  await form.getByRole("textbox", { name: "Message" }).fill("Check the open pull requests");
  await form.getByRole("combobox", { name: "When" }).selectOption({ label: "Every few hours or minutes" });
  await form.getByRole("spinbutton", { name: "Every" }).fill("2");
  await form.getByRole("button", { name: "Create" }).click();
  await expect(form).toBeHidden();

  const list = page.getByRole("region", { name: "Schedules" });
  await expect(list.getByText("Every 2 hours")).toBeVisible();
  await list.getByRole("button", { name: "Schedule actions" }).click();
  await page.getByRole("menuitem", { name: "Run now" }).click();

  const conversation = page.getByRole("log", { name: "Conversation" });
  await expect(conversation.getByText("Scheduled", { exact: true })).toBeVisible();
  await expect(conversation.getByText("Two pull requests wait for you.")).toBeVisible({ timeout: 30_000 });
  await expect(list.getByText(/^Last posted/)).toBeVisible();

  await list.getByRole("button", { name: "Schedule actions" }).click();
  await page.getByRole("menuitem", { name: "Pause" }).click();
  await expect(list.getByText("Paused", { exact: true })).toBeVisible();
});
