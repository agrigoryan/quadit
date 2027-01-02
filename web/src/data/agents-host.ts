// The machine that runs the agents as every member may know it (GET
// /agents/host): whether agents run there, which programs it has and who is
// signed in to each, whose settings they work with, and whether the reader
// can start a sign-in from here (insights/agents/use-sign-in.ts).

import type { AgentModel } from "@/data/agent-models";
import { liveKey, useLive } from "@/data/live";
import { queryClient } from "@/data/query";
import { useStore } from "@/data/store";
import type { Program } from "@/types/core";

/** Whose settings the programs work with: only Quadit's, or also those of the person whose computer it is (core.Setup*). */
export type AgentSetup = "clean" | "personal";

interface HostProgram {
  program: Program;
  found: boolean;
  models: AgentModel[];
  checked_at?: number | null;
}

export interface AgentsHost {
  enabled?: boolean;
  setup?: AgentSetup;
  can_sign_in?: boolean;
  /** Where they run: "none" before any server took them. */
  where?: string;
  programs: HostProgram[] | null;
  logins?: { program: Program; signed_in: boolean; looking?: boolean; held_until?: number | null }[] | null;
}

export const HOST_PATH = "/agents/host";

/** Whether a program can work: "looking" while it was not looked at yet. */
export type ProgramState = "looking" | "missing" | "signed_out" | "ready";

/** How `program` is on the host; undefined while that is not known. */
export function programState(host: AgentsHost | undefined, program: Program): ProgramState | undefined {
  const seen = host?.programs?.find((p) => p.program === program);
  const login = host?.logins?.find((l) => l.program === program);
  if (!seen || !login || host?.where === "none") return undefined;
  if (!seen.checked_at) return "looking";
  if (!seen.found) return "missing";
  if (login.looking) return "looking";
  return login.signed_in ? "ready" : "signed_out";
}

/** While one of them cannot work: getting it ready changes with no event. */
const SOON_MS = 5_000;

/** The host, read again on a beat while one of `programs` cannot work; reads nothing for none. */
export function useAgentsHost(programs: readonly Program[]): AgentsHost | undefined {
  const last = queryClient.getQueryData<AgentsHost>(liveKey(useStore.getState().slug, HOST_PATH));
  const waiting = programs.some((program) => programState(last, program) !== "ready");
  return useLive<AgentsHost>(programs.length > 0 ? HOST_PATH : null, {
    only: [],
    everyMs: waiting ? SOON_MS : undefined,
  }).data;
}
