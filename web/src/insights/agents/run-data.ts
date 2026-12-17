// Agents' runs as these pages read them. The store has the runs of the last
// days from the start, and the feed keeps each one current. Older runs a
// page asks for are fetched once and put into the store, where the feed
// keeps them current like the rest. The key those fetches are cached under
// is here.

import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { api, workspacePath } from "@/data/api";
import { inWorkspace, readError } from "@/data/query";
import { getRow, useRows, useSlug } from "@/data/selectors";
import { getState, mergeRows } from "@/data/store";
import type { Run } from "@/types/runs";

/**
 * Runs matching a /list/runs query ("agent=ID", "task=KEY", "limit=300"),
 * newest first, kept current. `keep` picks the store rows that belong to
 * the same set; give the same function each render (one at module level,
 * or memoized), or the list is sorted afresh each time. When the fetch
 * fails, `error` says why: the runs shown are then only the recent ones
 * the store had.
 */
export function useRuns(
  query: string | null,
  keep: (run: Run) => boolean,
): { runs: Run[]; loading: boolean; error: string } {
  const slug = useSlug();
  // Asked again when the stream comes back: a copy fetched afresh after a long gap gets its older runs back.
  const fetched = useQuery({
    queryKey: [...inWorkspace(slug), "runs", query],
    queryFn: async ({ signal }) => {
      const out = await api.get<{ runs: Run[] }>(workspacePath(slug, `/list/runs?${query}`), signal);
      // A run the store already has is newer there: the feed has been at it.
      if (getState().slug === slug)
        mergeRows(
          "runs",
          out.runs.filter((run) => !getRow("runs", run.id)),
        );
      return true;
    },
    enabled: query !== null,
  });

  const stored = useRows("runs");
  const runs = useMemo(() => stored.filter(keep).sort(newestFirst), [stored, keep]);
  return { runs, loading: query !== null && fetched.isPending, error: readError(fetched.error) };
}

/** Orders runs newest first, by when each was asked for. */
export const newestFirst = (a: Run, b: Run) => b.requested_at - a.requested_at;
