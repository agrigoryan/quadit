// What a person does to a chat: starts one, renames, archives, trashes or
// restores it. A chat's own row is a task's (task.update, task.delete and
// task.restore take a chat's id); the copy keeps it in `chats`, so what each
// shows ahead of the server is patched there.

import { mutate, send } from "@/data/mutate";
import type { FileRow } from "@/types/core";
import type { Task } from "@/types/core";
import { newId } from "@/lib/ids";
import { keepLastChat } from "@/chats/data";

interface NewChat {
  projectId: string;
  agentId: string;
  /** The first message: the whole of what was written. */
  message: string;
  files?: FileRow[];
}

/**
 * Starts a chat with its first message and gives its key. It is not shown
 * ahead of the server: the key and number are the project's, and the
 * chat's row arrives with its event.
 */
export async function createChat({ projectId, agentId, message, files = [] }: NewChat): Promise<string> {
  const results = await mutate({
    type: "chat.create",
    args: {
      id: newId(),
      project: projectId,
      agent: agentId,
      message,
      files: files.length ? files.map((file) => ({ id: newId(), file: file.id })) : undefined,
    },
  });
  keepLastChat(projectId, agentId);
  return results[0]?.key ?? "";
}

/** A chat's new title, cut of runs of spaces; nothing when it is empty or the same. */
export function renameChat(chat: Task, title: string) {
  const next = title.replace(/\s+/g, " ").trim();
  if (!next || next === chat.title) return;
  send({ type: "task.update", args: { id: chat.id, title: next } }, (tx) =>
    tx.patch("chats", chat.id, { title: next }),
  );
}

/** Archives a chat (it starts nothing then), or takes it out of the archive. */
export function archiveChat(chat: Task, archived: boolean) {
  send({ type: "task.update", args: { id: chat.id, archived } }, (tx) =>
    tx.patch("chats", chat.id, { archived_at: archived ? Date.now() : null }),
  );
}

/** Moves a chat to the trash, or brings it back. */
export function trashChat(chat: Task, trashed: boolean) {
  send(
    trashed ? { type: "task.delete", args: { id: chat.id } } : { type: "task.restore", args: { id: chat.id } },
    (tx) => tx.patch("chats", chat.id, { deleted_at: trashed ? Date.now() : null }),
  );
}
