// What a person does to an agent's conversation on a task, against the
// real server. A task is made for an agent from a prompt on the project's
// page, the box saying first what that would do. How much of agents' work
// shows is the person's, kept by the server.
//
// The specs that drove a run through a stand-in computer (claim, accept,
// items, end, watch) went with the computers: the server runs the agents
// itself (runners design v3.2). They come back once the server can start a
// stand-in program in place of a real one.

import { randomUUID } from "node:crypto";
import type { Page } from "@playwright/test";
import { expect, invitedMember, test, type Quadit } from "./quadit";
import { OWNER, WORKSPACE } from "./run";

/** A new agent that runs Claude Code; gives its handle. */
async function newAgent(owner: Quadit): Promise<string> {
  const handle = `conv-${randomUUID().slice(0, 6)}`;
  await owner.cli("do", "agent.create", JSON.stringify({ name: `Conv ${handle}`, handle, program: "claude" }));
  return handle;
}

const runBlock = (page: Page, handle: string, title: string) =>
  page.getByRole("article", { name: `@${handle}'s work: ${title}` });

test("a task for an agent from a prompt on the project's page", async ({ page, project, quadit: owner }) => {
  const handle = await newAgent(owner);
  await page.goto(`/${WORKSPACE.slug}/p/${project.key}`);
  await page.getByRole("button", { name: /^Agent: @/ }).click();
  await page.getByRole("option", { name: new RegExp(`Conv ${handle}`) }).click();
  const box = page.getByRole("textbox", { name: `New task for @${handle}` });
  const prompt = `Fix the login page on Safari ${randomUUID().slice(0, 4)}\n\nIt fails when the password has a space.`;
  await box.fill(prompt);
  await expect(page.getByText(new RegExp(`^@${handle} (starts when you send this|won't start yet)`))).toBeVisible();
  await page.getByRole("button", { name: "Create task", exact: true }).click();

  // The task opens, titled by the first line, its first message the whole text, the agent's run asked.
  const title = prompt.split("\n")[0] ?? "";
  await expect(page.getByRole("textbox", { name: "Title" })).toHaveValue(title);
  await expect(page.getByText("It fails when the password has a space.")).toBeVisible();
  await expect(runBlock(page, handle, `${OWNER.name} assigned it`).getByText("Waiting", { exact: true })).toBeVisible();
});

test("how much of agents' work shows is the person's, kept by the server", async ({ browser, page }) => {
  const { context } = await invitedMember(browser, page.request, `Shows ${randomUUID().slice(0, 6)}`);
  const member = await context.newPage();
  await member.goto(`/${WORKSPACE.slug}/settings/me/profile`);
  const choice = member.getByRole("radiogroup", { name: "Agents' work" });
  await expect(choice.getByRole("radio", { name: "Everything" })).toBeChecked();

  await choice.getByRole("radio", { name: "Messages only" }).click();
  await expect
    .poll(
      async () =>
        ((await (await context.request.get("/api/v1/auth/me")).json()) as { user: { transcript?: string } }).user
          .transcript,
    )
    .toBe("messages");
  await member.reload();
  await expect(
    member.getByRole("radiogroup", { name: "Agents' work" }).getByRole("radio", { name: "Messages only" }),
  ).toBeChecked();
  await context.close();
});
