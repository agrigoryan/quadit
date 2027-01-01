// The install's agents as the admin area reads and changes them (runners
// design v3.2, 4.1): GET /api/v1/admin/agents, read into the query cache;
// its settings changed with PATCH, which answers as GET; and the acts that
// need the host (check the programs, clear a quarantine, list leftovers)
// asked as requests, which the page follows to their answers by their ids
// (data/host-request.ts), and, should that fail, by reading the whole again
// on a slower beat while one is open. Moving the agents here is the one act that is
// not a request: this server takes the hold itself.

import { useMutation, useQuery } from "@tanstack/react-query";
import { adminKeys } from "@/admin/data";
import { api } from "@/data/api";
import type { AgentSetup } from "@/data/agents-host";
import { queryClient } from "@/data/query";
import type { Program } from "@/types/core";
import type { HostRequest } from "@/types/host-requests";
import type { WorkspaceGrant, WorkspaceGrantChange } from "@/types/workspace-agents";

/** Which machine runs the agents, and whether it is this server. */
export interface AgentHold {
  /** The machine whose data folder runs the agents; null before any server took them. */
  host_id: string | null;
  /** This server's machine. */
  this_host: string;
  fence: number;
  binding: number;
  taken_at?: number | null;
  /** When the agents last moved: nothing starts for 30 s after it. */
  bound_at?: number | null;
  /** Whether this very server holds the agents now. */
  holder_here: boolean;
}

/** A program as the host's last probe found it. */
export interface ProgramSeen {
  program: Program;
  found: boolean;
  version: string;
  path: string;
  /** What to type on that machine to sign it in for its runs. */
  sign_in_command: string;
  checked_at?: number | null;
}

/** The host's own sign-in of a program, and its usage hold. */
export interface HostLogin {
  account_id: string;
  program: Program;
  signed_in: boolean;
  /** Not known to be signed in because the host has yet to look, or looks again. */
  looking?: boolean;
  checked_at?: number | null;
  held_until?: number | null;
  held_reason?: "usage_limit" | null;
  /** Usage limits met in a row. */
  limit_streak: number;
}

/** An install-level or workspace-owned API-key account (never includes the key value). */
export interface AgentAccount {
  id: string;
  kind: "api_key";
  program: Program;
  workspace_id?: string;
  scope: "install" | "workspace";
  name: string;
  container_image?: string;
  held_until?: number | null;
  held_reason?: "usage_limit" | null;
  limit_streak: number;
  created_at: number;
  updated_at: number;
  agents: number;
}

export interface AccountCreateInput {
  program: Program;
  name: string;
  api_key: string;
  container_image?: string;
}

export interface AccountUpdateInput {
  name?: string;
  api_key?: string;
  container_image?: string;
}

/** Something the host could not end cleanly, held until it is proven gone (a group, or everything when its record is unreadable). */
export interface Quarantine {
  id: string;
  kind: "group" | "everything";
  words: string;
  /** Of an earlier machine that ran the agents: it keeps nothing here, and clearing it closes it at once. */
  foreign?: boolean;
  since: number;
}

export interface AgentsAdmin {
  enabled: boolean;
  /** Whether this server process was started to run agents: only then may it take them ("run agents here"). */
  can_hold: boolean;
  /** How many runs at once, 1 to 16. */
  parallel: number;
  paused: boolean;
  hold: AgentHold;
  programs: ProgramSeen[];
  logins: HostLogin[];
  /** Install-level API-key accounts. */
  accounts?: AgentAccount[];
  /** What is under way now. */
  open: { runs: number; operations: number };
  quarantine: Quarantine[];
  /** Recent requests to the host, newest first, open ones and answered ones. */
  requests: HostRequest[];
  /** Whether a workspace made from now on may run agents (its grant's `allowed`). */
  new_workspaces_allowed?: boolean;
  /** Whether work cut short as Quadit stopped goes on by itself once it runs again. */
  continue_interrupted?: boolean;
  /** Execution isolation mode: host process or Docker/OCI container. */
  isolation?: "host" | "container";
  /** Whose settings the programs work with. */
  setup?: AgentSetup;
  /** Whether a sign-in started from here opens in the reader's own browser: an install admin's, at the computer that runs the agents. */
  can_sign_in?: boolean;
  /** Default container image used when isolation === "container" (accounts may override). */
  container_image?: string;
  /** The names (NAME* for those starting so) of the variables of the server's own environment its agents' programs are given (--agents-pass-env). */
  pass_env?: string[] | null;
}

