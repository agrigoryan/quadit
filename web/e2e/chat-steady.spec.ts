// A conversation stays still while its agent works: driven by a server whose
// agents run the stand-in program (agents.ts), which works through steps at
// a steady pace while the page measures itself at every frame. What is
// drawn already keeps its place, its size and its letters, the list only
// ever grows, and a reader who scrolled up is not moved.

import { randomUUID } from "node:crypto";
import type { Page } from "@playwright/test";
import { type AgentsServer, expect, test } from "./agents";
import { chatOf, OWNER, WORKSPACE } from "./run";
import { claude, claudeSays, type Step } from "./standin";

test.describe.configure({ timeout: 120_000 });

/** Where some words were drawn in the list, and how: from its top, so that scrolling is not movement. */
interface Drawn {
  top: number;
  left: number;
  letters: string;
}

/** What one frame showed. */
interface Frame {
  height: number;
  /** How far the reader is from the end of the scroll. */
  fromEnd: number;
  /** The words followed that this frame showed; more than once when they were drawn twice. */
  words: Record<string, Drawn[]>;
}

/** Measures `list` at every frame from now on, following where each of `words` is drawn. */
async function measure(page: Page, list: string, words: string[]) {
  await page.evaluate(
    ([selector, followed]) => {
      const frames: Frame[] = [];
      (window as unknown as { frames: Frame[] }).frames = frames;
      const look = () => {
        const box = document.querySelector(selector);
        const scroller = box?.closest("[data-task-scroll]");
        if (box && scroller) {
          const from = box.getBoundingClientRect();
          const frame: Frame = {
            height: Math.round(from.height),
            fromEnd: Math.round(scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight),
            words: {},
          };
          const texts = document.createTreeWalker(box, NodeFilter.SHOW_TEXT);
          for (let node = texts.nextNode(); node; node = texts.nextNode()) {
            const said = followed.find((start) => node.textContent?.startsWith(start));
            if (!said || !node.parentElement) continue;
            const range = document.createRange();
            range.selectNodeContents(node);
            const at = range.getBoundingClientRect();
            const style = getComputedStyle(node.parentElement);
            (frame.words[said] ??= []).push({
              top: Math.round(at.top - from.top),
              left: Math.round(at.left - from.left),
              letters: `${style.fontSize}/${style.lineHeight}`,
            });
          }
          frames.push(frame);
        }
        requestAnimationFrame(look);
      };
      // After the frame's own work: what is measured is what is painted.
      requestAnimationFrame(look);
    },
    [list, words] as const,
  );
}

const measured = (page: Page) => page.evaluate(() => (window as unknown as { frames: Frame[] }).frames);

/** Every change of `value` from one frame to the next, first value first. */
function changes<T>(frames: Frame[], value: (frame: Frame) => T): T[] {
  const out: T[] = [];
  for (const frame of frames) {
    const now = value(frame);
    if (JSON.stringify(now) !== JSON.stringify(out.at(-1))) out.push(now);
  }
  return out;
}

const shrinks = (frames: Frame[]) =>
  changes(frames, (f) => f.height).flatMap((height, i, all) => {
    const before = all[i - 1];
    return before !== undefined && height < before ? [`${before} to ${height}`] : [];
  });

/** Where some words were drawn, each place once: one place when they never moved. */
const places = (frames: Frame[], words: string) =>
  changes(
    frames.filter((f) => f.words[words]),
    (f) => f.words[words],
  );

const PACE: Step = { sleep_ms: 250 };
const FIRST = "I look at the arena first.";
const LAST = "The arena is round now";
const REPLY = `${LAST}, and the boss waits in its middle until someone steps on the sand. I kept the old walls, so the torches still fit where they hung before, and nothing else in the level had to move.`;

/** Commands one after another, two at once, a thought, and the last words as they are said. */
function work(): Step[] {
  const command = (n: number): Step[] => [
    claude.call(`c${n}`, "Bash", `tool-${n}`, { command: `make step-${n}` }),
    PACE,
    claude.result(`tool-${n}`, "ok", { stdout: "ok", stderr: "", interrupted: false }),
    PACE,
  ];
  const said = REPLY.match(/.{1,30}/g) ?? [];
  return [
    claude.text("m1", FIRST),
    PACE,
    ...[1, 2, 3].flatMap(command),
    claude.call("c4", "Bash", "tool-4", { command: "make walls" }),
    claude.call("c5", "Read", "tool-5", { file_path: "{folder}/README.md" }),
    PACE,
    claude.result("tool-4", "ok", { stdout: "ok", stderr: "", interrupted: false }),
    PACE,
    claude.result("tool-5", "# game"),
    claude.text("m2", "The walls can stay."),
    PACE,
    ...claude.begin("t1", "thinking"),
    PACE,
    claude.thought("t1", 250),
    ...command(6),
    ...claude.begin("m3", "text"),
    ...said.flatMap((words) => [claude.says(words), { sleep_ms: 120 }]),
    claude.text("m3", REPLY),
    PACE,
    ...claude.done(REPLY),
  ];
}

