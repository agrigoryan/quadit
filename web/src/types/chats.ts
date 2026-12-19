// A chat: a person's talk with one agent about a project, above its tasks.
// Its own row is a chat's (`chats`, keyed C-N); its messages, decisions,
// runs and files hang on its thread (`thread_id`). The tasks its agent made
// or gave out from it are its hand-offs (`handoffs`).

/** A chat (core.Chat). */
export type Chat = {
  id: string;
  /** Its timeline: its messages, decisions, runs and files carry this id (data/threads.ts). */
  thread_id: string;
  project_id: string;
  number: number;
  /** Its person's standing chat with its agent, of no project (C18): one per person and agent. */
  standing?: boolean;
  /** "C-" and its number. */
  key: string;
  title: string;
  /** The agent it talks with: fixed when it was made. */
  agent_id: string;
  /** Its person: who started it. */
  created_by: string;
  extras?: Record<string, unknown>;
  created_at: number;
  created_seq: number;
  updated_seq: number;
  /** The last change to it or to anything in it (a message, a decision, a hand-off told). */
  activity_seq: number;
  archived_at?: number;
  deleted_at?: number;
  /** Who put it in the trash: a user id. */
  deleted_by?: string;
};

/** A task handed off by a chat (core.Handoff): made or given to someone by one of the chat's runs. */
export type Handoff = {
  id: string;
  /** The thread it was handed off from: a chat's. */
  thread_id: string;
  task_id: string;
  run_id?: string;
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

/** What a chat was told of a task it handed off (core.HandoffOutcome), in a handoff.updated event's `outcome`. */
export interface HandoffOutcome {
  /** The task's key. */
  task: string;
  title: string;
  outcome: "done" | "cancelled" | "waiting_on_person" | "failed_twice" | "left_open" | (string & {});
  /** Who caused it (a user id): who closed it, who asked, the agent whose run ended. */
  by?: string;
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

/** One chat as GET /chats lists it. */
export interface ChatView {
  id: string;
  key: string;
  number: number;
  title: string;
  /** Its project's key (empty for a chat with no project). */
  project: string;
  /** True for the person's one standing chat with this agent. */
  standing?: boolean;
  /** Its agent's @handle. */
  agent: string;
  /** Its person's @handle. */
  person: string;
  archived_at?: number;
  activity_seq: number;
  thread_id: string;
  /** "working", "queued", or absent. */
  run?: string;
  last?: { author: string; text: string; seq: number };
}
