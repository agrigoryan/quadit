// The shape of the browser's copy: every collection with the type of its
// rows, which collection each kind of feed entity lives in, and the key a
// row is filed under. data/store.ts holds the copy; data/apply.ts changes it.

import type {
  Attachment,
  Message,
  CustomEmoji,
  Cycle,
  Decision,
  Epic,
  Label,
  Member,
  Milestone,
  Notification,
  Project,
  Relation,
  Secret,
  Status,
  Task,
  TaskLink,
  Template,
  View,
  Watcher,
} from "@/types/core";
import type { Claim, Resource } from "@/types/agents";
import type { Chat, Handoff, Schedule } from "@/types/chats";
import type { Integration, Rule, Webhook } from "@/types/automation";
import type { BlockRow, DBProperty, DBView, Doc } from "@/types/docs";
import type { Improvement, Try } from "@/types/improve";
import type { Preference } from "@/types/plan";
import type { Review } from "@/types/reviews";
import type { Operation, Worktree } from "@/types/worktrees";
import type { Source } from "@/types/sources";
import type { Run } from "@/types/runs";
import type { WorkspaceAgents } from "@/types/workspace-agents";

export type Dict<T> = Record<string, T>;

/** A row of any collection, as the code that files rows of every kind sees it. */
export type AnyRow = Record<string, unknown>;

/**
 * Every row type here is a `type`, not an `interface`: only a type has the
 * implicit index signature that lets the code filing rows of every kind
 * (CopyOnWrite, data/mutate.ts) see a table as Dict<AnyRow>. An interface
 * here fails the type check in data/apply.ts.
 */
export interface Collections {
  tasks: Dict<Task>;
  /** The chats the reader may read that are not archived or trashed (one opened since comes too). */
  chats: Dict<Chat>;
  /** The tasks chats handed off, for readers of both ends. */
  handoffs: Dict<Handoff>;
  /** What Quadit posts in those chats at set times. */
  schedules: Dict<Schedule>;
  messages: Dict<Message>;
  decisions: Dict<Decision>;
  projects: Dict<Project>;
  statuses: Dict<Status>;
  labels: Dict<Label>;
  emoji: Dict<CustomEmoji>;
  members: Dict<Member>;
  epics: Dict<Epic>;
  milestones: Dict<Milestone>;
  cycles: Dict<Cycle>;
  views: Dict<View>;
  templates: Dict<Template>;
  preferences: Dict<Preference>;
  attachments: Dict<Attachment>;
  relations: Dict<Relation>;
  links: Dict<TaskLink>;
  notifications: Dict<Notification>;
  watchers: Dict<Watcher>;
  runs: Dict<Run>;
  /** The worktrees of tasks the reader may read, live and ended (a task's history). */
  worktrees: Dict<Worktree>;
  /** The reviews of those tasks' changes. */
  reviews: Dict<Review>;
  /** Those of these tasks that make a number better, try by try. */
  improvements: Dict<Improvement>;
  /** What each of those tried; of one with hundreds the starting copy has the latest (improve/data.ts). */
  tries: Dict<Try>;
  /** What Quadit itself does in those worktrees: merges, removals, measurements. */
  operations: Dict<Operation>;
  /** The live source of each project the reader may read; a retired one leaves the copy. */
  project_sources: Dict<Source>;
  /** The workspace's use of the install's agents: one row, filed under the workspace's id. */
  workspace_agents: Dict<WorkspaceAgents>;
  resources: Dict<Resource>;
  claims: Dict<Claim>;
  docs: Dict<Doc>;
  blocks: Dict<BlockRow>;
  /** Not in the starting copy: a database's properties and views come with its page (docs/store.ts). */
  properties: Dict<DBProperty>;
  dbviews: Dict<DBView>;
  webhooks: Dict<Webhook>;
  rules: Dict<Rule>;
  integrations: Dict<Integration>;
  /** Not in the starting copy: the secrets page fetches them (settings/secrets/data.ts). */
  secrets: Dict<Secret>;
}

export type CollectionName = keyof Collections;

/** Which collection an event's entity_type lives in. */
export const COLLECTION_OF: Record<string, CollectionName> = {
  task: "tasks",
  chat: "chats",
  handoff: "handoffs",
  schedule: "schedules",
  message: "messages",
  decision: "decisions",
  project: "projects",
  status: "statuses",
  label: "labels",
  emoji: "emoji",
  member: "members",
  epic: "epics",
  milestone: "milestones",
  cycle: "cycles",
  view: "views",
  template: "templates",
  preference: "preferences",
  attachment: "attachments",
  relation: "relations",
  link: "links",
  notification: "notifications",
  watcher: "watchers",
  run: "runs",
  review: "reviews",
  improvement: "improvements",
  try: "tries",
  worktree: "worktrees",
  operation: "operations",
  project_source: "project_sources",
  workspace_agents: "workspace_agents",
  resource: "resources",
  claim: "claims",
  doc: "docs",
  block: "blocks",
  property: "properties",
  dbview: "dbviews",
  webhook: "webhooks",
  rule: "rules",
  integration: "integrations",
  secret: "secrets",
};

export const emptyCollections = (): Collections => {
  const c = {} as Record<CollectionName, Dict<never>>;
  for (const name of new Set(Object.values(COLLECTION_OF))) c[name] = {};
  return c;
};

/** Members are keyed by user id; a watcher has no id of its own; a workspace's agents by the workspace. */
export function keyOf(collection: CollectionName, row: AnyRow): string {
  if (collection === "members") return String(row.user_id);
  if (collection === "watchers") return `${String(row.user_id)}:${String(row.subject_id)}`;
  if (collection === "workspace_agents") return String(row.workspace_id);
  return String(row.id);
}
