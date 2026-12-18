// An agent's runs on a task's page, each a block in the timeline. A person
// with no computer who addresses an agent is told it won't start yet and
// why, and the queued run says the same; one whose computer has no folder
// for the project is told how to tie one, and the run's block changes once
// the computer has. A stand-in computer then drives a run through the
// routes a real one calls (claim, accept, items, end, watch): the block
// follows it in words, the reply it ends with is the block's last message,
// the comment box, and a reply's box in a thread, say where the next one
// would start, and Stop stops one that works. Its transcript shows live,
// through a reload, and once ended is read again in pages.

import { randomUUID } from "node:crypto";
import type { Page } from "@playwright/test";
import { standInComputer } from "./computer";
import { expect, invitedMember, test, type Quadit } from "./quadit";
import { currentRun, fromOwnPage, OWNER, WORKSPACE } from "./run";

const API = `/api/v1/w/${WORKSPACE.slug}`;

/** A new agent that runs Claude Code; gives its handle. */
async function newAgent(owner: Quadit): Promise<string> {
  const handle = `runs-${randomUUID().slice(0, 6)}`;
  await owner.cli("do", "agent.create", JSON.stringify({ name: `Runs ${handle}`, handle, program: "claude" }));
  return handle;
}

/** A run's block in the task's timeline, by its agent and what started it. */
const runBlock = (page: Page, handle: string, title: string | RegExp) =>
  page.getByRole("article", {
    name:
      typeof title === "string" ? `Run of @${handle}: ${title}` : new RegExp(`^Run of @${handle}: ${title.source}$`),
  });

test("a run waits while its person has no computer, and says why", async ({
  page,
  browser,
  project,
  quadit: owner,
}) => {
  const handle = await newAgent(owner);
  const key = await project.newTask("Tune the jump");
  const { context } = await invitedMember(browser, page.request, `Queue ${randomUUID().slice(0, 6)}`);
  const member = await context.newPage();
  await member.goto(`/${WORKSPACE.slug}/task/${key}`);

  // Before anything is sent, the comment box says what writing to the agent would do.
  await member.getByRole("textbox", { name: "New comment" }).fill(`@${handle} could you look?`);
  await expect(
    member.getByText(`@${handle} won't start yet. You have no computer set up to run agents.`),
  ).toBeVisible();

  // The member hands the task to the agent: its run is queued, and says why it waits.
  const assigned = await context.request.post(`${API}/changes`, {
    data: { id: randomUUID(), type: "task.update", args: { id: key, assignee: `@${handle}` } },
    headers: fromOwnPage(currentRun().url),
  });
  expect(assigned.ok(), await assigned.text()).toBe(true);
  const run = runBlock(member, handle, /.+ assigned it/);
  await expect(run.getByText("Queued", { exact: true })).toBeVisible();
  await expect(run.getByText("You have no computer set up to run agents.")).toBeVisible();
  await expect(run.getByRole("link", { name: "Your computers" })).toHaveAttribute(
    "href",
    `/${WORKSPACE.slug}/settings/computers`,
  );
  await context.close();
});

test("a run waits while no computer of its person's has the project's folder, until one ties it", async ({
  page,
  browser,
  project,
  quadit: owner,
}) => {
  const handle = await newAgent(owner);
  const key = await project.newTask("Tune the dash");
  const { context } = await invitedMember(browser, page.request, `Folder ${randomUUID().slice(0, 6)}`);
  const computer = `Den ${randomUUID().slice(0, 4)}`;
  const den = await standInComputer(context.request, computer);
  const member = await context.newPage();
  await member.goto(`/${WORKSPACE.slug}/task/${key}`);

  const assigned = await context.request.post(`${API}/changes`, {
    data: { id: randomUUID(), type: "task.update", args: { id: key, assignee: `@${handle}` } },
    headers: fromOwnPage(currentRun().url),
  });
  expect(assigned.ok(), await assigned.text()).toBe(true);
  const run = runBlock(member, handle, /.+ assigned it/);
  await expect(run.getByText("Queued", { exact: true })).toBeVisible();
  await expect(
    run.getByText(
      `None of your computers has a folder for this project. On one of them, run quadit runner add ${project.key} FOLDER.`,
    ),
  ).toBeVisible();

  // The computer ties a folder for the project: the block says it takes the run, with no reload.
  await den.tie(project.key);
  await expect(run.getByText(`It can start on ${computer}.`)).toBeVisible({ timeout: 30_000 });
  await context.close();
});

