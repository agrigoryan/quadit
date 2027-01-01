// What the demo's agents do after the day the other screenshots show
// (stage.ts): a goal agreed on, built and checked in the Website project,
// and an improvement going on in Tidewell. They are played and photographed
// last, so that no other screen fills up with them.
//
// Quadit starts the runs, merges the work, asks for the checks and measures
// the tries as it always does. There is no app to time, so a try writes the
// number it is measured by into a file.

import { writeFile } from "node:fs/promises";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import type { Page } from "@playwright/test";
import type { Step } from "../../web/e2e/standin.ts";
import { antigravity, claudeCode, codex, type Voice } from "./programs.ts";
import { WS } from "./server.ts";
import { OPENS, type Stage } from "./stage.ts";

/** The agent writes `text` into a file of its folder and commits it. */
const wrote = (path: string, text: string, message: string): Step[] => [
  { git: ["-c", `alias.put=!mkdir -p "$(dirname ${path})" && echo "${text}" > ${path} && git add ${path}`, "put"] },
  { git: ["commit", "-q", "-m", message] },
];

/** Fails when a command of an agent's script did: the screens would miss what it was to do. */
async function allWell(stage: Stage) {
  const failed = (await stage.starts()).filter((s) => s.exit);
  if (failed.length) throw new Error(`an agent's command failed: ${JSON.stringify(failed)}`);
}

/**
 * Maya asks for a press kit and to agree first on what it must have. She
 * approves what Claude proposes, two agents build it, and once all of it is
 * merged each promise is checked. Leaves `page` at the chat.
 */
export async function playTheGoal(stage: Stage, page: Page) {
  const chat = await stage.chatOf("WEB");
  await stage.play([
    ...claudeCode.init,
    {
      quadit: [
        "goal",
        "{key}",
        "Press kit",
        "promise=Every picture downloads at full size with one click::Tried in a browser",
        "promise=The page opens in under a second on a phone::Measured",
        "promise=The texts are there in English and Spanish::Read side by side",
        "left_out=A video",
      ],
    },
    ...claudeCode.done("This is what I would deliver. Once you approve it, Codex builds the page, then Antigravity adds the pictures and texts."),
  ]);
  await stage.say(chat, "We need a press kit before the launch. Agree with me first on what it must have.");
  await page.goto(`/${WS}/p/WEB/chat`);
  const approve = page.getByRole("article", { name: "Approve the goal “Press kit”?" }).getByRole("button", { name: "Approve", exact: true });
  await approve.waitFor({ timeout: 45_000 });

  const tasks = [
    { title: "Press page with downloads", handle: "@codex", promises: "1,2", voice: codex, file: "press/index.html", did: "The press page is there, with a download under each picture." },
    { title: "Pictures and texts for the press", handle: "@antigravity", promises: "1,3", voice: antigravity, file: "press/texts.md", did: "Twelve pictures, and the texts in English and Spanish." },
  ];
  // A task's agent hands it back to the chat, whose agent merges it and gives out the next.
  const gives = ({ title, handle, promises }: (typeof tasks)[number]): Step => ({
    quadit: ["new", "WEB", title, "epic=Press kit", `promises=${promises}`, `assignee=${handle}`],
  });
  const works = ({ title, voice, file, did }: (typeof tasks)[number]): Step[] => [
    ...voice.init,
    ...voice.ran("ls press", "See what is there"),
    ...wrote(file, title, title),
    { quadit: ["update", "{key}", "status=Done"] },
    ...voice.done(did),
  ];
  // The task's program ends a moment after its task is done, and only then can its work be merged.
  const merges = (key: string): Step[] => [...claudeCode.ran(`quadit show ${key}`, "Read what came of it", "Done"), { sleep_ms: 3000 }, { quadit: ["task", "merge", key] }];
  await stage.play(
    [...claudeCode.init, ...claudeCode.ran("quadit epic 'Press kit'", "Read what was agreed", "3 promises"), gives(tasks[0]!), ...claudeCode.done("Codex has started on the page.")],
    works(tasks[0]!),
    [...claudeCode.init, ...merges("WEB-3"), gives(tasks[1]!), ...claudeCode.done("The page is merged. Antigravity adds the pictures and texts.")],
    works(tasks[1]!),
    [...claudeCode.init, ...merges("WEB-4"), ...claudeCode.done("All of it is merged. Each promise is being checked once more.")],
    checks(claudeCode),
    [...claudeCode.init, ...claudeCode.ran("quadit epic 'Press kit'", "Read what the check found", "3 of 3 hold"), ...claudeCode.done("The press kit is ready. I tried each promise on the finished page, and all three hold.")],
  );
  await approve.click();
  await page.getByText("3 of 3 proven").first().waitFor({ timeout: 120_000 });
  // Work watched as it happened stays open: read afresh once it ended, it is folded.
  await page.getByText("The press kit is ready.").waitFor();
  await page.waitForTimeout(4000);
  await page.reload();
  await page.getByText("3 of 3 proven").first().waitFor();
  await allWell(stage);
}

