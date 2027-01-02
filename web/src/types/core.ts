// The rows the server sends, as they are on the wire (internal/core/*.go).
// Ids are UUIDv7 strings, times are Unix milliseconds, dates are YYYY-MM-DD,
// and an empty optional field is left out.
//
// The types folder: what crosses the wire, declared once and named after
// the Go type it mirrors. This file holds the rows every part of the app
// meets (workspace, members, projects, statuses, tasks, comments,
// decisions, files); feed.ts, plan.ts, docs.ts, agents.ts, runs.ts and automation.ts
// hold the rest by topic, and changes.gen.ts, generated from the server,
// holds the arguments of every change. rows.gen.ts, also generated, is the
// server's rows, which rows.check.ts holds these types to: a field the
// server adds or changes fails the type check until it is written here.
// Nothing here imports from outside this folder.

import type { TranscriptShows } from "@/types/transcript";
import type { MergeAsked, ReviewRule } from "@/types/rows.gen";

export type Category = "backlog" | "unstarted" | "started" | "done" | "canceled";
export const CATEGORIES: Category[] = ["backlog", "unstarted", "started", "done", "canceled"];
export const isOpenCategory = (c: Category | undefined) => c !== "done" && c !== "canceled";
/** A task in a status of this category is finished, one way or the other. */
export const isClosedCategory = (c: Category | undefined) => !isOpenCategory(c);
/** A task in a status of this category was done; a canceled one was not. */
export const isDoneCategory = (c: Category | undefined) => c === "done";
/** A task in a status of this category was dropped: it counts as neither work left nor work done. */
export const isCanceledCategory = (c: Category | undefined) => c === "canceled";

export type Role = "owner" | "admin" | "member";

export interface Workspace {
  id: string;
  slug: string;
  name: string;
  icon?: string;
  seq: number;
  /** The workspace's own settings, as an admin set them. */
  settings?: Record<string, unknown>;
  created_at: number;
}

export type EmailChoice = "all" | "important" | "none";

/** Which notices a person wants (core.User's `notify`). */
export interface NotifyPrefs {
  /** Missing means "important". */
  email?: EmailChoice;
  /** Missing means on. */
  push?: boolean;
}

export interface User {
  id: string;
  kind: "person" | "agent";
  name: string;
  email?: string;
  avatar?: string;
  description?: string;
  timezone?: string;
  theme?: string;
  locale?: string;
  /** A person's: how much of agents' work timelines show; missing until they choose (all). */
  transcript?: TranscriptShows;
  /** When two-step sign-in was turned on; missing when it is off. */
  totp_at?: number;
  is_admin?: boolean;
  notify?: NotifyPrefs;
  /** An agent's: the workspace it belongs to, and who made it. */
  workspace_id?: string;
  created_by?: string;
  created_at: number;
  last_seen_at?: number;
  disabled_at?: number;
}

/** The programs Quadit starts for an agent (core.Programs), in the order they are offered. */
export const PROGRAMS = ["claude", "codex", "agy"] as const;
export type Program = (typeof PROGRAMS)[number];

export type Member = {
  workspace_id: string;
  user_id: string;
  role: Role;
  handle: string;
  kind: "person" | "agent";
  name: string;
  /** Given to admins only. */
  email?: string;
  avatar?: string;
  title?: string;
  /** For an agent: how many times a week it may pass work on to another agent; absent is no limit. */
  handoff_limit?: number;
  /** For an agent: what Quadit starts for it; absent for an agent made before agents had a program. */
  program?: Program;
  /** For an agent: explicit API-key account id; absent uses the install's host sign-in. */
  account_id?: string;
  /** For an agent: passed to its program as they are; absent leaves the program's own. */
  model?: string;
  effort?: string;
  /** `projects`: the member sees only these (ids). `read_only`: it may look but change nothing. */
  scope?: { projects?: string[]; read_only?: boolean };
  last_action?: string;
  last_seen_at?: number;
  /** The colour its initials are drawn on, 1 to 8 (ui/avatar.tsx), chosen when it joined and kept. */
  tint?: number;
  created_at: number;
  updated_seq: number;
  suspended_at?: number;
  removed_at?: number;
};

/** What a project has switched on (internal/core ProjectSettings). The server leaves out a switch that is off. */
export type ProjectSettings = {
  cycles?: boolean;
  cycle_days?: number;
  /** The weekday a cycle starts on; 0 is Sunday. */
  cycle_start?: number;
  /** The project estimates its tasks. */
  estimates?: boolean;
  /** What estimates are picked from (tasks/estimates.ts); left out, any whole number, as before scales. */
  estimate_scale?: EstimateScale;
  /** The scale has its two further values; nothing for "points". */
  estimate_extended?: boolean;
  /** 0 is an estimate of its own, apart from none. */
  estimate_zero?: boolean;
  /** A task without an estimate counts 0 points, not 1. */
  estimate_ignore_unestimated?: boolean;
  /** Larger work starts with a goal a person approves. */
  goals?: boolean;
  /** Which changes another agent reviews before they merge; left out, those someone asks it of. */
  review?: ReviewRule;
  /** How many added and removed lines a small change has at most; left out, 20. */
  review_small?: number;
  /** The agent that reviews, by its user id; left out, Quadit picks one that is not the builder. */
  reviewer?: string;
};