test("a reply's box in a thread says what the reply would start", async ({ page, project, quadit: owner }) => {
  const handle = await newAgent(owner);
  const computer = `Loft ${randomUUID().slice(0, 4)}`;
  await standInComputer(page.request, computer, project.key);
  const key = await project.newTask("Paint the castle");
  await owner.cli("do", "message.create", JSON.stringify({ task: key, body: "Which colour for the walls?" }));

  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  const thread = page.getByRole("article").filter({ hasText: "Which colour for the walls?" });
  await thread.getByRole("button", { name: "Reply" }).click();
  await thread.getByRole("textbox", { name: "Reply…" }).fill(`@${handle} grey, please`);
  await expect(thread.getByText(`@${handle} can start on ${computer} when you send this.`)).toBeVisible();
});

test("a computer takes a run through its states, its reply is the block's last message, and Stop stops the next one", async ({
  page,
  project,
  quadit: owner,
}) => {
  const handle = await newAgent(owner);
  const computer = `E2E Mac ${randomUUID().slice(0, 4)}`;
  const laptop = await standInComputer(page.request, computer, project.key);
  const key = await project.newTask("Make the boss harder", `assignee=@${handle}`);

  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  const first = runBlock(page, handle, `${OWNER.name} assigned it`);
  await expect(first.getByText("Queued", { exact: true })).toBeVisible();
  await expect(first.getByText(`It can start on ${computer}.`)).toBeVisible();

  // The computer takes it, and starts the program.
  const run = await laptop.claim();
  await expect(first.getByText("Starting", { exact: true })).toBeVisible();
  await expect(first.getByText(`Starting Claude Code on ${computer}.`)).toBeVisible();

  // The program took the prompt and works.
  await run.accept();
  await expect(first.getByText("Working", { exact: true })).toBeVisible();

  // It ends with the program's last message, which is the agent's reply: the block's last message, said once.
  await run.end("done", { final: "The boss has twice the health now." });
  await expect(first.getByText("Done", { exact: true })).toBeVisible();
  await expect(first.getByText("The boss has twice the health now.")).toBeVisible();
  await expect(page.getByText("The boss has twice the health now.")).toHaveCount(1);
  await expect(page.getByText("Run's reply")).toHaveCount(0);
  // This server keeps no transcript: nothing to open, and nothing said about it.
  await expect(first.getByRole("button", { name: "Show what it did" })).toHaveCount(0);
  await expect(first.getByText(/Could not read/)).toHaveCount(0);

  // Writing to the agent again: the comment box says where it would start, and it does.
  const box = page.getByRole("textbox", { name: "New comment" });
  await box.fill(`@${handle} now make it faster`);
  await expect(page.getByText(`@${handle} can start on ${computer} when you send this.`)).toBeVisible();
  await page.getByRole("button", { name: "Send", exact: true }).click();
  const second = runBlock(page, handle, `${OWNER.name} mentioned it`);
  await expect(second.getByText("Queued", { exact: true })).toBeVisible();
  const next = await laptop.claim();
  await next.accept();
  await expect(second.getByText("Working", { exact: true })).toBeVisible();

  // Stop asks the computer to stop the program, and Force stop is offered meanwhile; the run stops when it has, and says who stopped it.
  await second.getByRole("button", { name: `Stop @${handle}'s run on ${key}` }).click();
  await expect(second.getByRole("button", { name: "Stopping…" })).toBeDisabled();
  await expect(second.getByRole("button", { name: "Force stop" })).toBeVisible();
  await expect.poll(() => next.watch()).toMatchObject({ stop: true });
  await next.end("stopped");
  await expect(second.getByText("Stopped", { exact: true })).toBeVisible();
  await expect(second.getByText(`Stopped by ${OWNER.name}.`)).toBeVisible();
  await expect(second.getByRole("button", { name: /^Stop/ })).toHaveCount(0);
});

