// A chat: the talk of a project, or a person's own over the whole
// workspace, with the agent that answers there now. Each project and each
// person has one main chat, made with it. Its row (`chats`, keyed C-N) says
// whose it is; its messages, decisions, runs and files hang on its thread
// (`thread_id`). The tasks made or given out from it are its hand-offs
// (`handoffs`).

import type { Program } from "@/types/core";

/** A chat (core.Chat). */
export type Chat = {
  id: string;
  /** Its timeline: its messages, decisions, runs and files carry this id (data/threads.ts). */
  thread_id: string;
  /** Whose it is: a project's, read by all who read the project... */
  project_id?: string;
  /** ...or a person's, who alone reads it: the workspace chat. One of the two. */
  person_id?: string;
  /** The one chat its project or person always has. */
  main: boolean;
  number: number;
  /** "C-" and its number. */
  key: string;
  /** The agent that answers there now; none until a person chooses one. */
  agent_id?: string;
  /** Where the agents' context starts: what was said before it, none of them is given. */
  context_from_seq?: number;
  /** The provider, the model and the reasoning level of the replies in it; absent, as the agent is set. */
  program?: Program;
  model?: string;
  effort?: string;
  created_at: number;
  created_seq: number;
  updated_seq: number;
  /** The last change to it or to anything in it (a message, a decision, a hand-off told). */
  activity_seq: number;
};

/** A task handed off by a chat (core.Handoff): made or given to someone by one of the chat's runs. */
export type Handoff = {
  id: string;
  /** The thread it was handed off from: a chat's. */
  thread_id: string;
  task_id: string;
  run_id?: string;
  /** Who asked the agent for it (a user id): whose message its run answered. */
  asked_by?: string;
  /** "created" or "assigned". */
  how: string;
  /** The last outcome told to the chat. */
  outcome?: string;
  /** The conditions told that still stand. */
  told?: string[];
  told_at?: number;
  created_at: number;
  updated_seq: number;
};

/** When a schedule posts (core.Timing), by its own clock. */
export type Timing = {
  /** "once" (date, time), "every" (minutes), "daily" (time, on `days` or on all) or "monthly" (day, time). */
  kind: string;
  date?: string;
  time?: string;
  minutes?: number;
  /** "mon" to "sun". */
  days?: string[];
  day?: number;
  zone?: string;
};

/** A message Quadit posts in a chat at set times, as its person (core.Schedule). */
export type Schedule = {
  id: string;
  chat_id: string;
  /** Whose message it posts (a user id). */
  person_id: string;
  /** Who made it: the person, or an agent for them. */
  created_by: string;
  body: string;
  timing: Timing;
  /** The provider, the model and the reasoning level its messages are answered with; absent, as the chat's other replies. */
  program?: Program;
  model?: string;
  effort?: string;
  /** When it posts next; none while paused. In the past: it waits for an agent able to answer. */
  next_at?: number;
  paused_at?: number;
  /** "failed": it paused itself, its runs having failed one after another. */
  paused_for?: string;
  posted_at?: number;
  /** When it last passed over a time, its last message still being answered. */
  skipped_at?: number;
  /** How many of its last runs failed, one after another. */
  failures?: number;
  created_at: number;
  updated_seq: number;
  deleted_at?: number;
};

/** What a chat was told of a task it handed off (core.HandoffOutcome), in a handoff.updated event's `outcome`. */
export interface HandoffOutcome {
  /** The task's key. */
  task: string;
  title: string;
  outcome: "done" | "cancelled" | "waiting_on_person" | "failed_twice" | "left_open" | (string & {});
  /** Who caused it (a user id): who closed it, who asked, the agent whose run ended. */
  by?: string;
  /** The agent whose review of it passed (a user id), for "done". */
  reviewer?: string;
  /** The epic whose goal the task checked as a whole. */
  goal?: string;
  /** Whom the task waits on, or the decision was asked of (a user id), for "waiting_on_person". */
  on?: string;
  assignee?: string;
  branch?: string;
  /** The decision's question, for "waiting_on_person" on a decision. */
  decision?: string;
  /** The last run's reason, for "failed_twice". */
  reason?: string;
  /** For "left_open": the run posted a result. */
  result?: boolean;
}
