// The bundled quadit's runner commands, as the app runs them for the
// agents on this computer (`quadit help runner`, internal/cli/runner*.go):
// the one place that knows their arguments, what each reads and prints,
// and what serve's exit codes mean. Always the quadit the app carries,
// never one on the PATH, so the app runs the commands it was built with;
// always with the settings folder the quadit command uses by default (no
// QUADIT_CONFIG), so the app and a terminal on this computer are the same
// computer. What finds Claude Code and Codex (serve, and status --probe)
// gets the login shell's PATH, found once and kept until Check again asks
// for it anew; the other commands need none, and wait for no shell. None
// of the app's QUADIT_ settings reach them.

import { spawn } from "node:child_process";
import { isAbsolute } from "node:path";
import { withoutQuadit, withPath } from "@/main/child-env";
import type { Child, Spawn } from "@/main/child-process";
import { COMPUTER_FIELDS } from "@/shared/bridge";

/**
 * This computer as `quadit runner status --json` says it: what is on it,
 * with no server asked (internal/runner/status.go, Status, the one
 * definition of this shape). Its token is never in it.
 */
export interface ComputerDetail {
  version: string;
  /** Null when this computer is not set up to run agents. */
  setup: {
    server: string;
    workspace: { id: string; slug: string; name: string };
    computer: { id: string; name: string };
  } | null;
  /** Whether a runner serves this computer now, the app's or another. */
  serving: boolean;
  folders: {
    project_id: string;
    project: string;
    path: string;
    label: string;
    tied: boolean;
    /** How it is worked in; absent from a quadit that does not say it. */
    mode?: "worktree" | "in_place";
    /** In worktree mode, the branch its worktrees are made from; absent or empty: origin's default. */
    base?: string;
    /** In worktree mode, how a chat's agent merges its tasks' branches, and whether it pushes after. */
    merge?: "auto" | "ask";
    push?: "after_merge" | "never";
  }[];
  /** The agent programs as they were last looked at (`--probe` looks now). */
  programs: {
    program: string;
    found: boolean;
    version: string;
    signed_in: boolean;
    /** How it is signed in; "unknown" often (a key in the environment, a cloud provider). */
    sign_in: "subscription" | "api_key" | "unknown";
    /** When it was looked at (RFC 3339); absent or empty when it never was. */
    probed_at?: string;
  }[];
  runs: { run: string; task: string; agent: string; state: string; words: string; since: string; folder: string }[];
  closed: { why: string; folder: string; run: string; task: string; words: string }[];
}

/** A command run to its end: what it printed, and its exit code (null when it was ended by a signal or never ran). */
export interface Ran {
  code: number | null;
  stdout: string;
  stderr: string;
}

/** Runs a program to its end, `input` written to its standard input (Node's child_process.spawn, by default). */
export type RunToEnd = (
  binary: string,
  args: string[],
  options: { env: NodeJS.ProcessEnv; input: string },
) => Promise<Ran>;

/**
 * How a command that changes this computer went: done, or not, with its
 * exit code (null: it was ended, or never ran) and what it said. What it
 * said stays in the app (main/computer.ts words it for a page).
 */
export type Done = { ok: true; words?: string } | { ok: false; code: number | null; words: string };

/** How `quadit runner worktree remove` exits when it refuses a worktree that holds work found nowhere else. */
export const WORKTREE_HOLDS = 3;

/** How `quadit runner serve` ended: what its exit code says ("served": another runner serves this computer; "unusable": it was run wrongly, and would be again). */
export type ServeEnd = "stopped" | "served" | "removed" | "unusable" | "failed";

export interface RunnerCliParts {
  /** The bundled quadit; null where this build has none (a run from source). */
  binary: string | null;
  /** The app's environment, which the commands get without its QUADIT_ settings. */
  env: NodeJS.ProcessEnv;
  /** The PATH of the person's login shell (login-shell.ts). */
  shellPath(): Promise<string>;
  runToEnd: RunToEnd;
  spawn: Spawn;
}

/** How a folder is tied: its mode, and the branch its worktrees are made from. */
export interface FolderPlace {
  mode?: "worktree" | "in_place";
  base?: string;
  /** A worktree folder's: whether a chat's agent merges its tasks' branches by itself or asks first. */
  merge?: "auto" | "ask";
  /** A worktree folder's: whether it then pushes the base, or never does. */
  push?: "after_merge" | "never";
}

/** The forms of what reaches a command's arguments (the bridge holds a page's request to the same: shared/bridge.ts, COMPUTER_FIELDS). */
const PROJECT_KEY = COMPUTER_FIELDS.project;
const ID = COMPUTER_FIELDS.id;
const BASE_BRANCH = COMPUTER_FIELDS.base;

/** The longest a command is waited for: status asks each agent program for its version and sign-in. */
const COMMAND_LIMIT_MS = 60_000;

