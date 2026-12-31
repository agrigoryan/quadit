// Taking items out of the inbox: from the inbox itself, and from where what
// an item says is shown too (an agent's page).

import { getState } from "@/data/store";
import { type Batch, sendUndoable } from "@/data/undo";
import { t } from "@/lib/i18n";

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
