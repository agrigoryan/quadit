// An agent's runs, driven by the server itself (runners design v3.2): a
// server of their own runs the agents, with the stand-in program as
// Claude Code (agents.ts), on a project whose source is a git repository.
// A run's block follows it through its states, the reply it ends with is
// the block's last message, and Stop stops one that works; a task's work in
// its own worktree is listed under the task's Branch, merged by Quadit
// when its agent finishes under merge policy auto, and by a person's Merge
// under ask; an agent's card and a chat's message box stop its run; a
// message its run ends without taking starts the next, a failed run is asked
// again with Retry, and a new session is started from a run's menu.

import { execFile } from "node:child_process";
import { randomUUID } from "node:crypto";
import { promisify } from "node:util";
import type { Page } from "@playwright/test";
import { expect, test } from "./agents";
import { chatOf, OWNER, WORKSPACE } from "./run";
import { claude, claudeSays, claudeWorks } from "./standin";

const exec = promisify(execFile);

/** A run's block in the task's timeline, by its agent and what started it. */
const runBlock = (page: Page, handle: string, title: string) =>
  page.getByRole("article", { name: `@${handle}'s work: ${title}` });

// A run takes the server's beat to start, and a merge another.
test.describe.configure({ timeout: 120_000 });

test("the server takes a run through its states, its reply is the block's last message, and Stop stops the next one", async ({
  page,
  agents,
  project,
  handle,
}) => {
  await agents.play(
    claudeSays("Looking at the boss.", "The boss has twice the health now."),
    claudeWorks("Making it faster."),
  );
  const key = await project.newTask("Make the boss harder", `assignee=@${handle}`);

  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  const first = runBlock(page, handle, `${OWNER.name} assigned it`);
  // It ends with the program's last message, which is the agent's reply: the block's last message, said once.
  await expect(first.getByText("Done", { exact: true })).toBeVisible({ timeout: 30_000 });
  await expect(first.getByText("The boss has twice the health now.")).toBeVisible();
  await expect(page.getByText("The boss has twice the health now.")).toHaveCount(1);

  // Writing to the agent again starts the next run, which works until it is stopped.
  await page.getByRole("textbox", { name: "New comment" }).fill(`@${handle} now make it faster`);
  await page.getByRole("button", { name: "Send", exact: true }).click();
  const second = runBlock(page, handle, `${OWNER.name} mentioned it`);
  await expect(second.getByText("Working", { exact: true })).toBeVisible();
  await expect(second.getByText("Making it faster.")).toBeVisible({ timeout: 30_000 });

  // Stop asks the server to stop the program; the run stops when it has, and says who stopped it.
  await second.getByRole("button", { name: `Stop @${handle} on ${key}` }).click();
  await expect(second.getByText("Stopped", { exact: true })).toBeVisible({ timeout: 30_000 });
  await expect(second.getByText(`Stopped by ${OWNER.name}.`)).toBeVisible();
  await expect(second.getByRole("button", { name: /^Stop/ })).toHaveCount(0);
  const started = (await agents.starts()).filter((s) => s.argv);
  expect(
    started.map((s) => s.start),
    JSON.stringify(started),
  ).toEqual([0, 1]);
});