/** A project's estimate scale by name; "points" is any whole number. */
export type EstimateScale = "fibonacci" | "exponential" | "linear" | "tshirt" | "points";

export type Project = {
  id: string;
  workspace_id: string;
  key: string;
  name: string;
  description?: string;
  icon?: string;
  color?: string;
  lead_id?: string;
  rank?: string;
  settings?: ProjectSettings;
  /** The ids of the sample tasks the project was made with, in order (tasks/samples.ts). */
  samples?: string[];
  created_by: string;
  created_at: number;
  updated_seq: number;
  archived_at?: number;
  deleted_at?: number;
};

export type Status = {
  id: string;
  project_id: string;
  name: string;
  color?: string;
  category: Category;
  rank: string;
  is_default?: boolean;
  updated_seq: number;
  deleted_at?: number;
};

/** An image the workspace uploaded once to use as an icon anywhere; an icon names it "emoji:" and its id (ui/icon.tsx). */
export type CustomEmoji = {
  id: string;
  /** Written :name: by people: letters, digits, _ and -, in lower case. */
  name: string;
  file_id: string;
  created_by: string;
  created_at: number;
  updated_seq: number;
  deleted_at?: number;
};

export type Label = {
  id: string;
  project_id?: string;
  name: string;
  description?: string;
  color?: string;
  updated_seq: number;
  deleted_at?: number;
};

export type Task = {
  id: string;
  /** Its timeline: the messages, decisions, runs and files on it carry this id (data/threads.ts). */
  thread_id: string;
  project_id: string;
  number: number;
  key: string;
  title: string;
  description?: string;
  status_id: string;
  priority: number;
  assignee_id?: string;
  waiting_on_id?: string;
  /** The next move is nobody's here: the task waits on an outside event, which the note names. */
  waiting_outside?: boolean;
  waiting_on_note?: string;
  parent_id?: string;
  epic_id?: string;
  milestone_id?: string;
  cycle_id?: string;
  /** Left out where there is none; 0 is an estimate of its own (tasks/estimates.ts). */
  estimate?: number;
  label_ids?: string[];
  lease_holder_id?: string;
  lease_until?: number;
  /** The person who gave the task to an agent; the agent works with no more access than they have. */
  asked_by?: string;
  /** How many times the task may pass from agent to agent in all; absent is no limit. */
  handoff_limit?: number;
  /** Whether its change is reviewed before it merges, as review_by said; absent, as its project is set. */
  review?: string;
  review_by?: string;
  /** The provider, the model and the reasoning level its agent works on it with, as model_by chose; absent, as the agent is set. */
  program?: Program;
  model?: string;
  effort?: string;
  model_by?: string;
  /** The branch its work is merged into; absent, its project's. */
  merge_into?: string;
  /** The promises of its epic's goal it is to keep, by their numbers. */
  promises?: number[];
  rank: string;
  due_on?: string;
  created_by: string;
  created_at: number;
  updated_at: number;
  started_at?: number;
  completed_at?: number;
  canceled_at?: number;
  created_seq: number;
  updated_seq: number;
  /** The last change to it or to anything on it (a comment, a decision, a file). */
  activity_seq: number;
  archived_at?: number;
  deleted_at?: number;
  /** Who put it in the trash: a user id. */
  deleted_by?: string;
  /** What a task carries that is not worth a column yet; the server never sorts or filters by it. */
  extras?: Record<string, unknown>;
};

/** One end's id is "" when it is a task of a project the reader may not read. */
export type Relation = {
  id: string;
  task_id: string;
  related_task_id: string;
  type: "blocks" | "relates" | "duplicates";
  created_by: string;
  created_at: number;
};

/** What a result says was checked, measured and not verified. */
export interface Evidence {
  checked?: string;
  measured?: string;
  not_verified?: string;
}

/** What a message carries that is not worth a column (core.MessageExtras). */
export interface MessageExtras {
  /** On a result. */
  evidence?: Evidence;
  /** What else it holds: kept by the server, not read here. */
  [key: string]: unknown;
}

