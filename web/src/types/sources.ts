// Where a project's code is on the host that runs the agents, and how it is
// worked (runners design v3.2, 2.3 and 3.5): a source.

/** Where a project's source comes from: a folder already on the host, or a server-managed git clone. */
export type SourceKind = "local" | "git";
/** How agents work in a project's folder: each task in a worktree of its own, or in the folder itself. */
export type SourceMode = "worktree" | "in_place";
/** A worktree source's merge: a chat's agent merges its tasks' finished branches by itself (auto) or asks first. */
export type MergePolicy = "auto" | "ask";
/** A worktree source's push: it then pushes the base to origin (after_merge) or never. */
export type PushPolicy = "after_merge" | "never";

/** Where the source is, as the machine that runs the agents last checked it (2.3). */
export type SourceState =
  | "unchecked"
  | "ready"
  | "missing"
  | "not_a_folder"
  | "not_a_repository"
  | "not_top"
  | "base_missing"
  | "unreadable"
  | "unknown"
  | "inside_data"
  | "changed"
  | "conflict";

/**
 * A project's source as its readers see it (3.9): a synced row
 * (`project_source`, collection project_sources; 4.3) and the source of
 * GET /projects/KEY/source. `canonical` and `base_ref` go to its admins
 * only. A retired one (moved, cleared, re-pinned) leaves the copy.
 */
export type Source = {
  id: string;
  project_id: string;
  kind?: SourceKind;
  path: string;
  url?: string;
  secret_id?: string;
  subfolder?: string;
  mode: SourceMode;
  /** A worktree source's: the branch its tasks' worktrees are made from. */
  base?: string | null;
  merge?: MergePolicy | null;
  push?: PushPolicy | null;
  rev: number;
  /** Read as unchecked when it was checked for an earlier machine. */
  state: SourceState;
  state_words?: string;
  /** A conflict's words, made for this reader: the other project named only when they may read it. */
  conflict_words?: string;
  checked_at?: number | null;
  /** The machine is checking it now: a check asked and not yet answered (the server computes it). */
  checking: boolean;
  set_by?: string;
  set_at?: number;
  retired_at?: number | null;
  retired_why?: "moved" | "cleared" | "repinned" | null;
  canonical?: string;
  base_ref?: string;
  /**
   * Whose a merge commit Quadit makes there is, as the last check found
   * (worktree mode, C19an): git's own identity for the repository, or
   * Quadit <quadit@localhost> when git has none; absent when not read.
   */
  merge_identity?: "repository" | "quadit" | "";
  /** To install admins: the folder lies outside the folders its workspace was given (one taken away since). */
  outside_roots?: boolean;
  updated_seq?: number;
};
