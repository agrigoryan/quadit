// A person's act that needs the host that runs the agents (runners design
// v3.2, 2.1 and 3.11): any server writes it as a request, the route answers
// 202 with it, and only the holder does it and answers. The page follows it
// to its answer. Install admins see every one; its asker and, for a
// source's, the project's admins see it too. Never an id of a run or an
// operation in it: counts only.

export type HostRequestKind =
  | "source_set"
  | "source_clear"
  | "source_repin"
  | "probe"
  | "sign_in"
  | "quarantine_clear"
  | "leftovers"
  | "tree_inspect"
  | "op_close"
  | "chat_folder_remove";

/** open until the holder answers: done, or refused with a reason. */
export type HostRequestState = "open" | "done" | "refused";

/** Why the holder refused one; "" while open or done. */
export type HostRequestReason =
  | ""
  | "interrupted"
  | "in_use"
  | "source_changed"
  | "not_found"
  | "still_held"
  | "not_allowed"
  // A source set whose folder another project's source has (path_taken), or a tree changed since it was asked about (changed_since).
  | "path_taken"
  | "changed_since"
  // The holder's own (internal/runner/seam): a chat folder's lock busy, arguments it cannot read, a place it could not read.
  | "busy"
  | "bad_args"
  | "unreadable"
  // A request an earlier machine that ran the agents left open: the agents moved before it was answered.
  | "agents_moved"
  // A source set whose canonical folder, as the holder found it, leaves the workspace's folders (workspace agents design). HAND-WRITTEN until the join.
  | "outside_roots";

/** What is in use where a change of place was refused (4: never ids). */
export interface InUse {
  runs: number;
  operations: number;
  quarantined: number;
  /** Busy places no row of this install explains: another install on the same host. */
  elsewhere?: number;
}

/** A folder under the agents' data folder that Quadit has no record of: deleted by hand. */
export interface Leftover {
  path: string;
  /** Bytes. */
  size: number;
  /** When anything in it last changed (Unix ms). */
  modified?: number;
  /** The same, as the holder names it (seam.Leftover); read when `modified` is not there. */
  mtime?: number;
}

/** A process that keeps a quarantined group from being gone (seam.HeldProcess). */
export interface HeldProcess {
  pid: number;
  command: string;
}

/** One fact of a worktree as the holder inspected it: there, proven not there, or not known (place.Fact). */
export type TreeFact = "present" | "absent" | "unknown";

/** What a tree's "inspect again" found (place.WorktreeFacts), as far as a page says it. */
export interface TreeFacts {
  folder?: TreeFact;
  removed?: TreeFact;
  admin_dir?: TreeFact;
  registration?: TreeFact;
  branch?: TreeFact;
  head_on_branch?: TreeFact;
  out_elsewhere?: TreeFact;
  /** What made a fact unknown. */
  why?: string;
}

/**
 * The answer, by kind: a refused `in_use` carries the counts; a done
 * `leftovers` the folders (they live only here, H29); a refused
 * `still_held` the processes that still hold it (seam.StillHeld), and may
 * say more in words; a `tree_inspect` what it found and what the tree's
 * disk now is (seam.TreeSeen; no disk for a lost tree, which is final); an
 * `op_close` the base tip read and whether it holds the merge's head
 * (seam.TipRead). Anything else is not read.
 */
export interface HostRequestAnswer extends Partial<InUse> {
  /** A done `sign_in`'s: whether the program is signed in now. */
  signed_in?: boolean;
  folders?: Leftover[];
  words?: string;
  processes?: HeldProcess[];
  /** A refused `still_held`'s: the files of the group it could not read, by name. */
  unreadable?: string[];
  disk?: "none" | "making" | "made" | "gone" | "unknown";
  facts?: TreeFacts;
  tip?: string;
  contains?: boolean;
}

export interface HostRequest {
  id: string;
  kind: HostRequestKind;
  state: HostRequestState;
  reason?: HostRequestReason;
  answer?: HostRequestAnswer | null;
  asked_at: number;
  taken_at?: number;
  answered_at?: number;
  /** The project of a source's request. */
  project_id?: string;
}
