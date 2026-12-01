import { expect, test } from "./quadit";
import { WORKSPACE } from "./run";

// The workspace's own emoji: one uploaded from a project's icon picker is
// the project's mark in the sidebar, and is there to pick for an epic.

/** A 1×1 PNG. */
const PNG = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==",
  "base64",
);

test("an emoji uploaded from a project's icon picker marks the project in the sidebar and is picked for an epic", async ({
  page,
  project,
  quadit,
}) => {
  // Emoji names are the workspace's: this test's own, from its project.
  const name = `logo-${project.key.toLowerCase()}`;
  await quadit.cli("do", "epic.create", JSON.stringify({ project: project.key, name: "Launch" }));

  await page.goto(`/${WORKSPACE.slug}/p/${project.key}/settings/general`);
  const main = page.getByRole("main");
  await main.getByRole("button", { name: "Icon", exact: true }).click();
  const picker = page.getByRole("dialog", { name: "Pick an icon" });
  await picker.getByRole("button", { name: "Upload" }).click();
  await picker.locator("input[type=file]").setInputFiles({ name: `${name}.png`, mimeType: "image/png", buffer: PNG });
  await expect(picker.getByRole("textbox", { name: "Name" })).toHaveValue(name);
  await picker.getByRole("button", { name: "Add", exact: true }).click();
  await expect(picker).toBeHidden();
  await main.getByRole("button", { name: "Save" }).click();

  const nav = page.getByRole("navigation", { name: "Main" });
  const logo = nav.getByRole("link", { name: project.name, exact: true }).locator("img");
  await expect(logo).toHaveAttribute("src", new RegExp(`/f/.+/${name}$`));
  await expect.poll(() => logo.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBe(1);

  await page.goto(`/${WORKSPACE.slug}/p/${project.key}/epics`);
  await main.getByRole("link", { name: "Launch" }).click();
  await main.getByRole("button", { name: "Icon and colour" }).click();
  await page
    .getByRole("dialog", { name: "Icon and colour" })
    .getByRole("button", { name: `:${name}:` })
    .click();
  await expect(main.getByRole("button", { name: "Icon and colour" }).locator("img")).toHaveAttribute(
    "src",
    new RegExp(`/f/.+/${name}$`),
  );
  const epicId = page.url().split("/").pop() ?? "";
  await expect
    .poll(async () => {
      const answer = await page.request.get(`/api/v1/w/${WORKSPACE.slug}/epics/${epicId}?raw=1`);
      return ((await answer.json()) as { epic: { icon?: string } }).epic.icon;
    })
    .toMatch(/^emoji:/);
});
