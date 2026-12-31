// A goal from its proposal to its report, on a server that runs the agents
// itself with the stand-in program (agents.ts): the project is set to agree
// on promises, the chat's agent proposes them on a card, a person asks for
// changes and then approves, a task keeps them, and once it is merged every
// promise is checked again and the chat shows what that found.

import { type AgentsServer, expect, test } from "./agents";
import { chatOf, WORKSPACE } from "./run";
import { claudeSays, type Step } from "./standin";

// A run takes the server's beat to start, a merge another and the check of the whole one more.
test.describe.configure({ timeout: 180_000 });
test.use({ source: { mode: "worktree", merge: "auto", push: "never" } });

const proposes = (reply: string, ...promises: string[]): Step[] =>
  claudeSays("Let me look.", reply, {
    quadit: ["goal", "{key}", "Coin level", ...promises.map((p) => `promise=${p}`), "left_out=Music"],
  });

async function inChat(agents: AgentsServer, chat: string, handle: string, body: string) {
  await agents.cli("do", "chat.set_agent", JSON.stringify({ id: chat, agent: `@${handle}` }));
  await agents.cli("do", "message.create", JSON.stringify({ chat, body }));
}

test("larger work starts with promises a person approves, and ends with each one checked", async ({
  page,
  agents,
  project,
  handle,
}) => {
  await page.goto(`/${WORKSPACE.slug}/settings/projects/${project.key}`);
  await page.getByRole("switch", { name: /Agree on promises before larger work/ }).click();
  await expect(page.getByRole("switch", { name: /Agree on promises before larger work/ })).toBeChecked();

  const checks: Step[] = claudeSays(
    "Trying it.",
    "Checked.",
    { quadit: ["goal", "check", "P1", "pass", "Counted 3 coins."] },
    { quadit: ["goal", "check", "P2", "fail", "The count stays at 0."] },
    { quadit: ["update", "{key}", "status=done"] },
  );
  await agents.play(
    proposes("Here is what I would deliver.", "The coins are in the level::Test"),
    proposes("With a count now.", "The coins are in the level::Test", "Their count is shown::Tryout"),
    claudeSays("On it.", "One task does it.", {
      quadit: ["new", project.key, "Add the coins", "epic=Coin level", "promises=1,2", `assignee=@${handle}`],
    }),
    claudeSays(
      "On it.",
      "The coins are in.",
      { git: ["config", "alias.put", "!echo 3 > coins.txt && git add coins.txt"] },
      { git: ["put"] },
      { git: ["commit", "-q", "-m", "Add the coins"] },
      { quadit: ["update", "{key}", "status=done"] },
    ),
    // The chat hears that the task is done while its run still ends.
    claudeSays("It is done.", "It is in.", { sleep_ms: 3000 }, { quadit: ["task", "merge", `${project.key}-1`] }),
    checks,
    claudeSays("Reading what the check found.", "The coin level is nearly ready."),
  );

  const chat = await chatOf(page, project.key);
  await inChat(agents, chat, handle, "Add a coin level");
  await page.goto(`/${WORKSPACE.slug}/chat/${chat}`);
  const card = page.getByRole("article", { name: "Approve the goal “Coin level”?" });
  await expect(card.getByRole("list", { name: "Promises" }).getByRole("listitem")).toHaveCount(1, { timeout: 45_000 });
  await expect(card.getByText("Music")).toBeVisible();
  await expect(card.getByRole("checkbox", { name: "Review each change before merging" })).not.toBeChecked();
  await card.getByRole("button", { name: "Ask for changes" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("textbox").fill("Show how many there are");
  await dialog.getByRole("button", { name: "Ask for changes" }).click();

  const second = card.filter({ hasText: "Their count is shown" });
  await expect(second).toBeVisible({ timeout: 45_000 });
  await second.getByRole("button", { name: "Approve", exact: true }).click();

  const report = page.getByRole("region", { name: "Coin level" });
  await expect(report.getByText("1 of 2 proven")).toBeVisible({ timeout: 120_000 });
  await expect(report.getByText("The count stays at 0.")).toBeVisible();

  await report.getByRole("link", { name: "Coin level" }).click();
  const promises = page.getByRole("region", { name: "Promises" });
  await expect(promises.getByText(/1 of 2 proven · approved by you/)).toBeVisible();
  await expect(promises.getByText("Counted 3 coins.")).toBeVisible();
  await expect(promises.getByText("Broken", { exact: true })).toBeVisible();
  await expect(promises.getByRole("button", { name: "Check again" })).toBeVisible();
});
