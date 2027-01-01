// The agents' stand-in program (internal/runner/fakeagent/standin): what a
// server of the suite finds on its PATH as claude, codex and agy, so that no real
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
  /** Run the quadit on the program's PATH with these arguments ({key}: the task's or the chat's, from the prompt), as an agent does. */
  quadit?: string[];
  touch?: string;
  /** Wait for the next message given while it works (a minute at most), and say it was taken. */
  hear?: boolean;
  /** Wait until its input is closed, as a program whose work is done does before it ends. */
  closed?: boolean;
  /** "SIGINT": caught and passed over from now on; an until_signal after it waits for SIGTERM alone. */
  ignore?: "SIGINT";
  exit?: number;
}

/**
 * Builds the stand-in into `dir` (bin/fakeagent when CI built it already),
 * and makes `dir`/bin with claude, codex and agy in it, each the stand-in as that
 * program, playing `dir`/scripts.json; `more` is what else it reads of the
 * environment, {program} and {dir} in it filled in. Gives that bin folder.
 */
export async function standInPath(dir: string, more: Record<string, string> = {}): Promise<string> {
  const built = join(TOP, "bin", "fakeagent");
  let binary = built;
  if (!existsSync(built)) {
    binary = join(dir, "fakeagent");
    await exec("go", ["build", "-o", binary, "./internal/runner/fakeagent/standin"], { cwd: TOP });
  }
  const bin = join(dir, "bin");
  await mkdir(bin, { recursive: true });
  for (const program of ["claude", "codex", "agy"]) {
    const env = [
      `FAKEAGENT=${program}`,
      `FAKEAGENT_SCRIPTS=${JSON.stringify(join(dir, "scripts.json"))}`,
      `FAKEAGENT_RECORD=${JSON.stringify(join(dir, "record.jsonl"))}`,
      ...Object.entries(more).map(
        ([name, value]) => `${name}=${JSON.stringify(value.replace("{program}", program).replace("{dir}", dir))}`,
      ),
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
  // The marks of the starts played so far, and their record: the next start is the first again.
  for (const name of await readdir(dir)) {
    if (name.startsWith("scripts.json.start-") || name === "record.jsonl") await rm(join(dir, name), { force: true });
  }
}

/** A line the stand-in recorded (fakeagent.Record): a start, a command it ran, or a signal it caught. */
export interface Start {
  argv: string[] | null;
  dir: string;
  stdin: string;
  start: number;
  ran?: string[];
  said?: string;
  /** A message given while it worked, and taken. */
  heard?: string;
  exit?: number;
  signal?: string;
}

/** What each start of the stand-in was given since the scripts it plays were set, in order. */
export async function starts(dir: string): Promise<Start[]> {
  const raw = await readFile(join(dir, "record.jsonl"), "utf8").catch(() => "");
  return raw
    .split("\n")
    .filter((line) => line.startsWith("{"))
    .map((line) => JSON.parse(line) as Start);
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

/**
 * Claude Code's stream-json lines, one a step, as the server's reader of it
 * takes them (internal/runner/agent/claude.go). Each message has an id of
 * its own: a block's whole line ends the block its stream began.
 */
export const claude = {
  init: (model = "claude-x"): Step => ({
    out: JSON.stringify({
      type: "system",
      subtype: "init",
      cwd: "{folder}",
      session_id: "{session}",
      tools: ["Bash", "Edit"],
      model,
    }),
  }),
  /** A whole message of one block: a text, a thinking (`ms` long), or a tool's call. */
  text: (id: string, text: string, usage?: { model: string; input: number; output: number }): Step =>
    assistant(id, [{ type: "text", text }], usage),
  thought: (id: string, ms: number): Step => ({
    out: JSON.stringify({
      type: "assistant",
      message: { id, content: [{ type: "thinking", thinking: "", signature: "s" }] },
      thinking_duration_ms: ms,
      session_id: "{session}",
    }),
  }),
  call: (id: string, tool: string, toolID: string, input: Record<string, unknown>): Step =>
    assistant(id, [{ type: "tool_use", id: toolID, name: tool, input }]),
  /** A tool's result, with what Claude Code keeps of it beside. */
  result: (toolID: string, content: string, kept?: unknown, failed = false): Step => ({
    out: JSON.stringify({
      type: "user",
      message: { role: "user", content: [{ type: "tool_result", tool_use_id: toolID, content, is_error: failed }] },
      ...(kept === undefined ? {} : { tool_use_result: kept }),
      session_id: "{session}",
    }),
  }),
  /** A message begun, streamed (--include-partial-messages): its block `kind` at 0 begins. */
  begin: (id: string, kind: "text" | "thinking"): Step[] => [
    stream({ type: "message_start", message: { id, model: "claude-x" } }),
    stream({ type: "content_block_start", index: 0, content_block: { type: kind } }),
  ],
  /** More words of the text being said in a streamed message. */
  says: (words: string): Step =>
    stream({ type: "content_block_delta", index: 0, delta: { type: "text_delta", text: words } }),
  /** The session's end, done, with its final words (the agent's reply) and the process's usage. */
  done: (reply: string, usage?: Record<string, unknown>): Step[] => [
    {
      out: JSON.stringify({
        type: "result",
        subtype: "success",
        is_error: false,
        result: reply,
        num_turns: 1,
        ...(usage ? { modelUsage: usage } : {}),
        session_id: "{session}",
      }),
    },
    { exit: 0 },
  ],
};

function assistant(id: string, content: unknown[], usage?: { model: string; input: number; output: number }): Step {
  return {
    out: JSON.stringify({
      type: "assistant",
      message: {
        id,
        ...(usage ? { model: usage.model, usage: { input_tokens: usage.input, output_tokens: usage.output } } : {}),
        content,
      },
      session_id: "{session}",
    }),
  };
}

function stream(event: Record<string, unknown>): Step {
  return { out: JSON.stringify({ type: "stream_event", event, session_id: "{session}" }) };
}

/** The steps of the agent's plan made with the task tools: `subjects` created, pending. */
export function planned(subjects: string[]): Step[] {
  return subjects.flatMap((subject, i) => [
    claude.call(`plan-c${i}`, "TaskCreate", `task-c${i}`, { subject, description: subject }),
    claude.result(`task-c${i}`, `Task #${i + 1} created`, { task: { id: String(i + 1), subject } }),
  ]);
}

/** A task of the plan (1 the first) moved to `status`: in_progress or completed. */
export function moved(n: number, status: "in_progress" | "completed", tag: string): Step[] {
  return [
    claude.call(`plan-${tag}`, "TaskUpdate", `task-${tag}`, { taskId: String(n), status }),
    claude.result(`task-${tag}`, `Updated task #${n} status`, {
      success: true,
      statusChange: { from: "", to: status },
    }),
  ];
}
