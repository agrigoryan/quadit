// The agents' stand-in program (internal/runner/fakeagent/standin): what a
// server of the suite finds on its PATH as claude and codex, so that no real
// agent program is ever probed or started. It answers --version and the
// sign-in checks at once, signed in; any other start plays the next script
// of its folder's scripts.json (agents.ts writes them), and records what it
// was started with in record.jsonl beside it.

import { execFile } from "node:child_process";
import { existsSync } from "node:fs";
import { chmod, mkdir, readdir, readFile, rm, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";

const exec = promisify(execFile);

/** The repository's top folder. */
const TOP = fileURLToPath(new URL("../..", import.meta.url));

/** One step of a script (fakeagent.Step): one field set. */
export interface Step {
  /** A line to standard output; {session} and {folder} filled in. */
  out?: string;
  err?: string;
  sleep_ms?: number;
  /** Wait until this file is there (a minute at most): a test's barrier. */
  wait_for?: string;
  /** Block until SIGINT or SIGTERM, then print these lines. */
  until_signal?: string[];
  /** Run git in the folder the program works in, as an agent commits its work. */
  git?: string[];
  /** Run the quadit on the program's PATH with these arguments ({key}: the task's, from the prompt), as an agent does. */
  quadit?: string[];
  touch?: string;
  exit?: number;
}

/**
 * Builds the stand-in into `dir` (bin/fakeagent when CI built it already),
 * and makes `dir`/bin with claude and codex in it, each the stand-in as that
 * program, playing `dir`/scripts.json. Gives that bin folder.
 */
export async function standInPath(dir: string): Promise<string> {
  const built = join(TOP, "bin", "fakeagent");
  let binary = built;
  if (!existsSync(built)) {
    binary = join(dir, "fakeagent");
    await exec("go", ["build", "-o", binary, "./internal/runner/fakeagent/standin"], { cwd: TOP });
  }
  const bin = join(dir, "bin");
  await mkdir(bin, { recursive: true });
  for (const program of ["claude", "codex"]) {
    const env = [
      `FAKEAGENT=${program}`,
      `FAKEAGENT_SCRIPTS=${JSON.stringify(join(dir, "scripts.json"))}`,
      `FAKEAGENT_RECORD=${JSON.stringify(join(dir, "record.jsonl"))}`,
    ];
    // The runner gives a program only the variables it keeps: the stand-in's own come from here.
    await writeFile(join(bin, program), `#!/bin/sh\n${env.join(" ")} exec ${JSON.stringify(binary)} "$@"\n`);
    await chmod(join(bin, program), 0o755);
  }
  return bin;
}

/** Plays `scripts` from the next start on, one a start, the last one again past the end. */
export async function play(dir: string, scripts: Step[][]) {
  await writeFile(join(dir, "scripts.json"), JSON.stringify(scripts));
  // The marks of the starts played so far: the next start is the first again.
  for (const name of await readdir(dir)) {
    if (name.startsWith("scripts.json.start-")) await rm(join(dir, name), { force: true });
  }
}

/** What each start of the stand-in was given, in order. */
export async function starts(
  dir: string,
): Promise<{ argv: string[] | null; dir: string; start: number; ran?: string[]; said?: string; exit?: number }[]> {
  const raw = await readFile(join(dir, "record.jsonl"), "utf8").catch(() => "");
  return raw
    .split("\n")
    .filter((line) => line.startsWith("{"))
    .map((line) => JSON.parse(line) as { argv: string[] | null; dir: string; start: number; ran?: string[] });
}

/** A Claude Code session that says it started, says `words`, and ends with `reply` as its result. */
export function claudeSays(words: string, reply: string, ...more: Step[]): Step[] {
  return [
    {
      out: `{"type":"system","subtype":"init","cwd":"{folder}","session_id":"{session}","tools":["Bash"],"model":"claude-x"}`,
    },
    {
      out: JSON.stringify({
        type: "assistant",
        message: { content: [{ type: "text", text: words }] },
        session_id: "{session}",
      }),
    },
    ...more,
    {
      out: JSON.stringify({
        type: "result",
        subtype: "success",
        is_error: false,
        result: reply,
        session_id: "{session}",
      }),
    },
    { exit: 0 },
  ];
}

/** A Claude Code session that says it started and works until it is stopped. */
export function claudeWorks(words: string, ...before: Step[]): Step[] {
  return [
    {
      out: `{"type":"system","subtype":"init","cwd":"{folder}","session_id":"{session}","tools":["Bash"],"model":"claude-x"}`,
    },
    ...before,
    {
      out: JSON.stringify({
        type: "assistant",
        message: { content: [{ type: "text", text: words }] },
        session_id: "{session}",
      }),
    },
    { until_signal: ["{}"] },
  ];
}
