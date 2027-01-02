// A run's transcript, as the server reads it from the stand-in program
// playing Claude Code (agents.ts, standin.ts): it shows live in the run's
// block, through a reload, folded per stretch, and once ended is read again
// in pages; Stop and then Force stop end a run. Its words show as they are
// said, its thinking as it thinks, and its plan as a card its line follows.
// Each state is held by a gate the test lets go of once it saw it.

import { randomUUID } from "node:crypto";
import type { Page } from "@playwright/test";
import { expect, test } from "./agents";
import { OWNER, WORKSPACE } from "./run";
import { claude, moved, planned, type Step } from "./standin";

/** A run's block in the task's timeline, by its agent and what started it. */
const runBlock = (page: Page, handle: string, title: string) =>
  page.getByRole("article", { name: `@${handle}'s work: ${title}` });

test.describe.configure({ timeout: 150_000 });

test("a working run's transcript shows live in its block, folded per stretch, read in pages once ended, and Force stop ends the next one", async ({
  page,
  agents,
  project,
  handle,
}) => {
  const gate = randomUUID();
  const notes: Step[] = Array.from({ length: 240 }, (_, i) => claude.text(`note-${i}`, `Note ${5 + i}.`));
  const sonnet = { model: "claude-sonnet-4-5", input: 12_300, output: 4100 };
  await agents.play(
    [
      claude.init(sonnet.model),
      claude.text("m1", "I'll run the **tests** first."),
      claude.call("m2", "Bash", "toolu_1", { command: "go test ./...", description: "Run the tests" }),
      agents.gate(gate),
      claude.result("toolu_1", "ok  game  0.4s", { stdout: "ok  game  0.4s", stderr: "", interrupted: false }),
      claude.call("m3", "Edit", "toolu_2", {
        file_path: "{folder}/boss.go",
        old_string: "hp := 10",
        new_string: "hp := 20",
      }),
      { touch: "boss.go" },
      claude.result("toolu_2", "The file boss.go has been updated.", {
        filePath: "boss.go",
        structuredPatch: [{ oldStart: 1, oldLines: 1, newStart: 1, newLines: 1, lines: ["-hp := 10", "+hp := 20"] }],
      }),
      claude.call("m4", "Bash", "toolu_3", { command: "go vet ./..." }),
      claude.result("toolu_3", "Exit code 1\nvet: boss.go:3", undefined, true),
      ...notes,
      claude.text("m-last", "The boss hits harder now.", sonnet),
      ...claude.done("The boss hits harder now.", {
        [sonnet.model]: {
          inputTokens: sonnet.input,
          outputTokens: sonnet.output,
          cacheReadInputTokens: 0,
          cacheCreationInputTokens: 0,
          contextWindow: 200_000,
        },
      }),
    ],
    // The next run passes Stop's interrupt over: only Force stop ends it.
    [claude.init(), { ignore: "SIGINT" }, claude.text("m1", "Once more, then."), { until_signal: ["{}"] }],
  );
  const key = await project.newTask("Make the boss smarter", `assignee=@${handle}`);
  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  const block = runBlock(page, handle, `${OWNER.name} assigned it`);

  // The agent's words as it says them; the command that runs is named on its stretch's line.
  await expect(block.getByText("tests", { exact: true })).toBeVisible({ timeout: 30_000 });
  await expect(block.getByText("go test ./...")).toBeVisible();
  // Loaded again while it works, the page reads it from the start and follows on.
  await page.reload();
  await expect(block.getByText("tests", { exact: true })).toBeVisible();
  await expect(block.getByText("go test ./...")).toBeVisible();
  await agents.release(gate);

  // It ends with its last words, said once; its work is folded into one line that opens, a failed call
  // the agent got past among it.
  await expect(block.getByText("Done", { exact: true })).toBeVisible({ timeout: 30_000 });
  await expect(page.getByText("The boss hits harder now.")).toHaveCount(1);
  await expect(block.getByText("Note 244.", { exact: true })).toBeVisible();
  await expect(block.getByText("vet: boss.go:3")).toHaveCount(0);
  await block.getByRole("button", { name: /^Ran 2 commands and edited a file.*1 failed/ }).click();
  await block.getByRole("button", { name: /go vet/ }).click();
  await expect(block.getByText("vet: boss.go:3")).toBeVisible();
  await block.getByRole("button", { name: /boss\.go/ }).click();
  await expect(block.getByLabel("Changes to boss.go").getByText("+hp := 20")).toBeVisible();
  await expect(block.getByRole("region", { name: "Changed a file" })).toBeVisible();
  await block.getByRole("button", { name: "Details" }).click();
  await expect(block.getByText(sonnet.model)).toBeVisible();
  await expect(block.getByRole("meter", { name: "Context" })).toBeVisible();

  // Opened again later, an ended run's transcript is read once, in two pages (200 items each at most),
  // newest first; the earliest words come with "Show earlier", folded the same way.
  const secondPage = page.waitForResponse((res) => /\/items\?after=[1-9]/.test(res.url()));
  await page.reload();
  const did = block.getByRole("button", { name: /^Ran 2 commands and edited a file.*failed$/ });
  await expect(did).toHaveAttribute("aria-expanded", "false");
  await did.click();
  expect(((await (await secondPage).json()) as { more: boolean }).more).toBe(false);
  await expect(block.getByText("Note 244.", { exact: true })).toBeVisible();
  await expect(page.getByText("The boss hits harder now.")).toHaveCount(1);
  const earlier = block.getByRole("button", { name: /^Show earlier/ });
  while (await earlier.count()) await earlier.click();
  await expect(block.getByText("tests", { exact: true })).toBeVisible();
  await expect(block.getByText("Note 5.", { exact: true })).toBeVisible();
  await expect(block.getByText("1 failed", { exact: true })).toBeVisible();

  // The next run: Stop, which the program passes over, then Force stop with its confirm.
  await page.getByRole("textbox", { name: "New comment" }).fill(`@${handle} once more`);
  await page.getByRole("button", { name: "Send", exact: true }).click();
  const second = runBlock(page, handle, `${OWNER.name} mentioned it`);
  // Its first words: its program runs, and is there to pass a stop over.
  await expect(second.getByText("Once more, then.")).toBeVisible({ timeout: 30_000 });
  await second.getByRole("button", { name: `Stop @${handle} on ${key}` }).click();
  await expect(second.getByRole("button", { name: "Stopping…" })).toBeDisabled();
  await expect.poll(async () => (await agents.starts()).some((s) => s.signal === "interrupt")).toBe(true);
  await second.getByRole("button", { name: "Force stop" }).click();
  await page
    .getByRole("dialog", { name: `Force stop @${handle}?` })
    .getByRole("button", { name: "Force stop" })
    .click();
  await expect(second.getByText(`Force stopped by ${OWNER.name}.`)).toBeVisible({ timeout: 30_000 });
});