export class RunnerCli {
  readonly available: boolean;
  /** The login shell's PATH, found once (and again when asked). */
  private path: Promise<string> | null = null;

  constructor(private parts: RunnerCliParts) {
    this.available = parts.binary !== null;
  }

  /**
   * This computer as `quadit runner status --json` says it: cheap, it
   * starts no program and takes no lock, its programs as they were last
   * looked at. With `probe`, the programs are asked now (their version and
   * sign-in), which can take tens of seconds, on the login shell's PATH;
   * `again` finds that PATH anew first (a program installed since). Throws,
   * with a sentence, when it cannot be read.
   */
  async status({ probe = false, again = false } = {}): Promise<ComputerDetail> {
    if (again) this.path = null;
    const ran = await this.run(["runner", "status", "--json", ...(probe ? ["--probe"] : [])], "", probe);
    if (ran.code !== 0) throw new Error(said(ran, "This computer's agents could not be looked at"));
    try {
      const detail = JSON.parse(ran.stdout) as ComputerDetail;
      if (typeof detail === "object" && detail !== null && Array.isArray(detail.programs)) return detail;
    } catch {
      // Said below.
    }
    throw new Error("The quadit command said something about this computer's agents that the app cannot read.");
  }

  /**
   * Sets this computer up as the computer `computer` (its id, name and
   * token) that `server` made in the workspace `workspace` (its slug):
   * `quadit runner join`, the computer on its standard input; refused while
   * a runner serves this computer. The token
   * goes there and nowhere else: not in an argument, not in the
   * environment, not in a log.
   */
  join(server: string, workspace: string, computer: { computer: string; name: string; token: string }): Promise<Done> {
    // One argument: a slug may start with a dash.
    return this.change(["runner", "join", server, `--workspace=${workspace}`], JSON.stringify(computer));
  }

  /**
   * Ties `folder` (an absolute path) to the project `project` (its key, or its id):
   * `quadit runner add`, which checks the folder by its rules; with `mode`
   * (worktree or in place; absent, the command decides by the folder),
   * `base` (the branch worktrees are made from, "" origin's default; one
   * argument, so no parser reads it as a switch; absent, the folder's own
   * is kept), and a worktree folder's `merge` and `push`. As the computer `computer` only (guarded, below).
   * Throws, running nothing, for a key, folder, mode or base not of their
   * form.
   */
  add(computer: string, project: string, folder: string, place: FolderPlace = {}): Promise<Done> {
    if (!(PROJECT_KEY.test(project) || ID.test(project)) || !isAbsolute(folder))
      throw new Error("not a project's key and a folder");
    const { mode, base, merge, push } = place;
    if (mode !== undefined && mode !== "worktree" && mode !== "in_place") throw new Error("not a folder's mode");
    if (base !== undefined && base !== "" && !BASE_BRANCH.test(base)) throw new Error("not a branch's name");
    if (merge !== undefined && merge !== "auto" && merge !== "ask") throw new Error("not a folder's merge");
    if (push !== undefined && push !== "after_merge" && push !== "never") throw new Error("not a folder's push");
    return this.change(
      guarded(computer, [
        "add",
        project,
        folder,
        ...(mode ? ["--mode", mode] : []),
        ...(base !== undefined ? [`--base=${base}`] : []),
        ...(merge ? ["--merge", merge] : []),
        ...(push ? ["--push", push] : []),
      ]),
    );
  }

  /**
   * Removes the worktree of the task `task` (its id) here and its branch:
   * `quadit runner worktree remove`, which refuses one that holds work
   * found nowhere else (exit WORKTREE_HOLDS, saying what) unless `discard`
   * (`--discard`, which says first what is lost); as the computer
   * `computer` only. Done, its words are what it said it did (what went
   * with it, whether its branch stays). Throws, running nothing, for an id
   * not of its form.
   */
  removeWorktree(computer: string, task: string, { discard = false } = {}): Promise<Done> {
    if (!ID.test(task)) throw new Error("not a task's id");
    return this.change(guarded(computer, ["worktree", "remove", task, ...(discard ? ["--discard"] : [])]), "", true);
  }

  /** No folder for the project `project` (its id or key) any more: `quadit runner remove`, as the computer `computer` only. */
  remove(computer: string, project: string): Promise<Done> {
    return this.change(guarded(computer, ["remove", project]));
  }

  /**
   * Removes this computer on its server with its own token, then its setup
   * here: `quadit runner forget`, which removes nothing when the server
   * cannot be reached (exit 5). With `local`, only the setup here
   * (`--local`). Both refuse while a runner serves this computer (exit 3),
   * and as the computer `computer` only.
   */
  forget(computer: string, { local = false } = {}): Promise<Done> {
    return this.change(guarded(computer, ["forget", ...(local ? ["--local"] : [])]));
  }

