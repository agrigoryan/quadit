// A chat: a person's talk with one agent about a project, above its tasks.
// Its own row is a task's of kind "chat" (Task.kind), kept in the copy's
// `chats`, never in `tasks`; the tasks its agent made or gave out from it
// are its hand-offs (`handoffs`).

/** A task handed off by a chat (core.Handoff): made or given to someone by one of the chat's runs. */
export type Handoff = {
  id: string;
  chat_id: string;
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
  title: string;
  /** Its project's key. */
  project: string;
  /** Its agent's @handle. */
  agent: string;
  /** Its person's @handle. */
  person: string;
  archived_at?: number;
  activity_seq: number;
  /** "working", "queued", or absent. */
  run?: string;
  last?: { author: string; text: string; seq: number };
}
