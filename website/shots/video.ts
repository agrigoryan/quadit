// Records the film at the top of the website: one wish in a project's Agent
// chat, from the message to the finished picture, the whole app in frame.
// Maya asks for an app icon; Claude, who answers in the chat, makes the task
// and gives it to Antigravity; the task shows Antigravity at work, then its
// question with a picture per option; the recommended one is picked in the
// page, Antigravity finishes it, and Claude shows it in the chat. Quadit runs both agents
// itself; the program it starts is a stand-in that plays what they say and
// do here (stage.ts), timed against the film (film.ts). Nobody is seen
// operating the app: no pointer; the page scrolls itself to what comes next.
//
// It starts its own server on a free port with an empty data directory and
// seeds it as capture.ts does (server.ts), without the seed's own icon task.
// The frames go to website/shots/raw/video/ (ignored by git);
// encode-video.sh turns them into website/video/. The film plays once and
// ends on the finished icon, which stays on screen. About two minutes, most
// of it encoding.
//
//   make build
//   node website/shots/video.ts                   # from the repository's root: hero-app
//   node website/shots/video.ts --drift           # hero-app-drift: the camera leans a little toward each change
//   node website/shots/video.ts --captions        # hero-app-captions: a caption per beat
//   node website/shots/video.ts --draft           # the frames alone, nothing encoded

import { execFile } from "node:child_process";
import { rm } from "node:fs/promises";
import { join } from "node:path";
import { promisify } from "node:util";
import type { Page } from "@playwright/test";
import { claude } from "../../web/e2e/standin.ts";
import { type Film, FPS, prepare, startFilm } from "./film.ts";
import { WS, chromium, here, signedIn, startAndSeed } from "./server.ts";
import { antigravity, claudeCode } from "./programs.ts";
import { type Stage, openStage } from "./stage.ts";

const CAPTIONS = process.argv.includes("--captions");
const DRIFT = process.argv.includes("--drift");
const NAME = ["hero-app", DRIFT && "drift", CAPTIONS && "captions"].filter(Boolean).join("-");
const RAW = join(here, "raw/video", NAME);
const ART = join(here, "art");
const WISH = "We need a new app icon for 2.0. Show me three directions first.";
const TITLE = "App icon for 2.0";
const QUESTION = "Which direction for the 2.0 icon?";

async function main() {
  const server = await startAndSeed();
  const browser = await chromium.launch();
  let poster = 0;
  try {
    const context = await signedIn(browser, server.url, { motion: true });
    const stage = await openStage(context.request, server);
    // The seed's own icon task goes to the trash, so there is only the one the film is about.
    await stage.maya("do", "task.delete", JSON.stringify({ id: "TDW-1" }));
    await prepare(context);
    const page = await context.newPage();
    await page.goto(`/${WS}/p/TDW/chat`);
    await page.getByRole("heading", { name: "What should we work on in Tidewell?" }).waitFor();
    await page.getByRole("button", { name: "Hide the side panel" }).click();
    await page.evaluate(() => document.fonts.ready);
    await pictures(page);

    await rm(RAW, { recursive: true, force: true });
    // How far the camera leans in toward a change: never so far that the app leaves the frame.
    const film = await startFilm(page, RAW, { lean: DRIFT ? 1.08 : 1 });
    await play(page, film, stage);
    const { beats, length } = await film.stop();

    // The poster is the question with its pictures: the film begins in an empty chat, which says little.
    poster = Math.round(((beats.find((b) => b.name.startsWith("the pick"))?.at ?? 0) * FPS) / 1000) - 3;
    console.log(`${NAME}: ${(length / 1000).toFixed(1)} s`);
    for (const beat of beats) console.log(`  ${(beat.at / 1000).toFixed(1).padStart(5)} s  ${beat.name}`);
  } catch (err) {
    console.error(err); // first: the film's own frames fail once the browser is closed
    throw err;
  } finally {
    await browser.close();
    await server.stop();
  }
  if (process.argv.includes("--draft")) return;
  const encoded = await promisify(execFile)("bash", [join(here, "encode-video.sh"), NAME, String(poster)]);
  process.stdout.write(encoded.stdout);
}

/**
 * The storyboard. Every hold is film time; each beat is a moment the report
 * names. One change finishes before the next starts, and the page never
 * scrolls while something in it is changing.
 */