/** The project's chat, open on the page with nothing said yet, its agent chosen. */
async function newChat(page: Page, agents: AgentsServer, project: string, handle: string) {
  const key = await chatOf(page, project);
  await agents.cli("do", "chat.set_agent", JSON.stringify({ id: key, agent: `@${handle}` }));
  await page.goto(`/${WORKSPACE.slug}/chat/${key}`);
  return page.getByRole("log", { name: "Conversation" });
}

async function send(page: Page, words: string) {
  const box = page.getByRole("textbox", { name: "New message" });
  await box.fill(words);
  await box.press("Enter");
}

const LIST = "[role=log]";
const ASKED = "Make the arena round.";
const KEEP = "Keep the torches.";

test("a chat keeps still while its agent works, and its reply is where its last words were said", async ({
  page,
  agents,
  project,
  handle,
}) => {
  await agents.play([claude.init(), ...work()]);
  const list = await newChat(page, agents, project.key, handle);
  await measure(page, LIST, [ASKED, FIRST, LAST]);
  await send(page, ASKED);
  await expect(list.getByText(/^Worked for/)).toBeVisible({ timeout: 30_000 });
  await expect(list.getByText("nothing else in the level had to move.")).toHaveCount(1);

  const frames = await measured(page);
  expect(shrinks(frames), "the conversation got shorter").toEqual([]);
  for (const words of [ASKED, FIRST, LAST]) expect(places(frames, words), `"${words}" moved`).toHaveLength(1);
  expect(Math.max(...frames.map((f) => f.fromEnd)), "the reader at the end was left behind").toBeLessThanOrEqual(1);

  // Opened again, its work is folded, its line saying what was done.
  await page.reload();
  await expect(list.getByRole("button", { name: /^Worked for .+ · Ran / })).toHaveAttribute("aria-expanded", "false");
});

test("a message sent while the agent works is taken with nothing above it moving", async ({
  page,
  agents,
  project,
  handle,
}) => {
  const gate = randomUUID();
  await agents.play([claude.init(), claude.text("m0", FIRST), agents.gate(gate), { hear: true }, ...work().slice(2)]);
  const list = await newChat(page, agents, project.key, handle);
  await send(page, ASKED);
  await expect(list.getByText(FIRST)).toBeVisible({ timeout: 30_000 });
  await measure(page, LIST, [ASKED, FIRST]);
  await send(page, KEEP);
  await expect(list.getByText(`Waiting for @${handle}`)).toBeVisible();
  await agents.release(gate);
  await expect(list.getByText(/^Worked for/)).toBeVisible({ timeout: 30_000 });
  await expect(list.getByText("nothing else in the level had to move.")).toHaveCount(1);

  const frames = await measured(page);
  expect(shrinks(frames), "the conversation got shorter").toEqual([]);
  for (const words of [ASKED, FIRST]) expect(places(frames, words), `"${words}" moved`).toHaveLength(1);
});

test("a message its agent takes as it works leaves the reply where its words are said, under what it answers", async ({
  page,
  agents,
  project,
  handle,
}) => {
  const gate = randomUUID();
  const taken = [{ hear: true }, { quadit: ["comment", "{key}", "They stay."] }, ...work().slice(2)];
  await agents.play([claude.init(), claude.text("m0", FIRST), agents.gate(gate), ...taken]);
  const list = await newChat(page, agents, project.key, handle);
  await send(page, ASKED);
  await expect(list.getByText(FIRST)).toBeVisible({ timeout: 30_000 });
  await measure(page, LIST, [ASKED, FIRST, KEEP, "They stay.", "The walls can stay.", LAST]);
  await send(page, KEEP);
  await expect(list.getByText(`Waiting for @${handle}`)).toBeVisible();
  await agents.release(gate);
  await expect(list.getByText(/^Worked for/)).toBeVisible({ timeout: 30_000 });
  await expect(list.getByText("nothing else in the level had to move.")).toHaveCount(1);

  const frames = await measured(page);
  expect(shrinks(frames), "the conversation got shorter").toEqual([]);
  const order = [ASKED, FIRST, KEEP, "They stay.", "The walls can stay.", LAST];
  for (const words of order) expect(places(frames, words), `"${words}" moved`).toHaveLength(1);
  const tops = order.map((words) => frames.at(-1)?.words[words]?.[0]?.top ?? -1);
  expect(tops).toEqual([...tops].sort((a, b) => a - b));

  // Opened again: its work folded above, its reply under the message it took.
  await page.reload();
  await expect(list.getByRole("button", { name: /^Worked for .+ · Ran / })).toHaveAttribute("aria-expanded", "false");
  const said = (await list.innerText()).replace(/\s+/g, " ");
  expect(said).toMatch(/Make the arena round\..*Keep the torches\..*They stay\..*The arena is round now/);
});

