import { expect, test } from "./quadit";
import { WORKSPACE } from "./run";

// A project's settings among its own pages: from the sidebar to them and
// back to the project's page, with the sidebar on the project all along.
// The old address in Settings → Projects still opens them.

test("a project's settings open from the sidebar among its pages, and lead back to the project", async ({
  page,
  project,
}) => {
  await page.goto(`/${WORKSPACE.slug}/p/${project.key}`);
  const nav = page.getByRole("navigation", { name: "Main" });
  const pages = nav.getByRole("list", { name: project.name, exact: true });
  await pages.getByRole("link", { name: "Settings" }).click();

  await expect(page).toHaveURL(new RegExp(`/${WORKSPACE.slug}/p/${project.key}/settings/general$`));
  const main = page.getByRole("main");
  await expect(main.getByRole("link", { name: "Statuses" })).toBeVisible();
  await expect(main.getByLabel("Name", { exact: true })).toHaveValue(project.name);
  await expect(pages.getByRole("link", { name: "Settings" })).toHaveAttribute("aria-current", "page");

  await main.getByRole("link", { name: "Labels" }).click();
  await expect(page).toHaveURL(new RegExp(`/p/${project.key}/settings/labels$`));

  await nav.getByRole("link", { name: project.name, exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`/${WORKSPACE.slug}/p/${project.key}$`));
  await expect(main.getByRole("heading", { level: 1, name: project.name })).toBeVisible();

  await page.goto(`/${WORKSPACE.slug}/settings/projects/${project.key}`);
  await expect(page).toHaveURL(new RegExp(`/settings/projects/${project.key}/general$`));
  await expect(page.getByRole("main").getByLabel("Name", { exact: true })).toHaveValue(project.name);
});
