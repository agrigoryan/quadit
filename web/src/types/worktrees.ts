// A task's own worktree (core.Worktree), a synced row (worktree.updated)
// seen by whoever may read the task: its branch and base, what it holds as
// last told (HEAD, commits ahead of and behind the base, files not
// committed, whether pushed and whether in the base), its size, and why it
// is kept once its task is closed.

import type { KeptReason as KeptReasonWord } from "@/types/rows.gen";

/** Why a worktree is kept once its task is closed (core.KeptReasons). */
export type KeptReason = KeptReasonWord;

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
  /** When it was last told what it holds; absent until a run's end. */
  told_at?: number;
  created_at: number;
  /** When it was said to be gone. */
  removed_at?: number;
  updated_seq: number;
};
