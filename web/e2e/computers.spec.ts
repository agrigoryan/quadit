// Settings → Computers in a browser: a computer that registered with its
// token shows what it has, and its owner renames it, pauses and resumes it,
// and removes it.

import { randomUUID } from "node:crypto";
import { expect, test } from "./quadit";
import { currentRun, fromOwnPage, WORKSPACE } from "./run";

test("a computer shows its folders and programs, and its owner renames, pauses and removes it", async ({
  page,
  project,
}) => {
  const tag = randomUUID().slice(0, 6);
  const api = `/api/v1/w/${WORKSPACE.slug}`;
  const made = await page.request.post(`${api}/runners`, {
    data: { name: `Laptop ${tag}` },
    headers: fromOwnPage(currentRun().url),
  });
  expect(made.status()).toBe(201);
  const { token } = (await made.json()) as { token: string };
  const asComputer = { Authorization: `Bearer ${token}` };
  // A machine id of its own, so that a retry makes another computer.
  const machine = randomUUID().replaceAll("-", "").slice(0, 16);
  const registered = await page.request.put(`${api}/runner`, {
    data: {
      machine_id: machine,
      version: "0.13.0",
      programs: [
        { program: "claude", version: "2.1.3", signed_in: true },
        { program: "codex", version: "0.17", signed_in: false },
      ],
    },
    headers: asComputer,
  });
  expect(registered.status()).toBe(200);
  const folder = await page.request.put(`${api}/runner/folders/${project.key}`, {
    data: { label: "~/devel/game", mode: "in_place" },
    headers: asComputer,
  });
  expect(folder.status()).toBe(200);

  await page.goto(`/${WORKSPACE.slug}/settings/computers`);
  const laptop = page.getByRole("region", { name: `Laptop ${tag}` });
  await expect(laptop.getByText("Online")).toBeVisible();
  await expect(laptop.getByText("~/devel/game")).toBeVisible();
  await expect(laptop.getByText(project.key, { exact: true })).toBeVisible();
  await expect(laptop.getByText("Claude Code 2.1.3 · signed in")).toBeVisible();
  await expect(laptop.getByText("Codex 0.17 · not signed in")).toBeVisible();
  // Its token is never on the page.
  await expect(page.getByText(token)).toHaveCount(0);

  await laptop.getByRole("button", { name: "Rename" }).click();
  const rename = page.getByRole("dialog", { name: `Rename Laptop ${tag}` });
  await rename.getByLabel("Name").fill(`Studio ${tag}`);
  await rename.getByRole("button", { name: "Save" }).click();
  const studio = page.getByRole("region", { name: `Studio ${tag}` });
  await expect(studio).toBeVisible();

  await studio.getByRole("button", { name: "Pause" }).click();
  await expect(studio.getByText("Paused", { exact: true })).toBeVisible();
  await studio.getByRole("button", { name: "Resume" }).click();
  await expect(studio.getByText("Paused", { exact: true })).toHaveCount(0);

  await studio.getByRole("button", { name: "Remove" }).click();
  await page
    .getByRole("dialog", { name: `Remove Studio ${tag}?` })
    .getByRole("button", { name: "Remove" })
    .click();
  await expect(studio).toHaveCount(0);
  // The card goes at once; the removal reaches the server just after.
  await expect
    .poll(async () =>
      (await page.request.put(`${api}/runner`, { data: { machine_id: machine }, headers: asComputer })).status(),
    )
    .toBe(401);
});
