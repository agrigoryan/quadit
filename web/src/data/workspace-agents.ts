// The workspace's use of the install's agents, for the settings that change
// it and for what stands beside a run that waits.

import type { useCan } from "@/data/access";
import { mutate } from "@/data/mutate";
import { useRow, useWorkspaceId } from "@/data/selectors";
import type { Member, Program } from "@/types/core";
import type { WorkspaceAgents } from "@/types/workspace-agents";

/** The workspace's row; none from a server before the workspace agents. */
export const useWorkspaceAgents = (): WorkspaceAgents | undefined => useRow("workspace_agents", useWorkspaceId());

/** Whether `me` changes it: a workspace admin who is a person without project limits, never an agent. */
export const maySetWorkspaceAgents = (can: ReturnType<typeof useCan>, me: Member) =>
  can.administer && me.kind !== "agent" && (me.scope?.projects?.length ?? 0) === 0;

/** Has `to` go on with the work of `program` while that is at its usage limit, "" for the work to wait; shown at once. */
export function setAtLimit(row: WorkspaceAgents, program: Program, to: Program | "") {
  const { [program]: _, ...others } = row.at_limit ?? {};
  return mutate(
    { type: "workspace.agents.set", args: { at_limit: { [program]: to } } },
    (tx) => tx.patch("workspace_agents", row.workspace_id, { at_limit: to ? { ...others, [program]: to } : others }),
    { quiet: true },
  );
}
