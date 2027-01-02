// Where a run is, as a person is told it: at work from the moment it is
// asked for, unless something is known to keep it waiting; then how it
// ended. What Quadit does on the way (taking it, making its folder ready,
// starting its program) is the same work to whoever waits for it, so no
// place that shows a run tells those steps apart. The one rule, read by a
// chat's turn, a task's timeline, the agents' pages, the sidebar and the
// desktop app's summary.

import { isOpenRun, type Run, type RunState, type WaitsFor } from "@/types/runs";

/**
 * What a run is shown as: `waiting`, `working`, how it ended, or, for one
 * done whose agent asked a question since, `awaiting` its answer. One cut
 * short is `interrupted`, not failed: it did nothing wrong, and goes on.
 */
export type ShownState =
  "waiting" | "working" | "awaiting" | "interrupted" | Exclude<RunState, "requested" | "claimed" | "running">;

/** Whether a run was cut short, as Quadit stopped under it, before it was done. */
export const isInterrupted = (run: Run): boolean => run.state === "failed" && run.reason === "interrupted";

/**
 * Whether a run broke off in the middle of its work, its program failing:
 * what it was doing then is worth a look. Any other end has a cause outside
 * the work (a person's stop, a limit, a sign-in), which its reason says.
 */
export const brokeOff = (run: Run): boolean => run.state === "failed" && run.reason === "program_error";

/** Whether a run did not start because agents went in circles: a person may let them go on. */
export const isInCircles = (run: Run): boolean => run.state === "not_started" && run.reason === "circles";

/** Why a run waits, while something is known to keep it from starting: not once it was taken, nor when it starts next. */
export const waitsNow = (run: Run, told: WaitsFor | undefined): WaitsFor | undefined =>
  run.state === "requested" && told?.reason ? told : undefined;

/** Where a run is, with what was told of why it waits. */
export function shownState(run: Run, told: WaitsFor | undefined): ShownState {
  switch (run.state) {
    case "requested":
    case "claimed":
    case "running":
      return waitsNow(run, told) ? "waiting" : "working";
    case "failed":
      return isInterrupted(run) ? "interrupted" : "failed";
    default:
      return run.state;
  }
}

/** When its work began; undefined for one that never did. */
export const startedAt = (run: Run): number | undefined => run.claimed_at ?? run.accepted_at;

/** How long the program of a run the server ended is given to go, before a reader is told it may hold up new work. */
const GONE_WITHIN = 30_000;

/**
 * Whether a stopped run may still hold up new work: the server ended it
 * without seeing its program end, and the machine it was claimed on has not
 * said since that nothing of it is left.
 */
export const stillHeld = (run: Run, now: number): boolean =>
  run.state === "stopped" &&
  run.stop_confirmed === false &&
  !!run.claimed_at &&
  !run.reaped_at &&
  now - (run.ended_at ?? 0) >= GONE_WITHIN;

/** How long a run has worked, or did; null while that is not known, and when a clock went back. */
export function workedMs(run: Run, now: number): number | null {
  const since = startedAt(run);
  if (!since) return null;
  const length = (run.ended_at ?? now) - since;
  return length > 0 ? length : null;
}

/** Past this long without a word from its agent, a start is said to be slow: most take seconds. */
const SLOW_START_MS = 60_000;

/**
 * How long nothing has come of a run that should be at work: once that is
 * longer than a start takes, or once its agent, asked to look at what it
 * waits for, did not answer; null otherwise. `heard`: its agent said or did
 * something, or that is not known yet (detail/transcript/stage.ts heardFrom).
 */
export function silentMs(run: Run, told: WaitsFor | undefined, heard: boolean, now: number): number | null {
  if (isOpenRun(run) && run.quiet_since) return Math.max(now - run.quiet_since, 0);
  if (!isOpenRun(run) || heard || waitsNow(run, told)) return null;
  const length = now - (startedAt(run) ?? run.requested_at);
  return length >= SLOW_START_MS ? length : null;
}
