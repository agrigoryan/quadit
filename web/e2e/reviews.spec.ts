// Reviews before merging, on a server that runs the agents itself with the
// stand-in program (agents.ts): the project's setting is made in its
// General settings; another agent reviews a change, what it finds goes
// back to the builder, and the version that passed is merged; a small
// change goes in at once; a person merges without the review after being
// told what that leaves out.

import { execFile } from "node:child_process";
import { randomUUID } from "node:crypto";
import { promisify } from "node:util";
import type { Page } from "@playwright/test";
import { type AgentsServer, expect, test } from "./agents";
import { OWNER, WORKSPACE } from "./run";
import { claudeSays, type Step } from "./standin";

const exec = promisify(execFile);

// A run takes the server's beat to start, and a merge another.
test.describe.configure({ timeout: 180_000 });
test.use({ source: { mode: "worktree", merge: "auto", push: "never" } });

const block = (page: Page, handle: string, title: string) =>
  page.getByRole("article", { name: `@${handle}'s work: ${title}` });

/** The builder's work: a file of `lines` lines, committed, and its task called done. */
const builds = (file: string, lines: number, said: string): Step[] =>
  claudeSays(
    "On it.",
    said,
    { git: ["config", "alias.put", `!printf 'x\\n%.0s' $(seq ${lines}) > ${file} && git add ${file}`] },
    { git: ["put"] },
    { git: ["commit", "-q", "-m", `Add ${file}`] },
    { quadit: ["update", "{key}", "status=done"] },
  );

/** Another agent to review, and the project set to it in the app. */
async function reviewed(page: Page, agents: AgentsServer, project: string, rule: string): Promise<string> {
  const checker = `checks-${randomUUID().slice(0, 6)}`;
  await agents.cli(
    "do",
    "agent.create",
    JSON.stringify({ name: `Checks ${checker}`, handle: checker, program: "claude" }),
  );
  await page.goto(`/${WORKSPACE.slug}/settings/projects/${project}`);
  await page.getByLabel("Review before merging").selectOption({ label: rule });
  await page.getByRole("button", { name: "Reviewer" }).click();
  await page.getByRole("option", { name: new RegExp(`Checks ${checker}`) }).click();
  await expect(page.getByRole("button", { name: "Reviewer" })).toContainText(`Checks ${checker}`);
  return checker;
}

test("a change goes to another agent first, back to the builder, and in once it passed", async ({
  page,
  agents,
  project,
  handle,
}) => {
  const checker = await reviewed(page, agents, project.key, "Every change");
  const gate = randomUUID();
  await agents.play(
    builds("coins.txt", 3, "The coins are in."),
    claudeSays("Trying it.", "Sent back.", agents.gate(`${gate}-1`), {
      quadit: [
        "review",
        "fix",
        "The coins are never counted.::Run it: it prints nothing.",
        "note=The old menu still says 2025.",
      ],
    }),
    [agents.gate(`${gate}-2`), ...builds("count.txt", 2, "They are counted now.")],
    claudeSays("Trying it again.", "Good.", { quadit: ["review", "pass", "Counted 3 coins."] }),
  );
  const key = await project.newTask("Add the coins", `assignee=@${handle}`);
  await page.goto(`/${WORKSPACE.slug}/task/${key}`);

  const row = page.getByRole("button", { name: /^Review:/ });
  await expect(row).toContainText("In review", { timeout: 45_000 });
  const first = block(page, checker, "Reviews the change").first();
  await expect(first.getByText("Working", { exact: true })).toBeVisible();
  await agents.release(`${gate}-1`);

  await expect(first.getByText("Needs a fix", { exact: true })).toBeVisible({ timeout: 45_000 });
  await expect(first.getByText("The coins are never counted.")).toBeVisible();
  const note = first.getByText("The old menu still says 2025.");
  await expect(note).toBeHidden();
  await first.getByRole("button", { name: "1 note, nothing to do" }).click();
  await expect(note).toBeVisible();
  await expect(row).toContainText("Needs a fix");
  await expect(block(page, handle, "Its change was sent back")).toBeVisible({ timeout: 45_000 });
  await agents.release(`${gate}-2`);

  const second = block(page, checker, "Reviews the change again");
  await expect(second.getByText("Passed", { exact: true })).toBeVisible({ timeout: 60_000 });
  await expect(second.getByText("Counted 3 coins.")).toBeVisible();
  const trees = page.getByRole("region", { name: "Branch" });
  await expect(trees.getByText(/^Merged into main/)).toBeVisible({ timeout: 45_000 });
  await expect(row).toContainText("Passed");
  const { stdout } = await exec("git", ["ls-tree", "--name-only", "main"], { cwd: project.repo });
  expect(stdout.split("\n")).toEqual(expect.arrayContaining(["coins.txt", "count.txt"]));
});

test("a small change goes in at once, and says why it was not reviewed", async ({ page, agents, project, handle }) => {
  await reviewed(page, agents, project.key, "Every change except small ones");
  await agents.play(builds("typo.txt", 6, "Fixed."));
  const key = await project.newTask("Fix a typo", `assignee=@${handle}`);
  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  const trees = page.getByRole("region", { name: "Branch" });
  await expect(trees.getByText(/^Merged into main/)).toBeVisible({ timeout: 60_000 });
  await expect(page.getByRole("button", { name: /^Review:/ })).toHaveAccessibleName(
    "Review: Not reviewed. Small change, 6 lines",
  );
});

test("a person merges without the review, told what that leaves out", async ({ page, agents, project, handle }) => {
  const checker = await reviewed(page, agents, project.key, "Every change");
  const gate = randomUUID();
  await agents.play(
    builds("boss.txt", 3, "The boss is in."),
    claudeSays("Trying it.", "Good.", agents.gate(gate), { quadit: ["review", "pass", "Fine."] }),
  );
  const key = await project.newTask("Add the boss", `assignee=@${handle}`);
  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  await expect(page.getByRole("button", { name: /^Review:/ })).toContainText("In review", {
    timeout: 45_000,
  });
  const trees = page.getByRole("region", { name: "Branch" });
  await trees.getByRole("button", { name: /^Merge quadit\// }).click();
  const dialog = page.getByRole("dialog", { name: `Merge ${key} without a review?` });
  await expect(dialog.getByText(`@${checker} hasn't finished`, { exact: false })).toBeVisible();
  await dialog.getByRole("button", { name: "Merge anyway" }).click();
  await expect(trees.getByText(/^Merged into main/)).toBeVisible({ timeout: 45_000 });
  await expect(trees.getByText(`asked by ${OWNER.name}`, { exact: false })).toBeVisible();
  await expect(page.getByRole("button", { name: /^Review:/ })).toHaveAccessibleName(
    "Review: Not reviewed. Merged without it",
  );
});
