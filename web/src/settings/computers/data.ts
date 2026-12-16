// The computers a person sees on Settings → Computers, read from the server
// and changed there. A computer is not a synced row: its owner's runner
// calls the server all the time, so the list is read again every 30 s.

import { useMutation, useQuery } from "@tanstack/react-query";
import { api, workspacePath } from "@/data/api";
import { inWorkspace, queryClient } from "@/data/query";
import { useSlug } from "@/data/selectors";
import type { Computer } from "@/types/runners";

const computersKey = (slug: string) => [...inWorkspace(slug), "runners"] as const;

/** How often the list is read again, so that online and last seen stay true. */
export const COMPUTERS_EVERY_MS = 30_000;

/** The computers the person may see: their own, every one for an admin. */
export function useComputers() {
  const slug = useSlug();
  return useQuery({
    queryKey: computersKey(slug),
    queryFn: ({ signal }) => api.get<{ runners: Computer[] }>(workspacePath(slug, "/runners"), signal),
    select: (out) => out.runners,
    refetchInterval: COMPUTERS_EVERY_MS,
  });
}

/** What may be changed of a computer from this page. */
export type ComputerChange = { name?: string; paused?: boolean };

/** Renames, pauses or resumes a computer; the list is read again either way. */
export function useChangeComputer() {
  const slug = useSlug();
  return useMutation({
    mutationFn: ({ id, ...change }: ComputerChange & { id: string }) =>
      api.patch(workspacePath(slug, `/runners/${id}`), change),
    onSettled: () => queryClient.invalidateQueries({ queryKey: computersKey(slug) }),
  });
}

/** Removes a computer: its token stops working. The list is read again either way. */
export function useRemoveComputer() {
  const slug = useSlug();
  return useMutation({
    mutationFn: (id: string) => api.del(workspacePath(slug, `/runners/${id}`)),
    onSettled: () => queryClient.invalidateQueries({ queryKey: computersKey(slug) }),
  });
}