test("a working run's transcript shows live in its block, folded per stretch, read in pages once ended, and Force stop ends the next one", async ({
  page,
  project,
  quadit: owner,
}) => {
  const handle = await newAgent(owner);
  const computer = `E2E Mac ${randomUUID().slice(0, 4)}`;
  const laptop = await standInComputer(page.request, computer, project.key);
  const key = await project.newTask("Make the boss smarter", `assignee=@${handle}`);
  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  const block = runBlock(page, handle, `${OWNER.name} assigned it`);

  const run = await laptop.claim();
  await run.items([], { stage: "preparing" });
  await expect(block.getByText(`Preparing its folder on ${computer}.`)).toBeVisible();
  await run.accept();
  await run.items(
    [
      { ordinal: 1, kind: "text", state: "ok", body: "I'll run the **tests** first." },
      { ordinal: 2, kind: "tool", state: "running", tool: "Bash", title: "go test ./..." },
    ],
    { stage: "working", usage: { context_tokens: 48_000, context_window: 200_000 } },
  );
  // The agent's words as it says them; the command that runs stands out of the fold.
  await expect(block.getByText("tests", { exact: true })).toBeVisible();
  await expect(block.getByText("go test ./...")).toBeVisible();

  // Loaded again while it works, the page reads it from the start and follows on.
  await page.reload();
  await expect(block.getByText("tests", { exact: true })).toBeVisible();
  await expect(block.getByText("go test ./...")).toBeVisible();

  await run.items([
    {
      ordinal: 2,
      kind: "tool",
      state: "ok",
      tool: "Bash",
      title: "go test ./...",
      body: "ok  game  0.4s",
      meta: { exit: 0 },
    },
    {
      ordinal: 3,
      kind: "tool",
      state: "ok",
      tool: "Edit",
      title: "boss.go",
      body: "--- a/boss.go\n+++ b/boss.go\n@@ -1 +1 @@\n-hp := 10\n+hp := 20\n",
      meta: { path: "boss.go", added: 1, removed: 1 },
    },
    {
      ordinal: 4,
      kind: "tool",
      state: "failed",
      tool: "Bash",
      title: "go vet ./...",
      body: "vet: boss.go:3",
      meta: { exit: 1 },
    },
  ]);
  // A failed call shows without a click; the rest is folded into one line that opens. The command
  // sent again by its ordinal, now ended well, is one of the two folded, no longer standing as running.
  await expect(block.getByText("vet: boss.go:3")).toBeVisible();
  await block.getByRole("button", { name: /^Ran 2 commands and edited a file/ }).click();
  await block.getByRole("button", { name: /boss\.go/ }).click();
  await expect(block.getByLabel("Changes to boss.go").getByText("+hp := 20")).toBeVisible();

  // More than a page of it: 240 notes, sent 100 at a time as a computer may, then its last words.
  const notes = Array.from({ length: 240 }, (_, i) => ({
    ordinal: 5 + i,
    kind: "text" as const,
    state: "ok" as const,
    body: `Note ${5 + i}.`,
  }));
  for (let at = 0; at < notes.length; at += 100) await run.items(notes.slice(at, at + 100));
  await run.items([{ ordinal: 245, kind: "text", state: "ok", body: "The boss hits harder now." }]);
  await expect(block.getByText("Note 244.", { exact: true })).toBeVisible();

  await run.end("done", {
    final: "The boss hits harder now.",
    model: "claude-sonnet-4-5",
    usage: { input_tokens: 12_300, output_tokens: 4100, context_tokens: 52_000, context_window: 200_000 },
    files: [{ path: "boss.go", added: 1, removed: 1 }],
  });
  await expect(block.getByText("Done", { exact: true })).toBeVisible();
  await expect(page.getByText("The boss hits harder now.")).toHaveCount(1);
  await expect(block.getByRole("region", { name: "Changed a file" })).toBeVisible();
  await block.getByRole("button", { name: "Details" }).click();
  await expect(block.getByText("claude-sonnet-4-5")).toBeVisible();
  await expect(block.getByRole("meter", { name: "Context" })).toBeVisible();

  // Opened again later, an ended run's transcript is read once, in two pages (200 items each at most),
  // newest first; the earliest words come with "Show earlier", folded the same way.
  await page.reload();
  const secondPage = page.waitForResponse((res) => /\/items\?after=[1-9]/.test(res.url()));
  await block.getByRole("button", { name: "Show what it did" }).click();
  expect(((await (await secondPage).json()) as { more: boolean }).more).toBe(false);
  await expect(block.getByText("Note 244.", { exact: true })).toBeVisible();
  await expect(page.getByText("The boss hits harder now.")).toHaveCount(1);
  const earlier = block.getByRole("button", { name: /^Show earlier/ });
  while (await earlier.count()) await earlier.click();
  await expect(block.getByText("tests", { exact: true })).toBeVisible();
  await expect(block.getByText("Note 5.", { exact: true })).toBeVisible();
  await expect(block.getByText("vet: boss.go:3")).toBeVisible();

  // The next run: Stop, then Force stop with its confirm; the computer hears force and ends it.
  await page.getByRole("textbox", { name: "New comment" }).fill(`@${handle} once more`);
  await page.getByRole("button", { name: "Send", exact: true }).click();
  const second = runBlock(page, handle, `${OWNER.name} mentioned it`);
  // The server made the run before the computer asks for it: a claim asked sooner may find none.
  await expect(second.getByText("Queued", { exact: true })).toBeVisible();
  const next = await laptop.claim();
  await next.accept();
  await expect(second.getByText("Working", { exact: true })).toBeVisible();
  await second.getByRole("button", { name: `Stop @${handle}'s run on ${key}` }).click();
  await expect(second.getByRole("button", { name: "Stopping…" })).toBeDisabled();
  // The button says so at once; the stop reaches the server just after.
  await expect.poll(() => next.watch()).toMatchObject({ stop: true });
  await second.getByRole("button", { name: "Force stop" }).click();
  await page
    .getByRole("dialog", { name: `Force stop @${handle}?` })
    .getByRole("button", { name: "Force stop" })
    .click();
  await expect(second.getByRole("button", { name: "Force stopping…" })).toBeDisabled();
  expect(await next.watch()).toMatchObject({ stop: true, force: true });
  await next.end("stopped");
  await expect(second.getByText(`Force stopped by ${OWNER.name}.`)).toBeVisible();
});

