// A run Quadit's runner records for a task (agent-runs contract §7, §11.3):
// a test plays the runner by recording runs with session.start and
// session.update as the agent, with machine_id=. The task's Sessions show
// the run as it goes, in words, with Stop.

import { randomUUID } from "node:crypto";
import type { Page } from "@playwright/test";
import { expect, test, type Quadit } from "./quadit";
import { currentRun, fromOwnPage, quadit, WORKSPACE } from "./run";

/** What the pretend runner says of itself. */
const RUNNER = { machine_id: "0123456789abcdef", machine_name: "E2E Mac", folder: "~/devel/game", program: "claude" };

interface Agent {
  handle: string;
  token: string;
  /** Runs `quadit ARGS…` as the agent. */
  as(...args: string[]): Promise<string>;
}

/** A new agent, with a token of its own. */
async function newAgent(page: Page, owner: Quadit): Promise<Agent> {
  const handle = `runs-${randomUUID().slice(0, 6)}`;
  await owner.cli("do", "agent.create", JSON.stringify({ name: "Runs", handle, program: "claude" }));
  const made = await page.request.post(`/api/v1/w/${WORKSPACE.slug}/tokens`, {
    data: { user: `@${handle}` },
    headers: fromOwnPage(currentRun().url),
  });
  expect(made.status()).toBe(201);
  const { token } = (await made.json()) as { token: string };
  return { handle, token, as: (...args) => quadit(currentRun(), token, args) };
}

test("a run's line shows its state and computer, its steps as they come, and Stop stops it", async ({
  page,
  project,
  quadit: owner,
}) => {
  const agent = await newAgent(page, owner);
  const key = await project.newTask("Make the boss harder", `assignee=@${agent.handle}`);
  const id = randomUUID();
  await agent.as(
    "do",
    "session.start",
    JSON.stringify({ id, task: key, title: "Make the boss harder", state: "waiting", ...RUNNER }),
  );

  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  const run = page
    .getByRole("listitem")
    .filter({ has: page.getByRole("button", { name: /^(Show|Hide) what Make the boss harder did$/ }) });
  await expect(run.getByText("Waiting", { exact: true })).toBeVisible();
  await expect(run.getByText("E2E Mac")).toBeVisible();
  await expect(run.getByText(/^received /)).toBeVisible();

  // The program took the prompt and works: its steps come one update at a time.
  await agent.as(
    "do",
    "session.update",
    JSON.stringify({ id, state: "running", add_steps: [{ tool: "Read", text: "Read the boss's code" }] }),
  );
  await expect(run.getByText("Working", { exact: true })).toBeVisible();
  await run.getByRole("button", { name: "Show what Make the boss harder did" }).click();
  await expect(run.getByText("Read the boss's code")).toBeVisible();
  await agent.as(
    "do",
    "session.update",
    JSON.stringify({ id, add_steps: [{ tool: "Edit", text: "Raise its health" }] }),
  );
  await expect(run.getByText("Raise its health")).toBeVisible();
  // The agent's own words on the way, and commands that say nothing folded into one line.
  await agent.as(
    "do",
    "session.update",
    JSON.stringify({ id, add_steps: [{ text: "I'll run the tests." }, { tool: "shell" }, { tool: "shell" }] }),
  );
  await expect(run.getByText("I'll run the tests.")).toBeVisible();
  await expect(run.getByText("Ran 2 commands")).toBeVisible();
  await expect(run.getByRole("heading", { name: "What it did" })).toBeVisible();

  // A stop ends the run at once, and says who stopped it.
  await run.getByRole("button", { name: `Stop @${agent.handle}'s run on ${key}` }).click();
  await expect(run.getByText("Stopped", { exact: true })).toBeVisible();
  await expect(run.getByText(/^Stopped by /)).toBeVisible();
  await expect(run.getByRole("button", { name: /^Stop/ })).toHaveCount(0);
  const sessions = await page.request.get(`/api/v1/w/${WORKSPACE.slug}/list/sessions?task=${key}`);
  const { sessions: rows } = (await sessions.json()) as { sessions: { id: string; stop_requested_at?: number }[] };
  expect(rows.find((row) => row.id === id)?.stop_requested_at).toBeGreaterThan(0);
});
