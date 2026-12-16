// An agent's runs on a task's page. A person with no computer who addresses
// an agent is told it won't start yet and why, and the queued run says the
// same; one whose computer has no folder for the project is told how to tie
// one, and the run's line changes once the computer has. A stand-in
// computer then drives a run through the routes a real one calls (claim,
// accept, steps, end, watch): the run's line follows it in words, the reply
// it ends with is marked and leads back to it, the comment box, and a
// reply's box in a thread, say where the next one would start, and Stop
// stops one that works.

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

/** A run's line on the task's page, by what started it. */
const runLine = (page: Page, title: string) =>
  page.getByRole("listitem").filter({
    has: page
      .getByRole("button", { name: `Show the run: ${title}` })
      .or(page.getByRole("button", { name: `Hide the run: ${title}` })),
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
  const run = member
    .getByRole("listitem")
    .filter({ has: member.getByRole("button", { name: /^Show the run: .+ assigned it$/ }) });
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
  const run = member
    .getByRole("listitem")
    .filter({ has: member.getByRole("button", { name: /^Show the run: .+ assigned it$/ }) });
  await expect(run.getByText("Queued", { exact: true })).toBeVisible();
  await expect(
    run.getByText(
      `None of your computers has a folder for this project. On one of them, run quadit runner add ${project.key} FOLDER.`,
    ),
  ).toBeVisible();

  // The computer ties a folder for the project: the line says it takes the run, with no reload.
  await den.tie(project.key);
  await expect(run.getByText(`It can start on ${computer}.`)).toBeVisible({ timeout: 30_000 });
  await context.close();
});

test("a reply's box in a thread says what the reply would start", async ({ page, project, quadit: owner }) => {
  const handle = await newAgent(owner);
  const computer = `Loft ${randomUUID().slice(0, 4)}`;
  await standInComputer(page.request, computer, project.key);
  const key = await project.newTask("Paint the castle");
  await owner.cli("do", "comment.create", JSON.stringify({ task: key, body: "Which colour for the walls?" }));

  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  const thread = page.getByRole("article").filter({ hasText: "Which colour for the walls?" });
  await thread.getByRole("button", { name: "Reply" }).click();
  await thread.getByRole("textbox", { name: "Reply…" }).fill(`@${handle} grey, please`);
  await expect(thread.getByText(`@${handle} can start on ${computer} when you send this.`)).toBeVisible();
});

test("a computer takes a run through its states, its reply leads back to it, and Stop stops the next one", async ({
  page,
  project,
  quadit: owner,
}) => {
  const handle = await newAgent(owner);
  const computer = `E2E Mac ${randomUUID().slice(0, 4)}`;
  const laptop = await standInComputer(page.request, computer, project.key);
  const key = await project.newTask("Make the boss harder", `assignee=@${handle}`);

  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  const first = runLine(page, `${OWNER.name} assigned it`);
  await expect(first.getByText("Queued", { exact: true })).toBeVisible();
  await expect(first.getByText(`It can start on ${computer}.`)).toBeVisible();

  // The computer takes it, and starts the program.
  const run = await laptop.claim();
  await expect(first.getByText("Starting", { exact: true })).toBeVisible();
  await expect(first.getByText(`Starting Claude Code on ${computer}.`)).toBeVisible();

  // The program took the prompt and works: its steps come one report at a time.
  await run.accept();
  await expect(first.getByText("Working", { exact: true })).toBeVisible();
  await run.steps({ tool: "Read", text: "Read the boss's code" });
  await first.getByRole("button", { name: `Show the run: ${OWNER.name} assigned it` }).click();
  await expect(first.getByText("Read the boss's code")).toBeVisible();
  // The agent's own words on the way, and commands that say nothing folded into one line.
  await run.steps({ text: "I'll run the tests." }, { tool: "shell" }, { tool: "shell" });
  await expect(first.getByText("I'll run the tests.")).toBeVisible();
  await expect(first.getByText("Ran 2 commands")).toBeVisible();

  // It ends with the program's last message, which is the agent's reply on the task.
  await run.end("done", "The boss has twice the health now.");
  await expect(first.getByText("Done", { exact: true })).toBeVisible();
  await first.getByRole("button", { name: `Hide the run: ${OWNER.name} assigned it` }).click();
  const reply = page.getByRole("button", { name: "Run's reply" });
  await expect(reply).toBeVisible();
  await expect(page.getByText("The boss has twice the health now.").first()).toBeVisible();
  // The reply's mark leads to its run, opened.
  await reply.click();
  await expect(first.getByRole("button", { name: `Hide the run: ${OWNER.name} assigned it` })).toBeFocused();
  await expect(first.getByRole("heading", { name: "Its last message" })).toBeVisible();

  // Writing to the agent again: the comment box says where it would start, and it does.
  const box = page.getByRole("textbox", { name: "New comment" });
  await box.fill(`@${handle} now make it faster`);
  await expect(page.getByText(`@${handle} can start on ${computer} when you send this.`)).toBeVisible();
  await page.getByRole("button", { name: "Send", exact: true }).click();
  const second = runLine(page, `${OWNER.name} mentioned it`);
  await expect(second.getByText("Queued", { exact: true })).toBeVisible();
  const next = await laptop.claim();
  await next.accept();
  await expect(second.getByText("Working", { exact: true })).toBeVisible();

  // Stop asks the computer to stop the program; the run stops when it has, and says who stopped it.
  await second.getByRole("button", { name: `Stop @${handle}'s run on ${key}` }).click();
  await expect(second.getByRole("button", { name: "Stopping…" })).toBeDisabled();
  expect(await next.watch()).toMatchObject({ stop: true });
  await next.end("stopped");
  await expect(second.getByText("Stopped", { exact: true })).toBeVisible();
  await expect(second.getByText(`Stopped by ${OWNER.name}.`)).toBeVisible();
  await expect(second.getByRole("button", { name: /^Stop/ })).toHaveCount(0);
});
