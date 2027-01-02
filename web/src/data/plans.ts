// How much of the plan behind each provider's sign-in is used (GET
// /agents/plans, internal/engine/plans.go). The server has the numbers read
// anew when somebody looks at old ones, so reading them again while they are
// shown is all that keeps them fresh.

import { useLastRead, useLive } from "@/data/live";
import { type Program, PROGRAMS } from "@/types/core";

/** One limit of a plan (core.PlanLimit). */
export interface PlanLimit {
  /** What it counts, in the provider's words; absent for all that is done with the plan. */
  of?: string;
  /** How long its window is; absent when not known. */
  minutes?: number;
  /** How much of it is used, 0 to 100. */
  used: number;
  /** When it starts afresh; absent for one not used yet. */
  resets_at?: number;
}

export interface Plan {
  program: Program;
  signed_in: boolean;
  /** As they stood at `read_at`; null until they were read. */
  limits: PlanLimit[] | null;
  read_at: number | null;
  /** Newer numbers are on their way. */
  reading: boolean;
}

export const PLANS_PATH = "/agents/plans";

const EVERY_MS = 60_000;
/** While numbers are on their way. */
const SOON_MS = 2_000;
/** Older than this, they are shown with their age: the provider's program has not told newer ones. */
const OLD_MS = 15 * 60_000;

/** Each provider's plan, in the order providers are listed in everywhere, kept fresh while it is shown. */
export function usePlans(): Plan[] {
  const reading = useLastRead<{ plans: Plan[] }>(PLANS_PATH)?.plans.some((p) => p.reading);
  const read = useLive<{ plans: Plan[] }>(PLANS_PATH, { only: [], everyMs: reading ? SOON_MS : EVERY_MS });
  const plans = read.data?.plans ?? [];
  return PROGRAMS.flatMap((program) => plans.find((p) => p.program === program) ?? []);
}

/** The limit that ends the work first as things stand: the one most used, of equal ones the shortest. */
export const nearestLimit = (plan: Plan): PlanLimit | undefined => nearestLimits(plan)[0];

/** The same for each thing the plan counts apart, as one for some models: the most used first. */
export function nearestLimits(plan: Plan): PlanLimit[] {
  const sorted = (plan.limits ?? []).toSorted(
    (a, b) => b.used - a.used || (a.minutes ?? Infinity) - (b.minutes ?? Infinity),
  );
  return sorted.filter((limit, i) => sorted.findIndex((l) => l.of === limit.of) === i);
}

/** When the numbers were read, where that is too long ago to take them as today's; else undefined. */
export const oldSince = (plan: Plan, now: number): number | undefined =>
  plan.read_at !== null && now - plan.read_at > OLD_MS ? plan.read_at : undefined;
