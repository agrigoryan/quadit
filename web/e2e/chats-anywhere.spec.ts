// The workspace chat: a person's own, over all projects. It runs in its own
// folder with the projects' sources attached, replies to its person, and
// stays private to them (another member, even an admin, gets 404 and does
// not see it in /chats); and a chat whose agent is changed is answered by
// the new one, which its context reset has start afresh.

import { randomUUID } from "node:crypto";
import { expect, test } from "./agents";
import { chatOf, fromOwnPage, WORKSPACE } from "./run";
import { claudeSays } from "./standin";

const API = `/api/v1/w/${WORKSPACE.slug}`;

test("the workspace chat runs, replies, and stays private to its person", async ({
  agents,
  browser,
  handle,
  page,
  project: _project,
}) => {
  await agents.play(claudeSays("Answer from the workspace chat.", "Answer from the workspace chat."));

  await page.goto(`/${WORKSPACE.slug}/chat`);
  await page
    .locator("main header")
    .getByRole("button", { name: /^(Pick an agent|Agent that answers here)/ })
    .click();
  await page.getByRole("combobox", { name: "Agent that answers here" }).fill(`@${handle}`);
  await page.getByRole("option", { name: new RegExp(handle) }).click();

  const box = page.getByRole("textbox", { name: "New message" });
  await box.fill("Look across projects");
  await box.press("Enter");
  const conversation = page.getByRole("log", { name: "Conversation" });
  await expect(conversation.getByText("Answer from the workspace chat.")).toBeVisible({ timeout: 30_000 });
  const mine = (await (await agents.owner.get(`${API}/chats`)).json()) as {
    chats: { key: string; project?: string }[];
  };
  const chatKey = mine.chats.find((c) => !c.project)?.key ?? "";

  // Invite another member (even a workspace admin) and confirm they cannot see or read this chat.
  const headers = fromOwnPage(agents.url);
  const invRes = await agents.owner.post(`${API}/invites`, { data: {}, headers });
  expect(invRes.ok(), await invRes.text()).toBe(true);
  const { link } = (await invRes.json()) as { link: string };
  const token = link.slice(link.lastIndexOf("/") + 1);
  const tag = randomUUID().slice(0, 6);
  const otherCtx = await browser.newContext({ baseURL: agents.url, storageState: { cookies: [], origins: [] } });
  try {
    const joinRes = await otherCtx.request.post(`/api/v1/auth/invite/${token}`, {
      data: { name: `Other ${tag}`, email: `other-${tag}@example.com`, password: "other-member-password-123" },
      headers,
    });
    expect(joinRes.ok(), await joinRes.text()).toBe(true);
    const { user } = (await joinRes.json()) as { user: { id: string } };
    await agents.cli("do", "member.update", JSON.stringify({ id: user.id, role: "admin" }));

    const getChat = await otherCtx.request.get(`${API}/chats/${chatKey}`);
    expect(getChat.status()).toBe(404);

    const listChats = await otherCtx.request.get(`${API}/chats`);
    expect(listChats.ok(), await listChats.text()).toBe(true);
    const { chats } = (await listChats.json()) as { chats: { key: string }[] };
    expect(chats.some((c) => c.key === chatKey)).toBe(false);
  } finally {
    await otherCtx.close();
  }
});

test("another agent answers from the message after it is picked, and a reset leaves a line and starts it afresh", async ({
  agents,
  handle,
  page,
  project,
}) => {
  const other = `other-${randomUUID().slice(0, 6)}`;
  await agents.cli("do", "agent.create", JSON.stringify({ name: `Other ${other}`, handle: other, program: "claude" }));
  const key = await chatOf(page, project.key);
  await agents.cli("do", "chat.set_agent", JSON.stringify({ id: key, agent: `@${handle}` }));
  await agents.play(
    claudeSays("The first answers.", "The first answers."),
    claudeSays("The second answers.", "The second answers."),
    claudeSays("Afresh.", "Afresh."),
  );
  await page.goto(`/${WORKSPACE.slug}/chat/${key}`);
  await expect(page).toHaveURL(new RegExp(`/p/${project.key}/chat$`));
  const conversation = page.getByRole("log", { name: "Conversation" });
  const box = page.getByRole("textbox", { name: "New message" });
  await box.fill("Remember the word heron");
  await box.press("Enter");
  await expect(conversation.getByText("The first answers.")).toBeVisible({ timeout: 30_000 });

  await page
    .locator("main header")
    .getByRole("button", { name: `Agent that answers here: @${handle}` })
    .click();
  await page.getByRole("combobox", { name: "Agent that answers here" }).fill(`@${other}`);
  await page.getByRole("option", { name: new RegExp(other) }).click();
  await expect(conversation.getByText(new RegExp(`chose @${other} to answer here`))).toBeVisible();
  await box.fill("Which word?");
  await box.press("Enter");
  await expect(conversation.getByText("The second answers.")).toBeVisible({ timeout: 30_000 });

  await page.getByRole("button", { name: "Show the side panel" }).click();
  await page.getByRole("button", { name: "Reset context" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Reset context" }).click();
  await expect(conversation.getByText(/reset the context/)).toBeVisible();
  // What was said stays to read.
  await expect(conversation.getByText("Remember the word heron")).toBeVisible();
  await box.fill("And now?");
  await box.press("Enter");
  await expect(conversation.getByText("Afresh.")).toBeVisible({ timeout: 30_000 });
});
