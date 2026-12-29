// A chat's page, against the real server: a chat longer than the window
// opens at its newest entry and scrolls, and offers the way back to its
// latest once scrolled up; a question the agent asks in it is answered
// there by its person; and an address at that question lands on it. A
// project opens on its chat, where the first message picks its agent.
//
// The specs that drove a run through a stand-in computer (claim, accept,
// items, end, watch) went with the computers: the server runs the agents
// itself (runners design v3.2). They come back once the server can start a
// stand-in program in place of a real one.

import { randomUUID } from "node:crypto";
import { expect, test } from "./quadit";
import { AGENT, chatOf, OWNER, WORKSPACE } from "./run";

test("a long chat opens at its newest, scrolls, answers a question, and lands on it by its address", async ({
  page,
  project,
  quadit,
}) => {
  const key = await chatOf(page, project.key);
  await quadit.cli("do", "chat.set_agent", JSON.stringify({ id: key, agent: `@${AGENT.handle}` }));
  await quadit.cli("do", "message.create", JSON.stringify({ chat: key, body: "First message." }));

  // Enough said in it to pass the fold many times over.
  const paragraph = "A long answer about the arena, its lights, its floor and its walls. ".repeat(6);
  for (let i = 1; i <= 12; i++) await quadit.agent("comment", key, `Reply ${i}. ${paragraph}\n\n${paragraph}`);
  await quadit.agent("approval", key, "Make the two tasks?", `ask=@${OWNER.handle}`);

  await page.goto(`/${WORKSPACE.slug}/chat/${key}`);
  const conversation = page.getByRole("log", { name: "Conversation" });
  const question = conversation.getByRole("article", { name: "Make the two tasks?" });
  const first = conversation.getByText("First message.");
  // It opens at its newest entry: the question, not the first message.
  await expect(question).toBeInViewport();
  await expect(first).not.toBeInViewport();

  // It scrolls: back to its start, and the way back to the latest is offered.
  const scroller = page.locator("[data-task-scroll]");
  await expect.poll(() => scroller.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true);
  await scroller.evaluate((el) => el.scrollTo({ top: 0 }));
  await expect(first).toBeInViewport();
  await page.getByRole("button", { name: "Jump to latest" }).click();
  await expect(question).toBeInViewport();

  // An address at the question lands on it.
  const shown = JSON.parse(await quadit.cli("--json", "show", key)) as { decisions: { id: string; state: string }[] };
  const id = shown.decisions[0]?.id ?? "";
  await page.goto(`/${WORKSPACE.slug}/chat/${key}#decision-${id}`);
  await expect(question).toBeInViewport();

  // Its person answers it there.
  await question.getByRole("button", { name: "Approve", exact: true }).click();
  await expect
    .poll(async () => (JSON.parse(await quadit.cli("--json", "show", key)) as typeof shown).decisions[0]?.state)
    .toBe("picked");
});

test("a project opens on its chat: an agent is picked with the first message, which is then its answer to give", async ({
  page,
  project,
  quadit,
}) => {
  // Two agents at least, so that one has to be picked: Send asks which.
  const other = `other-${randomUUID().slice(0, 6)}`;
  await quadit.cli("do", "agent.create", JSON.stringify({ name: "Other", handle: other, program: "claude" }));
  await page.goto(`/${WORKSPACE.slug}/my-work`);
  const nav = page.getByRole("navigation", { name: "Main" });
  await nav.getByRole("link", { name: project.name, exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`/${WORKSPACE.slug}/p/${project.key}/chat$`));
  await expect(page.getByRole("heading", { name: `What should we work on in ${project.name}?` })).toBeVisible();

  const box = page.getByRole("textbox", { name: "New message" });
  await box.fill("Plan the boss fight");
  await box.press("Enter");
  await page.getByRole("combobox", { name: "Agent that answers here" }).fill(`@${AGENT.handle}`);
  await page.getByRole("option", { name: new RegExp(`^${AGENT.name}`) }).click();
  const conversation = page.getByRole("log", { name: "Conversation" });
  await expect(conversation.getByRole("article", { name: "Your message" })).toContainText("Plan the boss fight");

  // It is remembered, for everyone and after a reload.
  await page.reload();
  const picker = page.locator("main header").getByRole("button", { name: `Agent that answers here: @${AGENT.handle}` });
  await expect(picker).toBeVisible();
  await expect(conversation.getByText("Plan the boss fight")).toBeVisible();
});
