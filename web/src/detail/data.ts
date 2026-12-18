// What the task panel reads from the store beyond the task itself: its
// sub-tasks, relations, links and files, and how a person or agent is named
// in a sentence.

import { useMemo } from "react";
import { t } from "@/lib/i18n";
import { getRowEvenIfGone, sortByRank, useAttachmentsOn, useRows } from "@/data/selectors";
import type { Attached, Member, Relation, Task, TaskLink } from "@/types/core";

export function useSubtasks(taskId: string): Task[] {
  const tasks = useRows("tasks");
  return useMemo(() => sortByRank(tasks.filter((tk) => tk.parent_id === taskId)), [tasks, taskId]);
}

export function useTaskRelations(taskId: string): Relation[] {
  const relations = useRows("relations");
  return useMemo(
    () => relations.filter((r) => r.task_id === taskId || r.related_task_id === taskId),
    [relations, taskId],
  );
}

export function useTaskLinks(taskId: string): TaskLink[] {
  const links = useRows("links");
  return useMemo(
    () => links.filter((l) => l.task_id === taskId).sort((a, b) => (a.id < b.id ? -1 : 1)),
    [links, taskId],
  );
}

const NO_FILES: Attached[] = [];

/** The files of the task itself (on none of its comments or questions), by its thread. */
export function useTaskAttachments(threadId: string): Attached[] {
  return useAttachmentsOn("owner")[threadId] ?? NO_FILES;
}

/** How someone is named in a sentence: a person by name, an agent by handle. */
export function nameOf(member: Member | undefined): string {
  if (!member) return t("common.someone");
  return member.kind === "agent" ? `@${member.handle}` : member.name;
}

/** A member removed from the workspace is still named. */
export const who = (userId: string | undefined) => nameOf(getRowEvenIfGone("members", userId));

/** A relation as seen from one task. */
export type Side = "blocks" | "blockedBy" | "relates" | "duplicates" | "duplicatedBy";

/** Which way a stored relation reads from `taskId`, and the task at the other end. */
export function sideOf(
  r: Pick<Relation, "task_id" | "related_task_id" | "type">,
  taskId: string,
): { side: Side; otherId: string } {
  const mine = r.task_id === taskId;
  const otherId = mine ? r.related_task_id : r.task_id;
  if (r.type === "blocks") return { side: mine ? "blocks" : "blockedBy", otherId };
  if (r.type === "duplicates") return { side: mine ? "duplicates" : "duplicatedBy", otherId };
  return { side: "relates", otherId };
}

/** What a link is called: its title, else what it points at. */
export function linkName(link: Pick<TaskLink, "kind" | "title" | "ref" | "repo" | "url">): string {
  if (link.title) return link.title;
  if ((link.kind === "pr" || link.kind === "issue") && link.ref)
    return `${link.repo ? `${link.repo} ` : ""}#${link.ref}`;
  if (link.kind === "commit" && link.ref) return link.ref.slice(0, 8);
  if (link.ref) return link.ref;
  return (link.url ?? "").replace(/^https?:\/\/(www\.)?/, "").replace(/\/$/, "");
}
