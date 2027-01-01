// Builds an epic's activity: what its history records (the epic's own
// changes, its milestones', its links' and deleted comments) as short lines
// in the words the task timeline uses where they exist, and its comments as
// threads, all oldest first. Lines one actor makes within a minute share
// one line.

import { t } from "@/lib/i18n";
import { getRowEvenIfGone } from "@/data/selectors";
import { formatDay } from "@/lib/time";
import type { Dict } from "@/data/store";
import type { Message, FeedEvent, Milestone, TaskLink } from "@/types/core";
import type { FieldChange } from "@/types/feed";
import type { Goal } from "@/types/rows.gen";
import { who } from "@/detail/data";
import { commentDeletedPhrase, linkPhrase, linkRemovedPhrase } from "@/detail/timeline-phrases";
import { epicStateName } from "@/insights/plan/stats";

export interface ActivityLine {
  kind: "line";
  id: string;
  at: number;
  actorId: string;
  phrases: string[];
  /** Something was taken away: drawn fainter than the rest. */
  quiet?: boolean;
}

export interface ActivityThread {
  kind: "comment";
  id: string;
  at: number;
  comment: Message;
  replies: Message[];
}

export type ActivityItem = ActivityLine | ActivityThread;

const MERGE_WINDOW = 60_000;

const text = (v: unknown) => (typeof v === "string" ? v : "");
const day = (v: unknown) => (typeof v === "string" && v ? formatDay(v) : "");

/** What a change to the epic's goal says; nothing for what a check found, which the page shows. */
function goalPhrase(from: Goal | null, to: Goal | null): string | null {
  if (!to) return t("epic.activity.goalCleared");
  if (to.agreed_at && to.agreed_at !== from?.agreed_at)
    return t("epic.activity.goalAgreed", { n: to.promises?.length ?? 0 });
  if (to.asked?.sent_back && !from?.asked?.sent_back) return t("epic.activity.goalSentBack");
  if (to.asked && to.asked.decision_id !== from?.asked?.decision_id)
    return t("epic.activity.goalProposed", { n: to.asked.promises?.length ?? 0 });
  if (to.check && to.check.task_id !== from?.check?.task_id) return t("epic.activity.goalChecked");
  return null;
}

/** What a change to one of the epic's own fields says; nothing for bookkeeping fields. */
function epicPhrase(field: string, c: FieldChange): string | null {
  switch (field) {
    case "name":
      return t("timeline.renamed", { from: text(c.from), to: text(c.to) });
    case "description":
      return t("timeline.description");
    case "state":
      return t("epic.activity.state", { state: epicStateName(text(c.to)) });
    case "priority": {
      const p = Number(c.to) || 0;
      return p ? t("timeline.priority", { name: t(`priority.${p}` as "priority.1") }) : t("timeline.priorityCleared");
    }
    case "lead_id":
      return c.to ? t("epic.activity.lead", { name: who(text(c.to)) }) : t("epic.activity.leadCleared");
    case "start_on":
      return c.to ? t("epic.activity.start", { day: day(c.to) }) : t("epic.activity.startCleared");
    case "target_on":
      return c.to ? t("epic.activity.target", { day: day(c.to) }) : t("epic.activity.targetCleared");
    case "goal":
      return goalPhrase(c.from as Goal | null, c.to as Goal | null);
    case "color":
      return t("epic.activity.color");
    case "icon":
      return c.to ? t("epic.activity.icon") : t("epic.activity.iconCleared");
    case "deleted_at":
      return c.to ? t("timeline.trashed") : t("timeline.restored");
    default:
      return null;
  }
}

/** What a change to a milestone says, named as it is now or was when it went. */
function milestonePhrase(field: string, c: FieldChange, name: string): string | null {
  switch (field) {
    case "name":
      return t("epic.activity.milestoneRenamed", { from: text(c.from), to: text(c.to) });
    case "target_on":
      return c.to
        ? t("epic.activity.milestoneDate", { name, day: day(c.to) })
        : t("epic.activity.milestoneDateCleared", { name });
    case "description":
      return t("epic.activity.milestoneDescription", { name });
    case "rank":
      return t("epic.activity.milestonesReordered");
    default:
      return null;
  }
}

