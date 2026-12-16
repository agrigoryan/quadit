// The menu-bar panel: what waits on the person, per workspace a window
// shows, answered from the panel by the workspace's own page; the runs open
// now, with Stop; the agents; New task and Open Quadit.

import { randomUUID } from "node:crypto";
import { expect, test } from "./desktop";
import { AGENT, firstDecision, newTask, OWNER, quadit, type Run } from "./run";

test.afterEach(async ({ run }) => {
  await quadit(run, ["do", "notification.read", JSON.stringify({ all: true })]);
});

test("the panel lists a decision waiting on the person and answers it", async ({ desktop, run }) => {
  const { key } = await newTask(run, "Pick a database");
  await quadit(
    run,
    ["ask", key, "Which database?", "option=SQLite", "option=Postgres", `ask=@${OWNER.handle}`],
    run.agentToken,
  );
  await desktop.addServer(run.server);
  await desktop.signedIn(run.server);

  await desktop.chooseMenuItem("panel");
  const panel = await desktop.appPage("panel.html");
  await expect(panel.getByRole("heading", { name: /E2E/ })).toBeVisible();
  const question = panel.getByRole("listitem").filter({ hasText: "Which database?" });
  await expect(question).toBeVisible();
  await expect(panel.getByRole("heading", { name: "Agents" })).toBeVisible();
  await expect(panel.getByRole("button", { name: /Coder @coder/ })).toBeVisible();

  await question.getByRole("button", { name: /Postgres/ }).click();
  await expect
    .poll(() => firstDecision(run, key))
    .toMatchObject({ state: "picked", picked_label: "Postgres", decided_by: `@${OWNER.handle}` });
  // Answered, it leaves the panel once the page publishes again.
  await expect(question).toBeHidden();
});

test("a server whose window shows no workspace is listed with a way to open it", async ({ desktop, run }) => {
  await desktop.addServer(run.server, "Work");
  await desktop.hide(run.server);
  await desktop.chooseMenuItem("panel");
  const panel = await desktop.appPage("panel.html");
  // The server's own Open, by its name: the panel also ends with Open Quadit.
  await expect(panel.getByRole("button", { name: "Open Work" })).toBeVisible();
});

test("the panel says first what waits on the person: a task that waits on them, with who waits", async ({
  desktop,
  run,
}) => {
  const { key } = await newTask(run, "Check the new level graphics");
  await quadit(run, [
    "do",
    "task.update",
    JSON.stringify({ id: key, assignee: `@${AGENT.handle}`, waiting_on: `@${OWNER.handle}` }),
  ]);
  await desktop.addServer(run.server);
  await desktop.signedIn(run.server);
  await desktop.chooseMenuItem("panel");
  const panel = await desktop.appPage("panel.html");
  // The task is the agent's, so its run is listed lower down too: this is the item that waits.
  const task = panel
    .getByRole("listitem")
    .filter({ hasText: `${key} Check the new level graphics` })
    .filter({ hasText: `@${AGENT.handle} waits on you` });
  await expect(task).toBeVisible({ timeout: 20_000 });
  // It is the first thing under the workspace's name.
  await expect(panel.getByRole("heading", { level: 3 }).first()).toHaveText("Waiting on you");
  await expect(panel.getByText("Nothing waits on you.")).toBeHidden();
  // The menu bar's number and the Dock say it too.
  await expect.poll(() => desktop.badge()).toBeGreaterThanOrEqual(1);
  // Done with it: nothing waits.
  await quadit(run, ["do", "task.update", JSON.stringify({ id: key, waiting_on: "" })]);
  await expect(task).toBeHidden({ timeout: 20_000 });
});

/** Sends one call of a computer's (or the owner's) to the run's server and gives its answer. */
async function api(run: Run, token: string, method: string, path: string, body?: unknown): Promise<unknown> {
  const res = await fetch(`${run.direct}/api/v1/w/e2e${path}`, {
    method,
    headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`);
  return res.json();
}

test("the panel lists a run open now, and Stop asks it to stop through the workspace's page", async ({
  desktop,
  run,
}) => {
  const { project, key } = await newTask(run, "Make the boss harder");
  // The owner's computer, with the agent's program signed in and the project's folder.
  const { token } = (await api(run, run.token, "POST", "/runners", { name: "E2E Mac" })) as { token: string };
  await api(run, token, "PUT", "/runner", {
    machine_id: randomUUID().replaceAll("-", "").slice(0, 16),
    version: "0.13.0",
    programs: [{ program: AGENT.program, version: "2.1.347", signed_in: true }],
  });
  await api(run, token, "PUT", `/runner/folders/${project}`, { label: "~/devel/game", mode: "in_place" });
  // Assigned, the agent's run is asked for; the computer takes it and the program takes the prompt.
  await quadit(run, ["do", "task.update", JSON.stringify({ id: key, assignee: `@${AGENT.handle}` })]);
  const { claim } = (await api(run, token, "POST", "/runner/claim?wait=10")) as {
    claim: { run: { id: string; claim_id: string } } | null;
  };
  if (!claim) throw new Error("the computer took no run");
  const { id, claim_id } = claim.run;
  await api(run, token, "POST", `/runner/runs/${id}/accept`, {
    id: randomUUID(),
    claim_id,
    program_session: randomUUID(),
  });

  await desktop.addServer(run.server);
  await desktop.signedIn(run.server);
  await desktop.chooseMenuItem("panel");
  const panel = await desktop.appPage("panel.html");
  await expect(panel.getByRole("heading", { name: "Working now" })).toBeVisible({ timeout: 20_000 });
  const row = panel.getByRole("listitem").filter({ hasText: `@${AGENT.handle} ${key} Make the boss harder` });
  await expect(row.getByText(/^Working, for \d+m$/)).toBeVisible();
  await row.getByRole("button", { name: `Stop @${AGENT.handle} on ${key}` }).click();
  // The computer hears it is asked to stop.
  await expect
    .poll(async () => {
      const watched = (await api(run, token, "GET", `/runner/runs/${id}/watch?wait=0&claim_id=${claim_id}`)) as {
        stop: boolean;
      };
      return watched.stop;
    })
    .toBe(true);
});

test("the panel ends with New task and Open Quadit, and sizes itself to what it shows", async ({ desktop, run }) => {
  await desktop.addServer(run.server);
  await desktop.signedIn(run.server);
  await desktop.chooseMenuItem("panel");
  const panel = await desktop.appPage("panel.html");
  await expect(panel.getByRole("button", { name: "New task" })).toBeVisible();
  await expect(panel.getByRole("button", { name: "Open Quadit" })).toBeVisible();
  // No empty area under the footer: the window is as tall as its page (up to its most).
  const sizes = await panel.evaluate(() => ({
    window: window.innerHeight,
    page: Math.ceil(document.getElementById("panel")?.getBoundingClientRect().height ?? 0) + 2,
  }));
  expect(Math.abs(sizes.window - Math.min(Math.max(sizes.page, 120), 620))).toBeLessThanOrEqual(2);
});
