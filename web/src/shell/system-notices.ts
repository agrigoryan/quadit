// What the person's computer is told about the open workspace, outside the
// page: the unread count on the app's icon, and in the Quadit desktop app a
// notification for each new inbox item.
//
// A browser gets its notifications by push (public/sw.js, sent by the
// server). The desktop app has no push: its pages are given a bridge
// instead (types/desktop.ts), and the notifications come from the live
// stream, from the one window that reads it (data/sync.ts); the app shows
// each item once whichever window tells it. The words are push's own
// (jobNotify, internal/server/jobs.go): the server's headline of the item
// (core.NoteHeadlines, generated into i18n/en/push.gen.ts), with its
// snippet below.

import { useEffect } from "react";
import { fetchThreadOwner } from "@/data/find-task";
import { useSession } from "@/auth/session";
import { getRow, getRowEvenIfGone, useUnreadCounts, useWorkspaceId } from "@/data/selectors";
import { getThreadOwner } from "@/data/threads";
import { getState } from "@/data/store";
import { onStreamEvents } from "@/data/sync";
import { docPath } from "@/nav/page-link";
import { isKey, t } from "@/lib/i18n";
import { chatPath, taskPath } from "@/nav/task-link";
import { anchorOf, epicPathOf } from "@/pages/inbox-actions";
import { pickAction, readAction, replyBox } from "@/shell/desktop-requests";
import type { Notification } from "@/types/core";
import type { DesktopAction, DesktopNotification } from "@/types/desktop";

/** Keeps the computer told about the workspace open in the shell, for as long as the shell is on screen. */
export function useSystemNotices() {
  // What needs the person, as the sidebar counts it: updates they only follow make no number.
  const unread = useUnreadCounts().needs;
  // The app adds up the workspaces of a server, each once however many of its windows report it.
  const workspace = useWorkspaceId();

  useEffect(() => {
    const desktop = window.quaditDesktop;
    desktop?.setBadge(unread, workspace);
    // Where a browser has no badge, or keeps it to installed apps, there is nothing to set.
    if ("setAppBadge" in navigator) void navigator.setAppBadge(unread).catch(() => {});
  }, [unread, workspace]);

  // The shell going (signing out, say) takes this window's count off the icon: it shows no workspace now.
  // Going to another workspace needs nothing more: the app takes that workspace's report as this window's.
  useEffect(() => {
    const desktop = window.quaditDesktop;
    return () => {
      desktop?.setBadge(0);
      if ("clearAppBadge" in navigator) void navigator.clearAppBadge().catch(() => {});
    };
  }, []);

  useEffect(() => {
    const desktop = window.quaditDesktop;
    if (!desktop) return;
    return onStreamEvents((events) => {
      // "Send push notifications" off in the person's settings means nothing is shown outside the app.
      if (useSession.getState().user?.notify?.push === false) return;
      const me = getState().me?.user_id;
      for (const ev of events) {
        if (ev.type !== "notification.created") continue;
        const item = ev.data.row as Notification | undefined;
        if (!item || item.user_id !== me || item.read_at) continue;
        if (!item.thread_id || getThreadOwner(item.thread_id)) {
          desktop.notify(noticeOf(item));
          continue;
        }
        // An item on a thread the copy does not hold has its owner read first (GET /threads/{id}), so the notice
        // names it and opens it; one the server will not tell of opens the inbox.
        const slug = getState().slug;
        void fetchThreadOwner(slug, item.thread_id)
          .catch(() => true)
          .then(() => getState().slug === slug && desktop.notify(noticeOf(item)));
      }
    });
  }, []);
}

/**
 * What the desktop app shows for an inbox item, and the address a click
 * opens: its task, the page or the epic it is about, or the inbox. Its buttons answer a
 * question asked of me with one of its options, and mark the item read; a
 * mention, a reply or a comment can be answered in place.
 */
function noticeOf(item: Notification): DesktopNotification {
  const { slug } = getState();
  // Named even when gone, as push names them: the actor who left, the task in the trash. Nobody known, no name.
  const who = getRowEvenIfGone("members", item.actor_id)?.name ?? "";
  const owner = getThreadOwner(item.thread_id);
  const chat = owner?.kind === "chat" ? owner.row : undefined;
  const key = owner?.kind === "task" ? owner.row.key : "";
  const anchor = anchorOf(item);
  // An item that names its epic is about the epic, whatever its title starts with.
  const epic = epicPathOf(item);
  let path = `/${slug}/inbox`;
  if (epic) path = epic;
  else if (chat) path = chatPath(slug, chat.key) + (anchor ? `#${anchor}` : "");
  else if (key) path = taskPath(slug, key) + (anchor ? `#${anchor}` : "");
  else if (owner?.kind === "doc") path = docPath(slug, owner.row.id);
  // A type this version does not know yet reads as a comment, as on the server.
  const headline = `push.${item.type}`;
  return {
    title: t(isKey(headline) ? headline : "push.comment", { who, title: item.title ?? "" }).trim(),
    body: item.snippet ?? "",
    path,
    // The same task or page replaces its earlier notification, as push does.
    tag: item.thread_id || undefined,
    // The app shows an item once, however many of its windows hear it.
    id: item.id,
    actions: [...optionsOf(item), readAction(item)].slice(0, NOTICE_ACTIONS_MAX),
    reply: replyBox(item),
  };
}

/** The app shows at most this many buttons on a notification. */
const NOTICE_ACTIONS_MAX = 3;

/** A button for each option of the question an item asks me, as far as the notification has room. */
function optionsOf(item: Notification): DesktopAction[] {
  if (item.type !== "decision_asked") return [];
  const decision = getRow("decisions", item.entity_id);
  if (decision?.state !== "open") return [];
  return (decision.options ?? []).map((option) => pickAction(decision, option));
}
