// The computers that run agents, as the server sends them
// (internal/core/runners.go, and internal/server/runners.go for what is
// shown with each). They are not synced rows: a page reads them.

import type { Program } from "@/types/core";
import type {
  FolderMode as FolderModeWord,
  KeptReason as KeptReasonWord,
  MergeMode as MergeModeWord,
  PushMode as PushModeWord,
} from "@/types/rows.gen";

/** A computer that runs agents for its owner (core.Runner). */
export type Runner = {
  id: string;
  owner_id: string;
  name: string;
  /** Of the runner, as it said when it last registered. */
  version?: string;
  /** The programs it found; none until it first registers. */
  programs?: RunnerProgram[];
  /** How many runs it takes at once, 1 to 8. */
  parallel: number;
  paused: boolean;
  seen_at?: number;
  created_at: number;
  removed_at?: number;
};

/** A program a computer found, as it said when it last registered (core.RunnerProgram). */
export type RunnerProgram = {
  program: Program;
  version?: string;
  signed_in: boolean;
  checked_at: number;
};

/**
 * A computer as GET /runners shows it: to every member, its name, owner,
 * whether it is online or when last seen, and whether it is paused; to its
 * owner and admins (`details`), also its folders (of projects the reader
 * may read), programs, version and accounts.
 */
export type Computer = Runner & {
  online: boolean;
  details: boolean;
  folders?: ComputerFolder[];
  accounts?: { program: Program; held_until?: number; held_reason?: string }[];
};

/** How a computer works in a folder (core.FolderModes): in the folder itself, or in a worktree for each task. */
export type FolderMode = FolderModeWord;
/** A worktree folder's merge: a chat's agent merges its tasks' finished branches by itself (auto) or asks first. */
export type MergeMode = MergeModeWord;
/** A worktree folder's push: it then pushes the base (after_merge) or never. */
export type PushMode = PushModeWord;

/** Why a computer keeps a worktree whose task is closed (core.KeptReasons). */
export type KeptReason = KeptReasonWord;

/**
 * A computer's folder for a project, as its owner and admins see it: its
 * label, mode and base (worktree mode; absent: the computer chooses), and
 * the live worktrees made from it, of tasks the reader may read.
 */
export interface ComputerFolder {
  project_id: string;
  project_key: string;
  label: string;
  mode: FolderMode;
  base?: string;
  /** A worktree folder's (missing on one in place). */
  merge?: MergeMode;
  push?: PushMode;
  worktrees?: ComputerWorktree[];
}

/**
 * A task's own worktree on a computer (core.Worktree), a synced row
 * (worktree.updated) seen by whoever may read the task: its branch and
 * base, what it holds as the computer last told (HEAD, commits ahead of
 * and behind the base, files not committed, whether pushed and whether in
 * the base), its size, and why it is kept once its task is closed.
 */
export type Worktree = {
  id: string;
  runner_id: string;
  project_id: string;
  task_id: string;
  branch: string;
  base?: string;
  base_commit?: string;
  head?: string;
  ahead: number;
  behind: number;
  dirty: number;
  pushed: boolean;
  merged: boolean;
  bytes?: number;
  kept?: KeptReason;
  /** When the computer last told what it holds; absent until a run's end or a sweep. */
  told_at?: number;
  created_at: number;
  /** When the computer said it is gone, or the computer was removed. */
  removed_at?: number;
  updated_seq: number;
};

/**
 * A worktree as its computer's folder shows it, to the computer's owner and
 * admins: with its path on the computer and its task's key; to the owner
 * alone, the agents' sessions made in it.
 */
export type ComputerWorktree = Worktree & { path: string; task_key: string; sessions?: WorktreeSession[] };

/**
 * An agent's program session made in a worktree, which its computer's
 * owner may go on with by hand: of the agent's conversation on the task,
 * at its generation (a run of that generation and program is one of it).
 */
export interface WorktreeSession {
  agent_id: string;
  program: string;
  session: string;
  generation: number;
}