export type AgentsChange = Partial<
  Pick<
    AgentsAdmin,
    | "enabled"
    | "parallel"
    | "paused"
    | "new_workspaces_allowed"
    | "continue_interrupted"
    | "setup"
    | "isolation"
    | "container_image"
  >
>;

export const PARALLEL_MIN = 1;
export const PARALLEL_MAX = 16;

const PATH = "/api/v1/admin/agents";

/** How often the page reads again: while a request waits for its answer (each is followed by its id, this is the fallback), else now and then. */
const OPEN_EVERY = 10_000;
const IDLE_EVERY = 30_000;

export const useAgentsAdmin = () =>
  useQuery({
    queryKey: adminKeys.agents,
    queryFn: ({ signal }) => api.get<AgentsAdmin>(PATH, signal),
    refetchInterval: (query) => (query.state.data?.requests.some((r) => r.state === "open") ? OPEN_EVERY : IDLE_EVERY),
  });

export const readAgain = () => queryClient.invalidateQueries({ queryKey: adminKeys.agents });

/** Changes the agents' settings; the answer is the whole page's, shown at once. Throws the server's refusal. */
export function useChangeAgents() {
  return useMutation({
    mutationFn: (change: AgentsChange) => api.patch<AgentsAdmin>(PATH, change),
    onSuccess: (out) => queryClient.setQueryData(adminKeys.agents, out),
  });
}

/** Asks the host something (a probe, a quarantine's clear, the leftovers); the page then follows the request. */
export function useAskHost() {
  return useMutation({
    mutationFn: (path: "/check" | "/leftovers" | `/quarantine/${string}/clear`) =>
      // A clear of an earlier machine's is done at once: no request, `cleared`.
      api.post<{ request: HostRequest | null; cleared?: boolean }>(`${PATH}${path}`),
    onSettled: readAgain,
  });
}

/** Moves the agents to this server's machine, against the hold as the page saw it. Throws holder_alive or hold_changed. */
export function useRunHere() {
  return useMutation({
    mutationFn: (seen: Pick<AgentHold, "host_id" | "fence">) =>
      api.post<object>(`${PATH}/here`, { understood: true, seen: { host_id: seen.host_id, fence: seen.fence } }),
    onSettled: readAgain,
  });
}

/** Every workspace's grant of the install's agents (workspace agents design, "API"), with its runs under way. */
export const useWorkspaceGrants = () =>
  useQuery({
    queryKey: adminKeys.agentsWorkspaces,
    queryFn: ({ signal }) => api.get<WorkspaceGrant[]>(`${PATH}/workspaces`, signal),
    refetchInterval: IDLE_EVERY,
  });

/** Changes one workspace's grant (allowed, ceiling, folders); the answer is its row, put in the list at once. Throws the server's refusal. */
export function useChangeGrant() {
  return useMutation({
    mutationFn: ({ id, change }: { id: string; change: WorkspaceGrantChange }) =>
      api.patch<WorkspaceGrant>(`${PATH}/workspaces/${encodeURIComponent(id)}`, change),
    onSuccess: (row) =>
      queryClient.setQueryData<WorkspaceGrant[]>(adminKeys.agentsWorkspaces, (list) =>
        list?.map((g) => (g.workspace.id === row.workspace.id ? { ...g, ...row } : g)),
      ),
  });
}

export function useCreateInstallAccount() {
  return useMutation({
    mutationFn: (input: AccountCreateInput) => api.post<AgentAccount>(`${PATH}/accounts`, input),
    onSuccess: readAgain,
  });
}

export function useUpdateInstallAccount() {
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: AccountUpdateInput }) =>
      api.patch<AgentAccount>(`${PATH}/accounts/${encodeURIComponent(id)}`, input),
    onSuccess: readAgain,
  });
}

export function useDeleteInstallAccount() {
  return useMutation({
    mutationFn: (id: string) => api.del(`${PATH}/accounts/${encodeURIComponent(id)}`),
    onSuccess: readAgain,
  });
}
