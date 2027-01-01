// Improvements: a number an agent makes better, try by try
// (internal/core/improvements.go).

import type * as Server from "@/types/rows.gen";

/** Where an improvement stands (core.ImproveStates). */
export type ImproveState = "preparing" | "asked" | "running" | "finishing" | "ended";

/** Why it ended (core.ImproveEnds). */
export type ImproveEnd = "target" | "tries" | "time" | "no_gain" | "person" | "unusable" | "failed";

/** Where a try stands (core.TryStates). */
export type TryState = "changing" | "measuring" | "kept" | "undone" | "broken" | "cut_off";

/** What is measured, and how: Quadit keeps the script, and its agent cannot change it. */
export type Measure = Omit<Server.Measure, "better"> & { better: "lower" | "higher" };

/** A measure proposed to a person, with the limits suggested for it. */
export type ImproveAsk = Omit<Server.ImproveAsk, "measure"> & { measure: Measure };

export type ImproveLimits = Server.ImproveLimits;

/** A task whose agent makes a number better: a synced row. */
export type Improvement = Omit<Server.Improvement, "state" | "ended_for" | "measure" | "asked"> & {
  state: ImproveState;
  ended_for?: ImproveEnd;
  /** As a person approved it; absent until then. */
  measure?: Measure;
  /** What waits for a person's word. */
  asked?: ImproveAsk;
};

/** One idea: changed, measured, then kept or undone. */
export type Try = Omit<Server.Try, "state"> & { state: TryState };
