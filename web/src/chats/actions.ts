// What a person does to a chat: starts one, renames, archives, trashes or
// restores it (chat.create, chat.update, chat.delete, chat.restore); what
// each shows ahead of the server is patched in the copy's `chats`.

import { mutate, send } from "@/data/mutate";
import type { Chat } from "@/types/chats";
import type { FileRow } from "@/types/core";
import { newId } from "@/lib/ids";
import { keepLastChat } from "@/chats/data";

interface NewChat {
  /** Its id, made by the caller (the page that shows it starting), or here. */
  id?: string;
  projectId: string;
  agentId: string;
  /** The first message: the whole of what was written. */
  message: string;
  files?: FileRow[];
}

/**
 * Starts a chat with its first message and gives its key. It is not shown
 * ahead of the server: the key and number are the workspace's, and the
 * chat's row arrives with its event.
 */
export async function createChat({ id = newId(), projectId, agentId, message, files = [] }: NewChat): Promise<string> {
  const results = await mutate({
    type: "chat.create",
    args: {
      id,
      project: projectId || undefined,
      agent: agentId,
      message,
      files: files.length ? files.map((file) => ({ id: newId(), file: file.id })) : undefined,
    },
  });
  keepLastChat(projectId, agentId);
  return results[0]?.key ?? "";
}

/**
 * Sends a person's message to their one standing chat with an agent (C18h):
 * creates it on the first message or reuses (and un-archives) the existing one.
 */
export async function sendStandingChat({
  id = newId(),
  agentId,
  message,
  files = [],
}: Omit<NewChat, "projectId">): Promise<{ key: string; ref: string }> {
  const results = await mutate({
    type: "chat.standing",
    args: {
      id,
      agent: agentId,
      message,
      files: files.length ? files.map((file) => ({ id: newId(), file: file.id })) : undefined,
    },
  });
  return { key: results[0]?.key ?? "", ref: results[0]?.ref ?? "" };
}

/** A chat's new title, cut of runs of spaces; nothing when it is empty or the same. */
export function renameChat(chat: Chat, title: string) {
  const next = title.replace(/\s+/g, " ").trim();
  if (!next || next === chat.title) return;
  send({ type: "chat.update", args: { id: chat.id, title: next } }, (tx) =>
    tx.patch("chats", chat.id, { title: next }),
  );
}

/** Archives a chat (it starts nothing then), or takes it out of the archive. */
export function archiveChat(chat: Chat, archived: boolean) {
  send({ type: "chat.update", args: { id: chat.id, archived } }, (tx) =>
    tx.patch("chats", chat.id, { archived_at: archived ? Date.now() : null }),
  );
}

/** Moves a chat to the trash, or brings it back. */
export function trashChat(chat: Chat, trashed: boolean) {
  send(
    trashed ? { type: "chat.delete", args: { id: chat.id } } : { type: "chat.restore", args: { id: chat.id } },
    (tx) => tx.patch("chats", chat.id, { deleted_at: trashed ? Date.now() : null }),
  );
}
