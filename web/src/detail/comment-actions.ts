// Writing comments on a task or an epic, and messages in a chat: the unsent draft of each task's
// comment box (kept while the app is open, so moving between tasks loses
// nothing), and the changes that post, edit and delete a comment.

import type { Changes } from "@/types/changes.gen";
import { create } from "zustand";
import { newId } from "@/lib/ids";
import { ApiError } from "@/data/api";
import { mutate, send } from "@/data/mutate";
import { getState } from "@/data/store";
import type { Chat } from "@/types/chats";
import type { Run } from "@/types/runs";
import type { Message, Epic, FileRow, Task } from "@/types/core";
import { commentFiles, uploadWaiting, type WaitingFile } from "@/data/comment-files";

export interface Draft {
  body: string;
  files: WaitingFile[];
  /** Who the task should wait on once the comment is sent. */
  handTo: string | null;
}

export const EMPTY_DRAFT: Draft = { body: "", files: [], handTo: null };

export const useDrafts = create<{ drafts: Record<string, Draft> }>(() => ({ drafts: {} }));

export function editDraft(taskId: string, change: (draft: Draft) => Draft) {
  useDrafts.setState((s) => ({ drafts: { ...s.drafts, [taskId]: change(s.drafts[taskId] ?? EMPTY_DRAFT) } }));
}

/** Forgets every draft: they are the person's who wrote them. */
export const clearDrafts = () => useDrafts.setState({ drafts: {} });

/** Uploads files into a task's draft; each shows as a chip that fills in when it lands. */
export function addDraftFiles(taskId: string, files: File[]) {
  uploadWaiting(files, (change) => editDraft(taskId, (d) => ({ ...d, files: change(d.files) })));
}

/** What a comment is written on: a task, a chat (where it is a message), or an epic. */
export type CommentOn = { task: Task } | { chat: Chat } | { epic: Epic };

/** The row a comment is written on. */
const ownerOf = (on: CommentOn): Task | Chat | Epic => ("task" in on ? on.task : "chat" in on ? on.chat : on.epic);

/** The project of what a comment is on: who may write there, and whose pages @ offers first. */
export const projectOf = (on: CommentOn) => ownerOf(on).project_id;

/** The thread of what a comment is on: what its rows carry. */
export const threadOf = (on: CommentOn) => ownerOf(on).thread_id;

interface NewComment {
  on: CommentOn;
  body: string;
  /** The comment this replies to. */
  parentId?: string;
  files?: FileRow[];
  /** Who the task should wait on after it: a task's comment only. */
  handTo?: string | null;
  /** The agent it is for, in a chat: refused when another answers there by the time it arrives. */
  agentId?: string;
  /** Told when the server refused it, with its reason, after it was taken back. */
  onRefused?: (reason: string | undefined) => void;
  /** The runs to stop first, in the same batch: the message, and what waited, start the next. */
  stops?: Run[];
}

/**
 * Posts a comment. It shows at once, with its files, and a task is handed on
 * if asked. What the server refuses is said and taken back.
 */
export function createComment({
  on,
  body,
  parentId,
  files = [],
  handTo,
  agentId,
  onRefused,
  stops = [],
}: NewComment): void {
  const me = getState().me;
  if (!me) return;
  const id = newId();
  const now = Date.now();
  const task = "task" in on ? on.task : undefined;
  const thread = threadOf(on);
  const attached = commentFiles(files, id, thread);
  const args: Changes["message.create"] =
    "task" in on
      ? { id, task: on.task.id, body }
      : "chat" in on
        ? { id, chat: on.chat.id, body }
        : { id, epic: on.epic.id, body };
  if (parentId) args.parent = parentId;
  if (attached.args) args.attachments = attached.args;
  if (task && handTo) args.waiting_on = handTo;
  if ("chat" in on && agentId) args.agent = agentId;

  const stopped = stops.map((run) => ({ type: "run.stop" as const, args: { id: run.id } }));
  mutate<"run.stop" | "message.create">([...stopped, { type: "message.create", args }], (tx) => {
    for (const run of stops) tx.patch("runs", run.id, { stop_requested_at: now, stop_requested_by: me.user_id });
    tx.insert("messages", {
      id,
      thread_id: thread,
      kind: "plain",
      parent_id: parentId,
      author_id: me.user_id,
      body,
      created_at: now,
    });
    attached.show(tx);
    if (task && handTo) tx.patch("tasks", task.id, { waiting_on_id: handTo, waiting_on_note: null });
  }).catch((err: unknown) => {
    if (err instanceof ApiError) onRefused?.(err.reason);
  });
}

/** The server's warning on an edit saved after an agent's run had taken the comment as it was (TAKEN, then words). */
const TAKEN = "taken:";

/**
 * Edits a comment. Resolves with the agents, by @handle, whose run had
 * already taken it as it was, so that the edit does not reach them; none
 * otherwise, a refusal included (already said).
 */
export async function updateComment(comment: Message, body: string): Promise<string[]> {
  try {
    const results = await mutate({ type: "message.update", args: { id: comment.id, body } }, (tx) =>
      tx.patch("messages", comment.id, { body, edited_at: Date.now() }),
    );
    const warning = results.flatMap((r) => r.warnings ?? []).find((w) => w.startsWith(TAKEN));
    return warning?.match(/@[a-z0-9_-]+/g) ?? [];
  } catch {
    return [];
  }
}

export function deleteComment(comment: Message) {
  send({ type: "message.delete", args: { id: comment.id } }, (tx) =>
    tx.patch("messages", comment.id, { deleted_at: Date.now() }),
  );
}
