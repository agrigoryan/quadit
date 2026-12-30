import { expect, test } from "./quadit";

test("Tasks is one place that opens in the layout last shown, and the timeline is a place of its own", async ({
  page,
  project,
}) => {
  const todo = await project.newTask("Paint the gate");
  await page.goto(`/e2e/p/${project.key}/tasks`);
  await expect(page.getByRole("link", { name: `Open ${todo}` })).toBeVisible();
  const places = page.getByRole("navigation", { name: "Main" }).getByRole("list", { name: project.name, exact: true });
  const tasks = places.getByRole("link", { name: "Tasks", exact: true });
  const tab = (name: string) => page.getByRole("tab", { name, selected: true });
  const board = new RegExp(`/e2e/p/${project.key}/board$`);
  await expect(places.getByRole("link", { name: "Board", exact: true })).toHaveCount(0);
  await expect(page.getByRole("tablist", { name: "Layout" }).getByRole("tab")).toHaveText(["List", "Board"]);

  // The board is the same row, and is where the row leads from then on, after a reload too.
  await page.getByRole("tab", { name: "Board" }).click();
  await expect(page).toHaveURL(board);
  await expect(tasks).toHaveAttribute("aria-current", "page");
  await places.getByRole("link", { name: "Timeline", exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`/e2e/p/${project.key}/timeline$`));
  await expect(page.getByRole("radio", { name: "Weeks" })).toBeVisible();
  await expect(page.getByRole("tablist", { name: "Layout" })).toHaveCount(0);
  await page.reload();
  await tasks.click();
  await expect(page).toHaveURL(board);
  await expect(tab("Board")).toBeVisible();

  // An address opens the layout it names; filters stay across a switch.
  await page.goto(`/e2e/p/${project.key}/tasks?q=gate`);
  await expect(tab("List")).toBeVisible();
  await page.getByRole("tab", { name: "Board" }).click();
  await expect(page).toHaveURL(new RegExp(`/e2e/p/${project.key}/board\\?q=gate$`));
  await page.getByRole("tab", { name: "List" }).click();
  await expect(page).toHaveURL(new RegExp(`/e2e/p/${project.key}/tasks\\?q=gate$`));

  // G then T goes where the row does.
  await page.getByRole("tab", { name: "Board" }).click();
  await expect(tab("Board")).toBeVisible();
  for (const [letter, address] of [
    ["i", /\/e2e\/inbox$/],
    ["t", new RegExp(`/e2e/p/${project.key}/board`)],
  ] as const) {
    await page.keyboard.press("g");
    await page.keyboard.press(letter);
    await expect(page).toHaveURL(address);
  }
});
