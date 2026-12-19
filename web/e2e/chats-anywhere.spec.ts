// Chats without a project and the standing chat per agent (C18):
// - A chat started with "No project" runs in its own folder with attached
//   sources, replies to its person, and stays private to its starter (another
//   workspace member gets 404 and does not see it in /chats).
// - An agent's page starts and reuses one standing chat per person and agent,
//   pins it at the top of the agent's chats list, and shows "Open standing chat".

import { randomUUID } from "node:crypto";
import { expect, test } from "./agents";
import { fromOwnPage, WORKSPACE } from "./run";
import { claudeSays } from "./standin";

const API = `/api/v1/w/${WORKSPACE.slug}`;

test("a chat without a project runs, replies, and stays private to its starter", async ({
  agents,
  browser,
  handle,
  page,
  project,
}) => {
  await agents.play(claudeSays("Answer from the projectless chat.", "Answer from the projectless chat."));

  await page.goto(`/${WORKSPACE.slug}/chats/new?project=${project.key}&agent=${handle}`);
  await page.getByRole("heading", { level: 2 }).getByRole("button").click();
  await page.getByRole("option", { name: "No project" }).click();
  await expect(page.getByRole("heading", { level: 2, name: "What should we work on?" })).toBeVisible();

  const box = page.getByRole("textbox", { name: `Message to @${handle}` });
  await box.fill("Look across projects");
  await box.press("Enter");

  await expect(page).toHaveURL(new RegExp(`/${WORKSPACE.slug}/chat/C-\\d+$`));
  const chatKey = page.url().slice(page.url().lastIndexOf("/") + 1);

  const conversation = page.getByRole("log", { name: "Conversation" });
  await expect(conversation.getByText("Answer from the projectless chat.")).toBeVisible({ timeout: 30_000 });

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

test("an agent's standing chat is created on first message, pinned on its page, and reused on the next", async ({
  agents,
  handle,
  page,
}) => {
  await agents.play(
    claudeSays("First standing reply.", "First standing reply."),
    claudeSays("Second standing reply.", "Second standing reply."),
  );

  // First message from /agents/:handle opens the standing chat.
  await page.goto(`/${WORKSPACE.slug}/agents/${handle}`);
  const firstBox = page.getByRole("textbox", { name: `Message to @${handle}` });
  await firstBox.fill("Start our standing chat");
  await firstBox.press("Enter");

  await expect(page).toHaveURL(new RegExp(`/${WORKSPACE.slug}/chat/C-\\d+$`));
  const standingKey = page.url().slice(page.url().lastIndexOf("/") + 1);
  const conversation = page.getByRole("log", { name: "Conversation" });
  await expect(conversation.getByText("First standing reply.")).toBeVisible({ timeout: 30_000 });

  // Returning to /agents/:handle shows "Open standing chat" and lists the standing chat.
  await page.goto(`/${WORKSPACE.slug}/agents/${handle}`);
  const openLink = page.getByRole("link", { name: "Open standing chat" });
  await expect(openLink).toBeVisible();
  await expect(openLink).toHaveAttribute("href", `/${WORKSPACE.slug}/chat/${standingKey}`);

  // Sending again from /agents/:handle appends to the same standing chat.
  const secondBox = page.getByRole("textbox", { name: `Message to @${handle}` });
  await secondBox.fill("Follow up in the standing chat");
  await secondBox.press("Enter");

  await expect(page).toHaveURL(new RegExp(`/${WORKSPACE.slug}/chat/${standingKey}$`));
  await expect(page.getByRole("log", { name: "Conversation" }).getByText("Second standing reply.")).toBeVisible({
    timeout: 30_000,
  });
});