  /**
   * Gets `quadit runner serve --stop-on-stdin-close` ready (its
   * environment, which may wait for the login shell), and gives the
   * function that starts it, synchronously, its output to the file open at
   * `log`: whoever starts it checks, with nothing awaited between, that it
   * is still wanted. Closing its standard input stops it, as Ctrl-C does,
   * and it stops too if the app is gone. As the computer `computer` only:
   * another setup here, it exits 4. Throws where this build has no quadit.
   */
  async serve(computer: string): Promise<(log: number) => Child> {
    const binary = this.binaryOrThrow();
    const env = await this.env(true);
    return (log) =>
      this.parts.spawn(binary, guarded(computer, ["serve", "--stop-on-stdin-close"]), {
        env,
        stdio: ["pipe", log, log],
        windowsHide: true,
      });
  }

  /**
   * What an exit of serve says (`quadit help runner`): 0 stopped as asked;
   * 2 its arguments were wrong; 3 another runner serves; 4 the computer is
   * gone, or the setup here is not the computer the app means; anything
   * else (1, or ended by a signal: null) failed.
   */
  static ended(code: number | null): ServeEnd {
    if (code === 0) return "stopped";
    if (code === 2) return "unusable";
    if (code === 3) return "served";
    if (code === 4) return "removed";
    return "failed";
  }

  /** Runs a command that changes this computer; `telling`, what it printed is kept when it is done too. */
  private async change(args: string[], input = "", telling = false): Promise<Done> {
    const ran = await this.run(args, input);
    if (ran.code === 0) return telling && ran.stdout.trim() ? { ok: true, words: ran.stdout.trim() } : { ok: true };
    return { ok: false, code: ran.code, words: said(ran, `quadit ${args.slice(0, 2).join(" ")} failed`) };
  }

  /** Runs a command to its end; what it printed has every token-shaped string blanked before anything reads it. */
  private async run(args: string[], input = "", findsPrograms = false): Promise<Ran> {
    const binary = this.binaryOrThrow();
    const ran = await this.parts.runToEnd(binary, args, { env: await this.env(findsPrograms), input });
    return { code: ran.code, stdout: blankTokens(ran.stdout), stderr: blankTokens(ran.stderr) };
  }

  /** The commands' environment: the app's, without its QUADIT_ settings; with the login shell's PATH for one that finds the agent programs. */
  private async env(findsPrograms: boolean): Promise<NodeJS.ProcessEnv> {
    const env = withoutQuadit(this.parts.env);
    if (!findsPrograms) return env;
    this.path ??= this.parts.shellPath();
    return withPath(env, await this.path);
  }

  private binaryOrThrow(): string {
    if (!this.parts.binary) throw new Error("This copy of the app carries no quadit command to run agents with.");
    return this.parts.binary;
  }
}

/**
 * `command` of `quadit runner`, as the computer `computer` only (`quadit
 * runner --computer ID COMMAND`): the quadit command itself refuses when
 * the setup on disk is not that computer (set up again in a terminal
 * meanwhile, say), and never makes a setup. What the app checked a moment
 * before cannot have changed under it.
 */
function guarded(computer: string, command: string[]): string[] {
  return ["runner", "--computer", computer, ...command];
}

/**
 * What has the shape of a token the server makes (auth.NewAPIToken: qd_,
 * 8 characters, _, 40 more; a little looser, so a cut or longer one is
 * caught too).
 */
const TOKEN_SHAPED = /qd_[A-Za-z0-9_-]{8}_[A-Za-z0-9_-]{8,}/g;

/** `text` with every token-shaped string blanked: a server that reflects a token back gets it nowhere. */
export function blankTokens(text: string): string {
  return text.replace(TOKEN_SHAPED, "qd_…");
}

/** What a command that failed said, in its own words (its last lines on standard error), or `otherwise`. */
function said(ran: Ran, otherwise: string): string {
  const words = ran.stderr.trim() || ran.stdout.trim();
  return words || `${otherwise} (${ran.code === null ? "it was stopped" : `exit code ${ran.code}`}).`;
}

/** Runs a program to its end with Node's spawn, ended after a minute. */
export const runToEnd: RunToEnd = (binary, args, { env, input }) =>
  new Promise((done) => {
    const child = spawn(binary, args, { env, windowsHide: true, timeout: COMMAND_LIMIT_MS });
    let stdout = "";
    let stderr = "";
    child.stdout.on("data", (chunk: Buffer) => (stdout += chunk.toString()));
    child.stderr.on("data", (chunk: Buffer) => (stderr += chunk.toString()));
    child.once("error", (err) => done({ code: null, stdout, stderr: stderr || err.message }));
    child.once("close", (code) => done({ code, stdout, stderr }));
    // A program that is gone before it read its input closes it: the write fails, and its exit says why.
    child.stdin.on("error", () => {});
    child.stdin.end(input);
  });