async function play(page: Page, film: Film, stage: Stage) {
  // The task opens beside the chat it came from.
  const panel = page.locator("[data-task-panel]");
  const conversation = page.getByRole("log", { name: "Conversation" });
  const caption = (text: string | null) => (CAPTIONS ? film.caption(text) : Promise.resolve());

  // The finished icon, as Claude shows it at the end.
  const icon = /https?:\S*\/f\/\S+/.exec(await stage.maya("upload", join(ART, "icon-tideclock.png")))?.[0];
  if (!icon) throw new Error("the icon's upload gave no address");

  await stage.play(
    [
      ...claudeCode.init,
      stage.gate("plan"),
      ...claudeCode.says("Antigravity draws the icons here. I'll make a task of it, with what 2.0 needs."),
      ...claudeCode.ran("quadit tasks project=TDW label=design", "Look at the design tasks", "TDW-6, TDW-7, TDW-8"),
      stage.gate("give"),
      {
        quadit: ["new", "TDW", TITLE, "assignee=@antigravity", "labels=design", "priority=high", "description=Three directions for the home screen, legible at 29 pt. Maya picks one."],
      },
      ...claudeCode.done("Antigravity is on it, and will ask you to pick one of three."),
    ],
    [
      ...antigravity.init,
      { quadit: ["take", "{key}"] },
      ...antigravity.says("Three directions: a wave, a tide clock and a lighthouse. I'll draw each and try it at the small sizes."),
      stage.gate("draw"),
      ...antigravity.ran("magick icon-*.png -resize 87x87 small-%d.png", "Try each at 29 pt", "3 pictures"),
      ...antigravity.ran("open sheet.png", "Look at them on a busy home screen"),
      stage.gate("ask"),
      {
        quadit: [
          "ask",
          "{key}",
          QUESTION,
          "option=Wave::One bold wave. Strong at large sizes, busy below 40 pt.",
          `file=${join(ART, "icon-wave.png")}`,
          "option=Tide clock::A dial with the moon and the water line. Says what the app does.",
          `file=${join(ART, "icon-tideclock.png")}`,
          "option=Lighthouse::Warm and friendly; the beam turns to noise when small.",
          `file=${join(ART, "icon-lighthouse.png")}`,
          "recommended=2",
          "why=Reads best at 29 pt on a busy home screen.",
          "ask=@maya",
        ],
      },
      ...antigravity.done("The tide clock is my pick. Which one is yours?"),
    ],
    // The task waits for Maya, and Claude hears of it.
    [...claudeCode.init, claude.thought("heard", 900), ...claudeCode.done("Antigravity has three directions for you to pick from, and recommends the tide clock.")],
  );

  film.beat("the project's Agent chat, empty");
  await caption("Say what you want");
  await film.hold(700);
  const box = page.getByRole("textbox", { name: "New message" });
  await box.focus();
  await box.pressSequentially(WISH, { delay: 55 });
  await film.hold(350);
  await box.press("Enter");
  await conversation.getByText(WISH).waitFor();

  film.beat("Claude plans it and gives it to Antigravity");
  await caption("The agent plans it and hands it out");
  await film.hold(700);
  await stage.release("plan");
  await conversation.getByText("Antigravity draws the icons here.").waitFor();
  await film.hold(1500);
  await stage.release("give");
  const reply = conversation.getByText("Antigravity is on it");
  await reply.waitFor();
  const card = conversation.getByRole("link", { name: new RegExp(TITLE) }).last();
  await card.waitFor();
  await film.ring(card);
  await film.lean(card, 1800);
  await film.hold(1700);

  film.beat("the task beside the chat: Antigravity at work");
  await caption("Watch the work, or don't");
  await film.lean(null, 400);
  await film.press(card);
  await panel.getByText("Three directions: a wave").waitFor();
  await film.hold(1200);
  await stage.release("draw");
  await panel.getByText("Ran 2 commands").waitFor();
  await film.hold(1500);

  film.beat("Antigravity asks, with a picture per option");
  await caption("It asks when the call is yours");
  await stage.release("ask");
  const question = panel.getByRole("article", { name: QUESTION });
  await question.getByText("Your answer is needed").waitFor();
  await pictures(page);
  await film.hold(300);
  const tideClock = question.getByRole("article", { name: "Tide clock" });
  await film.scrollTo(tideClock, 700);
  await film.ring(question);
  await film.lean(question, 2400);
  await film.hold(2500);

  // What Antigravity does with the answer, and then Claude with Antigravity's result.
  await stage.started(3);
  await stage.play(
    [
      ...antigravity.init,
      stage.gate("final"),
      ...antigravity.says("Tide clock it is. I'll make the final sizes."),
      ...antigravity.ran("magick tideclock.svg -resize 1024x1024 icon-1024.png", "Make every size", "9 pictures"),
      stage.gate("result"),
      // Done first: a result on an open task would hand it to Maya to look at.
      { quadit: ["update", "{key}", "status=Done"] },
      {
        quadit: ["result", "{key}", "The Tide clock icon, final, at every size from 1024 to 29 pt.", "checked=29, 40 and 60 pt on light and dark wallpapers", `file=${join(ART, "icon-tideclock.png")}`],
      },
      ...antigravity.done("The icon is final."),
    ],
    [...claudeCode.init, stage.gate("tell"), claude.thought("read", 900), ...claudeCode.done(`The new icon is ready, at every size the App Store and the home screen need.\n\n![The Tide clock icon](${icon})`)],
  );

  film.beat("the pick: Tide clock");
  await caption("You pick");
  await film.lean(tideClock, 1600);
  await film.press(tideClock.getByRole("button", { name: "This one", exact: true }));
  await tideClock.getByText("Picked").waitFor();
  await film.ring(tideClock);
  await film.hold(1200);

  film.beat("Antigravity finishes it");
  await caption("It finishes the job");
  await stage.release("final");
  const working = panel.getByText("Tide clock it is.");
  await film.scrollTo(working, 600);
  await film.hold(700);
  await stage.release("result");
  const result = panel.getByRole("article").filter({ hasText: "The Tide clock icon, final" }).last();
  await result.waitFor();
  await panel.getByText("The icon is final.").waitFor();
  await pictures(page);
  await film.scrollTo(result, 700);
  await film.scrollTo(result, 250); // its picture took its room meanwhile
  await film.ring(result);
  await film.lean(result, 1800);
  await film.hold(1700);

  film.beat("the icon, in the chat");
  await caption("And tells you when it's done");
  await film.lean(null, 700);
  await film.press(panel.getByRole("button", { name: "Close", exact: true }));
  await panel.waitFor({ state: "hidden" });
  await film.hold(500);
  await stage.release("tell");
  await conversation.getByText("The new icon is ready").waitFor();
  const shown = conversation.getByRole("img", { name: "The Tide clock icon" });
  await shown.waitFor();
  await pictures(page);
  await film.scrollTo(shown, 500);
  await film.hold(1900);
  film.beat("the last frame, held");
  await film.hold(1000);
}

/** Waits until every picture on the page has loaded. */
async function pictures(page: Page) {
  await page.waitForFunction(() => [...document.images].every((i) => i.complete && i.naturalWidth > 0));
}

await main();
