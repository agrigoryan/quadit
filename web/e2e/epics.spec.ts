import type { Page } from "@playwright/test";
import { expect, test } from "./quadit";
import { WORKSPACE } from "./run";

// An epic's own page and the timeline: its colour, icon and priority are
// picked on the page, people talk about it in comments, links go on it as
// resources, and a milestone's diamond is dragged to a new date. Each is
// checked on the server, or on the page read again from it.

/** An epic's rows as the server stores them. */
interface RawEpic {
  epic: { color?: string; icon?: string; priority: number };
  comments: { body: string; epic_id?: string }[];
  links: { kind: string; url?: string; title?: string; epic_id?: string }[];
}

/** Opens the project's epic of that name from its epics list, and gives the epic's id. */
async function openEpic(page: Page, projectKey: string, name: string): Promise<string> {
  await page.goto(`/${WORKSPACE.slug}/p/${projectKey}/epics`);
  await page.getByRole("main").getByRole("link", { name }).click();
  await expect(page.getByRole("main").getByRole("heading", { level: 1, name })).toBeVisible();
  return page.url().split("/").pop() ?? "";
}

async function rawEpic(page: Page, id: string): Promise<RawEpic> {
  const answer = await page.request.get(`/api/v1/w/${WORKSPACE.slug}/epics/${id}?raw=1`);
  expect(answer.ok()).toBe(true);
  return (await answer.json()) as RawEpic;
}

test("an epic's colour, icon and priority are picked on its page, and show in the list and on the timeline", async ({
  page,
  project,
  quadit,
}) => {
  await quadit.cli(
    "do",
    "epic.create",
    JSON.stringify({ project: project.key, name: "Spring cleaning", start_on: "2026-12-01", target_on: "2026-12-20" }),
  );
  const id = await openEpic(page, project.key, "Spring cleaning");
  const main = page.getByRole("main");

  await main.getByRole("button", { name: "Icon and colour" }).click();
  const picker = page.getByRole("dialog", { name: "Icon and colour" });
  await picker.getByRole("radio", { name: "Pink" }).click();
  await picker.getByRole("button", { name: "🚀" }).click();
  await expect(picker).toBeHidden();
  await main.getByRole("button", { name: "Priority" }).click();
  await page.getByRole("option", { name: "High" }).click();
  await expect(main.getByRole("button", { name: "Priority" })).toContainText("High");

  await expect
    .poll(async () => (await rawEpic(page, id)).epic)
    .toMatchObject({ color: "#ec4899", icon: "🚀", priority: 2 });

  await page.goto(`/${WORKSPACE.slug}/p/${project.key}/epics`);
  const row = main.getByRole("listitem").filter({ has: page.getByRole("link", { name: "Spring cleaning" }) });
  await expect(row.getByText("🚀")).toBeVisible();
  await expect(row.getByRole("img", { name: "High" })).toBeVisible();

  await page.goto(`/${WORKSPACE.slug}/p/${project.key}/timeline`);
  const bar = main.getByRole("slider", { name: /^Spring cleaning, epic/ });
  await expect(bar).toHaveAttribute("style", /#ec4899/);
});

test("people comment on an epic and reply in its threads, among what happened to it", async ({
  page,
  project,
  quadit,
}) => {
  await quadit.cli("do", "epic.create", JSON.stringify({ project: project.key, name: "Launch", state: "planned" }));
  const id = await openEpic(page, project.key, "Launch");
  const main = page.getByRole("main");
  const activity = main.getByRole("region", { name: "Activity" });
  await expect(activity.getByText(/created this epic/)).toBeVisible();
  await main.getByRole("button", { name: "State" }).click();
  await page.getByRole("option", { name: "Active" }).click();
  await expect(activity.getByText(/set the state to Active/)).toBeVisible();

  const box = activity.getByRole("textbox", { name: "Leave a comment…" });
  await box.click();
  await box.fill("Can we ship the beta before the holidays?");
  await activity.getByRole("button", { name: "Comment" }).click();
  const thread = activity.getByRole("article").filter({ hasText: "Can we ship the beta" });
  await expect(thread).toBeVisible();

  await thread.getByRole("button", { name: "Reply" }).click();
  await thread.getByRole("textbox", { name: "Reply…" }).fill("Yes, on the 18th");
  await thread.getByRole("textbox", { name: "Reply…" }).press("ControlOrMeta+Enter");
  await expect(thread.getByText("Yes, on the 18th")).toBeVisible();

  await expect
    .poll(async () => (await rawEpic(page, id)).comments.map((c) => c.body))
    .toEqual(["Can we ship the beta before the holidays?", "Yes, on the 18th"]);
  await page.reload();
  await expect(activity.getByRole("article").getByText("Yes, on the 18th")).toBeVisible();
});

test("a link and a page go on an epic as its resources, and come off again", async ({ page, project, quadit }) => {
  await quadit.cli("do", "epic.create", JSON.stringify({ project: project.key, name: "Redesign" }));
  await quadit.cli("do", "doc.create", JSON.stringify({ project: project.key, title: "Redesign brief" }));
  const id = await openEpic(page, project.key, "Redesign");
  const resources = page.getByRole("main").getByRole("region", { name: "Resources" });

  await resources.getByRole("button", { name: "Add link" }).click();
  await resources.getByRole("textbox", { name: "Address" }).fill("figma.com/file/redesign");
  await resources.getByRole("textbox", { name: "Name" }).fill("Designs");
  await resources.getByRole("button", { name: "Add", exact: true }).click();
  await expect(resources.getByRole("link", { name: "Designs" })).toHaveAttribute(
    "href",
    "https://figma.com/file/redesign",
  );

  await resources.getByRole("button", { name: "Add page" }).click();
  await page.getByRole("option", { name: "Redesign brief" }).click();
  await expect(resources.getByRole("link", { name: "Redesign brief" })).toBeVisible();

  await expect.poll(async () => (await rawEpic(page, id)).links.map((l) => l.kind).sort()).toEqual(["doc", "url"]);
  await page.reload();
  await expect(resources.getByRole("link", { name: "Designs" })).toBeVisible();
  await expect(resources.getByRole("link", { name: "Redesign brief" })).toBeVisible();

  await resources.getByRole("button", { name: "Remove the link Designs" }).click();
  await expect(resources.getByRole("link", { name: "Designs" })).toBeHidden();
  await expect.poll(async () => (await rawEpic(page, id)).links.map((l) => l.kind)).toEqual(["doc"]);
});

/** The day `n` days from today, as YYYY-MM-DD. */
const daysFromToday = (n: number) => new Date(Date.now() + n * 86_400_000).toISOString().slice(0, 10);

test("a milestone's diamond is dragged along the timeline to a new date, and moved with the arrow keys", async ({
  page,
  project,
  quadit,
}) => {
  await quadit.cli(
    "do",
    "epic.create",
    JSON.stringify({ project: project.key, name: "Beta", start_on: daysFromToday(0), target_on: daysFromToday(30) }),
  );
  await quadit.cli(
    "do",
    "milestone.create",
    JSON.stringify({ epic: "Beta", name: "Code freeze", target_on: daysFromToday(9) }),
  );
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`/${WORKSPACE.slug}/p/${project.key}/timeline`);
  // The one milestone still to reach is the next one.
  const diamond = page.getByRole("main").getByRole("slider", { name: /^Next milestone: Code freeze/ });
  await expect(diamond).toBeVisible();
  const was = Number(await diamond.getAttribute("aria-valuenow"));

  // Three days to the right, a day being 24 pixels wide in weeks.
  const box = await diamond.boundingBox();
  if (!box) throw new Error("the diamond is not drawn");
  const x = box.x + box.width / 2;
  const y = box.y + box.height / 2;
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x + 36, y, { steps: 4 });
  await page.mouse.move(x + 72, y, { steps: 4 });
  await page.mouse.up();
  await expect(diamond).toHaveAttribute("aria-valuenow", String(was + 3));

  await diamond.focus();
  await page.keyboard.press("ArrowLeft");
  await expect(diamond).toHaveAttribute("aria-valuenow", String(was + 2));

  // What the server has, read again.
  await expect
    .poll(async () => {
      await page.reload();
      return diamond.getAttribute("aria-valuenow");
    })
    .toBe(String(was + 2));
});