/**
 * A comment on a task, a doc or an epic, or a message in a chat: one entry
 * of a thread (`thread_id`; data/threads.ts finds its owner). What it is on
 * inside the thread is its anchor: a decision (`decision_id`), one of its
 * options (`option_id` with `decision_id`), or a block of a page
 * (`block_id`, with the `quote` it started on). A reply (`parent_id`) carries
 * its root's anchor. None: it is on the owner itself.
 */
export type Message = {
  id: string;
  thread_id: string;
  parent_id?: string;
  decision_id?: string;
  option_id?: string;
  block_id?: string;
  /** The words of a page a thread was started on; they carry its marker in the page's text. */
  quote?: string;
  /** When an edit took the thread's words out of the page: it is then on the page as a whole (no block_id). */
  detached_at?: number;
  /** A page comment's thread was closed. */
  resolved_at?: number;
  kind: "plain" | "result";
  extras?: MessageExtras;
  /** The run whose reply this is: its program's last message, posted when the run ended. */
  run_id?: string;
  /** The schedule that posted it (types/chats.ts), when one did. */
  schedule_id?: string;
  author_id: string;
  body: string;
  created_at: number;
  edited_at?: number;
  /** The feed position at which it was written, and at which it last changed. */
  created_seq: number;
  updated_seq: number;
  deleted_at?: number;
};

export type Outcome = "as_is" | "with_changes" | "none" | "approved" | "declined";

export interface DecisionOption {
  id: string;
  decision_id: string;
  label: string;
  description?: string;
  rank: string;
}

export type Decision = {
  id: string;
  /** The thread it was asked in: a task's or a chat's. */
  thread_id: string;
  /** merge: a chat's agent asked to merge a task's work, made by the server (decisions/merge-approval.tsx). */
  kind: "choice" | "approval" | "merge";
  question: string;
  details?: string;
  action?: string;
  /** The arguments of the change an approval is for; the approval covers that change and no other. */
  action_args?: Record<string, unknown>;
  /** When the approved change ran. */
  action_used_at?: number;
  /**
   * open: waits on whom it was asked of. sent_back: answered with a note
   * and no pick: waits on whoever asked, to ask again or carry on.
   * picked and not_needed (closed without an answer) are settled.
   */
  state: "open" | "picked" | "sent_back" | "not_needed";
  asked_id?: string;
  unclear_note?: string;
  recommended_option_id?: string;
  recommendation?: string;
  picked_option_id?: string;
  outcome?: Outcome;
  outcome_note?: string;
  decided_by?: string;
  decided_at?: number;
  rank: string;
  created_by: string;
  created_at: number;
  updated_at: number;
  updated_seq: number;
  deleted_at?: number;
  options?: DecisionOption[];
  /** A merge approval's: what it asks to merge, and what its answer did. */
  merge?: MergeAsk;
};

/**
 * What a merge approval asks (runners design v3.2, 2.7): the task's branch
 * at a head, into a base, and whether it then pushes; and what the answer
 * did (`answer`), and the merge it queued (`operation_id`): rows.gen.ts
 * MergeAsked, its answer narrowed.
 */
export type MergeAsk = Omit<MergeAsked, "answer"> & {
  answer?: "" | "queued" | "declined" | "changed_since" | "tree_busy" | "expired" | "closed" | "tree_ended" | "gone";
};

export interface FileRow {
  id: string;
  name: string;
  content_type: string;
  size: number;
  /** Bytes received so far, while it is being uploaded. */
  received?: number;
  sha256?: string;
  state: string;
  width?: number;
  height?: number;
  duration_ms?: number;
  uploaded_by: string;
  created_at: number;
  deleted_at?: number;
  url: string;
  preview_url?: string;
}

/**
 * A file in a thread. Its anchor says what it is on: a message
 * (`message_id`), a decision (`decision_id`) or one of its options
 * (`option_id` with `decision_id`); none, the owner itself (a task's or a
 * page's file).
 */
export type Attachment = {
  id: string;
  file_id: string;
  thread_id: string;
  message_id?: string;
  decision_id?: string;
  option_id?: string;
  role?: string;
  caption?: string;
  rank: string;
  created_by: string;
  created_at: number;
  deleted_at?: number;
  file?: FileRow;
};

/** An attachment whose file is known: every one that is drawn. */
export type Attached = Attachment & { file: FileRow };

/** A key or password agents can use but never read. Its value is never sent to the browser. */
export type Secret = {
  id: string;
  name: string;
  description?: string;
  /** Where a request with it may go: "api.example.com", "*.example.com", "http://host:port". */
  hosts?: string[];
  /** User ids of the members that may use it; none means every member. */
  agents?: string[];
  /** A companion may put the value in the environment of a command it runs. */
  env: boolean;
  created_by: string;
  created_at: number;
  updated_at: number;
  last_used_at?: number;
  updated_seq: number;
  deleted_at?: number;
};

export * from "@/types/feed";
export * from "@/types/plan";
