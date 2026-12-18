// The queue of agents' work as the server sends it (internal/core/runs.go):
// a run, one turn of an agent on a task or a chat, which the server takes
// and starts the agent's program for; why a queued run waits (engine.WaitsFor);
// and what addressing an agent would do now (engine.Outlook). The words
// each can hold are generated from the server (types/runs.gen.ts).

import type { NotificationType } from "@/types/plan";
import { type blockedCauses, type outlooks, type runReasons, type runStates, waitsReasons } from "@/types/runs.gen";
import type { SourceMode } from "@/types/sources";

/**
 * A run's state (core.Run*): requested, claimed and running are open, an
 * agent has at most one open run on a task. not_started never opened.
 */
export type RunState = (typeof runStates)[number];

/** Why a run did not start or failed (core.Run* reasons). */
export type RunReason = (typeof runReasons)[number];

/** One turn of an agent on a task, for one person (core.Run). */
export type Run = {
  id: string;
  /** The agent's session it is a turn of: one per agent and thread. */
  session_id: string;
  agent_id: string;
  /** The thread it works on: a task's or a chat's. */
  thread_id: string;
  project_id: string;
  state: RunState;
  /** Why it did not start or failed (core.Run* reasons); "" otherwise. */
  reason: RunReason | "";
  /** The feed position and type of the inbox item that caused it (the type of the run it goes on from, for one that does). */
  cause_seq?: number;
  cause_type?: NotificationType;
  /** An agent's words caused it, inside a run of its own. */
  by_agent: boolean;
  /** The person it is for; absent only on a run that did not start for want of one. */
  asked_by?: string;
  /** The run it goes on from, after a usage limit or a sign-in stopped that one. */
  continues_run?: string;
  /** The run a person asked again (run.retry) that this one is. */
  retry_of?: string;
  generation: number;
  attempt: number;
  program?: string;
  /** How many changes it made, its own reply apart. */
  changes: number;
  requested_at: number;
  claimed_at?: number;
  /** When the program took the prompt. */
  accepted_at?: number;
  ended_at?: number;
  stop_requested_at?: number;
  stop_requested_by?: string;
  /** When a limit lifts: for a usage limit, when the program said it resets; for run_cap, when the hourly limit lifts. */
  resets_at?: number;
  /** Where it works: the source's mode when claimed, and in a worktree the task's branch and its base once known. */
  place?: RunPlace;
  /** The program's last message, whatever the end. */
  summary?: string;
  /** The model the program ran, as it said at the end. */
  model?: string;
  /** What the run spent, as its program said at the end. */
  usage?: RunUsage;
  /** The files the run changed (at most 200), and how many more did. */
  files?: RunFile[];
  files_more?: number;
  /** A person asked it killed at once. */
  forced?: boolean;
  /** On a run that ended stopped, and no other: whether its program's end was seen (false: the server ended it unseen). */
  stop_confirmed?: boolean;
  updated_seq: number;
};

/**
 * Where a run works in its project's source (core.RunPlace): in place, in
 * its task's worktree on `branch`, made from `base`, or (a chat's run in a
 * worktree source) in the folder's main checkout, with no branch of its own.
 */
export interface RunPlace {
  mode: SourceMode | "main";
  branch?: string;
  base?: string;
}

/** What a run spent (core.RunUsage); a count not told is absent. */
export interface RunUsage {
  model?: string;
  input_tokens?: number;
  output_tokens?: number;
  cache_read_tokens?: number;
  cache_write_tokens?: number;
  context_tokens?: number;
  context_window?: number;
  cost_usd?: number;
  turns?: number;
}

/** A file a run changed, with the lines added and removed (core.RunFile). */
export interface RunFile {
  path: string;
  added: number;
  removed: number;
}

export const isOpenRun = (run: Run) => run.state === "requested" || run.state === "claimed" || run.state === "running";

/**
 * The reasons a run waits that went with the computers (runners design v3.2, 3.4): the server
 * runs the agents itself. Still in runs.gen.ts until it is generated again; never said.
 */
export type GoneWaitsReason = "no_computer" | "no_folder" | "folder_busy" | "offline";
const GONE: readonly string[] = ["no_computer", "no_folder", "folder_busy", "offline"] satisfies GoneWaitsReason[];

/** The reasons runs.gen.ts lists that are still said. */
export const keptWaitsReasons = waitsReasons.filter(
  (r): r is Exclude<(typeof waitsReasons)[number], GoneWaitsReason> => !GONE.includes(r),
);

/**
 * The reasons a run waits that came with the server running the agents itself (runners design
 * v3.2, 3.4 and 3.14), one disposition each. In runs.gen.ts once it is generated again.
 */
export const hostWaitsReasons = [
  "no_source",
  "source_not_ready",
  "source_changing",
  "source_busy",
  "agents_off",
  "agents_elsewhere",
  "agents_unbound",
  "quiet",
  "tree_busy",
  "tree_unknown",
  "tree_foreign",
  "tree_lost",
  "merge_unresolved",
] as const;

/** Why a requested run waits (core.Waits*, 3.4), or "" when it starts next. */
export type WaitsReason =
  "" | Exclude<(typeof waitsReasons)[number], GoneWaitsReason> | (typeof hostWaitsReasons)[number];

/**
 * Why a task that blocks a run's task keeps it waiting (core.BlockedCauses):
 * it is open, or closed with its work maybe not in its base yet.
 */
export type BlockedCause = (typeof blockedCauses)[number] | (typeof treeBlockedCauses)[number];

/**
 * The causes that came with the server's own worktrees (runners design v3.2, 3.6): the blocker's
 * latest tree not known on disk, or lost and the loss not accepted. In runs.gen.ts once it is
 * generated again.
 */
export const treeBlockedCauses = ["work_unknown", "work_lost"] as const;

/**
 * Why a requested run has not started yet (engine.WaitsFor): until when its
 * account is held (account_held); blocked, the task that blocks it (for its
 * project's readers); source_not_ready, the source's state.
 */
export interface WaitsFor {
  reason: WaitsReason;
  /** blocked: the key of the task that blocks its task, given only to a reader of that task's project. */
  task?: string;
  /** blocked: why that task does. */
  cause?: BlockedCause;
  until?: number;
  /** source_not_ready: the source's state, and its words (runners design v3.2, 4.4). */
  source?: { state: string; words?: string };
  /** busy: how many runs the server has going, of how many at once (4.4). */
  busy?: { running: number; parallel: number };
}

/**
 * What would happen now if I addressed an agent on a task (engine.Outlook):
 * it starts, is queued behind its open run there, starts
 * nothing (`none`: it may not read the task; `task_closed`; `no_program`:
 * the agent has none chosen), or why its run would wait, with its facts.
 * Reasons only an agent's words meet (no_asker, run_cap, no_progress)
 * never come to a person.
 */
export interface Outlook {
  outlook:
    (typeof outlooks)[number] | Exclude<WaitsReason, ""> | Extract<RunReason, "no_asker" | "run_cap" | "no_progress">;
  /** blocked: the key of the task that blocks it, given only to a reader of that task's project. */
  task?: string;
  /** blocked: why that task does. */
  cause?: BlockedCause;
  until?: number;
  /** starts: the mode of the source it would start in, in place or in the task's own worktree. */
  mode?: SourceMode;
  /** source_not_ready: the source's state, and its words (runners design v3.2, 4.4). */
  source?: { state: string; words?: string };
  /** busy: how many runs the server has going, of how many at once (4.4). */
  busy?: { running: number; parallel: number };
}
