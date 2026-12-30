// An agent's own page, driven by a server whose agents run the stand-in
// program (agents.ts): the question an agent asks of the person is on it in
// full; asking back is answered under the question, which stays open; the
// answer sends the agent on; and what it works on, what waits and what it
// finished are each in their part. The sidebar's mark of the agent follows.

import { randomUUID } from "node:crypto";
import { expect, test } from "./agents";
import { OWNER, WORKSPACE } from "./run";
import { claude, claudeSays } from "./standin";

test.describe.configure({ timeout: 120_000 });

test("a question is asked back about and answered on the agent's page, and the agent goes on", async ({
  page,
  agents,
  project,
  handle,
}) => {
  const [answering, working] = [randomUUID(), randomUUID()];
  await agents.play(
    claudeSays("Looking at the boss.", "I asked which boss to draw.", {
      quadit: ["ask", "{key}", "Which boss?", "option=The dragon", "option=The giant", `ask=@${OWNER.handle}`],
    }),
    claudeSays("Measuring.", "The giant is 40 tiles tall.", agents.gate(answering)),
    [
      claude.init(),
      claude.text("m1", "Drawing the giant."),
      agents.gate(working),
      ...claude.done("The giant is drawn.\n\nIts club is separate."),
    ],
  );
  const key = await project.newTask("Draw the boss", `assignee=@${handle}`);
  await page.goto(`/${WORKSPACE.slug}/agents/${handle}`);
  const part = (name: string) => page.getByRole("region", { name, exact: true });
  const row = page.getByRole("link", { name: `Runs ${handle}` });

  // The question, in full, first on the page; the sidebar says one waits.
  const question = part("Needs you").getByRole("article", { name: "Which boss?" });
  await expect(question.getByRole("article", { name: "The giant" })).toBeVisible({ timeout: 30_000 });
  await expect(part("Needs you").getByRole("link", { name: "Draw the boss" })).toBeVisible();
  await expect(row.getByRole("img", { name: "Needs you" })).toBeVisible();
  await expect(part("Working now")).toContainText("Not working on anything right now.", { timeout: 30_000 });

  // Asked back: the agent answers under the question, which still waits.
  await question.getByRole("button", { name: "Ask back" }).click();
  await question.getByRole("textbox", { name: /The question stays open/ }).fill("How tall is the giant?");
  await question.getByRole("button", { name: "Send comment" }).click();
  await expect(question.getByText(`@${handle} is answering…`)).toBeVisible({ timeout: 30_000 });
  await agents.release(answering);
  await expect(question.getByText("The giant is 40 tiles tall.")).toBeVisible({ timeout: 30_000 });
  await expect(question.getByText(`@${handle} is answering…`)).toHaveCount(0);
  await expect(question.getByText("Your answer is needed")).toBeVisible();

  // The same on the task, said once: under the question, and a line that leads there from the run.
  await part("Needs you").getByRole("link", { name: "Draw the boss" }).click();
  const activity = page.getByRole("region", { name: "Activity" });
  await expect(activity.getByText("The giant is 40 tiles tall.")).toHaveCount(1);
  await expect(activity.getByText("Replied under its question: “Which boss?”")).toBeVisible();
  await page.goto(`/${WORKSPACE.slug}/agents/${handle}`);

  // Answered here: nothing waits any more, and the agent goes on.
  await question
    .getByRole("article", { name: "The giant" })
    .getByRole("button", { name: "This one", exact: true })
    .click();
  await expect(part("Needs you")).toHaveCount(0);
  await expect(part("Working now").getByRole("link", { name: "Draw the boss" })).toBeVisible({ timeout: 30_000 });
  await expect(part("Working now")).toContainText("Drawing the giant.");
  await expect(part("Working now").getByRole("button", { name: /Stop/ })).toBeVisible();
  await expect(row.getByRole("img", { name: "Working" })).toBeVisible();

  await agents.release(working);
  await expect(part("Recently finished").getByRole("listitem")).toContainText("The giant is drawn.", {
    timeout: 30_000,
  });
  await expect(part("Recently finished")).not.toContainText("Its club is separate.");
  await expect(row.getByRole("img")).toHaveCount(0);

  // All its tasks: the project's Tasks, kept to it.
  await part("All its tasks").getByRole("link").click();
  await expect(page).toHaveURL(new RegExp(`/p/${project.key}/tasks\\?assignee=(@|%40)${handle}$`));
  await expect(page.getByText("Draw the boss")).toBeVisible();
  expect((await agents.starts()).filter((s) => s.argv)).toHaveLength(3);
  expect(key).toContain(project.key);
});

test("a task handed back is sent back, then found good and marked done, on the agent's page", async ({
  page,
  agents,
  project,
  handle,
}) => {
  await agents.play(
    claudeSays("Drawing.", "Done.", { quadit: ["comment", "{key}", "The map has two islands.", "kind=result"] }),
    claudeSays("Again.", "Done.", { quadit: ["comment", "{key}", "The map has three islands.", "kind=result"] }),
  );
  const key = await project.newTask("Draw the map", `assignee=@${handle}`);
  await page.goto(`/${WORKSPACE.slug}/agents/${handle}`);
  const needs = page.getByRole("region", { name: "Needs you", exact: true });
  const mark = page.getByRole("link", { name: `Runs ${handle}` }).getByRole("img", { name: "Needs you" });
  await expect(needs.getByText("The map has two islands.")).toBeVisible({ timeout: 30_000 });
  await expect(mark).toBeVisible();

  await needs.getByRole("button", { name: "Reply" }).click();
  await needs.getByRole("textbox", { name: `Tell @${handle} what to change…` }).fill("Add a third island.");
  await needs.getByRole("button", { name: "Send back" }).click();
  await expect(needs.getByText("The map has three islands.")).toBeVisible({ timeout: 30_000 });
  expect((await agents.starts()).filter((s) => s.argv).at(-1)?.stdin).toContain("Add a third island.");

  await needs.getByRole("button", { name: "Looks good" }).click();
  await expect(mark).toHaveCount(0);
  await needs.getByRole("button", { name: `Mark ${key} done` }).click();
  await expect(needs).toHaveCount(0);
  await expect
    .poll(async () => (JSON.parse(await agents.cli("--json", "show", key)) as { task: { status: string } }).task.status)
    .toBe("Done");
});

test("what is queued says why it waits", async ({ page, agents, project, handle }) => {
  await agents.play(claudeSays("Working.", "Done."));
  const first = await project.newTask("Draw the map");
  await project.newTask("Draw the towns", `assignee=@${handle}`, `blocked_by=${first}`);
  await page.goto(`/${WORKSPACE.slug}/agents/${handle}`);
  const next = page.getByRole("region", { name: "Up next" });
  await expect(next.getByRole("link", { name: "Draw the towns" })).toBeVisible({ timeout: 30_000 });
  await expect(next).toContainText(first);
});