/** The phrases of one event, and whether it took something away. */
function phrasesOf(ev: FeedEvent): { phrases: string[]; quiet?: boolean } {
  const changes = Object.entries(ev.data.changes ?? {});
  const row = ev.data.row;
  const milestoneName = () =>
    text(row?.name) || getRowEvenIfGone("milestones", ev.entity_id)?.name || t("epic.activity.aMilestone");
  switch (ev.type) {
    case "epic.created":
      return { phrases: [t("epic.activity.created")] };
    case "epic.updated":
      return { phrases: changes.flatMap(([field, c]) => epicPhrase(field, c) ?? []) };
    case "epic.deleted":
      return { phrases: [t("timeline.trashed")], quiet: true };
    case "epic.restored":
      return { phrases: [t("timeline.restored")] };
    case "milestone.created": {
      const m = row as Partial<Milestone> | undefined;
      return {
        phrases: [
          m?.target_on
            ? t("epic.activity.milestoneAddedOn", { name: milestoneName(), day: formatDay(m.target_on) })
            : t("epic.activity.milestoneAdded", { name: milestoneName() }),
        ],
      };
    }
    case "milestone.updated": {
      const name = getRowEvenIfGone("milestones", ev.entity_id)?.name ?? t("epic.activity.aMilestone");
      return { phrases: changes.flatMap(([field, c]) => milestonePhrase(field, c, name) ?? []) };
    }
    case "milestone.deleted":
      return { phrases: [t("epic.activity.milestoneRemoved", { name: milestoneName() })], quiet: true };
    case "milestone.restored":
      return { phrases: [t("epic.activity.milestoneRestored", { name: milestoneName() })] };
    case "link.created": {
      const link = ev.data.row as TaskLink | undefined;
      return { phrases: link ? [linkPhrase(link)] : [] };
    }
    case "link.deleted":
      return { phrases: [linkRemovedPhrase(getRowEvenIfGone("links", ev.entity_id))], quiet: true };
    case "message.deleted":
      return {
        phrases: [commentDeletedPhrase(getRowEvenIfGone("messages", ev.entity_id), ev.actor_id)],
        quiet: true,
      };
    default:
      // A comment's own events are its card.
      return { phrases: [] };
  }
}

/** The epic's comments (the messages of its thread) as threads: each top-level comment with its replies, oldest first. `comments` holds live ones only. */
function threads(threadId: string, comments: Dict<Message>): { comment: Message; replies: Message[] }[] {
  const ours = Object.values(comments)
    .filter((c) => c.thread_id === threadId)
    .sort((a, b) => a.created_at - b.created_at || (a.id < b.id ? -1 : 1));
  const live = new Set(ours.map((c) => c.id));
  const replies: Dict<Message[]> = {};
  const tops: Message[] = [];
  for (const c of ours) {
    // A reply whose parent was deleted stands on its own.
    if (c.parent_id && live.has(c.parent_id)) (replies[c.parent_id] ??= []).push(c);
    else tops.push(c);
  }
  return tops.map((comment) => ({ comment, replies: replies[comment.id] ?? [] }));
}

/**
 * `events`: the history read so far, in any order; `comments`: the live
 * comments, drawn as threads. A comment just written has no place in the
 * history yet: it goes last, where it will stay.
 */
export function buildActivity(threadId: string, events: FeedEvent[], comments: Dict<Message>): ActivityItem[] {
  type Placed = { seq: number; item: ActivityItem };
  const placed: Placed[] = [];
  for (const ev of events) {
    const { phrases, quiet } = phrasesOf(ev);
    if (phrases.length === 0) continue;
    placed.push({
      seq: ev.seq,
      item: { kind: "line", id: `ev-${ev.seq}`, at: ev.at, actorId: ev.actor_id, phrases, quiet },
    });
  }
  for (const { comment, replies } of threads(threadId, comments)) {
    placed.push({
      seq: comment.created_seq || Number.MAX_SAFE_INTEGER,
      item: { kind: "comment", id: comment.id, at: comment.created_at, comment, replies },
    });
  }
  placed.sort((a, b) => a.seq - b.seq || a.item.at - b.item.at);

  const items: ActivityItem[] = [];
  for (const { item } of placed) {
    const prev = items[items.length - 1];
    if (
      item.kind === "line" &&
      prev?.kind === "line" &&
      prev.actorId === item.actorId &&
      !!prev.quiet === !!item.quiet &&
      item.at - prev.at < MERGE_WINDOW
    ) {
      // A move up and then down again says it once.
      const more = item.phrases.filter((p) => !prev.phrases.includes(p));
      items[items.length - 1] = { ...prev, phrases: [...prev.phrases, ...more] };
      continue;
    }
    items.push(item);
  }
  return items;
}
