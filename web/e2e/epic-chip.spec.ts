import { expect, test } from "./quadit";

// A row in the task list names its task's epic at the right: the name is a
// link to the epic's page, with a card about the epic when the pointer rests
// on it, and the rest of the row still opens the task.
test("a row's epic opens the epic's page and shows a card about it; the row still opens the task", async ({
  page,
  project,
  quadit,
}) => {
  await quadit.cli(
    "do",
    "epic.create",
    JSON.stringify({ project: project.key, name: "Spring cleaning", state: "active", lead: "@coder" }),
  );
  const key = await project.newTask("Sweep the porch", "epic=Spring cleaning");
  await project.newTask("Wash the windows", "epic=Spring cleaning", "status=Done");
  // The epic shows on rows from 1280px wide.
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`/e2e/p/${project.key}/tasks`);
  const epic = page.getByRole("main").getByRole("link", { name: "Spring cleaning" }).first();

  await epic.hover();
  const card = page.getByRole("tooltip");
  await expect(card.getByText("Spring cleaning")).toBeVisible();
  await expect(card.getByText("Active", { exact: true })).toBeVisible();
  await expect(card.getByText("1 of 2 done")).toBeVisible();
  await expect(card.getByText("Coder")).toBeVisible();

  const epicPage = new RegExp(`/e2e/p/${project.key}/epics/[^/]+$`);
  // A real link: Cmd or Ctrl opens the epic in a new tab and leaves the list where it is.
  const [tab] = await Promise.all([page.context().waitForEvent("page"), epic.click({ modifiers: ["ControlOrMeta"] })]);
  await expect(tab).toHaveURL(epicPage);
  await tab.close();
  await expect(page).toHaveURL(new RegExp(`/e2e/p/${project.key}/tasks$`));

  await epic.click();
  await expect(page).toHaveURL(epicPage);
  await expect(page.getByRole("main").getByRole("heading", { level: 1, name: "Spring cleaning" })).toBeVisible();

  // From the keyboard, Enter on it follows it, not the list's Enter that opens the row's task.
  await page.goBack();
  await epic.focus();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(epicPage);

  await page.goBack();
  const row = page
    .getByRole("main")
    .locator("[data-task]")
    .filter({ has: page.getByRole("link", { name: `Open ${key}` }) });
  // In the empty middle of the row, away from the title, where the link stretched over the row takes the click.
  const box = await row.boundingBox();
  await row.click({ position: { x: (box?.width ?? 0) * 0.55, y: (box?.height ?? 0) / 2 } });
  await expect(page).toHaveURL(new RegExp(`/e2e/task/${key}$`));
});
