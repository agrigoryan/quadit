// The queue of agents' work as the server sends it (internal/core/runs.go):
// a run, one turn of an agent on a task that a person's computer takes and
// starts the agent's program for; why a queued run waits (engine.WaitsFor);
// and what addressing an agent would do now (engine.Outlook). The words
// each can hold are generated from the server (types/runs.gen.ts).

import type { NotificationType } from "@/types/plan";
import type { FolderMode } from "@/types/runners";
import type { blockedCauses, outlooks, runReasons, runStates, waitsReasons } from "@/types/runs.gen";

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
  /** The person it is for, whose computers may take it; absent only on a run that did not start for want of one. */
  asked_by?: string;
  /** The run it goes on from, after a usage limit or a sign-in stopped that one. */
  continues_run?: string;
  /** The run a person asked again (run.retry) that this one is. */
  retry_of?: string;
  generation: number;
  runner_id?: string;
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
  /** The name of the computer that took it. */
  machine_name?: string;
  /** Where it works in that computer's folder: the folder's mode when claimed, and in a worktree the task's branch and its base once the computer said. */
  place?: RunPlace;
  /** The program's last message, whatever the end. */
  summary?: string;
  /** The model the program ran, as its computer said at the end. */
  model?: string;
  /** What the run spent, as its computer said at the end. */
  usage?: RunUsage;
  /** The files the run changed (at most 200), and how many more did. */
  files?: RunFile[];
  files_more?: number;
  /** A person asked it killed at once. */
  forced?: boolean;
  /** On a run that ended stopped, and no other: whether its computer reported that end itself (false: the server ended it). */
  stop_confirmed?: boolean;
  updated_seq: number;
};

/**
 * Where a run works in its computer's folder (core.RunPlace): in place, in
 * its task's worktree on `branch`, made from `base`, or (a chat's run in a
 * worktree folder) in the folder's main checkout, with no branch of its own.
 */
export interface RunPlace {
  mode: FolderMode | "main";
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

/** Why a requested run waits (core.Waits*), or "" when a computer takes it at its next call. */
export type WaitsReason = "" | (typeof waitsReasons)[number];

/**
 * Why a task that blocks a run's task keeps it waiting (core.BlockedCauses):
 * it is open, or closed with its work maybe not in its base yet.
 */
export type BlockedCause = (typeof blockedCauses)[number];

/** A computer by its name, with when it last called (engine.ComputerSeen). */
export interface ComputerSeen {
  name: string;
  seen_at?: number;
}

/**
 * Why no computer of its person's has taken a requested run yet
 * (engine.WaitsFor): the computer closest to taking it, until when its
 * account is held (account_held), and, offline, each computer that would
 * take it were it online; blocked, the task that blocks it (for its
 * project's readers).
 */
export interface WaitsFor {
  reason: WaitsReason;
  /** blocked: the key of the task that blocks its task, given only to a reader of that task's project. */
  task?: string;
  /** blocked: why that task does. */
  cause?: BlockedCause;
  /** blocked, closed (working, not_merged, not_known): the computer whose worktree or run of that task is waited for (for its project's readers). */
  computer?: string;
  /** blocked, closed: that computer's id, given with its name. */
  computer_id?: string;
  until?: number;
  offline?: readonly ComputerSeen[];
}

/**
 * What would happen now if I addressed an agent on a task (engine.Outlook):
 * it starts (on `computer`), is queued behind its open run there, starts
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
  /** blocked: why that task does; closed, with the computer its work is waited on, by name and id (for its project's readers). */
  cause?: BlockedCause;
  computer?: string;
  computer_id?: string;
  until?: number;
  offline?: readonly ComputerSeen[];
  /** starts: the mode of the folder it would start in on that computer, in place or in the task's own worktree. */
  mode?: FolderMode;
}
