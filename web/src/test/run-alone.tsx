// A run's block as a timeline holds it, with no timeline around it.

import type { ComponentProps } from "react";
import type { RunBlockItem } from "@/detail/timeline-model";
import { RunBlock } from "@/detail/transcript/run-block";
import { useFolds } from "@/detail/transcript/run-work";
import type { Run } from "@/types/runs";

type Props = Omit<ComponentProps<typeof RunBlock>, "item" | "folds"> &
  Pick<RunBlockItem, "reply"> & { run: Run; newSession?: boolean };

export function RunAlone({ run, reply, newSession = false, ...props }: Props) {
  const item: RunBlockItem = {
    kind: "run",
    id: `run-${run.id}`,
    at: run.requested_at,
    run,
    reply,
    newSession,
    more: [],
    ends: 0,
  };
  return <RunBlock item={item} folds={useFolds([run])} {...props} />;
}
