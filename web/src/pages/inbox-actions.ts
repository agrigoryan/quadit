// What can be done to inbox items. Each shows at once and is sent as the
// `notification.read` change (internal/engine/ch_inbox.go); a reply is a
// comment where the item was said.

import { send } from "@/data/mutate";
import { getRowEvenIfGone } from "@/data/selectors";
import { getState } from "@/data/store";
import { getThreadOwner } from "@/data/threads";
import { epicPath } from "@/insights/paths";
import { isKey, t } from "@/lib/i18n";
import { type Batch, sendUndoable } from "@/data/undo";
import type { Changes } from "@/types/changes.gen";
import type { Notification } from "@/types/core";

/**
 * An item's title as shown beside its task's key: the server writes "SVA-5
 * Jump feels floaty", and the key, the task's own, is shown apart. A title
 * that does not start with it stays whole.
 */
export function titleBeside(title: string | undefined, key: string | undefined): string {
  const whole = title ?? "";
  return key && whole.startsWith(`${key} `) ? whole.slice(key.length + 1) : whole;
}

/** What an item says happened, as the inbox says it: "@ann assigned this to you". A type this version does not know yet reads as a plain comment. */
export function sentenceOf(item: Pick<Notification, "type">, who: string): string {
  const key = `inbox.type.${item.type}`;
  return t(isKey(key) ? key : "inbox.type.comment", { who });
}

/** The part of its task an item is about, as the task's address names it: a question asked opens at that question. */
export const anchorOf = (item: Notification): string | undefined =>
  item.entity_type === "decision" && item.entity_id ? `decision-${item.entity_id}` : undefined;

/** The address of the epic an item is about, in the trash too; undefined for an item about none, or one this copy does not hold. */
export function epicPathOf(item: Pick<Notification, "thread_id">): string | undefined {
  const owner = getThreadOwner(item.thread_id);
  const epic = owner?.kind === "epic" ? owner.row : undefined;
  const project = epic && getRowEvenIfGone("projects", epic.project_id);
  return epic && project ? epicPath(getState().slug, project.key, epic.id) : undefined;
}

/** The batch that marks items read, or unread again. */
export const reading = (ids: string[], read: boolean): Batch => ({
  changes: [{ type: "notification.read", args: read ? { ids } : { ids, unread: true } }],
  show: (tx) => {
    for (const id of ids) tx.patch("notifications", id, { read_at: read ? Date.now() : null });
  },
});

/**
 * Where a reply to an item goes: the thread of the comment it is about, else
 * the owner of the thread it is on (its task, chat, page or epic). Undefined
 * for an item that is not something said to the person, or said nowhere a
 * reply can go, or on a thread this copy does not hold.
 */
export function replyPlace(
  item: Notification,
): Pick<Changes["message.create"], "parent" | "task" | "chat" | "doc" | "epic"> | undefined {
  if (item.type !== "mentioned" && item.type !== "replied" && item.type !== "comment") return undefined;
  if (item.entity_type === "message" && item.entity_id) return { parent: item.entity_id };
  const owner = getThreadOwner(item.thread_id);
  if (!owner) return undefined;
  return { [owner.kind]: owner.row.id };
}

/** Marks items read or unread; undone, the ones it changed go back. */
function setRead(ids: string[], read: boolean) {
  const { notifications } = getState().collections;
  const changed = ids.filter((id) => notifications[id] && !!notifications[id].read_at !== read);
  if (changed.length === 0) return;
  const name = t(read ? "undo.read" : "undo.unread", { n: changed.length });
  sendUndoable(name, reading(changed, read), reading(changed, !read));
}

/** An item opened is read: that follows from opening it, and is not a step of its own to undo. */
export function markOpened(id: string) {
  const batch = reading([id], true);
  send(batch.changes, batch.show);
}

export const markRead = (ids: string[]) => setRead(ids, true);
export const markUnread = (ids: string[]) => setRead(ids, false);

/** Takes items out of the inbox. Undone, they are back in it, unread if they were. */
export function archive(ids: string[]) {
  const { notifications } = getState().collections;
  const unread = ids.filter((id) => notifications[id] && !notifications[id].read_at);
  const back: Batch = {
    changes: [{ type: "notification.read", args: { ids, unarchive: true } }],
    show: (tx) => {
      for (const id of ids) tx.patch("notifications", id, { archived_at: null });
      for (const id of unread) tx.patch("notifications", id, { read_at: null });
    },
  };
  // Taking an item out marks it read: one that was unread is made so again.
  if (unread.length > 0) back.changes.push({ type: "notification.read", args: { ids: unread, unread: true } });
  sendUndoable(
    t("undo.archive", { n: ids.length }),
    {
      changes: [{ type: "notification.read", args: { ids, archive: true } }],
      show: (tx) => {
        const now = Date.now();
        for (const id of ids) tx.patch("notifications", id, { archived_at: now, read_at: now });
      },
    },
    back,
  );
}

/** Takes the read items of those shown out of the inbox, in one step to undo; the unread stay. */
export function archiveRead(shown: Notification[]) {
  const ids = shown.filter((n) => n.read_at).map((n) => n.id);
  if (ids.length > 0) archive(ids);
}

/**
 * Marks a tab of the inbox read, in one step to undo: on the server every
 * unread item of the tab (`addressed`: Needs you, else Updates) up to the
 * newest one shown, those older than the rows held here among them; items
 * that arrive meanwhile stay unread. Undone, the items shown that it marked
 * are unread again.
 */
export function markAllRead(shown: Notification[], addressed: boolean) {
  const ids = shown.filter((n) => !n.read_at).map((n) => n.id);
  if (ids.length === 0) return;
  const now = Date.now();
  const args = { all: true, addressed, up_to: Math.max(...shown.map((n) => n.seq)) };
  sendUndoable(
    t("undo.read", { n: ids.length }),
    {
      changes: [{ type: "notification.read", args }],
      show: (tx) => {
        for (const id of ids) tx.patch("notifications", id, { read_at: now });
      },
    },
    reading(ids, false),
  );
}