const checks = (voice: Voice): Step[] => [
  ...voice.init,
  ...voice.ran("npx playwright test press", "Try every download", "12 passed"),
  { quadit: ["goal", "check", "P1", "pass", "All 12 pictures saved at full size."] },
  { quadit: ["goal", "check", "P2", "pass", "0.7 s on a phone over 4G."] },
  { quadit: ["goal", "check", "P3", "pass", "Both languages read side by side, nothing missing."] },
  { quadit: ["update", "{key}", "status=Done"] },
  ...voice.done("All three promises hold."),
];

/** What is tried, the milliseconds it comes to (none: it broke something), and what it taught the next. */
const TRIES: { idea: string; ms?: number; learned: string }[] = [
  { idea: "Build the year's paths in the background", ms: 612, learned: "The first frame no longer waits for the paths." },
  { idea: "Keep the hour labels' sizes", ms: 655, learned: "Labels are hardly seen at this zoom. The time is in reading the tides." },
  { idea: "Read a year of tides in one query", ms: 431, learned: "365 queries became one. Drawing is the larger part again." },
  { idea: "Draw only the months on the screen", ms: 298, learned: "Most of the year was drawn where nobody saw it." },
  { idea: "Leave out every other point of the curve", learned: "High water came out 4 cm too low, so every point stays." },
  { idea: "Keep last year's paths on disk", ms: 305, learned: "Reading them back takes as long as building them." },
  { idea: "Work out the heights eight at a time", ms: 246, learned: "The sums were the slowest part left." },
  { idea: "Pack the stations' file smaller", ms: 251, learned: "The file is read once, so its size hardly counts." },
];

/**
 * Codex makes a year of tides open faster, try by try, on its ninth try
 * when this returns. Gives the key of its task.
 */
export async function playTheImprovement(stage: Stage, dir: string) {
  const script = join(dir, "measure.sh");
  await writeFile(script, `test "$(cat ${OPENS})" != wrong || { echo "High water differs from the tide tables"; exit 1; }\ncat ${OPENS} > "$QUADIT_MEASURED"\n`);
  const tries = TRIES.map(({ idea, ms }, i): Step[] => [
    ...codex.init,
    ...codex.ran("swift run chart-bench --profile", "See where the time goes", "done"),
    { quadit: ["try", idea, ...(i ? [`learned=${TRIES[i - 1]!.learned}`] : [])] },
    ...wrote(OPENS, String(ms ?? "wrong"), idea),
    ...codex.done(idea),
  ]);
  await stage.play(
    [
      ...codex.init,
      ...codex.ran("rg -n 'func year' Tidewell", "Find where a year is drawn", "Tidewell/Chart/YearChart.swift:22"),
      {
        quadit: [
          "improve",
          "propose",
          "Time until a year of tides shows",
          "better=lower",
          "unit=ms",
          `script=${script}`,
          "always=Every height matches the tide tables",
          "always=All tests pass",
          "time=8h",
          "tries=50",
          "target=200",
          "why=You said overnight, and 200 ms feels instant.",
        ],
      },
      ...codex.done("Measured on an iPhone 12, the slowest phone we support."),
    ],
    ...tries,
    [
      ...codex.init,
      ...codex.ran("swift run chart-bench --profile", "See where the time goes", "done"),
      { quadit: ["try", "Load the moon phases after the first frame", `learned=${TRIES.at(-1)!.learned}`] },
      ...codex.says("The moon phases are worked out before anything shows. They can come a moment later."),
      { until_signal: ["{}"] },
    ],
  );
  const title = "Open a year of tides faster";
  await stage.maya("improve", "start", "TDW", title, "details=Overnight. It has to feel instant.", "agent=@codex");
  const key = /TDW-\d+/.exec((await stage.maya("tasks", "project=TDW")).split("\n").find((line) => line.includes(title)) ?? "")?.[0];
  if (!key) throw new Error("the improvement has no task");
  await stage.until("waits for approval", "improve", key);
  await stage.maya("improve", "approve", key);
  for (const { idea } of TRIES) await stage.until(idea, "improve", key);
  await stage.until("Load the moon phases", "improve", key);
  await allWell(stage);

  // Each try took a moment here; with an app to build and time, nine take hours.
  const db = new DatabaseSync(join(dir, "data/quadit.sqlite"));
  db.exec("PRAGMA busy_timeout = 5000");
  db.prepare("UPDATE improvements SET worked_ms = ?").run(3.2 * 3_600_000);
  db.close();
  return key;
}
