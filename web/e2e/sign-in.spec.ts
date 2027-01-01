// A new install's way to a working agent: the programs shown with who is
// signed in, one signed in with its button (the stand-in's own sign-in,
// which waits for a file as a program waits for its person's browser), and
// the work that waited for it started by itself. Then the other setup:
// picked, looked at again, and the next run without what a clean one has.

import { existsSync } from "node:fs";
import { writeFile } from "node:fs/promises";
import { join } from "node:path";
import { expect, test } from "./agents";
import { WORKSPACE } from "./run";
import { claudeSays } from "./standin";

test.use({
  standInEnv: { FAKEAGENT_SIGNIN: "{dir}/signed-in-{program}", FAKEAGENT_BROWSER: "{dir}/browser-{program}" },
});

test("a program is signed in with a button, and the work that waited starts", async ({
  agents,
  project,
  handle,
  page,
}) => {
  await agents.play(claudeSays("Drawn.", "The boss is drawn."));
  const key = await project.newTask("Draw the boss", `assignee=@${handle}`);

  await page.goto(`/${WORKSPACE.slug}/my-work`);
  const first = page.getByRole("region", { name: "Get your agents ready" });
  await expect(first.getByText("Not signed in")).toHaveCount(3);

  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  await expect(page.getByText(/is not signed in where Quadit runs agents/)).toBeVisible();

  await page.goto(`/${WORKSPACE.slug}/settings/agents/${handle}`);
  const notice = page.getByRole("region", { name: "Not ready to work" });
  await expect(notice).toBeVisible();
  await notice.getByRole("button", { name: "Sign in to Claude Code" }).click();
  await expect(notice.getByText(/^Finish signing in in your browser/)).toBeVisible();
  await expect.poll(() => existsSync(join(agents.dir, "browser-claude.waiting"))).toBe(true);
  await writeFile(join(agents.dir, "browser-claude"), "");
  await expect(notice).toBeHidden();

  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  await expect(page.getByText("The boss is drawn.").first()).toBeVisible();
  const clean = (await agents.starts()).at(-1);
  expect(clean?.argv).toContain("--setting-sources");

  await page.goto("/admin/agents");
  const setup = page.getByRole("radiogroup", { name: "How agents are set up" });
  await expect(setup.getByRole("radio", { name: "Clean setup" })).toBeChecked();
  await setup.getByRole("radio", { name: "My own setup" }).click();
  await expect(setup.getByRole("radio", { name: "My own setup" })).toBeChecked();
  await agents.cli("comment", key, `@${handle} now his hat`);
  await expect.poll(async () => (await agents.starts()).filter((s) => s.argv?.includes("-p")).length).toBe(2);
  const own = (await agents.starts()).filter((s) => s.argv?.includes("-p")).at(-1);
  expect(own?.argv).not.toContain("--setting-sources");
});
