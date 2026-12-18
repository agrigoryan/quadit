// Follows one request to the machine that runs the agents to its answer, by
// its id (GET /api/v1/host-requests/{id}: its asker, an install admin, and
// for a project's request that project's admins may read it). It is read
// again every second while it is open, and once answered the page's own read
// is asked again (`answered`), since the answer changed what it shows. When
// the request cannot be read by its id, the page's own read, which brings
// its requests too, is all there is: the newer of the two is shown.

import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { api } from "@/data/api";
import type { HostRequest } from "@/types/host-requests";

const EVERY = 1_000;

export const hostRequestKey = (id: string) => ["host-request", id] as const;

/** Answered beats open; else the one read last (`answered_at`, `taken_at`). */
function newer(a: HostRequest | undefined, b: HostRequest | undefined): HostRequest | undefined {
  if (!a || !b) return a ?? b;
  if ((a.state === "open") !== (b.state === "open")) return a.state === "open" ? b : a;
  return (b.answered_at ?? b.taken_at ?? 0) > (a.answered_at ?? a.taken_at ?? 0) ? b : a;
}

/**
 * `asked` as it is now: followed by its id while it is open, or as the
 * page's read last brought it (`seen`). `answered` runs once when it is
 * answered here.
 */
export function useHostRequest(
  asked: HostRequest | undefined,
  seen: HostRequest | undefined,
  answered?: () => unknown,
): HostRequest | undefined {
  const id = asked?.id ?? seen?.id;
  const query = useQuery({
    queryKey: hostRequestKey(id ?? ""),
    queryFn: ({ signal }) =>
      api.get<{ request: HostRequest }>(`/api/v1/host-requests/${encodeURIComponent(id ?? "")}`, signal),
    enabled: !!id && (asked ?? seen)?.state === "open",
    // A request that cannot be read by its id is left to the page's read.
    refetchInterval: (q) =>
      q.state.error ? false : !q.state.data || q.state.data.request.state === "open" ? EVERY : false,
    retry: false,
  });
  const now = newer(newer(asked, seen), query.data?.request);
  const state = now?.state;
  const told = useRef<string | undefined>(undefined);
  const latest = useRef(answered);
  useEffect(() => {
    latest.current = answered;
  });
  useEffect(() => {
    if (!id || !state || state === "open" || told.current === id) return;
    // Told once, for a request this page followed while it was open.
    if (asked?.id === id || query.data) {
      told.current = id;
      void latest.current?.();
    }
  }, [id, state, asked?.id, query.data]);
  return now;
}
