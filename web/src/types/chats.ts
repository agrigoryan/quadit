// A chat: the talk of a project, or a person's own over the whole
// workspace, with the agent that answers there now. Each project and each
// person has one main chat, made with it. Its row (`chats`, keyed C-N) says
// whose it is; its messages, decisions, runs and files hang on its thread
// (`thread_id`). The tasks made or given out from it are its hand-offs
// (`handoffs`).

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
