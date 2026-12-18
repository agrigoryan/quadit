// Where a project's code is on the host that runs the agents, and how it is
// worked (runners design v3.2, 2.3 and 3.5): a source.

/** How agents work in a project's folder: each task in a worktree of its own, or in the folder itself. */
export type SourceMode = "worktree" | "in_place";
/** A worktree source's merge: a chat's agent merges its tasks' finished branches by itself (auto) or asks first. */
export type MergePolicy = "auto" | "ask";
/** A worktree source's push: it then pushes the base to origin (after_merge) or never. */
export type PushPolicy = "after_merge" | "never";