test("a run's words show as they are said, its thinking as it thinks, and its plan as a card its line follows", async ({
  page,
  project,
  quadit: owner,
}) => {
  const handle = await newAgent(owner);
  const laptop = await standInComputer(page.request, `E2E Mac ${randomUUID().slice(0, 4)}`, project.key);
  const key = await project.newTask("Plan the boss fight", `assignee=@${handle}`);
  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  const block = runBlock(page, handle, `${OWNER.name} assigned it`);
  const run = await laptop.claim();
  await run.accept();

  // Thinking, and nothing else yet: the line says so, and the row counts the time.
  await run.items([{ ordinal: 1, kind: "thinking", state: "running", started_at: Date.now() }], { stage: "working" });
  await expect(block.getByText("Thinking", { exact: true })).toBeVisible();
  await expect(block.getByText(/^Thinking…/)).toBeVisible();
  await run.items([{ ordinal: 1, kind: "thinking", state: "ok", meta: { ms: 6000 } }]);
  await expect(block.getByText("Working", { exact: true })).toBeVisible();

  // The plan, rewritten in place three times; the line names the entry in progress.
  const plan = block.getByRole("region", { name: "Plan" });
  await run.items([
    {
      ordinal: 2,
      kind: "plan",
      state: "running",
      title: "0 of 3 done",
      body: "[~] Read the boss\n[ ] Tune it\n[ ] Test it",
    },
  ]);
  await expect(plan.getByText("0 of 3 done")).toBeVisible();
  await expect(block.getByText("Now: Read the boss")).toBeVisible();
  await run.items([
    {
      ordinal: 2,
      kind: "plan",
      state: "running",
      title: "1 of 3 done",
      body: "[x] Read the boss\n[~] Tune it\n[ ] Test it",
    },
  ]);
  await expect(block.getByText("Now: Tune it")).toBeVisible();
  await run.items([
    {
      ordinal: 2,
      kind: "plan",
      state: "running",
      title: "2 of 3 done",
      body: "[x] Read the boss\n[x] Tune it\n[~] Test it",
    },
  ]);
  await expect(plan.getByText("2 of 3 done", { exact: true }).first()).toBeVisible();
  await expect(block.getByText("Now: Test it")).toBeVisible();
  await expect(block.getByRole("region", { name: "Plan" })).toHaveCount(1);

  // Words as they are said: one block that grows, Markdown as far as it goes, then whole.
  await run.items([{ ordinal: 3, kind: "text", state: "running", body: "The boss now has **two pha" }]);
  await expect(block.locator("strong", { hasText: "two pha" })).toBeVisible();
  await expect(block.getByText("Writing…")).toBeVisible();
  await run.items([
    { ordinal: 3, kind: "text", state: "running", body: "The boss now has **two phases**, and the sec" },
  ]);
  await expect(block.getByText(/and the sec/)).toBeVisible();
  await run.items([
    { ordinal: 3, kind: "text", state: "ok", body: "The boss now has **two phases**, and the second is faster." },
  ]);
  await expect(block.getByText(/and the second is faster\./)).toBeVisible();
  await expect(block.getByText("Writing…")).toHaveCount(0);
  await expect(block.getByText(/^The boss now has/)).toHaveCount(1);

  // Ended with an entry still in progress and words still being said: the plan stays as it ended,
  // the line names no entry, and nothing is still being written.
  await run.items([{ ordinal: 4, kind: "text", state: "running", body: "One more thing: the arena" }]);
  await expect(block.getByText("Writing…")).toBeVisible();
  await run.end("done", { final: "The boss is ready." });
  await expect(block.getByText("Done", { exact: true })).toBeVisible();
  await expect(block.getByText(/^Now:/)).toHaveCount(0);
  await expect(block.getByText("Writing…")).toHaveCount(0);
  await expect(block.getByText(/^One more thing: the arena/)).toBeVisible();
  await expect(plan.getByText("2 of 3 done", { exact: true }).first()).toBeVisible();
  await expect(plan.getByRole("listitem").filter({ hasText: "Test it" })).toHaveText("In progress: Test it");
});
