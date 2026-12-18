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
  | "quarantine_clear"
  | "leftovers"
  | "tree_inspect"
  | "op_close"
  | "chat_folder_remove";

/** open until the holder answers: done, or refused with a reason. */
export type HostRequestState = "open" | "done" | "refused";

/** Why the holder refused one; "" while open or done. */
export type HostRequestReason =
  "" | "interrupted" | "in_use" | "source_changed" | "not_found" | "still_held" | "not_allowed";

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
  modified: number;
}

/**
 * The answer, by kind: a refused `in_use` carries the counts; a done
 * `leftovers` the folders (they live only here, H29); a refused
 * `still_held` may say what still holds it. Anything else is not read.
 */
export interface HostRequestAnswer extends Partial<InUse> {
  folders?: Leftover[];
  words?: string;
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
