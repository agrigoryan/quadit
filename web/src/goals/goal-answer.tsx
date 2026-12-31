// How a person answers a goal proposed to them (decisions/decision-block.tsx):
// Approve, with whether each change made for it is reviewed before it
// merges, or Ask for changes.

import { useState } from "react";
import { useRow, useRows } from "@/data/selectors";
import { pick } from "@/decisions/actions";
import type { Viewer } from "@/decisions/data";
import type { AskedGoal } from "@/goals/data";
import { t } from "@/lib/i18n";
import type { Decision } from "@/types/core";
import { Button } from "@/ui/button";
import { Checkbox } from "@/ui/form";

interface Props {
  decision: Decision;
  goal: AskedGoal;
  viewer: Viewer;
  onAskChanges: () => void;
}

export function GoalAnswer({ decision, goal, viewer, onAskChanges }: Props) {
  const epic = useRow("epics", goal.epicId);
  const project = useRow("projects", epic?.project_id);
  // Agents that work straight in the project's folder have no change to review.
  const inPlace = useRows("project_sources").some((s) => s.project_id === epic?.project_id && s.mode === "in_place");
  /** As the person set it; until then, as it was asked or the project is set. */
  const [chosen, setChosen] = useState<boolean>();
  const asked = epic?.goal?.asked?.review || epic?.goal?.review;
  const review = chosen ?? (asked ? asked === "yes" : project?.settings?.review === "every");
  return (
    <div className="mt-3 flex flex-col gap-3">
      {!inPlace && (
        <Checkbox checked={review} onChange={setChosen}>
          {t("goals.reviewEach")}
        </Checkbox>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <Button
          variant={viewer.mine ? "move" : "secondary"}
          className="max-sm:h-10 max-sm:flex-1"
          onClick={() =>
            // Left as it was, the project's setting goes on deciding.
            pick(decision, {
              outcome: "approved",
              review: chosen === undefined ? undefined : chosen ? "yes" : "no",
            })
          }
          data-answer
        >
          {t("goals.approve")}
        </Button>
        <Button className="max-sm:h-10 max-sm:flex-1" onClick={onAskChanges}>
          {t("goals.askChanges")}
        </Button>
      </div>
    </div>
  );
}
