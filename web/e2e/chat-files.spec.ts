// What an agent shows in a chat of the files the workspace has: it names
// them in its reply by the address `quadit show` prints, and the page draws
// each as itself, a picture that opens large, a clip and a page of notes as
// tiles that open, anything else as one that downloads. Looking at one
// itself (quadit download) leaves nothing in the project's checkout.

import { execFile } from "node:child_process";
import { writeFile } from "node:fs/promises";
import { promisify } from "node:util";
import { expect, test } from "./agents";
import { chatOf, WORKSPACE } from "./run";
import { claude } from "./standin";

const exec = promisify(execFile);
const ICON = '<svg xmlns="http://www.w3.org/2000/svg" width="64" height="32"><rect width="64" height="32"/></svg>';
/** A PNG, one pixel. */
const PIXEL = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==";

test("a chat's agent shows the files of a task in its reply, and leaves none in the project", async ({
  page,
  agents,
  project,
  handle,
}, testInfo) => {
  test.setTimeout(90_000);
  const paths = ["boss.png", "icon.svg", "notes.md"].map((name) => testInfo.outputPath(name));
  await writeFile(paths[0] as string, Buffer.from(PIXEL, "base64"));
  await writeFile(paths[1] as string, ICON);
  await writeFile(paths[2] as string, "# Notes\n\nThe boss is **round**.\n");
  const zip = new URL("files/handbook.zip", import.meta.url).pathname;
  const key = await project.newTask("Icons", `file=${paths[0]}`);
  await agents.cli("comment", key, "The rest", `file=${paths[1]}`, `file=${paths[2]}`, `file=${zip}`);
  const files = [...(await agents.cli("show", key)).matchAll(/file: (\S+) (\S+)/g)].map(([, name, at]) => ({
    name,
    at,
  }));
  expect(files.map((f) => f.name)).toEqual(["boss.png", "icon.svg", "notes.md", "handbook.zip"]);

  const chat = await chatOf(page, project.key);
  await agents.cli("do", "chat.set_agent", JSON.stringify({ id: chat, agent: `@${handle}` }));
  const shown = files.map((f) => `![${f.name}](${(f.at as string).replace("127.0.0.1", "quadit.example")})`);
  await agents.play([
    claude.init(),
    claude.text("m1", "Looking."),
    { quadit: ["show", key] },
    { quadit: ["download", files[0]?.at as string] },
    claude.text("m2", "Found them."),
    ...claude.done(`Here they are:\n\n${shown.join("\n\n")}\n\n![theirs](https://elsewhere.example/boss.png)`),
  ]);
  await agents.cli("do", "message.create", JSON.stringify({ chat, body: `Show me the icons of ${key}` }));
  const asked: string[] = [];
  page.on("request", (r) => asked.push(new URL(r.url()).host));
  await page.goto(`/${WORKSPACE.slug}/chat/${chat}`);
  const conversation = page.getByRole("log", { name: "Conversation" });

  // Pictures, at this server's address whatever host the agent wrote; the one from elsewhere is a link.
  for (const name of ["boss.png", "icon.svg"]) {
    const picture = conversation.getByRole("img", { name });
    await expect(picture).toBeVisible({ timeout: 30_000 });
    await expect.poll(() => picture.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);
  }
  await expect(conversation.getByRole("link", { name: "theirs" })).toBeVisible();
  await expect(conversation.getByRole("link", { name: "Download handbook.zip" })).toBeVisible();
  expect(new Set(asked)).toEqual(new Set([new URL(agents.url).host]));

  await conversation.getByRole("button", { name: "Open boss.png" }).click();
  const viewer = page.getByRole("dialog", { name: "boss.png" });
  await expect(viewer.getByRole("img")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(viewer).toHaveCount(0);

  await conversation.getByRole("button", { name: "Open notes.md" }).click();
  await expect(page.getByRole("dialog", { name: "notes.md" }).getByText("round")).toBeVisible();

  // The agent looked at a picture itself: it was saved, and the checkout is as it was.
  const saved = (await agents.starts()).find((s) => s.ran?.[0] === "download");
  expect(saved?.said).toContain("boss.png");
  expect(saved?.said).not.toContain(project.repo);
  expect((await exec("git", ["status", "--porcelain"], { cwd: project.repo })).stdout).toBe("");
  await expect(conversation.getByText("Changed in the main checkout")).toHaveCount(0);
});