test.describe("under merge policy ask", () => {
  test.use({ source: { mode: "worktree", merge: "ask", push: "never" } });

  test("a task's work in its own worktree is listed under Branch, and a person merges it into main", async ({
    page,
    agents,
    project,
    handle,
  }) => {
    await agents.play(
      claudeSays("Adding the boss.", "The boss is in.", {
        git: ["commit", "--allow-empty", "-q", "-m", "Add the boss"],
      }),
    );
    const key = await project.newTask("Add the boss", `assignee=@${handle}`);
    await page.goto(`/${WORKSPACE.slug}/task/${key}`);
    await expect(runBlock(page, handle, `${OWNER.name} assigned it`).getByText("Done", { exact: true })).toBeVisible({
      timeout: 30_000,
    });

    const trees = page.getByRole("region", { name: "Branch" });
    await expect(trees.getByText("1 commit", { exact: false })).toBeVisible({ timeout: 15_000 });
    const merge = trees.getByRole("button", { name: /^Merge quadit\// });
    await merge.click();
    const dialog = page.getByRole("dialog", { name: /^Merge quadit\/.+ into main\?$/ });
    await dialog.getByRole("button", { name: "Merge" }).click();
    await expect(trees.getByText(/^Merged into main/)).toBeVisible({ timeout: 30_000 });
    await expect(trees.getByText(`asked by ${OWNER.name}`, { exact: false })).toBeVisible();
    const { stdout } = await exec("git", ["log", "--format=%s", "main"], { cwd: project.repo });
    expect(stdout).toContain("Add the boss");
  });
});

test.describe("under merge policy auto", () => {
  test.use({ source: { mode: "worktree", merge: "auto", push: "never" } });

  test("a task assigned directly is merged into main by Quadit when its agent finishes", async ({
    page,
    agents,
    project,
    handle,
  }) => {
    await agents.play(
      claudeSays(
        "Adding the coins.",
        "The coins are in.",
        { git: ["commit", "--allow-empty", "-q", "-m", "Add the coins"] },
        // The agent marks its task done, as it does once its work is in: then Quadit merges it.
        { quadit: ["update", "{key}", "status=done"] },
      ),
    );
    const key = await project.newTask("Add the coins", `assignee=@${handle}`);
    await page.goto(`/${WORKSPACE.slug}/task/${key}`);
    const trees = page.getByRole("region", { name: "Branch" });
    await expect(
      trees.getByText(
        /^Merged into main, not pushed \(1 commit\): the project does not push after a merge.* · by Quadit, when the task finished$/,
      ),
    ).toBeVisible({
      timeout: 45_000,
    });
    const { stdout } = await exec("git", ["log", "--format=%s", "main"], { cwd: project.repo });
    expect(stdout).toContain("Add the coins");
  });
});

test("an agent's card shows its open run, and Stop stops it", async ({ page, agents, project, handle }) => {
  await agents.play(claudeWorks("Writing the boss music."));
  const key = await project.newTask("Boss music", `assignee=@${handle}`);

  await page.goto(`/${WORKSPACE.slug}/agents`);
  const card = page.getByRole("article", { name: `Runs ${handle}` });
  await expect(card.getByText("Working", { exact: true }).first()).toBeVisible({ timeout: 30_000 });
  await expect(card.getByRole("link", { name: new RegExp(key) }).first()).toBeVisible();

  // Stop, once on the card: the server stops the program, and the run says it stopped.
  const stop = card.getByRole("button", { name: `Stop @${handle} on ${key}` });
  await expect(stop).toHaveCount(1);
  await stop.click();
  await expect(card.getByText("Stopped", { exact: true })).toBeVisible({ timeout: 30_000 });
  await expect(card.getByRole("button", { name: /^Stop/ })).toHaveCount(0);
});

test("a chat's run is stopped from its message box", async ({ page, agents, project, handle }) => {
  await agents.play(claudeWorks("Planning the arena."));
  const key = await chatOf(page, project.key);
  await agents.cli("do", "chat.set_agent", JSON.stringify({ id: key, agent: `@${handle}` }));
  await agents.cli("do", "message.create", JSON.stringify({ chat: key, body: "Plan it." }));

  await page.goto(`/${WORKSPACE.slug}/chat/${key}`);
  const conversation = page.getByRole("log", { name: "Conversation" });
  await expect(conversation.getByText("Planning the arena.")).toBeVisible({ timeout: 30_000 });
  await page.getByRole("button", { name: `Stop @${handle} on ${key}` }).click();
  await expect(page.getByRole("button", { name: `Stop @${handle} on ${key}` })).toHaveCount(0, {
    timeout: 30_000,
  });
  await expect(conversation.getByText(/Stopped/).first()).toBeVisible();
});

test("a message a run ends without taking starts the next, Retry of a failed run, and a new session from a run's menu", async ({
  page,
  agents,
  project,
  handle,
}) => {
  const gate = randomUUID();
  await agents.play(
    [claude.init(), claude.text("m1", "Drawing."), agents.gate(`${gate}-1`), ...claude.done("Drawn.")],
    [
      claude.init(),
      claude.text("m1", "Making it crimson."),
      agents.gate(`${gate}-2`),
      { err: "It crashed." },
      { exit: 1 },
    ],
    claudeSays("Painting it red.", "Red now."),
  );
  const key = await project.newTask("Draw the boss", `assignee=@${handle}`);
  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  const first = runBlock(page, handle, `${OWNER.name} assigned it`);
  await expect(first.getByText("Working", { exact: true })).toBeVisible({ timeout: 30_000 });

  // Written while it works: it waits for the agent, and is editable until a run takes it.
  const box = page.getByRole("textbox", { name: "New comment" });
  await box.fill("And make it red.");
  await expect(page.getByText(`@${handle} already has work here.`, { exact: false })).toBeVisible();
  await page.getByRole("button", { name: "Send", exact: true }).click();
  const queued = page.getByText(`Waiting for @${handle}`);
  await expect(queued).toBeVisible();
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  await page.getByRole("textbox", { name: "Edit your comment" }).fill("And make it crimson.");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("And make it crimson.")).toBeVisible();
  await expect(queued).toBeVisible();

  // The run ends; the next takes the message, as it is now: it waits no more.
  await agents.release(`${gate}-1`);
  const second = runBlock(page, handle, `${OWNER.name} commented`);
  await expect(second.getByText("Working", { exact: true })).toBeVisible({ timeout: 30_000 });
  await expect(queued).toHaveCount(0);
  const prompts = async () => (await agents.starts()).filter((s) => s.argv).map((s) => s.stdin);
  await expect.poll(async () => (await prompts())[1]).toContain("And make it crimson.");

  // It fails: Retry asks it again, as a new run for the same thing, where it was asked again.
  await agents.release(`${gate}-2`);
  await expect(second.getByText("Failed", { exact: true })).toBeVisible({ timeout: 30_000 });
  await second.getByRole("button", { name: "Retry" }).click();
  const retried = runBlock(page, handle, `${OWNER.name} asked again`);
  await expect(retried).toBeVisible();
  await expect(second.getByRole("button", { name: "Retry" })).toHaveCount(0);
  await expect(retried.getByText("Done", { exact: true })).toBeVisible({ timeout: 30_000 });
  await expect(page.getByText("Red now.")).toBeVisible();

  // A new session, from the latest run's menu, says what it does first; the timeline then says so.
  await retried.getByRole("button", { name: `More for @${handle}` }).click();
  await page.getByRole("menuitem", { name: "Reset context…" }).click();
  const dialog = page.getByRole("dialog", { name: `Reset @${handle}'s context?` });
  await expect(dialog.getByText(/won't remember what was said here before/)).toBeVisible();
  await dialog.getByRole("button", { name: "Reset context" }).click();
  await expect(page.getByText(`Context reset for @${handle}, asked by ${OWNER.name}`)).toBeVisible();
});
