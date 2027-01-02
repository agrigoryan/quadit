// The models each agent program offers and the reasoning levels each model
// takes, as the programs themselves list them on the machine that runs the
// agents (GET /agents/host, internal/core/models.go).

import { type AgentsHost, HOST_PATH, programState } from "@/data/agents-host";
import { liveKey, useLastRead, useLive, useNow } from "@/data/live";
import { queryClient } from "@/data/query";
import { useStore } from "@/data/store";
import { tMaybe } from "@/lib/i18n";
import { type Member, type Program, PROGRAMS } from "@/types/core";

/** A model a program offers (core.Model). */
export interface AgentModel {
  /** What an agent is set to for it. */
  id: string;
  name: string;
  /** Another id of the same model. */
  same?: string;
  /** The one the program works with when none is chosen. */
  default?: boolean;
  /** One the program keeps apart from those it suggests. */
  older?: boolean;
  /** The reasoning levels it takes, the lightest first; absent for one that takes none. */
  levels?: string[];
}

/** The reasoning levels the programs know, the lightest first (core.levelOrder). */
const LEVELS = ["none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"];
export const levelName = (level: string) => tMaybe(`agent.effort.${level}`, level);
/** Those to choose from while no list is known. */
const COMMON_LEVELS = ["low", "medium", "high"];

/** One of the programs agents run on, as people pick it: its models, and whether work on it can start now. */
export interface Provider {
  program: Program;
  models: AgentModel[];
  /** What keeps its work waiting; "" for nothing known. */
  waits: "" | "missing" | "signed_out" | "held";
  /** held: when its usage limit resets. */
  until?: number;
}

/** What one agent is set to work with. */
export type AgentRuns = Pick<Member, "program" | "account_id" | "model" | "effort">;

/**
 * What agents can run on, for `agent` when one is given: one with an
 * account of its own on a provider has another default model there, and
 * waits on another sign-in and limit than the machine's.
 */
export function useProviders(agent?: AgentRuns): Provider[] {
  const now = useNow();
  const last = useLastRead<AgentsHost>(HOST_PATH);
  // A program there that has given no list may be about to: it is asked as the server starts.
  const awaited = !!last?.programs?.some((p) => p.found && p.models.length === 0);
  const host = useLive<AgentsHost>(HOST_PATH, { only: [], everyMs: awaited ? 5000 : undefined }).data ?? last;
  return PROGRAMS.map((program) => {
    const models = host?.programs?.find((p) => p.program === program)?.models ?? [];
    if (agent?.account_id && agent.program === program) return { program, models: withoutDefault(models), waits: "" };
    const until = host?.logins?.find((l) => l.program === program)?.held_until ?? 0;
    const state = programState(host, program);
    if (state === "missing" || state === "signed_out") return { program, models, waits: state };
    return until > now ? { program, models, waits: "held", until } : { program, models, waits: "" };
  });
}

/** The models `program` offers, of those of `providers`. */
export const modelsOn = (providers: Provider[], program: Program | "" | undefined): AgentModel[] =>
  providers.find((p) => p.program === program)?.models ?? [];

/** A model's name for the timeline, from the list last read; its id until one was. */
export function lastKnownName(id: string): string {
  const host = queryClient.getQueryData<AgentsHost>(liveKey(useStore.getState().slug, HOST_PATH));
  return modelName(host?.programs?.flatMap((p) => p.models) ?? [], id);
}

/** A provider, a model of it and a reasoning level chosen together, "" each for nothing chosen. A model is never chosen without its provider. */
export interface ModelChoice {
  program: Program | "";
  model: string;
  effort: string;
}

export const NOTHING_CHOSEN: ModelChoice = { program: "", model: "", effort: "" };

/** What was chosen for a task, a chat or a schedule, as its row has it. */
export const choiceOf = (
  row: { program?: Program | ""; model?: string; effort?: string } | undefined,
): ModelChoice => ({
  program: row?.program ?? "",
  model: row?.model ?? "",
  effort: row?.effort ?? "",
});

export const sameChoice = (a: ModelChoice, b: ModelChoice) =>
  a.program === b.program && a.model === b.model && a.effort === b.effort;

/**
 * What work of `agent` is done with, `chosen` being what was chosen for it,
 * the nearest to the work first: core.Works. "" is the provider's own.
 */
export function worksWith(providers: Provider[], agent: AgentRuns, ...chosen: ModelChoice[]): ModelChoice {
  const program = chosen.find((c) => c.program)?.program || agent.program || "";
  const models = modelsOn(providers, program);
  // A choice for another provider says nothing about this one.
  const here = chosen.filter((c) => !c.program || c.program === program);
  const own = agent.program === program ? agent : {};
  const model = here.find((c) => c.model && modelOf(models, c.model))?.model ?? own.model ?? "";
  const effort = here.find((c) => c.effort)?.effort ?? own.effort ?? "";
  return { program, model, effort: levelKept(models, model, effort) };
}

/** A model by its name; by its id where it is not in the list, and "" where the program's own is not known. */
export const modelName = (models: AgentModel[], id: string) => modelOf(models, id)?.name ?? id;

/** A choice in words: "GPT-6.3-Astra High", and the provider where its own model is not known. */
export function choiceWords(providers: Provider[], { program, model, effort }: ModelChoice): string {
  const name =
    modelName(modelsOn(providers, program), model) || (program ? tMaybe(`run.program.${program}`, program) : "");
  return [name, effort && levelName(effort)].filter(Boolean).join(" ");
}

/** The model an agent set to `id` works with; undefined for one that is not in the list. */
export function modelOf(models: AgentModel[], id: string): AgentModel | undefined {
  return models.find((m) => (id === "" ? m.default : m.id === id || m.same === id));
}

/** The models for an agent with an account of its own, whose default is not known (core.WithoutDefault). */
export const withoutDefault = (models: AgentModel[]) => models.map((m) => ({ ...m, default: false }));

/** The reasoning levels to choose from for an agent set to the model `id`: every one its program has when the model is not known. */
export function levelsOf(models: AgentModel[], id: string): string[] {
  const model = modelOf(models, id);
  if (model) return model.levels ?? [];
  if (models.length === 0) return COMMON_LEVELS;
  return LEVELS.filter((level) => models.some((m) => m.levels?.includes(level)));
}

/** The level that stays chosen as the model changes to `id`: the same, or the highest it takes below that; as it is for a model that is not known (core.LevelFor). */
export function levelKept(models: AgentModel[], id: string, level: string): string {
  const levels = modelOf(models, id)?.levels ?? [];
  if (level === "" || !modelOf(models, id) || levels.includes(level)) return level;
  return LEVELS.slice(0, Math.max(LEVELS.indexOf(level), 0)).findLast((lower) => levels.includes(lower)) ?? "";
}
