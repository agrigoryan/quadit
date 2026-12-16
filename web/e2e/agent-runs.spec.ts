// An agent's runs on a task's page. A person with no computer who addresses
// an agent is told it won't start yet and why, and the queued run says the
// same. A stand-in computer then drives a run through the routes a real one
// calls (claim, accept, steps, end, watch): the run's line follows it in
// words, the reply it ends with is marked and leads back to it, the comment
// box says where the next one would start, and Stop stops one that works.

import { randomUUID } from "node:crypto";
import type { APIRequestContext, Page } from "@playwright/test";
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
  page
    .getByRole("listitem")
    .filter({
      has: page
        .getByRole("button", { name: `Show the run: ${title}` })
        .or(page.getByRole("button", { name: `Hide the run: ${title}` })),
    });

/**
 * A computer of the signed-in person's, made and registered as the app on
 * it would: Claude Code found and signed in, a folder for the project. It
 * calls the routes a computer calls, with its own token.
 */
async function standInComputer(request: APIRequestContext, name: string, projectKey: string) {
  const made = await request.post(`${API}/runners`, { data: { name }, headers: fromOwnPage(currentRun().url) });
  expect(made.status()).toBe(201);
  const { token } = (await made.json()) as { token: string };
  const headers = { Authorization: `Bearer ${token}` };
  const call = async (method: "GET" | "POST" | "PUT", path: string, data?: unknown) => {
    const res = await request.fetch(`${API}${path}`, { method, data, headers });
    expect(res.ok(), `${method} ${path}: ${await res.text()}`).toBe(true);
    return (await res.json()) as Record<string, unknown>;
  };
  await call("PUT", "/runner", {
    machine_id: randomUUID().replaceAll("-", "").slice(0, 16),
    version: "0.13.0",
    programs: [{ program: "claude", version: "2.1.3", signed_in: true }],
  });
  await call("PUT", `/runner/folders/${projectKey}`, { label: "~/devel/game", mode: "in_place" });

  return {
    /** Takes the next run it may take, at once; the run's reports name the claim. */
    async claim() {
      const { claim } = (await call("POST", "/runner/claim?wait=0")) as {
        claim: { run: { id: string; claim_id: string } } | null;
      };
      expect(claim).not.toBeNull();
      const { id, claim_id } = claim?.run ?? { id: "", claim_id: "" };
      const runs = `/runner/runs/${id}`;
      const report = (what: string, more: Record<string, unknown>) =>
        call("POST", `${runs}/${what}`, { id: randomUUID(), claim_id, ...more });
      return {
        accept: () => report("accept", { program_session: randomUUID() }),
        steps: (...steps: { tool?: string; text?: string }[]) => report("steps", { steps }),
        end: (state: string, final?: string) => report("end", { state, ...(final ? { final } : {}) }),
        watch: () => call("GET", `${runs}/watch?claim_id=${claim_id}&wait=0`),
      };
    },
  };
}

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
  await expect(first.getByText(`${computer} takes it next.`)).toBeVisible();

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
  await expect(page.getByText(`@${handle} starts on ${computer} when you send this.`)).toBeVisible();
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
