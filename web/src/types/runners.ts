// The computers that run agents, as the server sends them
// (internal/core/runners.go, and internal/server/runners.go for what is
// shown with each). They are not synced rows: a page reads them.

import type { Program } from "@/types/core";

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
  folders?: { project_id: string; project_key: string; label: string; mode: string }[];
  accounts?: { program: Program; held_until?: number; held_reason?: string }[];
};
