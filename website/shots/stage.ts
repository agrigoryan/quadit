// The demo workspace's agents at work. Quadit runs them as it runs any
// agent, on a git repository of the demo project; the program it starts is
// the stand-in of the end-to-end tests (web/e2e/standin.ts), which plays
// what each agent says and does here. So everything on the screen is the
// real app's, and the same each time it is photographed.

import { execFile } from "node:child_process";
import { mkdir, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { promisify } from "node:util";
import type { APIRequestContext } from "@playwright/test";
import { claude, moved, planned, play, starts, type Step } from "../../web/e2e/standin.ts";
import { QUADIT, WS } from "./server.ts";

const exec = promisify(execFile);
const API = `/api/v1/w/${WS}`;

export type Stage = Awaited<ReturnType<typeof openStage>>;

/**
 * Turns the workspace's agents on and gives the project its code. `owner`
 * makes requests as the signed-in owner.
 */
export async function openStage(owner: APIRequestContext, { url, dir, standIn }: { url: string; dir: string; standIn: string }) {
  // A write made with the sign-in cookie names its origin, as the app's pages do.
  const headers = { Origin: url };
  const ok = async (res: Awaited<ReturnType<APIRequestContext["get"]>>, what: string) => {
    if (!res.ok()) throw new Error(`${what}: ${res.status()} ${await res.text()}`);
    return res.json();
  };
  const { token } = (await ok(await owner.post(`${API}/tokens`, { data: { name: "stage" }, headers }), "token")) as { token: string };
  /** The quadit command as the owner. */
  const maya = async (...args: string[]) =>
    (
      await exec(QUADIT, args, {
        env: { PATH: process.env.PATH ?? "", HOME: dir, QUADIT_URL: url, QUADIT_TOKEN: token, QUADIT_CONFIG: join(dir, "stage-cli.json") },
      })
    ).stdout;

  const stage = {
    maya,
    /** What the agents' next starts play, in order. */
    play: (...scripts: Step[][]) => play(standIn, scripts),
    starts: () => starts(standIn),
    /** A step that waits until the film lets it go on. */
    gate: (name: string): Step => ({ wait_for: join(standIn, "gates", name) }),
    async release(name: string) {
      await mkdir(join(standIn, "gates"), { recursive: true });
      await writeFile(join(standIn, "gates", name), "");
    },
    /** Waits until `n` of the programs play has a script for have started: which script an agent gets is the order they start in. */
    async started(n: number) {
      for (const end = Date.now() + 40_000; Date.now() < end; await new Promise((wait) => setTimeout(wait, 100)))
        if ((await starts(standIn)).filter((s) => s.argv).length >= n) return;
      throw new Error(`${n} agents did not start`);
    },
    /** The key of a project's Agent chat. */
    async chatOf(project: string) {
      const { chats } = (await ok(await owner.get(`${API}/chats?limit=500`), "chats")) as { chats: { key: string; project?: string }[] };
      const chat = chats.find((c) => c.project === project);
      if (!chat) throw new Error(`no chat of ${project}`);
      return chat.key;
    },
    say: (chat: string, body: string) => maya("do", "message.create", JSON.stringify({ chat, body })),
    /** Waits until a command's answer has `words` in it. */
    async until(words: string | RegExp, ...args: string[]) {
      let said = "";
      for (const end = Date.now() + 40_000; Date.now() < end; ) {
        said = await maya(...args);
        if (said.search(words) >= 0) return said;
        await new Promise((wait) => setTimeout(wait, 150));
      }
      throw new Error(`quadit ${args.join(" ")} never said ${words}:\n${said}`);
    },
  };

  for (const project of ["TDW", "WEB"]) {
    const repo = join(dir, "code", project === "TDW" ? "tidewell" : "website");
    await repository(repo);
    const source = { expect: null, path: repo, mode: "worktree", merge: "auto", push: "never" };
    await ok(await owner.put(`${API}/projects/${project}/source`, { data: source, headers }), "source");
    for (const end = Date.now() + 40_000; ; ) {
      const read = (await ok(await owner.get(`${API}/projects/${project}/source`), "source")) as { source?: { state: string; checking: boolean } };
      if (read.source?.state === "ready" && !read.source.checking) break;
      if (Date.now() > end) throw new Error(`the source of ${project} is not ready: ${JSON.stringify(read)}`);
      await new Promise((wait) => setTimeout(wait, 200));
    }
    await maya("do", "chat.set_agent", JSON.stringify({ id: await stage.chatOf(project), agent: "@atlas" }));
  }
  // The answer Maya gave Forge as the workspace was filled starts it at once.
  await stage.play(swellHeight);
  await ok(await owner.patch("/api/v1/admin/agents", { data: { enabled: true }, headers }), "agents on");
  // Its work merged as well: until then the project's folder is in use, and the chat's agent waits.
  await stage.until("Quadit merged TDW-12", "show", "TDW-12");
  return stage;
}

/** The demo project's code: enough of it for the agents to work on. */
async function repository(dir: string) {
  await mkdir(join(dir, "Tidewell/Chart"), { recursive: true });
  const git = (...args: string[]) => exec("git", args, { cwd: dir });
  await git("init", "-q", "-b", "main");
  await git("config", "user.name", "Harbor Studio");
  await git("config", "user.email", "studio@harbor.example");
  await writeFile(join(dir, "README.md"), "# Tidewell\n");
  await writeFile(join(dir, "Tidewell/Chart/TideChart.swift"), "struct TideChart {}\n");
  await writeFile(join(dir, "RELEASE_NOTES.md"), "# Beta 2\n");
  await git("add", ".");
  await git("commit", "-q", "-m", "Tidewell");
}

/** The program's session begins; no model is named, as the stand-in is none. */
export const init = claude.init("");

let calls = 0;
/** A command the agent ran, and what it printed. */
export function ran(command: string, description: string, output = ""): Step[] {
  const id = `ran-${++calls}`;
  return [
    claude.call(id, "Bash", `tool-${id}`, { command, description }),
    claude.result(`tool-${id}`, output, { stdout: output, stderr: "", interrupted: false }),
  ];
}
/** A file the agent changed: the lines taken out and put in. */
export function edited(path: string, at: number, before: string[], after: string[]): Step[] {
  const id = `edit-${++calls}`;
  return [
    claude.call(id, "Edit", `tool-${id}`, { file_path: `{folder}/${path}`, old_string: before.join("\n"), new_string: after.join("\n") }),
    claude.result(`tool-${id}`, `The file ${path} has been updated.`, {
      filePath: path,
      structuredPatch: [
        {
          oldStart: at,
          oldLines: before.length,
          newStart: at,
          newLines: after.length,
          lines: [...before.map((l) => `-${l}`), ...after.map((l) => `+${l}`)],
        },
      ],
    }),
  ];
}
export const says = (text: string): Step => claude.text(`said-${++calls}`, text);
const commit = (message: string): Step => ({ git: ["commit", "--allow-empty", "-q", "-m", message] });
/** Works on until the server stops. */
const working: Step = { until_signal: ["{}"] };

const swellHeight: Step[] = [
  init,
  says("Feet in the US, metres elsewhere, with a setting to override."),
  ...ran("rg -n swellHeight Tidewell", "Find where swell height is shown", "Tidewell/Swell/SwellRow.swift:18"),
  ...edited("Tidewell/Swell/SwellRow.swift", 18, ['Text("\\(swell.metres) m")'], ["Text(swell.formatted(units.swell))"]),
  commit("Swell height by region"),
  { quadit: ["result", "{key}", "Feet for US stations, metres elsewhere, and a units setting.", "checked=unit tests for 14 regions"] },
  { quadit: ["update", "{key}", "status=Done"] },
  ...claude.done("Feet for US stations, metres elsewhere, and a units setting."),
];

/** Everything the screenshots show: a day's talk in the project's Agent chat, and each agent at something. */
export async function playTheDay(stage: Stage) {
  const chat = await stage.chatOf("TDW");

  // The morning's scheduled message, and its answer.
  await stage.play([
    init,
    ...ran("quadit tasks project=TDW label=bug", "Look at the open bugs", "TDW-5, TDW-9"),
    ...claude.done("One new crash overnight, on iPad in split view. It is the one Priya is on in TDW-9, so I added the two reports there."),
  ]);
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  await stage.maya("schedule", "add", chat, "Go through the new crash reports and make a task for each new one.", "daily=09:00", "days=mon,tue,wed,thu,fri", `zone=${zone}`);
  await stage.maya("schedule", "add", chat, "Write a summary of the week for the team.", "daily=16:00", "days=fri", `zone=${zone}`);
  const [, morning] = /([0-9a-f]{8}-[0-9a-f-]{27})/.exec(await stage.maya("--json", "schedule", `chat=${chat}`)) ?? [];
  await stage.maya("do", "schedule.run", JSON.stringify({ id: morning }));
  await stage.until("One new crash overnight", "show", chat);

  // What Maya wants, planned and given out; Forge's part comes back, Scout's goes on.
  await stage.play(
    [
      init,
      says("Two jobs that don't depend on each other. I'll check what we know about the stutter first."),
      ...ran("quadit search stutter", "Look for what testers wrote", "3 comments"),
      ...ran("git log --oneline -5 -- Tidewell/Chart", "See what changed in the chart", "a41c9e2 Hour labels follow the text size"),
      {
        quadit: ["new", "TDW", "Tide chart stutters while scrolling", "assignee=@forge", "labels=ios,bug", "priority=high", "message=Testers see it since the hour labels follow the text size. Find the cause, fix it, and measure before and after."],
      },
      stage.gate("forge-started"),
      {
        quadit: ["new", "TDW", "Release notes for beta 3", "assignee=@scout", "labels=copy", "message=From what was merged since beta 2, in plain words, five lines at most."],
      },
      ...claude.done("Both are under way. Forge is finding out why the chart stutters and will fix it, and Scout is writing the release notes. I'll tell you how each turns out."),
    ],
    [
      init,
      says("The hour labels are measured again on every frame. I'll keep their sizes."),
      stage.gate("scout-started"),
      ...ran("xctrace record --template 'Time Profiler' --launch Tidewell", "Profile the chart while it scrolls", "9.1 ms a frame, 6.2 ms of it in label layout"),
      ...edited("Tidewell/Chart/TideChart.swift", 41, ["let size = label.sizeThatFits(.unspecified)"], ["let size = labelSizes[label.id, default: measure(label)]"]),
      ...ran("xcodebuild test -scheme Tidewell -quiet", "Run the tests", "212 tests passed"),
      commit("Keep the hour labels' sizes while scrolling"),
      { quadit: ["result", "{key}", "The chart scrolls at 120 fps again. The hour labels were measured on every frame; their sizes are now kept.", "checked=212 tests, and scrolling through a year of tides", "measured=9.1 ms a frame before, 2.8 ms after"] },
      { quadit: ["update", "{key}", "status=Done"] },
      ...claude.done("The chart scrolls at 120 fps again."),
    ],
    [init, says("Reading what was merged since beta 2."), ...ran("git log --oneline beta-2..main", "List what was merged", "14 commits"), working],
    [
      init,
      ...ran("quadit show TDW-18", "Read Forge's result", "Done"),
      { sleep_ms: 3000 }, // Forge's program ends a moment after its task is done, and only then can its work be merged
      { quadit: ["task", "merge", "TDW-18"] },
      ...claude.done("The stutter is fixed and merged. The hour labels were measured again on every frame; now their sizes are kept, and a frame takes 2.8 ms instead of 9.1.\n\nScout is still on the release notes."),
    ],
  );
  await stage.say(chat, "Testers say the tide chart stutters while they scroll. Find out why and fix it. And we need release notes for beta 3.");
  await stage.started(2);
  await stage.release("forge-started");
  await stage.started(3);
  await stage.release("scout-started");
  await stage.until("The stutter is fixed and merged", "show", chat);
  const failed = (await stage.starts()).filter((s) => s.exit);
  if (failed.length) throw new Error(`an agent's command failed: ${JSON.stringify(failed)}`);

  // Forge, in the middle of something.
  await stage.play([
    init,
    says("I'll move the path building off the main thread first, then look at what is left."),
    ...planned(["Build the paths in the background", "Redraw only what scrolled into view", "Measure on an iPhone 12"]),
    ...moved(1, "in_progress", "f1"),
    ...ran("rg -n 'Path\\(' Tidewell/Chart", "Find where paths are built", "Tidewell/Chart/TideChart.swift:63"),
    ...edited("Tidewell/Chart/TideChart.swift", 63, ["let path = curve.path(in: rect)"], ["let path = await paths.path(for: curve, in: rect)"]),
    ...ran("xcodebuild test -scheme Tidewell -quiet", "Run the tests", "212 tests passed"),
    ...moved(1, "completed", "f2"),
    ...moved(2, "in_progress", "f3"),
    says("The paths are built in the background now, and all tests pass. Next, only the part that scrolled into view is drawn again."),
    ...ran("rg -n setNeedsDisplay Tidewell/Chart", "Find what asks for a redraw", "Tidewell/Chart/TideChart.swift:88"),
    working,
  ]);
  await stage.maya("comment", "TDW-2", "@forge please go on with this one, the beta needs it.");
  await stage.started(1);

  // Iris: a task handed back, and one under way, beside the question it asked.
  await stage.play([
    init,
    ...ran("quadit show {key}", "Read the task", ""),
    { quadit: ["result", "{key}", "Five screenshots for the App Store, in the order they tell the story: the chart, a station offline, alerts, the widget, the iPad.", "checked=6.9 and 6.5 inch sizes"] },
    ...claude.done("The five screenshots are ready."),
  ]);
  await stage.maya("comment", "WEB-2", "@iris the build is in, you can take these now.");
  await stage.until("five screenshots|Five screenshots", "show", "WEB-2");
}