test("a run's words show as they are said, its thinking as it thinks, and its plan as a card its line follows", async ({
  page,
  agents,
  project,
  handle,
}) => {
  const gate = (n: number) => `${gates}-${n}`;
  const gates = randomUUID();
  await agents.play([
    claude.init(),
    // A first thought, whole: the turn is the model's. Then another, begun and not yet ended.
    claude.thought("m0", 500),
    ...claude.begin("m1", "thinking"),
    agents.gate(gate(1)),
    claude.thought("m1", 6000),
    // The plan, made and moved on three times.
    ...planned(["Read the boss", "Tune it", "Test it"]),
    ...moved(1, "in_progress", "u1"),
    agents.gate(gate(2)),
    ...moved(1, "completed", "u2"),
    ...moved(2, "in_progress", "u3"),
    agents.gate(gate(3)),
    ...moved(2, "completed", "u4"),
    ...moved(3, "in_progress", "u5"),
    agents.gate(gate(4)),
    // Words as they are said, then whole.
    ...claude.begin("m5", "text"),
    claude.says("The boss now has **two pha"),
    agents.gate(gate(5)),
    claude.says("ses**, and the sec"),
    agents.gate(gate(6)),
    claude.text("m5", "The boss now has **two phases**, and the second is faster."),
    agents.gate(gate(7)),
    // More words begun, and the session ends before they are whole.
    ...claude.begin("m6", "text"),
    claude.says("One more thing: the arena"),
    agents.gate(gate(8)),
    ...claude.done("The boss is ready."),
  ]);
  const key = await project.newTask("Plan the boss fight", `assignee=@${handle}`);
  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  const block = runBlock(page, handle, `${OWNER.name} assigned it`);

  // Thinking, and nothing else yet: the line says so, and the row counts the time.
  await expect(block.getByText("Thinking", { exact: true })).toBeVisible({ timeout: 30_000 });
  await expect(block.getByText(/^Thinking…/)).toBeVisible();
  await agents.release(gate(1));

  // The plan, rewritten in place three times; the line names the entry in progress.
  const plan = block.getByRole("region", { name: "Plan" });
  await expect(plan.getByText("0 of 3 done")).toBeVisible();
  await expect(block.getByText("Now: Read the boss")).toBeVisible();
  await expect(block.getByText("Working", { exact: true })).toBeVisible();
  await agents.release(gate(2));
  await expect(block.getByText("Now: Tune it")).toBeVisible();
  await agents.release(gate(3));
  await expect(plan.getByText("2 of 3 done", { exact: true }).first()).toBeVisible();
  await expect(block.getByText("Now: Test it")).toBeVisible();
  await expect(block.getByRole("region", { name: "Plan" })).toHaveCount(1);
  await agents.release(gate(4));

  // Words as they are said: one block that grows, Markdown as far as it goes, then whole.
  await expect(block.locator("strong", { hasText: "two pha" })).toBeVisible();
  await expect(block.locator("[aria-busy]")).toBeVisible();
  await agents.release(gate(5));
  await expect(block.getByText(/and the sec/)).toBeVisible();
  await agents.release(gate(6));
  await expect(block.getByText(/and the second is faster\./)).toBeVisible();
  await expect(block.locator("[aria-busy]")).toHaveCount(0);
  await expect(block.getByText(/^The boss now has/)).toHaveCount(1);
  await agents.release(gate(7));

  // Ended with an entry still in progress and words still being said: the plan stays as it ended,
  // the line names no entry, and nothing is still being written.
  await expect(block.locator("[aria-busy]")).toBeVisible();
  await agents.release(gate(8));
  await expect(block.getByText("Done", { exact: true })).toBeVisible({ timeout: 30_000 });
  await expect(block.getByText(/^Now:/)).toHaveCount(0);
  await expect(block.locator("[aria-busy]")).toHaveCount(0);
  await expect(block.getByText(/^One more thing: the arena/)).toBeVisible();
  await expect(plan.getByText("2 of 3 done", { exact: true }).first()).toBeVisible();
  await expect(plan.getByRole("listitem").filter({ hasText: "Test it" })).toHaveText("In progress: Test it");
});
