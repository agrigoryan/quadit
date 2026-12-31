// An epic's goal: what it must deliver, as promises a person agreed to. The
// epic's row carries what was agreed and asked; how far each promise is,
// the server works out from the tasks that are to keep it (useGoal).

import { sendOnce } from "@/data/mutate";
import { useLive } from "@/data/live";
import type { Changes } from "@/types/changes.gen";
import type { Attached, Decision } from "@/types/core";
import type { GoalPromise, PromiseState } from "@/types/rows.gen";

/** A file as the server's texts name it (attachmentView). */
interface ShownFile {
  id: string;
  name: string;
  type: string;
  size: number;
  url: string;
  preview?: string;
}

/** A promise and how far it is. */
export interface PromiseStanding extends GoalPromise {
  state: PromiseState;
  /** The keys of the tasks that are to keep it. */
  tasks?: string[];
  /** What the last check found, and the files that show it. */
  note?: string;
  files?: ShownFile[];
}

/** GET /epics/{id}/goal (goalView). */
export interface GoalStanding {
  left_out?: string;
  agreed_at?: number;
  asked?: boolean;
  sent_back?: boolean;
  promises: PromiseStanding[];
  checking?: boolean;
  /** The key of the last check's task. */
  check?: string;
  rounds?: number;
  on_request?: boolean;
}

/** How far the goal of an epic is; undefined until read, and for an epic without one. Pass undefined to read nothing. */
export function useGoal(epicId: string | undefined): GoalStanding | undefined {
  const { data } = useLive<{ goal: GoalStanding | null }>(epicId ? `/epics/${epicId}/goal` : null, {
    only: ["epic", "task", "review", "worktree", "operation", "run"],
  });
  return data?.goal ?? undefined;
}

export const provenOf = (goal: GoalStanding) => goal.promises.filter((p) => p.state === "proven").length;

/** The files that show a promise, as the app's file tiles take them. */
export const filesOf = (promise: PromiseStanding): Attached[] =>
  (promise.files ?? []).map((f) => ({
    id: f.id,
    file_id: f.id,
    rank: f.id,
    created_by: "",
    created_at: 0,
    thread_id: "",
    file: {
      id: f.id,
      name: f.name,
      content_type: f.type,
      size: f.size,
      state: "ready",
      url: f.url,
      preview_url: f.preview,
      uploaded_by: "",
      created_at: 0,
    },
  }));

/** What a decision on a goal asks to agree to. */
export interface AskedGoal {
  epicId: string;
  promises: GoalPromise[];
  leftOut: string;
}

/** The goal a decision puts to a person, or null for any other decision. */
export function askedGoal(decision: Decision): AskedGoal | null {
  if (decision.action !== "goal.agree") return null;
  const args = decision.action_args as { epic?: string; promises?: GoalPromise[]; left_out?: string } | undefined;
  return { epicId: args?.epic ?? "", promises: args?.promises ?? [], leftOut: args?.left_out ?? "" };
}

/** Writes an epic's goal as its person agrees to it; rejects with the server's reason. */
export const agreeGoal = (args: Changes["goal.agree"]) => sendOnce({ type: "goal.agree", args });

/** Has every promise checked again now; rejects with the server's reason. */
export const checkGoal = (epicId: string) => sendOnce({ type: "goal.check", args: { epic: epicId } });
