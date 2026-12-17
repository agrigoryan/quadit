// Writing comments on a task or an epic: the unsent draft of each task's
// comment box (kept while the app is open, so moving between tasks loses
// nothing), and the changes that post, edit and delete a comment.

import type { Changes } from "@/types/changes.gen";
import { create } from "zustand";
import { newId } from "@/lib/ids";
import { mutate, send } from "@/data/mutate";
import { getState } from "@/data/store";
import type { Comment, Epic, FileRow, Task } from "@/types/core";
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

/** Uploads files into a task's draft; each shows as a chip that fills in when it lands. */
export function addDraftFiles(taskId: string, files: File[]) {
  uploadWaiting(files, (change) => editDraft(taskId, (d) => ({ ...d, files: change(d.files) })));
}

/** What a comment is written on: a task, or an epic. */
export type CommentOn = { task: Task } | { epic: Epic };

/** The project of what a comment is on: who may write there, and whose pages @ offers first. */
export const projectOf = (on: CommentOn) => ("task" in on ? on.task.project_id : on.epic.project_id);

interface NewComment {
  on: CommentOn;
  body: string;
  /** The comment this replies to. */
  parentId?: string;
  files?: FileRow[];
  /** Who the task should wait on after it: a task's comment only. */
  handTo?: string | null;
}

/** Posts a comment. It shows at once, with its files, and a task is handed on if asked. */
export function createComment({ on, body, parentId, files = [], handTo }: NewComment) {
  const me = getState().me;
  if (!me) return;
  const id = newId();
  const now = Date.now();
  const task = "task" in on ? on.task : undefined;
  const subject = "task" in on ? { type: "task" as const, id: on.task.id } : { type: "epic" as const, id: on.epic.id };
  const attached = commentFiles(files, id, task?.id);
  const args: Changes["comment.create"] = task ? { id, task: task.id, body } : { id, epic: subject.id, body };
  if (parentId) args.parent = parentId;
  if (attached.args) args.attachments = attached.args;
  if (task && handTo) args.waiting_on = handTo;

  send({ type: "comment.create", args }, (tx) => {
    tx.insert("comments", {
      id,
      task_id: task?.id,
      epic_id: task ? undefined : subject.id,
      subject_type: subject.type,
      subject_id: subject.id,
      kind: "comment",
      parent_id: parentId,
      author_id: me.user_id,
      body,
      created_at: now,
    });
    attached.show(tx);
    if (task && handTo) tx.patch("tasks", task.id, { waiting_on_id: handTo, waiting_on_note: null });
  });
}

/** The server's warning on an edit saved after an agent's run had taken the comment as it was (TAKEN, then words). */
const TAKEN = "taken:";

/**
 * Edits a comment. Resolves true when the server said an agent's run had
 * already taken it as it was, so the edit does not reach that agent; false
 * otherwise, a refusal included (already said).
 */
export async function updateComment(comment: Comment, body: string): Promise<boolean> {
  try {
    const results = await mutate({ type: "comment.update", args: { id: comment.id, body } }, (tx) =>
      tx.patch("comments", comment.id, { body, edited_at: Date.now() }),
    );
    return results.some((r) => r.warnings?.some((w) => w.startsWith(TAKEN)));
  } catch {
    return false;
  }
}

export function deleteComment(comment: Comment) {
  send({ type: "comment.delete", args: { id: comment.id } }, (tx) =>
    tx.patch("comments", comment.id, { deleted_at: Date.now() }),
  );
}
