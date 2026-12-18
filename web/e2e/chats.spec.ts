// A chat's page, against the real server with a stand-in computer: a chat
// longer than the window opens at its newest entry and scrolls, and offers
// the way back to its latest once scrolled up; its agent's run can be
// stopped from its message box; a question the agent asks in it is
// answered there by its person; and an address at that question lands on
// it.

import { randomUUID } from "node:crypto";
import { standInComputer } from "./computer";
import { expect, test } from "./quadit";
import { AGENT, OWNER, WORKSPACE } from "./run";

test("a long chat opens at its newest, scrolls, stops its run, answers a question, and lands on it by its address", async ({
  page,
  project,
  quadit,
}) => {
  const laptop = await standInComputer(page.request, `E2E Mac ${randomUUID().slice(0, 4)}`, project.key);
  const { key } = JSON.parse(
    await quadit.cli(
      "--json",
      "do",
      "chat.create",
      JSON.stringify({
        project: project.key,
        agent: `@${AGENT.handle}`,
        title: "Plan the arena",
        message: "First message.",
      }),
    ),
  ) as { key: string };

  // Its agent at work on it.
  const run = await laptop.claim();
  await run.accept();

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

  // Its agent's run is stopped from the message box; its turn says so.
  await page.getByRole("button", { name: `Stop @${AGENT.handle}'s run on ${key}` }).click();
  await expect(conversation.getByText("Stopping…").first()).toBeVisible();
  await expect.poll(async () => JSON.stringify(await run.watch())).toContain("stop");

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

test("a new chat is the empty chat: written in the project picked, it opens as the chat, listed in the sidebar", async ({
  page,
  project,
}) => {
  await standInComputer(page.request, `E2E Mac ${randomUUID().slice(0, 4)}`, project.key);
  // The agent asked for: agents other tests make may come before it by name.
  await page.goto(`/${WORKSPACE.slug}/chats/new?project=${project.key}&agent=${AGENT.handle}`);
  await expect(page.getByRole("heading", { name: /^What should we work on in/ })).toContainText(project.name);
  await expect(page.getByRole("button", { name: `Agent: @${AGENT.handle}` })).toBeVisible();
  await expect(page.getByText(/^Runs on E2E Mac/)).toBeVisible();
  const box = page.getByRole("textbox", { name: `Message to @${AGENT.handle}` });
  await box.fill("Plan the boss fight");
  await box.press("Enter");
  await expect(page).toHaveURL(new RegExp(`/${WORKSPACE.slug}/chat/C-\\d+$`));
  const conversation = page.getByRole("log", { name: "Conversation" });
  await expect(conversation.getByRole("article", { name: "Your message" })).toContainText("Plan the boss fight");
  await expect(
    page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: /^Plan the boss fight/ }),
  ).toBeVisible();
});
