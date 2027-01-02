// An improvement and its tries, as the pages read them from the copy, and
// what a person says of one. An improvement is a task: its agent, model,
// review and merge are the task's own.

import { useMemo } from "react";
import { choiceOf, type ModelChoice, sameChoice } from "@/data/agent-models";
import { useLive } from "@/data/live";
import { type ChangeSpec, mutate, sendOnce } from "@/data/mutate";
import { useLookup, useOpenDecisionsByThread, useRows } from "@/data/selectors";
import { gain, middle } from "@/improve/numbers";
import type { LimitArgs } from "@/types/changes.gen";
import type { Decision, Task } from "@/types/core";
import { isClosedCategory, isDoneCategory } from "@/types/core";
import type { Improvement, Measure, Try } from "@/types/improve";
import { isOpenRun, type Run } from "@/types/runs";

/** An improvement with the task it is. */
export interface Improving {
  imp: Improvement;
  task: Task;
}

/** The improvements of a project, the latest first. */
export function useImprovements(projectId: string): Improving[] {
  const rows = useRows("improvements");
  const tasks = useLookup("tasks");
  return useMemo(
    () =>
      rows
        .flatMap((imp) => {
          const task = tasks[imp.task_id];
          return task?.project_id === projectId ? [{ imp, task }] : [];
        })
        .sort((a, b) => b.imp.created_at - a.imp.created_at),
    [rows, tasks, projectId],
  );
}

/** The improvement a task is, if it is one. */
export function useImprovementOf(taskId: string | undefined): Improvement | undefined {
  const rows = useRows("improvements");
  return taskId ? rows.find((imp) => imp.task_id === taskId) : undefined;
}

const byNumber = (a: Try, b: Try) => a.n - b.n;

/** The tries the copy holds, by improvement, in order. Of one with hundreds it may hold only the latest. */
export function useTriesHeld(): Readonly<Record<string, Try[]>> {
  const rows = useRows("tries");
  return useMemo(() => {
    const of: Record<string, Try[]> = {};
    for (const row of rows) (of[row.improvement_id] ??= []).push(row);
    for (const tries of Object.values(of)) tries.sort(byNumber);
    return of;
  }, [rows]);
}

const NONE: Try[] = [];

/** Every try of an improvement, in order: the copy's, and where it does not hold the first ones, or none, the server's. */
export function useTries(imp: Improvement, task: Task): Try[] {
  const held = useTriesHeld()[imp.id] ?? NONE;
  const whole = held[0]?.n === 1;
  const { data } = useLive<{ tries: Try[] }>(whole ? null : `/improvements/${task.key}`, { only: [] });
  return useMemo(() => {
    if (whole || !data) return held;
    const from = held[0]?.n ?? Number.POSITIVE_INFINITY;
    return [...data.tries.filter((one) => one.n < from), ...held];
  }, [whole, data, held]);
}

/** How it is measured: as approved, or as it is proposed until then. */
export const measureOf = (imp: Improvement): Measure | undefined => imp.measure ?? imp.asked?.measure;

/**
 * What the best version so far measures: the last try kept, or the start
 * (core.Improvement.Best). Where the copy no longer holds that try, what the
 * best version measured beside a later one.
 */
export function bestOf(imp: Improvement, tries: readonly Try[]): number | undefined {
  if (!imp.best_try_id) return middle(imp.start_values);
  const best = tries.find((one) => one.id === imp.best_try_id);
  return middle(best?.measured ?? tries.findLast((one) => one.best_measured)?.best_measured);
}

/** From what to what it went: measured once more side by side at the end, and until then as it was first. */
export function wentFrom(
  imp: Improvement,
  tries: readonly Try[],
): { was: number | undefined; now: number | undefined } {
  const end = middle(imp.end_values);
  return end === undefined
    ? { was: middle(imp.start_values), now: bestOf(imp, tries) }
    : { was: middle(imp.start_again), now: end };
}

/** Whether what it gained was there once more when both were measured again at the end. */
export function gainHeld(imp: Improvement): boolean {
  const [was, now] = [middle(imp.start_again), middle(imp.end_values)];
  return !!imp.measure && was !== undefined && now !== undefined && gain(imp.measure.better, was, now) > 0;
}

