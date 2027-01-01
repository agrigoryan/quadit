// What a decision may ask to agree to beyond a plain approval, by the change
// it asks for (Decision.action; engine/decision_asks.go): each topic brings
// what is shown under the question and how it is answered.

import type { ComponentType } from "react";
import type { Viewer } from "@/decisions/data";
import { GoalAbout, GoalAnswer } from "@/goals/goal-answer";
import { MeasureAbout, MeasureAnswer } from "@/improve/measure-answer";
import type { Decision } from "@/types/core";

export interface AnswerProps {
  decision: Decision;
  viewer: Viewer;
  /** Opens the box where the person says what should change. */
  onAskChanges: () => void;
}

interface Proposal {
  About: ComponentType<{ decision: Decision }>;
  Answer: ComponentType<AnswerProps>;
}

export const PROPOSALS: Readonly<Record<string, Proposal>> = {
  "goal.agree": { About: GoalAbout, Answer: GoalAnswer },
  "improve.approve": { About: MeasureAbout, Answer: MeasureAnswer },
};

/** Whether it asks to agree to something proposed, which can be changed and proposed anew. */
export const isProposal = (decision: Decision) => !!decision.action && decision.action in PROPOSALS;
