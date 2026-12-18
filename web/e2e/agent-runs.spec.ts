// An agent's runs on a task's page: a reply's box in a thread says what the
// reply would start.
//
// The specs that drove a run through a stand-in computer (claim, accept,
// items, end, watch) went with the computers: the server runs the agents
// itself (runners design v3.2). They come back once the server can start a
// stand-in program in place of a real one.

import { randomUUID } from "node:crypto";
import { expect, test, type Quadit } from "./quadit";
import { WORKSPACE } from "./run";

/** A new agent that runs Claude Code; gives its handle. */
async function newAgent(owner: Quadit): Promise<string> {
  const handle = `runs-${randomUUID().slice(0, 6)}`;
  await owner.cli("do", "agent.create", JSON.stringify({ name: `Runs ${handle}`, handle, program: "claude" }));
  return handle;
}

test("a reply's box in a thread says what the reply would start", async ({ page, project, quadit: owner }) => {
  const handle = await newAgent(owner);
  const key = await project.newTask("Paint the castle");
  await owner.cli("do", "message.create", JSON.stringify({ task: key, body: "Which colour for the walls?" }));

  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  const thread = page.getByRole("article").filter({ hasText: "Which colour for the walls?" });
  await thread.getByRole("button", { name: "Reply" }).click();
  await thread.getByRole("textbox", { name: "Reply…" }).fill(`@${handle} grey, please`);
  // Whether it starts or waits is the server's agents' and the project's source's; either way the box says so.
  await expect(thread.getByText(new RegExp(`^@${handle} (starts when you send this|won't start yet)`))).toBeVisible();
});
