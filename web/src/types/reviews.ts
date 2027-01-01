// Reviews: another agent's check of a task's change before it merges
// (internal/core/reviews.go).

import type * as Server from "@/types/rows.gen";

/** A review of one version of a task's change: a synced row. */
export type Review = Omit<Server.Review, "state" | "why" | "verdict"> & {
  state: Server.ReviewState;
  why: Server.ReviewWhy;
  /** What the reviewer said, taken as its run ends. */
  verdict?: "pass" | "fix";
};

/** Whether a task's change is reviewed, why, and how far that is, as the server works it out (engine.ReviewStanding). */
export interface ReviewStanding {
  /** It is reviewed, or may turn out to be once its size is known. */
  applies: boolean;
  /** The change as it is now is reviewed before it merges. */
  needed: boolean;
  why: Server.ReviewWhy;
  /** Who said so, for the why "asked". */
  by?: string;
  /** Added and removed lines, once known; and how many a small change has at most. */
  lines?: number;
  small: number;
  /** This version passed. */
  passed?: boolean;
  /** A person merged it without its review. */
  unreviewed?: boolean;
  /** The latest review. */
  last?: Review;
}

/** Whether the change is held up by its review: a person can merge it all the same. */
export const waitsForReview = (standing: ReviewStanding | undefined) => !!standing?.needed && !standing.passed;
