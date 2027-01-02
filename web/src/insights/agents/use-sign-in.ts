// A program's own sign-in, in the browser of the computer that runs the
// agents: Quadit starts it there, and hears it end.

import { useMutation } from "@tanstack/react-query";
import { adminKeys } from "@/admin/data";
import { HOST_PATH } from "@/data/agents-host";
import { api } from "@/data/api";
import { useHostRequest } from "@/data/host-request";
import { liveKey } from "@/data/live";
import { PLANS_PATH } from "@/data/plans";
import { queryClient } from "@/data/query";
import { useStore } from "@/data/store";
import type { Program } from "@/types/core";
import type { HostRequest } from "@/types/host-requests";

/** Reads again everything that says whether the agents can work, and what waits for it. */
export function readAgain() {
  const { slug } = useStore.getState();
  for (const queryKey of [
    liveKey(slug, HOST_PATH),
    liveKey(slug, PLANS_PATH),
    liveKey(slug, "/agents"),
    adminKeys.agents,
  ])
    void queryClient.invalidateQueries({ queryKey });
}

/**
 * Signs `program` in: `start` opens its own sign-in in the browser, and
 * starts it anew while one is under way. `request` is the one under way or
 * ended, `error` why none could be started.
 */
export function useSignIn(program: Program) {
  const ask = useMutation({
    mutationFn: () => api.post<{ request: HostRequest }>("/api/v1/admin/agents/sign-in", { program }),
  });
  const request = useHostRequest(ask.data?.request, undefined, readAgain);
  return { start: () => ask.mutate(), starting: ask.isPending, request, error: ask.error };
}
