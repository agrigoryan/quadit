import { expect, test } from "./quadit";
import { WORKSPACE } from "./run";

// A project's overview: its row in the sidebar leads there, and the page
// shows the project's epic and its current cycle. Folding the project's
// pages away in the sidebar lasts through a reload.

test("a project's Overview in the sidebar opens its page, with its epic and its current cycle", async ({
  page,
  project,
  quadit,
}) => {
  await quadit.cli("do", "epic.create", JSON.stringify({ project: project.key, name: "Great migration" }));
  // Cycles switched on, the server plans the first ones, the one under way among them.
  await quadit.cli("do", "project.update", JSON.stringify({ id: project.key, settings: { cycles: true } }));

  await page.goto(`/${WORKSPACE.slug}/my-work`);
  const nav = page.getByRole("navigation", { name: "Main" });
  const overview = nav.getByRole("list", { name: project.name, exact: true }).getByRole("link", { name: "Overview" });
  await overview.click();

  await expect(page).toHaveURL(new RegExp(`/${WORKSPACE.slug}/p/${project.key}$`));
  const main = page.getByRole("main");
  await expect(main.getByRole("heading", { level: 1, name: project.name })).toBeVisible();
  await expect(
    main.getByRole("region", { name: "Epics" }).getByRole("link", { name: "Great migration" }),
  ).toBeVisible();
  await expect(
    main.getByRole("region", { name: "Current cycle" }).getByRole("link", { name: "Cycle 1" }),
  ).toBeVisible();
  await expect(overview).toHaveAttribute("aria-current", "page");
});

test("a project's pages folded away in the sidebar stay folded after a reload", async ({ page, project }) => {
  await page.goto(`/${WORKSPACE.slug}/my-work`);
  const nav = page.getByRole("navigation", { name: "Main" });
  const pages = nav.getByRole("list", { name: project.name, exact: true });
  await expect(pages.getByRole("link", { name: "Tasks" })).toBeVisible();

  await nav.getByRole("button", { name: `Hide the pages of ${project.name}` }).click();
  await expect(pages).toBeHidden();
  await page.reload();
  await expect(nav.getByRole("button", { name: `Show the pages of ${project.name}` })).toBeVisible();
  await expect(pages).toBeHidden();

  await nav.getByRole("button", { name: `Show the pages of ${project.name}` }).click();
  await page.reload();
  await expect(pages.getByRole("link", { name: "Tasks" })).toBeVisible();
});