/** What Codex and Antigravity write as they say words, and as their work is done. */
const others = {
  codex: {
    says: (id: string, text: string) => ({
      method: "item/completed",
      params: { threadId: "{session}", item: { id, type: "agentMessage", text } },
    }),
    done: {
      method: "turn/completed",
      params: { threadId: "{session}", turn: { id: "turn-1", status: "completed" } },
    },
  },
  agy: {
    says: (messageId: string, text: string) => ({
      method: "session/update",
      params: {
        sessionId: "{session}",
        update: { sessionUpdate: "agent_message_chunk", messageId, content: { type: "text", text } },
      },
    }),
    // {prompt} is a number: put in without its quotes below.
    done: { id: "{prompt}", result: { stopReason: "end_turn" } },
  },
};

for (const [program, { says, done }] of Object.entries(others))
  test(`what ${program} says under a message it takes stays there as its reply`, async ({ page, agents, project }) => {
    const gate = randomUUID();
    const line = (it: object): Step => ({ out: JSON.stringify(it).replace('"{prompt}"', "{prompt}") });
    await agents.play([
      line(says("m1", FIRST)),
      agents.gate(gate),
      { hear: true },
      line(says("m2", "The walls can stay.")),
      PACE,
      line(says("m3", REPLY)),
      PACE,
      line(done),
      { closed: true },
      { exit: 0 },
    ]);
    const handle = `${program}-${randomUUID().slice(0, 6)}`;
    await agents.cli("do", "agent.create", JSON.stringify({ name: handle, handle, program }));
    const list = await newChat(page, agents, project.key, handle);
    await send(page, ASKED);
    await expect(list.getByText(FIRST)).toBeVisible({ timeout: 30_000 });
    await measure(page, LIST, [FIRST, KEEP, "The walls can stay.", LAST]);
    await send(page, KEEP);
    await expect(list.getByText(KEEP)).toBeVisible();
    await agents.release(gate);
    // One that took less than a second says no time.
    await expect(list.getByText(/^(Worked for|Done$)/)).toBeVisible({ timeout: 30_000 });
    await expect(list.getByText("nothing else in the level had to move.")).toHaveCount(1);

    const frames = await measured(page);
    for (const words of [FIRST, KEEP, "The walls can stay.", LAST])
      expect(places(frames, words), `"${words}" moved`).toHaveLength(1);
    const said = (await list.innerText()).replace(/\s+/g, " ");
    expect(said).toMatch(
      /I look at the arena first\..*Keep the torches\..*The walls can stay\..*The arena is round now/,
    );
  });

test("a message that comes as the agent says its last words leaves them, now its reply, where they are", async ({
  page,
  agents,
  project,
  handle,
}) => {
  const gate = randomUUID();
  const [start, rest] = [REPLY.slice(0, 60), REPLY.slice(60)];
  await agents.play(
    [
      claude.init(),
      ...claude.begin("m1", "text"),
      claude.says(start),
      agents.gate(gate),
      claude.says(rest),
      claude.text("m1", REPLY),
      ...claude.done(REPLY),
    ],
    claudeSays("Looking at the torches.", "The torches stay."),
  );
  const list = await newChat(page, agents, project.key, handle);
  await send(page, ASKED);
  await expect(list.getByText(LAST)).toBeVisible({ timeout: 30_000 });
  await measure(page, LIST, [ASKED, LAST]);
  await send(page, KEEP);
  await expect(list.getByText(KEEP)).toBeVisible();
  await agents.release(gate);
  await expect(list.getByText("The torches stay.")).toBeVisible({ timeout: 30_000 });
  await expect(list.getByText("nothing else in the level had to move.")).toHaveCount(1);

  const frames = await measured(page);
  for (const words of [ASKED, LAST]) expect(places(frames, words), `"${words}" moved`).toHaveLength(1);
  const said = (await list.innerText()).replace(/\s+/g, " ");
  expect(said).toMatch(/The arena is round now.*Keep the torches\..*The torches stay\./);
});

