// A person's acts on a task's worktree and on the merges and removals of it
// (runners design v3.2, 3.6–3.8 and 4.1), each a route of the workspace:
// merge the task's work (C19ah), remove (by the tree's id, confirmed against what an earlier removal
// found), inspect again and close an interrupted merge (requests the
// machine that runs the agents answers), abandon, accept a loss, cancel a
// waiting one; and an operation read with what it found. The rows they
// change come back through the feed.

import { useQuery } from "@tanstack/react-query";
import { ApiError, api, workspacePath } from "@/data/api";
import { useCan } from "@/data/access";
import { useMe } from "@/data/selectors";
import { newId } from "@/lib/ids";
import type { Task } from "@/types/core";
import type { HostRequest } from "@/types/host-requests";
import type { Inventory, InventoryFacts, Operation, OperationRead, PathFact, Worktree } from "@/types/worktrees";

const tree = (slug: string, id: string, act: string) =>
  workspacePath(slug, `/worktrees/${encodeURIComponent(id)}/${act}`);
const operation = (slug: string, id: string, act = "") =>
  workspacePath(slug, `/operations/${encodeURIComponent(id)}${act ? `/${act}` : ""}`);

/**
 * Removes a tree, or, with `confirms`, the inventory an earlier removal
 * found: it holds only if a new look finds the same. The answer waits up to
 * 30 s for the end; one still running then comes later through the feed.
 */
export const removeTree = (slug: string, id: string, confirms?: string) =>
  api.post<{ operation: Operation }>(tree(slug, id, "remove"), {
    request_id: newId(),
    ...(confirms ? { confirms } : {}),
  });

/**
 * Merges task `key`'s latest worktree, as a person. The answer is held until
 * the merge ends; the operation comes through the feed meanwhile.
 */
export const mergeTask = (slug: string, key: string) =>
  api.post<{ operation: Operation }>(workspacePath(slug, `/tasks/${encodeURIComponent(key)}/merge`), {
    request_id: newId(),
    intent: "merge",
  });

/** Has the machine look at the tree again: a request. */
export const inspectTree = (slug: string, id: string) => api.post<{ request: HostRequest }>(tree(slug, id, "inspect"));

/** Stops looking after the tree, as it was read (`version`); nothing on disk is touched. */
export const abandonTree = (slug: string, w: Pick<Worktree, "id" | "updated_seq">, words: string) =>
  api.post<{ worktree: Worktree }>(tree(slug, w.id, "abandon"), { expect: { version: w.updated_seq }, words });

/** Accepts that a lost tree's work is gone. */
export const acceptLoss = (slug: string, id: string) => api.post<{ worktree: Worktree }>(tree(slug, id, "accept-loss"));

/** Cancels an operation that has not started. */
export const cancelOperation = (slug: string, id: string) =>
  api.post<{ operation: Operation }>(operation(slug, id, "cancel"));

/**
 * Closes an interrupted operation, with what the person found: a removal is
 * asked again in the same write (`again`, a new request), or closed when it
 * is of an earlier machine; a merge is a request: the machine reads the
 * checkout's tip and answers whether it holds the merge.
 */
export const closeOperation = (slug: string, id: string, words: string, again: boolean) =>
  api.post<{ operation?: Operation; request?: HostRequest }>(operation(slug, id, "close"), {
    words,
    ...(again ? { request_id: newId() } : {}),
  });

/** An operation with its steps and what it found, for whom may read them; `id` null reads nothing. */
export function useOperation(slug: string, id: string | null) {
  return useQuery({
    queryKey: ["operation", slug, id],
    queryFn: ({ signal }) => api.get<OperationRead>(operation(slug, id ?? ""), signal),
    enabled: !!id,
    staleTime: 60_000,
  });
}

/** A step's facts as sent: a Go []byte is base64 of the JSON; anything else is taken as it is. */
function decoded(facts: unknown): unknown {
  if (typeof facts !== "string") return facts;
  try {
    const bytes = Uint8Array.from(atob(facts), (c) => c.charCodeAt(0));
    return JSON.parse(new TextDecoder().decode(bytes)) as unknown;
  } catch {
    return null;
  }
}

type Part = Pick<InventoryFacts, "at_risk" | "refs"> & { entries?: PathFact[] };
type ModeFacts = Omit<InventoryFacts, "branch" | "admin"> & {
  folder?: Part | null;
  admin?: PathFact[] | Part | null;
  branch?: InventoryFacts["branch"] | (Part & { branch?: InventoryFacts["branch"] }) | null;
};

/** A mode's facts (runner/place) brought to one shape: see inventoryOf. */
function factsOf(mode: Inventory["mode"], raw: unknown): InventoryFacts | null {
  if (!raw || typeof raw !== "object") return null;
  if (mode === "tree") return raw;
  const m = raw as ModeFacts;
  const ofBranch = m.branch && "digest" in m.branch ? (m.branch as Part & { branch?: InventoryFacts["branch"] }) : null;
  const admin = m.admin && !Array.isArray(m.admin) ? m.admin : null;
  return {
    branch: mode === "branch" ? (m.branch as InventoryFacts["branch"]) : ofBranch?.branch,
    at_risk: [...(admin?.at_risk ?? []), ...(ofBranch?.at_risk ?? []), ...(mode === "branch" ? (m.at_risk ?? []) : [])],
    refs: admin?.refs ?? [],
    untracked: m.folder?.entries ?? [],
    admin: admin?.entries ?? [],
  };
}

/**
 * What a removal that stopped found, from the operation as its project's
 * admins read it: its inventory, or, where the read has none, the
 * inspected step's (seam.InventoryRecord, its facts base64 of their JSON).
 * Its mode's facts (runner/place) are brought to one shape: a registered
 * tree's as they are; a plain folder's entries as untracked; a git
 * record's entries as its folder's files, with its commits and refs at
 * risk; the branch's commits at risk with them. Named by the id a
 * confirmation sends (the result's inventory); null when it is not there
 * to read.
 */
export function inventoryOf(read: OperationRead | undefined, op: Operation): Inventory | null {
  const id = op.result?.inventory ?? read?.operation.inventory?.id ?? op.inventory_id;
  const top = read?.operation.inventory;
  const record =
    top ?? read?.operation.steps?.findLast((s) => s.step === "inspected" && s.data?.inventory)?.data?.inventory;
  if (!id || !record) return null;
  const facts = factsOf(record.mode, decoded(record.facts));
  return facts ? { id, mode: record.mode, facts } : null;
}

/** Whether the reader may act on the trees of project `projectId`: an admin of it, as a person. */
export function useTreeAdmin(projectId: string | undefined): boolean {
  const me = useMe();
  const can = useCan();
  return !!projectId && can.administer && can.edit(projectId) && me.kind !== "agent";
}

/** Whether the reader may merge the work of `task`: one who may change it, as a person. */
export function useMayMerge(task: Task): boolean {
  const me = useMe();
  const can = useCan();
  return can.editTask(task) && me.kind !== "agent";
}

/** A refusal of an act on a tree, by its code; null for one these do not name. */
export function treeRefusalCode(err: unknown): "tree_busy" | "merge_unresolved" | "worktree_live" | null {
  if (!(err instanceof ApiError)) return null;
  if (err.code === "tree_busy" && err.reason === "merge_unresolved") return "merge_unresolved";
  if (err.code === "tree_busy" || err.code === "merge_unresolved" || err.code === "worktree_live") return err.code;
  return null;
}
