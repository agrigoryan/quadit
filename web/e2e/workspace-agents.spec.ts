// Agents bound to their workspace (C19am): a workspace turned off holds its
// runs waiting with the workspace_off words; a workspace admin who is not an
// install admin is refused a project folder outside the workspace's roots and
// accepted inside them.

import { randomUUID } from "node:crypto";
import { mkdir } from "node:fs/promises";
import { join } from "node:path";
import { expect, test } from "./agents";
import { fromOwnPage, WORKSPACE } from "./run";
import { claudeSays } from "./standin";

const API = `/api/v1/w/${WORKSPACE.slug}`;

test("turning a workspace off holds its runs waiting with the words, and turning it on runs them", async ({
  agents,
  handle,
  page,
  project,
}) => {
  await agents.play(claudeSays("Finished once turned back on.", "Finished once turned back on."));

  // Turn agents off for this workspace through Settings → Agents.
  await page.goto(`/${WORKSPACE.slug}/settings/agents`);
  const toggle = page.getByRole("switch", { name: "Run agents in this workspace" });
  await expect(toggle).toBeChecked();
  await toggle.click();
  await expect(toggle).not.toBeChecked();

  try {
    const key = await project.newTask("Wait while workspace is off", `assignee=@${handle}`);
    await page.goto(`/${WORKSPACE.slug}/task/${key}`);
    const run = page.getByRole("article", { name: new RegExp(`^@${handle}'s work: `) });
    await expect(run.getByText("Waiting", { exact: true })).toBeVisible();
    await expect(
      run.getByText(
        "Agents are turned off in this workspace. Its admins turn them on in the workspace's settings, under Agents.",
      ),
    ).toBeVisible();

    // Turn agents back on and verify the waiting run finishes.
    await page.goto(`/${WORKSPACE.slug}/settings/agents`);
    await page.getByRole("switch", { name: "Run agents in this workspace" }).click();
    await expect(page.getByRole("switch", { name: "Run agents in this workspace" })).toBeChecked();

    await page.goto(`/${WORKSPACE.slug}/task/${key}`);
    await expect(run.getByText("Done", { exact: true })).toBeVisible({ timeout: 30_000 });
  } finally {
    await agents.cli("do", "workspace.agents.set", JSON.stringify({ enabled: true }));
  }
});

test("a workspace admin who is not an install admin is refused a folder outside roots and accepted inside", async ({
  agents,
  browser,
}) => {
  const headers = fromOwnPage(agents.url);
  const tag = randomUUID().slice(0, 6);
  const key = `R${Array.from(randomUUID().replaceAll("-", "").slice(0, 5), (c) => String.fromCharCode(65 + (parseInt(c, 16) % 26))).join("")}`;
  await agents.cli("do", "project.create", JSON.stringify({ key, name: `Roots ${key}` }));

  // Invite a workspace admin who is NOT an install admin.
  const invRes = await agents.owner.post(`${API}/invites`, { data: {}, headers });
  expect(invRes.ok(), await invRes.text()).toBe(true);
  const { link } = (await invRes.json()) as { link: string };
  const token = link.slice(link.lastIndexOf("/") + 1);
  const email = `wsadmin-${tag}@example.com`;
  const password = "workspace-admin-password-123";
  const adminCtx = await browser.newContext({ baseURL: agents.url, storageState: { cookies: [], origins: [] } });
  try {
    const joinRes = await adminCtx.request.post(`/api/v1/auth/invite/${token}`, {
      data: { name: `WS Admin ${tag}`, email, password },
      headers,
    });
    expect(joinRes.ok(), await joinRes.text()).toBe(true);
    const { user } = (await joinRes.json()) as { user: { id: string } };
    await agents.cli("do", "member.update", JSON.stringify({ id: user.id, role: "admin" }));

    // Find the workspace id and grant it one allowed root folder.
    const grantsRes = await agents.owner.get("/api/v1/admin/agents/workspaces");
    expect(grantsRes.ok(), await grantsRes.text()).toBe(true);
    const grants = (await grantsRes.json()) as { workspace: { id: string; slug: string } }[];
    const ws = grants.find((g) => g.workspace.slug === WORKSPACE.slug);
    if (!ws) throw new Error("workspace not found");

    const allowedRoot = join(agents.dir, `allowed-${tag}`);
    const insideDir = join(allowedRoot, "repo-in");
    const outsideDir = join(agents.dir, `outside-${tag}`, "repo-out");
    await mkdir(insideDir, { recursive: true });
    await mkdir(outsideDir, { recursive: true });

    const setRoots = await agents.owner.patch(`/api/v1/admin/agents/workspaces/${ws.workspace.id}`, {
      data: { roots: [allowedRoot] },
      headers,
    });
    expect(setRoots.ok(), await setRoots.text()).toBe(true);

    try {
      const page = await adminCtx.newPage();
      await page.goto(`/${WORKSPACE.slug}/settings/projects/${key}/source`);
      await expect(page.getByText(`Inside one of the folders this workspace may use: ${allowedRoot}.`)).toBeVisible();

      // Refused outside roots.
      await page.getByRole("textbox", { name: "Folder" }).fill(outsideDir);
      await page.getByLabel("How agents work in it").selectOption("in_place");
      await page.getByRole("button", { name: "Set its folder" }).click();
      await expect(
        page.getByText(`That folder is not inside the folders this workspace may use: ${allowedRoot}.`),
      ).toBeVisible();

      // Accepted inside roots.
      await page.getByRole("textbox", { name: "Folder" }).fill(insideDir);
      await page.getByRole("button", { name: "Set its folder" }).click();
      await expect(page.getByText("Ready", { exact: true })).toBeVisible({ timeout: 30_000 });
    } finally {
      await agents.owner.patch(`/api/v1/admin/agents/workspaces/${ws.workspace.id}`, {
        data: { roots: [] },
        headers,
      });
    }
  } finally {
    await adminCtx.close();
  }
});
