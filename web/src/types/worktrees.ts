// A task's worktree and the server's acts on it (runners design v3.2, 2.5,
// 2.6 and 3.9): synced rows (4.3) seen by whoever may read the task. A tree
// is allocated when a run first needs it, kept at <data>/agents/work/<id>,
// and stays as the task's history once ended; `end_state` is that history,
// `disk` what is known to be on disk. An operation is a merge of its branch
// or a removal of the tree, one attempt each, run by the machine that runs
// the agents; a removal that finds work at risk stops, and a person confirms
// against what it found (its inventory, read with GET /operations/{id}).

import type * as Server from "@/types/rows.gen";

/** How a tree ended; absent while it is live. */
export type TreeEnd = Server.TreeEnd;

/** What is known to be on disk: nothing, being made, made, gone, or not proven either way. */
export type TreeDisk = Server.DiskState;

/**
 * The tree as its task's readers see it (engine.TreeView): the row
 * (rows.gen.ts Worktree, held to it in rows.check.ts) with its words
 * narrowed, and what the view adds.
 */
export type Worktree = Omit<Server.Worktree, "setup" | "end_state" | "disk" | "untracked" | "bytes"> & {
  /** Files not committed and not ignored, as last seen; the server stops sending it (taken as none). */
  untracked?: number;
  /** Its size on disk, as last seen; the server stops sending it. */
  bytes?: number;
  /** The project's setup script in it. */
  setup: "none" | "running" | "done" | "failed";
  /** Absent while live (isLive). */
  end_state?: TreeEnd;
  disk: TreeDisk;
  /** Of an earlier machine that ran the agents: it can only be abandoned (the binding, as the reader sees it). */
  foreign: boolean;
  /** Where it is on that machine: to the admins of its source's project only. */
  path?: string;
};

/** Whether a tree is live: it has not ended. */
export const isLive = (tree: Pick<Worktree, "end_state">) => !tree.end_state;

export type OperationKind = "merge" | "remove";

/** queued until the machine starts it; running; then its end. unresolved: interrupted where only a person can tell what was done. */
export type OperationState = "queued" | "running" | "done" | "failed" | "unresolved" | "canceled" | "closed";

/** The steps of its one attempt, the last one written; ":before" ones before an act that cannot be taken back. */
export type OperationStep =
  | ""
  | "checked"
  | "merging:before"
  | "merged"
  | "pushing:before"
  | "pushed"
  | "inspected"
  | "moving:before"
  | "moved"
  | "verified"
  | "removing:before"
  | "folder_removed"
  | "deleting_branch:before"
  | "branch_deleted";

/** What an operation's end tells a reader of its task (3.9: the public result, engine.publicResult). */
export interface OperationResult {
  /** A merge's commit in the base. */
  merged?: string;
  /** Whether it was pushed to origin. */
  pushed?: boolean;
  /** A merge's: the commits it brought into the base, and how many of them were pushed. */
  commits?: number;
  pushed_commits?: number;
  /** Its reason by name (a failure's, a refusal's). */
  why?: string;
  /** A conflict's paths, or those in the way, or changed in the checkout. */
  paths?: string[];
  /** A removal's: what it found at risk, in counts. */
  at_risk?: InventoryCounts;
  /** A removal's: the inventory it found (or its person confirmed). */
  inventory?: string;
  /** An --ask's: the decision a person is asked on. */
  decision?: string;
  /** An --ask's: what a person is asked to approve. */
  head?: string;
  base?: string;
  may_push?: boolean;
  /** An --ask whose run had ended: no decision was made. */
  no_decision?: string;
}

/** An operation as a reader of its task sees it; its origin only to whom may read the chat it came from. */
export type Operation = {
  id: string;
  kind: OperationKind;
  /** run (a chat's agent), approval (a person's yes), person (a person's merge or removal), system (a direct task's merge when its agent finished, policy auto; the clean-up after a merge). */
  origin?: "run" | "approval" | "person" | "system";
  task_id?: string | null;
  worktree_id: string;
  source_id?: string;
  state: OperationState;
  step?: OperationStep;
  /** A done one's outcome, or a failed or canceled one's reason; "" while open or closed. */
  outcome: string;
  result?: OperationResult | null;
  /** A person's merge or removal: who asked. A run's merge: only to whom may read its chat. */
  asked_by?: string | null;
  ask?: boolean | null;
  chat_thread_id?: string | null;
  run_id?: string | null;
  decision_id?: string | null;
  /** A confirming removal: the inventory its person confirmed; a removal that stopped for risk: the one it found. */
  inventory_id?: string | null;
  ended_by?: string | null;
  created_at: number;
  started_at?: number | null;
  ended_at?: number | null;
  /** Of an earlier machine: it reads unresolved and can only be closed. */
  foreign?: boolean;
  /** A merge asked by an agent, to a reader who does not see its origin. */
  by_agent?: boolean;
  updated_seq: number;
};

/** Counts of what a removal would lose. */
export interface InventoryCounts {
  commits: number;
  changed: number;
  untracked: number;
  refs: number;
}

/** A ref that a removal deletes, by name, type and full id. */
export interface BoundRef {
  name: string;
  type: string;
  oid: string;
}

/** A file as a removal's inspection found it. */
export interface PathFact {
  path: string;
  kind?: string;
  size?: number;
}

/** What a removal's inspection found (the runner's place.Inventory), as far as a page shows it. */
export interface InventoryFacts {
  branch?: BoundRef;
  /** Every ref that disappears, the branch first. */
  refs?: BoundRef[];
  /** Commits on no other ref: lost with the branch. */
  at_risk?: string[];
  conflicts?: string[];
  /** Paths whose index entry differs from HEAD's. */
  staged?: string[];
  working?: { fact: PathFact; deleted?: boolean }[];
  untracked?: PathFact[];
  /** Files in its git folder a person may have put there (H2). */
  admin?: PathFact[];
  ignored_files?: number;
  ignored_bytes?: number;
}

/**
 * What a removal found, once, as the page reads it from the operation
 * (detail/tree-data.ts inventoryOf): `id` is what a confirmation names (the
 * result's inventory), and it holds only if a new look finds the same.
 */
export interface Inventory {
  id: string;
  /** tree: a registered worktree; folder: a plain folder; admin_dir: git's record alone; branch: a branch alone. */
  mode: "tree" | "folder" | "admin_dir" | "branch";
  facts: InventoryFacts;
}

/**
 * A step as its readers see it; `data` its facts (seam.StepFacts): the
 * inspected step's is the inventory the removal took, its mode's facts as
 * base64 of their JSON (a Go []byte).
 */
export interface OperationStepRead {
  n: number;
  step: OperationStep;
  at: number;
  data?: {
    inventory?: { id: string; mode: Inventory["mode"]; digest: string; at_risk: boolean; facts?: string | null };
  } | null;
}

/** GET /operations/{id}: the operation, and for whom may read them its words, steps and a removal's inventory. */
export interface OperationRead {
  operation: Operation & {
    diagnostics?: string;
    steps?: OperationStepRead[];
    /** A removal's inventory, its facts its mode's (runner/place); read from its inspected step where absent. */
    inventory?: { id: string; mode: Inventory["mode"]; digest: string; at: number; facts: unknown } | null;
  };
}
