// The views of agents bound to their workspace (internal/engine/agents_workspaces.go):
// WorkspaceAgentsView (row kind workspace_agents), WorkspaceGrant (GET/PATCH
// /api/v1/admin/agents/workspaces), and its patch shape. The change
// workspace.agents.set is generated in changes.gen.ts.

import type { Program } from "@/types/core";

/**
 * A workspace's use of the install's agents, as every member reads it (row
 * kind workspace_agents, engine.WorkspaceAgentsView): its own switch and runs
 * at once, the install admin's grant, and the limit in force. `roots` to its
 * admins who are persons alone.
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
  /** By provider, the one that goes on with its work while it is at its usage limit; not in it: the work waits. */
  at_limit?: Partial<Record<Program, Program>>;
  /** The folders its admins may point projects into; empty: only an install admin sets a project's folder. */
  roots?: string[];
  updated_seq?: number;
};

/** A workspace as the install admin's Agents page lists it (GET /api/v1/admin/agents/workspaces). */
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