test("a reader who scrolled up is not moved by what the agent does, nor by its reply", async ({
  page,
  agents,
  project,
  handle,
}) => {
  const gate = randomUUID();
  const notes = Array.from({ length: 30 }, (_, i) => claude.text(`n${i}`, `Note ${i + 1}.`));
  await agents.play([claude.init(), ...notes, agents.gate(gate), ...work()]);
  const list = await newChat(page, agents, project.key, handle);
  await send(page, ASKED);
  await expect(list.getByText("Note 30.")).toBeVisible({ timeout: 30_000 });
  const scroller = page.locator("[data-task-scroll]");
  const at = () => scroller.evaluate((el) => Math.round(el.scrollTop));
  const fromEnd = () => scroller.evaluate((el) => Math.round(el.scrollHeight - el.scrollTop - el.clientHeight));
  // Taken along by thirty notes, past the window's height.
  await expect.poll(fromEnd).toBe(0);
  expect(await at()).toBeGreaterThan(0);
  // The pointer put over it by hand: hover() would scroll it.
  const box = await scroller.boundingBox();
  if (!box) throw new Error("the conversation is not on the page");
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  // Less than a line: they chose to leave the end all the same.
  await page.mouse.wheel(0, -20);
  await expect.poll(fromEnd).toBe(20);
  const before = await at();
  await agents.release(gate);
  await expect(list.getByText(/^Worked for/)).toBeAttached({ timeout: 30_000 });
  await expect(list.getByText("nothing else in the level had to move.")).toHaveCount(1);
  expect(await at()).toBe(before);
  await expect(page.getByRole("button", { name: "New activity" })).toBeVisible();
});

test("a task's timeline only grows while its agent works, and its reply keeps the size of its last words", async ({
  page,
  agents,
  project,
  handle,
}) => {
  const gate = randomUUID();
  await agents.play([claude.init(), agents.gate(gate), ...work()]);
  const key = await project.newTask(ASKED, `assignee=@${handle}`);
  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  const block = page.getByRole("article", { name: `@${handle}'s work: ${OWNER.name} assigned it` });
  await expect(block.getByText(/Working/).first()).toBeVisible({ timeout: 30_000 });
  await measure(page, `article[aria-label^="@${handle}'s work"]`, [FIRST, LAST]);
  await agents.release(gate);
  await expect(block.getByText("Done", { exact: true })).toBeVisible({ timeout: 30_000 });
  await expect(block.getByText("nothing else in the level had to move.")).toHaveCount(1);

  const frames = await measured(page);
  expect(shrinks(frames), "the run's block got shorter").toEqual([]);
  expect(places(frames, FIRST), "its first words moved").toHaveLength(1);
  const drawn = places(frames, LAST).flatMap((at) => at ?? []);
  expect(new Set(drawn.map((d) => `${d.left} ${d.letters}`)).size, "its last words changed their look").toBe(1);
});

test("a comment written as a task's agent works stays where it is, what the agent does next and its reply under it", async ({
  page,
  agents,
  project,
  handle,
}) => {
  const gate = randomUUID();
  const rest = [{ hear: true }, { quadit: ["comment", "{key}", "They stay."] }, ...work().slice(2)];
  await agents.play([claude.init(), claude.text("m0", FIRST), agents.gate(gate), ...rest]);
  const key = await project.newTask(ASKED, `assignee=@${handle}`);
  await page.goto(`/${WORKSPACE.slug}/task/${key}`);
  const activity = page.getByRole("region", { name: "Activity" });
  await expect(activity.getByText(FIRST)).toBeVisible({ timeout: 30_000 });
  const followed = [FIRST, KEEP, "They stay.", "The walls can stay.", LAST];
  await measure(page, 'section[aria-label="Activity"] ol', followed);
  const box = activity.getByRole("textbox", { name: /comment/i });
  await box.fill(KEEP);
  await box.press("ControlOrMeta+Enter");
  await expect(activity.getByText(`Waiting for @${handle}`)).toBeVisible();
  await agents.release(gate);
  await expect(activity.getByText("Hide what it did")).toBeVisible({ timeout: 30_000 });
  await expect(activity.getByText("Done", { exact: true })).toBeVisible({ timeout: 30_000 });
  await expect(activity.getByText("nothing else in the level had to move.")).toHaveCount(1);

  const frames = await measured(page);
  expect(shrinks(frames), "the timeline got shorter").toEqual([]);
  // The reply is a comment, with its own line above it: its words make room for that, and go nowhere else.
  for (const words of followed.slice(0, -1)) expect(places(frames, words), `"${words}" moved`).toHaveLength(1);
  const last = places(frames, LAST).flatMap((at) => at ?? []);
  expect(new Set(last.map((d) => `${d.left} ${d.letters}`)).size, "its last words changed their look").toBe(1);
  expect(Math.max(...last.map((d) => d.top)) - Math.min(...last.map((d) => d.top))).toBeLessThan(80);
  const tops = followed.map((words) => frames.at(-1)?.words[words]?.[0]?.top ?? -1);
  expect(tops).toEqual([...tops].sort((a, b) => a - b));

  // Opened again: its work folded above, its reply under what it took and answered.
  await page.reload();
  await expect(activity.getByText(/^Ran /)).toBeVisible();
  const said = (await activity.innerText()).replace(/\s+/g, " ");
  expect(said).toMatch(/Keep the torches\..*They stay\..*The arena is round now/);
});
