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
import type { Operation, OperationRead, Worktree } from "@/types/worktrees";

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
