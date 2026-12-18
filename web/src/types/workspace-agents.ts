// The shapes of agents bound to their workspace (workspace agents design,
// 2026-12-18, "API"), written by hand until the server's branch is joined.
// HAND-WRITTEN STAND-INS: each is replaced by the generated one at the join
// (make generate), and the change below goes with changes.gen.ts.

import "@/types/changes.gen";

/**
 * A workspace's use of the install's agents, as every member reads it (row
 * kind workspace_agents): its own switch and runs at once, the install
 * admin's grant, and the limit in force. `roots` to its admins who are
 * persons alone. REPLACE with the generated row at the join.
 */
export type WorkspaceAgents = {
  workspace_id: string;
  /** Its admins' switch. */
  enabled: boolean;
  /** Its own runs at once; null: the ceiling (or the install's limit). */
  parallel: number | null;
  /** The install admin lets it run agents on this install. */
  allowed: boolean;
  /** The install admin's most runs at once for it; null: the install's own limit. */
  ceiling: number | null;
  /** The runs at once in force: the least of its own, the ceiling and the install's. */
  limit: number;
  /** The folders its admins may point projects into; empty: only an install admin sets a project's folder. */
  roots?: string[];
  updated_seq?: number;
};

/** A workspace as the install admin's Agents page lists it (GET /api/v1/admin/agents/workspaces). REPLACE at the join. */
export interface WorkspaceGrant {
  workspace: { id: string; slug: string; name: string };
  allowed: boolean;
  ceiling: number | null;
  roots: string[];
  enabled: boolean;
  parallel: number | null;
  /** Its runs under way now. */
  runs: number;
  /** How many of its projects' folders lie outside its folders (a folder taken away since). */
  sources_outside_roots: number;
}

/** What the install admin changes of a workspace's grant (PATCH /api/v1/admin/agents/workspaces/{id}). */
export type WorkspaceGrantChange = Partial<Pick<WorkspaceGrant, "allowed" | "ceiling" | "roots">>;

declare module "@/types/changes.gen" {
  interface Changes {
    /** A workspace admin who is a person turns the workspace's agents on or off, and sets its runs at once. REPLACE at the join. */
    "workspace.agents.set": {
      enabled?: boolean;
      parallel?: number | null;
    };
  }
}