test("zoomed out to months, a press on a milestone's diamond moves that one, not its neighbour a day later", async ({
  page,
  project,
  quadit,
}) => {
  await quadit.cli(
    "do",
    "epic.create",
    JSON.stringify({ project: project.key, name: "Gamma", start_on: daysFromToday(0), target_on: daysFromToday(60) }),
  );
  await quadit.cli(
    "do",
    "milestone.create",
    JSON.stringify({ epic: "Gamma", name: "Spec signed", target_on: daysFromToday(20) }),
  );
  await quadit.cli(
    "do",
    "milestone.create",
    JSON.stringify({ epic: "Gamma", name: "Kickoff", target_on: daysFromToday(21) }),
  );
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`/${WORKSPACE.slug}/p/${project.key}/timeline`);
  await page.getByRole("radio", { name: "Months" }).click();
  const main = page.getByRole("main");
  const earlier = main.getByRole("slider", { name: /Spec signed/ });
  const later = main.getByRole("slider", { name: /Kickoff/ });
  const was = {
    earlier: Number(await earlier.getAttribute("aria-valuenow")),
    later: await later.getAttribute("aria-valuenow"),
  };

  // The middle of the earlier diamond, where the later one's drawing overlaps it; seven days to the right.
  const box = await earlier.boundingBox();
  if (!box) throw new Error("the diamond is not drawn");
  const x = box.x + box.width / 2;
  const y = box.y + box.height / 2;
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x + 25, y, { steps: 4 });
  await page.mouse.move(x + 49, y, { steps: 4 });
  await page.mouse.up();
  await expect(earlier).toHaveAttribute("aria-valuenow", String(was.earlier + 7));
  await expect(later).toHaveAttribute("aria-valuenow", was.later ?? "");
});
