// What a person does to an agent's conversation on a task, against the
// real server with a stand-in computer. A message sent while the agent works
// says it is queued for it, with Edit and Delete, until a run takes it; a
// run that failed is asked again with Retry; a new session is started from
// the run's menu after a confirm, and the timeline says so where it was
// asked. A task is made for an agent from a prompt on the project's page,
// the box saying first what that would do. How much of agents' work shows
// is the person's, kept by the server: a choice this browser kept before is
// sent up once and forgotten here.

import { randomUUID } from "node:crypto";
import type { Page } from "@playwright/test";
import { standInComputer } from "./computer";
import { expect, invitedMember, test, type Quadit } from "./quadit";
import { OWNER, WORKSPACE } from "./run";

/** A new agent that runs Claude Code; gives its handle. */
async function newAgent(owner: Quadit): Promise<string> {
  const handle = `conv-${randomUUID().slice(0, 6)}`;
  await owner.cli("do", "agent.create", JSON.stringify({ name: `Conv ${handle}`, handle, program: "claude" }));
  return handle;
}

const runBlock = (page: Page, handle: string, title: string) =>
  page.getByRole("article", { name: `Run of @${handle}: ${title}` });

test("a queued message, Retry, and a new session from a run's menu", async ({ page, project, quadit: owner }) => {
  const handle = await newAgent(owner);
  const computer = `E2E Mac ${randomUUID().slice(0, 4)}`;
  const laptop = await standInComputer(page.request, computer, project.key);
  const key = await project.newTask("Draw the boss", `assignee=@${handle}`);
  const run = await laptop.claim();
  await run.accept();

  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  const first = runBlock(page, handle, `${OWNER.name} assigned it`);
  await expect(first.getByText("Working", { exact: true })).toBeVisible();

  // Written while it works: queued for it, and editable until a run takes it.
  const box = page.getByRole("textbox", { name: "New comment" });
  await box.fill("And make it red.");
  await expect(page.getByText(`@${handle} has a run open here.`, { exact: false })).toBeVisible();
  await page.getByRole("button", { name: "Send", exact: true }).click();
  const queued = page.getByText(`Queued for @${handle}`);
  await expect(queued).toBeVisible();
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  await page.getByRole("textbox", { name: "Edit your comment" }).fill("And make it crimson.");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("And make it crimson.")).toBeVisible();
  await expect(queued).toBeVisible();

  // The run ends; the next takes the message, as it is now: no longer queued.
  await run.end("done", { final: "Drawn." });
  const next = await laptop.claim();
  await expect(queued).toHaveCount(0);
  const second = runBlock(page, handle, `${OWNER.name} commented`);
  await next.accept();
  await expect(second.getByText("Working", { exact: true })).toBeVisible();

  // It fails: Retry asks it again, as a new run for the same thing.
  await next.end("failed", { reason: "program_error", final: "It crashed." });
  await expect(second.getByText("Failed", { exact: true })).toBeVisible();
  await second.getByRole("button", { name: "Retry" }).click();
  await expect(page.getByRole("article", { name: `Run of @${handle}: ${OWNER.name} commented` })).toHaveCount(2);
  await expect(second.getByRole("button", { name: "Retry" })).toHaveCount(0);
  const again = await laptop.claim();
  await again.accept();
  await again.end("done", { final: "Red now." });
  await expect(page.getByText("Red now.")).toBeVisible();

  // A new session, from the latest run's menu, says what it does first; the timeline then says so.
  const latest = page.getByRole("article", { name: `Run of @${handle}: ${OWNER.name} commented` }).last();
  await latest.getByRole("button", { name: "Run options" }).click();
  await page.getByRole("menuitem", { name: "New session…" }).click();
  const dialog = page.getByRole("dialog", { name: `Start a new session of @${handle}?` });
  await expect(dialog.getByText(/won't remember what was said in its earlier runs here/)).toBeVisible();
  await dialog.getByRole("button", { name: "Start new session" }).click();
  await expect(page.getByText(`New session of @${handle} from here, asked by ${OWNER.name}`)).toBeVisible();
});

test("a task for an agent from a prompt on the project's page", async ({ page, project, quadit: owner }) => {
  const handle = await newAgent(owner);
  const computer = `E2E Mac ${randomUUID().slice(0, 4)}`;
  await standInComputer(page.request, computer, project.key);

  await page.goto(`/${WORKSPACE.slug}/p/${project.key}`);
  await page.getByRole("button", { name: /^For @/ }).click();
  await page.getByRole("option", { name: new RegExp(`Conv ${handle}`) }).click();
  const box = page.getByRole("textbox", { name: `New task for @${handle}` });
  const prompt = `Fix the login page on Safari ${randomUUID().slice(0, 4)}\n\nIt fails when the password has a space.`;
  await box.fill(prompt);
  await expect(page.getByText(`@${handle} can start on ${computer} when you send this.`)).toBeVisible();
  await page.getByRole("button", { name: "Create task", exact: true }).click();

  // The task opens, titled by the first line, its first message the whole text, the agent's run asked.
  const title = prompt.split("\n")[0] ?? "";
  await expect(page.getByRole("textbox", { name: "Title" })).toHaveValue(title);
  await expect(page.getByText("It fails when the password has a space.")).toBeVisible();
  await expect(runBlock(page, handle, `${OWNER.name} assigned it`).getByText("Queued", { exact: true })).toBeVisible();
});

test("how much of agents' work shows is the person's, kept by the server", async ({ browser, page }) => {
  const { context } = await invitedMember(browser, page.request, `Shows ${randomUUID().slice(0, 6)}`);
  const member = await context.newPage();
  // A choice this browser kept before the server kept it.
  await member.addInitScript(() => {
    if (!sessionStorage.getItem("seeded")) {
      localStorage.setItem("quadit.transcript", JSON.stringify("quiet"));
      sessionStorage.setItem("seeded", "1");
    }
  });
  await member.goto(`/${WORKSPACE.slug}/settings/me/profile`);
  const choice = member.getByRole("radiogroup", { name: "Agents' work" });
  await expect(choice.getByRole("radio", { name: "Quiet" })).toBeChecked();
  // Sent up once, and forgotten here.
  await expect.poll(() => member.evaluate(() => localStorage.getItem("quadit.transcript"))).toBeNull();
  const me = await context.request.get("/api/v1/auth/me");
  expect(((await me.json()) as { user: { transcript?: string } }).user.transcript).toBe("quiet");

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