/** What is going on with an improvement, for its badge and its page. */
export type Standing =
  | "preparing"
  | "working"
  | "finishing"
  /** A question of it is open, or it stopped and someone is to say what becomes of it. */
  | "waits"
  /** Neither its agent nor Quadit is at it, and nothing is asked: its last run did not end well. */
  | "halted"
  | "done"
  | "merged"
  | "nothing"
  | "dropped";

export interface Facts {
  standing: Standing;
  /** The questions open on it. */
  asks: Decision[];
  /** Its last run, when it is halted. */
  run?: Run;
}

const NO_ASKS: Decision[] = [];

/** Says, of any improvement, what is going on with it. */
export function useStanding(): (of: Improving) => Facts {
  const asks = useOpenDecisionsByThread();
  const runs = useRows("runs");
  const operations = useRows("operations");
  const trees = useRows("worktrees");
  const statuses = useLookup("statuses");
  return ({ imp, task }) => {
    const open = asks[task.thread_id] ?? NO_ASKS;
    const say = (standing: Standing, run?: Run): Facts => ({ standing, asks: open, run });
    if (imp.state === "ended") {
      const category = statuses[task.status_id]?.category;
      if (trees.some((tree) => tree.task_id === task.id && tree.end_state === "merged")) return say("merged");
      if (isDoneCategory(category)) return say("done");
      if (isClosedCategory(category)) return say(imp.measure && !imp.best_try_id ? "nothing" : "dropped");
      return say("waits");
    }
    if (open.length > 0 || imp.state === "asked") return say("waits");
    if (imp.state === "finishing") return say("finishing");
    const its = runs.filter((run) => run.thread_id === task.thread_id);
    const busy =
      its.some(isOpenRun) ||
      operations.some((op) => op.task_id === task.id && (op.state === "queued" || op.state === "running"));
    const last = its.reduce<Run | undefined>((a, b) => (a && a.requested_at > b.requested_at ? a : b), undefined);
    // A run that ended well is followed at once: only one that did not leaves it standing.
    if (!busy && last && (last.state !== "done" || (imp.state === "preparing" && !imp.asked)))
      return say("halted", last);
    return say(imp.state === "preparing" ? "preparing" : "working");
  };
}

/** The change that gives the task of an improvement another agent or model; none where nothing differs. */
function toAgent(task: Task, chosen: ModelChoice & { agentId: string }): ChangeSpec<"task.update">[] {
  if (task.assignee_id === chosen.agentId && sameChoice(choiceOf(task), chosen)) return [];
  const args = {
    id: task.id,
    assignee: chosen.agentId,
    program: chosen.program || null,
    model: chosen.model || null,
    effort: chosen.effort || null,
  };
  return [{ type: "task.update", args }];
}

interface ToStart extends ModelChoice {
  project: string;
  what: string;
  details: string;
  agent: string;
}

/** Starts an improvement: its agent first finds a way to measure. Resolves with its task's key. */
export async function startImproving(args: ToStart): Promise<string> {
  const results = await sendOnce({ type: "improve.start", args });
  return results[0]?.key ?? "";
}

/** What a person sets of one: when it ends, and who works on it. */
export interface ImproveSettings {
  limits: LimitArgs;
  agent: ModelChoice & { agentId: string };
}

/** The question answered is the one shown: a newer one may have taken its place. */
const seen = (type: string, imp: Improvement) =>
  type === "improve.approve" && imp.asked?.decision_id ? { decision: imp.asked.decision_id } : {};

/** Sends a change of its limits, with its agent's when that differs; rejects with the server's reason. */
const withSettings =
  (type: "improve.approve" | "improve.limits") =>
  ({ imp, task }: Improving, { limits, agent }: ImproveSettings) =>
    mutate(
      [...toAgent(task, agent), { type, args: { id: imp.id, limits, ...seen(type, imp) } }] as ChangeSpec[],
      undefined,
      {
        quiet: true,
      },
    );

/** Has it begin as it was proposed, with a person's own settings. */
export const approveMeasure = withSettings("improve.approve");

/** Changes the settings of one that runs. */
export const changeImproving = withSettings("improve.limits");

/** Stops it: what it gained so far stays. Before it began, that drops it. */
export const stopImproving = (imp: Improvement) => sendOnce({ type: "improve.stop", args: { id: imp.id } });
